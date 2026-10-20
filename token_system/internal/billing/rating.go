package billing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

const defaultTimezone = "Asia/Shanghai"

// RatingLine is one priced slice. Amounts are already rounded; display must not re-rate.
type RatingLine struct {
	Meter      string `json:"meter"`
	Quantity   int64  `json:"quantity"`
	UnitPrice  string `json:"unit_price"`
	TierCoef   string `json:"tier_coef"`
	TimeCoef   string `json:"time_coef"`
	ListAmount string `json:"list_amount"`
	Unit       string `json:"unit"`
}

// RatingDetail is stored on charge ledger rows and read back by bills.
type RatingDetail struct {
	Lines               []RatingLine `json:"lines"`
	ListAmount          string       `json:"list_amount"`
	DiscountAmount      string       `json:"discount_amount,omitempty"`
	ListCurrency        string       `json:"list_currency"`
	FXRate              string       `json:"fx_rate"`
	RawSettlement       string       `json:"raw_settlement"`
	CostReal            string       `json:"cost_real"`
	Capped              bool         `json:"capped"`
	BillableTokens      int64        `json:"billable_tokens"`
	PeriodSettledBefore int64        `json:"period_settled_before"`
}

// FXSnapshot is the rate that turns list currency into settlement currency.
// Rate 1 with ID 0 means the currencies match and no row is required.
type FXSnapshot struct {
	ID   int64
	Rate decimal.Decimal
}

type ratedUsage struct {
	Input      int64
	CacheWrite int64
	CacheRead  int64
	Reasoning  int64
	Output     int64
	ToolCalls  int64
	Legacy     bool
	Prices     map[string]decimal.Decimal
	TimeCoef   decimal.Decimal
	Bands      []tierBand
}

type tierBand struct {
	From int64
	To   *int64
	Coef decimal.Decimal
}

type ruleDoc struct {
	TimeWindows []windowRaw         `json:"time_windows"`
	Tiers       []tierRaw           `json:"tiers"`
	Meters      map[string]meterRaw `json:"meters"`
}

type windowRaw struct {
	Days  string          `json:"days"`
	Start string          `json:"start"`
	End   string          `json:"end"`
	Coef  json.RawMessage `json:"coef"`
}

type tierRaw struct {
	Upto json.RawMessage `json:"upto_tokens"`
	Coef json.RawMessage `json:"coef"`
}

type meterRaw struct {
	Price json.RawMessage `json:"price"`
	Unit  string          `json:"unit"`
}

type parsedWindow struct {
	Days  map[int]struct{}
	Start int
	End   int
	Coef  decimal.Decimal
}

var meterOrder = []string{"input", "cache_write", "cache_read", "reasoning", "output"}

var allowedMeters = map[string]struct{}{
	"cache_read":  {},
	"cache_write": {},
	"reasoning":   {},
	"tool_call":   {},
}

// ComputeCharge prices one request. applyCap limits the settlement amount to costEst.
// Empty rules keep the legacy prompt × input + completion × output formula.
func ComputeCharge(usage ChargeInput, price PriceSnapshot, fx FXSnapshot, periodSettled int64, costEst decimal.Decimal, applyCap bool) (ChargeResult, error) {
	if periodSettled < 0 {
		return ChargeResult{}, fmt.Errorf("%w: period settled tokens", ErrPriceUnavailable)
	}
	if fx.Rate.LessThanOrEqual(zero) {
		return ChargeResult{}, fmt.Errorf("%w: exchange rate", ErrPriceUnavailable)
	}
	rated, billable, err := prepareUsage(usage, price)
	if err != nil {
		return ChargeResult{}, err
	}
	lines := make([]RatingLine, 0, 6)
	cursor := periodSettled
	for _, meter := range meterOrder {
		qty := meterQty(rated, meter)
		if qty <= 0 {
			continue
		}
		unitPrice := rated.Prices[meter]
		slices, next, err := sliceTiers(rated.Bands, cursor, qty)
		if err != nil {
			return ChargeResult{}, err
		}
		cursor = next
		for _, sl := range slices {
			amt := lineAmount(sl.qty, unitPrice, sl.coef, rated.TimeCoef, true)
			lines = append(lines, RatingLine{
				Meter:      meter,
				Quantity:   sl.qty,
				UnitPrice:  unitPrice.StringFixed(8),
				TierCoef:   sl.coef.StringFixed(8),
				TimeCoef:   rated.TimeCoef.StringFixed(8),
				ListAmount: amt.StringFixed(8),
				Unit:       "1k_tokens",
			})
		}
	}
	if rated.ToolCalls > 0 {
		unitPrice := rated.Prices["tool_call"]
		amt := lineAmount(rated.ToolCalls, unitPrice, decimal.NewFromInt(1), rated.TimeCoef, false)
		lines = append(lines, RatingLine{
			Meter:      "tool_call",
			Quantity:   rated.ToolCalls,
			UnitPrice:  unitPrice.StringFixed(8),
			TierCoef:   "1.00000000",
			TimeCoef:   rated.TimeCoef.StringFixed(8),
			ListAmount: amt.StringFixed(8),
			Unit:       "count",
		})
	}
	list := zero
	gross := zero
	one := decimal.NewFromInt(1)
	for i := range lines {
		net := dec(lines[i].ListAmount)
		list = list.Add(net)
		qty := lines[i].Quantity
		unit := catalogUnit(price, lines[i].Meter, dec(lines[i].UnitPrice))
		perK := lines[i].Unit == "1k_tokens"
		gross = gross.Add(lineAmount(qty, unit, one, one, perK))
	}
	raw := list.Mul(fx.Rate).RoundBank(exp8)
	grossSettle := gross.Mul(fx.Rate).RoundBank(exp8)
	discount := grossSettle.Sub(raw)
	if discount.IsNegative() {
		discount = zero
		grossSettle = raw
	}
	result := ChargeResult{
		CostReal:        raw,
		ListAmount:      list,
		GrossSettlement: grossSettle,
		DiscountAmount:  discount,
		Lines:           lines,
		BillableTokens:  billable,
		FXRate:          fx.Rate,
	}
	if !applyCap {
		return result, nil
	}
	if raw.LessThanOrEqual(costEst) || (costEst.IsZero() && raw.IsZero()) {
		return result, nil
	}
	result.Capped = true
	result.Gap = raw.Sub(costEst)
	if costEst.IsNegative() {
		costEst = zero
	}
	result.CostReal = costEst
	return result, nil
}

func catalogUnit(price PriceSnapshot, meter string, charged decimal.Decimal) decimal.Decimal {
	switch meter {
	case "input", "cache_write", "cache_read":
		if price.CatalogInput.GreaterThan(zero) {
			return price.CatalogInput
		}
	case "output", "reasoning":
		if price.CatalogOutput.GreaterThan(zero) {
			return price.CatalogOutput
		}
	}
	return charged
}

func meterQty(u ratedUsage, meter string) int64 {
	switch meter {
	case "input":
		return u.Input
	case "cache_write":
		return u.CacheWrite
	case "cache_read":
		return u.CacheRead
	case "reasoning":
		return u.Reasoning
	case "output":
		return u.Output
	default:
		return 0
	}
}

func lineAmount(qty int64, price, tierCoef, timeCoef decimal.Decimal, perK bool) decimal.Decimal {
	if qty <= 0 {
		return zero
	}
	amt := decimal.NewFromInt(qty).Mul(price).Mul(tierCoef).Mul(timeCoef)
	if perK {
		amt = amt.Div(decimal.NewFromInt(TokenUnit))
	}
	return amt.RoundBank(exp8)
}

type tierSlice struct {
	qty  int64
	coef decimal.Decimal
}

func sliceTiers(bands []tierBand, cursor, qty int64) ([]tierSlice, int64, error) {
	if qty <= 0 {
		return nil, cursor, nil
	}
	if cursor < 0 {
		return nil, cursor, fmt.Errorf("%w: tier cursor", ErrPriceUnavailable)
	}
	if len(bands) == 0 {
		return []tierSlice{{qty: qty, coef: decimal.NewFromInt(1)}}, cursor + qty, nil
	}
	out := make([]tierSlice, 0, 2)
	left := qty
	pos := cursor
	for left > 0 {
		band, ok := bandAt(bands, pos)
		if !ok {
			return nil, pos, fmt.Errorf("%w: tier gap", ErrPriceUnavailable)
		}
		take := left
		if band.To != nil {
			room := *band.To - pos
			if room <= 0 {
				return nil, pos, fmt.Errorf("%w: tier gap", ErrPriceUnavailable)
			}
			if room < take {
				take = room
			}
		}
		out = append(out, tierSlice{qty: take, coef: band.Coef})
		pos += take
		left -= take
	}
	return out, pos, nil
}

func bandAt(bands []tierBand, pos int64) (tierBand, bool) {
	for _, b := range bands {
		if pos < b.From {
			return tierBand{}, false
		}
		if b.To == nil || pos < *b.To {
			return b, true
		}
	}
	return tierBand{}, false
}

func prepareUsage(usage ChargeInput, price PriceSnapshot) (ratedUsage, int64, error) {
	if usage.PromptTokens < 0 || usage.CompletionTokens < 0 || usage.CacheReadTokens < 0 || usage.CacheWriteTokens < 0 || usage.ReasoningTokens < 0 || usage.ToolCallCount < 0 {
		return ratedUsage{}, 0, fmt.Errorf("%w: negative usage", ErrPriceUnavailable)
	}
	active, doc, err := classifyRules(price.Rules)
	if err != nil {
		return ratedUsage{}, 0, fmt.Errorf("%w: %s", ErrPriceUnavailable, err.Error())
	}
	one := decimal.NewFromInt(1)
	if !active {
		return ratedUsage{
			Input:    usage.PromptTokens,
			Output:   usage.CompletionTokens,
			Legacy:   true,
			Prices:   map[string]decimal.Decimal{"input": price.InputPrice, "output": price.OutputPrice},
			TimeCoef: one,
			Bands:    nil,
		}, usage.PromptTokens + usage.CompletionTokens, nil
	}
	if usage.CacheReadTokens+usage.CacheWriteTokens > usage.PromptTokens || usage.ReasoningTokens > usage.CompletionTokens {
		return ratedUsage{}, 0, fmt.Errorf("%w: usage split", ErrPriceUnavailable)
	}
	loc, err := loadLocation(usage.Timezone)
	if err != nil {
		return ratedUsage{}, 0, fmt.Errorf("%w: timezone", ErrPriceUnavailable)
	}
	windows, err := compileWindows(doc.TimeWindows)
	if err != nil {
		return ratedUsage{}, 0, fmt.Errorf("%w: %s", ErrPriceUnavailable, err.Error())
	}
	coef := one
	if len(windows) > 0 {
		if usage.OccurredAt.IsZero() {
			return ratedUsage{}, 0, fmt.Errorf("%w: usage time", ErrPriceUnavailable)
		}
		coef = matchWindow(windows, usage.OccurredAt, loc)
	}
	bands, err := compileTiers(doc.Tiers)
	if err != nil {
		return ratedUsage{}, 0, fmt.Errorf("%w: %s", ErrPriceUnavailable, err.Error())
	}
	prices := map[string]decimal.Decimal{
		"input":       price.InputPrice,
		"output":      price.OutputPrice,
		"cache_read":  price.InputPrice,
		"cache_write": price.InputPrice,
		"reasoning":   price.OutputPrice,
	}
	toolSet := false
	var toolPrice decimal.Decimal
	for name, meter := range doc.Meters {
		p, err := parseNonNeg(meter.Price)
		if err != nil {
			return ratedUsage{}, 0, fmt.Errorf("%w: meter %s", ErrPriceUnavailable, name)
		}
		if name == "tool_call" {
			toolSet = true
			toolPrice = p
			continue
		}
		prices[name] = p
	}
	rated := ratedUsage{
		Input:      usage.PromptTokens - usage.CacheReadTokens - usage.CacheWriteTokens,
		CacheWrite: usage.CacheWriteTokens,
		CacheRead:  usage.CacheReadTokens,
		Reasoning:  usage.ReasoningTokens,
		Output:     usage.CompletionTokens - usage.ReasoningTokens,
		Prices:     prices,
		TimeCoef:   coef,
		Bands:      bands,
	}
	if toolSet {
		rated.ToolCalls = usage.ToolCallCount
		rated.Prices["tool_call"] = toolPrice
	}
	billable := rated.Input + rated.CacheWrite + rated.CacheRead + rated.Reasoning + rated.Output
	return rated, billable, nil
}

func classifyRules(raw json.RawMessage) (bool, ruleDoc, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, ruleDoc{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var doc ruleDoc
	if err := dec.Decode(&doc); err != nil {
		return false, ruleDoc{}, fmt.Errorf("%w: %s", ErrInvalidRules, err.Error())
	}
	if err := ValidateRules(trimmed); err != nil {
		return false, ruleDoc{}, err
	}
	if len(doc.TimeWindows) == 0 && len(doc.Tiers) == 0 && len(doc.Meters) == 0 {
		return false, ruleDoc{}, nil
	}
	return true, doc, nil
}

// ValidateRules checks a draft before publish. Empty rules stay on the legacy formula.
func ValidateRules(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}")) {
		return nil
	}
	if len(trimmed) > 1<<16 {
		return fmt.Errorf("%w: rules too large", ErrInvalidRules)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var doc ruleDoc
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalidRules, err.Error())
	}
	if _, err := compileWindows(doc.TimeWindows); err != nil {
		return err
	}
	if _, err := compileTiers(doc.Tiers); err != nil {
		return err
	}
	for name, meter := range doc.Meters {
		if _, ok := allowedMeters[name]; !ok {
			return fmt.Errorf("%w: unknown meter %s", ErrInvalidRules, name)
		}
		if _, err := parseNonNeg(meter.Price); err != nil {
			return fmt.Errorf("%w: meter %s price", ErrInvalidRules, name)
		}
		unit := strings.TrimSpace(meter.Unit)
		if name == "tool_call" {
			if unit != "" && unit != "count" {
				return fmt.Errorf("%w: tool_call unit", ErrInvalidRules)
			}
			continue
		}
		if unit != "" {
			return fmt.Errorf("%w: meter %s unit", ErrInvalidRules, name)
		}
	}
	return nil
}

func compileWindows(raw []windowRaw) ([]parsedWindow, error) {
	out := make([]parsedWindow, 0, len(raw))
	for _, w := range raw {
		days, err := parseDays(w.Days)
		if err != nil {
			return nil, err
		}
		start, err := parseHHMM(w.Start)
		if err != nil {
			return nil, err
		}
		end, err := parseHHMM(w.End)
		if err != nil {
			return nil, err
		}
		if start >= end {
			return nil, fmt.Errorf("%w: window must start before end; split midnight", ErrInvalidRules)
		}
		coef, err := parsePositive(w.Coef)
		if err != nil {
			return nil, fmt.Errorf("%w: window coef", ErrInvalidRules)
		}
		out = append(out, parsedWindow{Days: days, Start: start, End: end, Coef: coef})
	}
	if err := rejectOverlap(out); err != nil {
		return nil, err
	}
	return out, nil
}

func rejectOverlap(windows []parsedWindow) error {
	for day := 1; day <= 7; day++ {
		type span struct{ start, end int }
		var spans []span
		for _, w := range windows {
			if _, ok := w.Days[day]; !ok {
				continue
			}
			for _, prev := range spans {
				if w.Start < prev.end && prev.start < w.End {
					return fmt.Errorf("%w: overlapping time windows", ErrInvalidRules)
				}
			}
			spans = append(spans, span{w.Start, w.End})
		}
	}
	return nil
}

func matchWindow(windows []parsedWindow, at time.Time, loc *time.Location) decimal.Decimal {
	local := at.In(loc)
	wd := int(local.Weekday())
	if wd == 0 {
		wd = 7
	}
	min := local.Hour()*60 + local.Minute()
	for _, w := range windows {
		if _, ok := w.Days[wd]; !ok {
			continue
		}
		if min >= w.Start && min < w.End {
			return w.Coef
		}
	}
	return decimal.NewFromInt(1)
}

func compileTiers(raw []tierRaw) ([]tierBand, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	bands := make([]tierBand, 0, len(raw))
	var prev int64
	for i, t := range raw {
		coef, err := parsePositive(t.Coef)
		if err != nil {
			return nil, fmt.Errorf("%w: tier coef", ErrInvalidRules)
		}
		last := i == len(raw)-1
		upto, unlimited, err := parseUpto(t.Upto)
		if err != nil {
			return nil, err
		}
		if last {
			if !unlimited {
				return nil, fmt.Errorf("%w: last tier must be unlimited", ErrInvalidRules)
			}
			from := prev
			bands = append(bands, tierBand{From: from, To: nil, Coef: coef})
			continue
		}
		if unlimited || upto <= prev {
			return nil, fmt.Errorf("%w: tier bounds", ErrInvalidRules)
		}
		to := upto
		bands = append(bands, tierBand{From: prev, To: &to, Coef: coef})
		prev = upto
	}
	return bands, nil
}

func parseUpto(raw json.RawMessage) (int64, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, true, nil
	}
	d, err := parseDecimalRaw(trimmed)
	if err != nil || d.IsNegative() || !d.Equal(d.Truncate(0)) {
		return 0, false, fmt.Errorf("%w: upto_tokens", ErrInvalidRules)
	}
	return d.IntPart(), false, nil
}

func parseDays(s string) (map[int]struct{}, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("%w: window days", ErrInvalidRules)
	}
	out := map[int]struct{}{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("%w: window days", ErrInvalidRules)
		}
		if strings.Contains(part, "-") {
			ab := strings.Split(part, "-")
			if len(ab) != 2 {
				return nil, fmt.Errorf("%w: window days", ErrInvalidRules)
			}
			a, aok := atoiDay(ab[0])
			b, bok := atoiDay(ab[1])
			if !aok || !bok || a > b {
				return nil, fmt.Errorf("%w: window days", ErrInvalidRules)
			}
			for d := a; d <= b; d++ {
				out[d] = struct{}{}
			}
			continue
		}
		d, ok := atoiDay(part)
		if !ok {
			return nil, fmt.Errorf("%w: window days", ErrInvalidRules)
		}
		out[d] = struct{}{}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: window days", ErrInvalidRules)
	}
	return out, nil
}

func atoiDay(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 || n > 7 {
		return 0, false
	}
	return n, true
}

func parseHHMM(s string) (int, error) {
	s = strings.TrimSpace(s)
	if len(s) != 5 || s[2] != ':' {
		return 0, fmt.Errorf("%w: window clock", ErrInvalidRules)
	}
	hh, okH := atoiClock(s[:2])
	mm, okM := atoiClock(s[3:])
	if !okH || !okM || hh > 23 || mm > 59 {
		return 0, fmt.Errorf("%w: window clock", ErrInvalidRules)
	}
	return hh*60 + mm, nil
}

func atoiClock(s string) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

func parsePositive(raw json.RawMessage) (decimal.Decimal, error) {
	d, err := parseDecimalRaw(raw)
	if err != nil || !d.GreaterThan(zero) {
		return zero, fmt.Errorf("coef")
	}
	return d, nil
}

func parseNonNeg(raw json.RawMessage) (decimal.Decimal, error) {
	d, err := parseDecimalRaw(raw)
	if err != nil || d.IsNegative() {
		return zero, fmt.Errorf("price")
	}
	return d, nil
}

func parseDecimalRaw(raw json.RawMessage) (decimal.Decimal, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return zero, fmt.Errorf("empty")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return zero, err
		}
		return decimal.NewFromString(strings.TrimSpace(s))
	}
	return decimal.NewFromString(string(trimmed))
}

func loadLocation(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultTimezone
	}
	return time.LoadLocation(name)
}

func periodBounds(t time.Time, cycle string, loc *time.Location) (start, end time.Time) {
	if loc == nil {
		loc = time.Local
	}
	t = t.In(loc)
	switch strings.ToLower(strings.TrimSpace(cycle)) {
	case "minutely", "minute", "min", "minutes":
		start = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
		return start, start.Add(time.Minute)
	case "hourly", "hour", "hours":
		start = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc)
		return start, start.Add(time.Hour)
	case "daily", "day":
		start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		return start, start.AddDate(0, 0, 1)
	case "weekly", "week":
		start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		wd := int(start.Weekday())
		if wd == 0 {
			wd = 7
		}
		start = start.AddDate(0, 0, -(wd - 1))
		return start, start.AddDate(0, 0, 7)
	case "quarterly", "quarter", "q":
		m := time.Month(((int(t.Month())-1)/3)*3 + 1)
		start = time.Date(t.Year(), m, 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(0, 3, 0)
	case "yearly", "annual", "annually", "year":
		start = time.Date(t.Year(), 1, 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(1, 0, 0)
	default:
		start = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(0, 1, 0)
	}
}

// SelectPrice picks the contract row for the tenant, otherwise the list price.
// Among candidates, the latest effective_from wins, then the highest version.
func SelectPrice(rows []PricePlan, model string, tenantID int64, at time.Time) (PricePlan, bool) {
	model = strings.TrimSpace(model)
	var contract *PricePlan
	var list *PricePlan
	for i := range rows {
		p := rows[i]
		if p.PublicModel != model || p.Status != PricePublished || !p.HasEffective || p.EffectiveFrom.After(at) {
			continue
		}
		if tenantID > 0 && p.TenantID == tenantID {
			contract = newerPrice(contract, p)
			continue
		}
		if p.TenantID == 0 {
			list = newerPrice(list, p)
		}
	}
	if contract != nil {
		return *contract, true
	}
	if list != nil {
		return *list, true
	}
	return PricePlan{}, false
}

func newerPrice(cur *PricePlan, p PricePlan) *PricePlan {
	if cur == nil || p.EffectiveFrom.After(cur.EffectiveFrom) || (p.EffectiveFrom.Equal(cur.EffectiveFrom) && p.Version > cur.Version) {
		cp := p
		return &cp
	}
	return cur
}

func parseExtraMeters(extra []byte) (cacheRead, cacheWrite, reasoning, toolCount int64, err error) {
	trimmed := bytes.TrimSpace(extra)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}")) {
		return 0, 0, 0, 0, nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("%w: extra_usage", ErrPriceUnavailable)
	}
	cacheRead, err = optionalInt(raw, "cache_read_tokens")
	if err != nil {
		return 0, 0, 0, 0, err
	}
	cacheWrite, err = optionalInt(raw, "cache_write_tokens")
	if err != nil {
		return 0, 0, 0, 0, err
	}
	reasoning, err = optionalInt(raw, "reasoning_tokens")
	if err != nil {
		return 0, 0, 0, 0, err
	}
	toolCount, err = optionalInt(raw, "tool_call_count")
	if err != nil {
		return 0, 0, 0, 0, err
	}
	return cacheRead, cacheWrite, reasoning, toolCount, nil
}

func optionalInt(raw map[string]json.RawMessage, key string) (int64, error) {
	v, ok := raw[key]
	if !ok || len(bytes.TrimSpace(v)) == 0 || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return 0, nil
	}
	d, err := parseDecimalRaw(v)
	if err != nil || d.IsNegative() || !d.Equal(d.Truncate(0)) {
		return 0, fmt.Errorf("%w: %s", ErrPriceUnavailable, key)
	}
	return d.IntPart(), nil
}

func normalizeRules(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}")) {
		return nil, nil
	}
	if err := ValidateRules(trimmed); err != nil {
		return nil, err
	}
	active, _, err := classifyRules(trimmed)
	if err != nil {
		return nil, err
	}
	if !active {
		return nil, nil
	}
	return trimmed, nil
}
