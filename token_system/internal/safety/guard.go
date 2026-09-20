package safety

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"token_system/internal/httperr"
	"token_system/internal/snapshot"
)

const (
	KindKeyword       = "keyword"
	KindRegex         = "regex"
	KindModelReview   = "model_review"
	ActionBlock       = "block"
	ActionReplace     = "replace"
	ActionAlert       = "alert"
	TimeoutFailOpen   = "fail_open"
	TimeoutFailClosed = "fail_closed"
)

// Guard is the independent ContentGuard. It has no auth, rate-limit, or billing code.
type Guard struct {
	Hits     HitSink
	Reviewer Reviewer

	mu  sync.Mutex
	eng *engine
	ver string
}

func New(hits HitSink, reviewer Reviewer) *Guard {
	return &Guard{Hits: hits, Reviewer: reviewer}
}

func Default() *Guard { return New(nil, NewHTTPReviewer()) }

type Input struct {
	RequestID string
	TenantID  int64
	Model     string
	Path      string
	Body      []byte
}

type Output struct {
	RequestID   string
	TenantID    int64
	Model       string
	Path        string
	ContentType string
	Body        []byte
	Flushed     bool
}

type Result struct {
	Code      string
	Msg       string
	Body      []byte
	Flagged   bool
	Truncated bool
}

func (r Result) OK() bool { return r.Code == "" }

type ruleExtra struct {
	Pattern         string `json:"pattern"`
	Replace         string `json:"replace"`
	WordlistID      int64  `json:"wordlist_id"`
	ReviewChannelID int64  `json:"review_channel_id"`
	ReviewModel     string `json:"review_model"`
	TimeoutMs       int    `json:"timeout_ms"`
	TimeoutPolicy   string `json:"timeout_policy"`
	InputEnabled    *bool  `json:"input_enabled"`
	OnRisk          string `json:"on_risk"`
}

type compiledRule struct {
	snap   snapshot.SafetyRule
	extra  ruleExtra
	re     *regexp.Regexp
	listID int64
}

type engine struct {
	inputOff  map[int64]bool
	globalOff bool
	rules     []compiledRule
	ac        map[int64]*Matcher
}

func (g *Guard) CheckInput(ctx context.Context, snap *snapshot.Snapshot, in Input) Result {
	eng := g.compile(snap)
	if eng == nil {
		return Result{}
	}
	if !eng.inputEnabled(in.TenantID) {
		return Result{}
	}
	rules := eng.matching(in.TenantID, in.Model, false)
	if len(rules) == 0 {
		return Result{}
	}
	texts := ExtractInputTexts(in.Path, in.Body)
	if len(texts) == 0 {
		return Result{}
	}
	curTexts := append([]string(nil), texts...)
	for i, text := range curTexts {
		res, rewritten := g.apply(ctx, snap, eng, rules, in.RequestID, in.TenantID, text, false)
		if !res.OK() {
			return res
		}
		if rewritten != "" {
			curTexts[i] = rewritten
		}
	}
	changed := false
	body := in.Body
	for i, orig := range texts {
		if curTexts[i] == orig {
			continue
		}
		changed = true
		body = []byte(strings.Replace(string(body), orig, curTexts[i], 1))
	}
	if changed {
		return Result{Body: body}
	}
	return Result{}
}

func (g *Guard) NeedOutput(snap *snapshot.Snapshot, tenantID int64, model, path string) bool {
	if !IsCompletionPath(path) {
		return false
	}
	eng := g.compile(snap)
	if eng == nil {
		return false
	}
	return len(eng.matching(tenantID, model, true)) > 0
}

func (g *Guard) CheckOutput(ctx context.Context, snap *snapshot.Snapshot, in Output) Result {
	if !IsCompletionPath(in.Path) {
		return Result{}
	}
	eng := g.compile(snap)
	if eng == nil {
		return Result{}
	}
	rules := eng.matching(in.TenantID, in.Model, true)
	if len(rules) == 0 {
		return Result{}
	}
	text := ExtractOutputText(in.Path, in.ContentType, in.Body)
	res, rewritten := g.apply(ctx, snap, eng, rules, in.RequestID, in.TenantID, text, true)
	if !res.OK() {
		if in.Flushed {
			g.note(in.RequestID, in.TenantID, 0, "block", "output", true)
			log.Printf("safety_output_flagged request_id=%s", in.RequestID)
			return Result{Flagged: true, Truncated: true}
		}
		res.Code = httperr.CodeOutputBlocked
		if res.Msg == "" {
			res.Msg = "response blocked by content safety"
		}
		return res
	}
	if rewritten != "" && rewritten != text {
		body := in.Body
		if strings.Contains(strings.ToLower(in.ContentType), "text/event-stream") || looksLikeSSE(in.Body) {
			body = RewriteSSEChunk(in.Body, func(s string) string {
				_, out := g.apply(ctx, snap, eng, rules, in.RequestID, in.TenantID, s, true)
				if out != "" {
					return out
				}
				return s
			})
		} else {
			body = RewriteJSONCompletion(in.Body, func(s string) string { return rewritten })
		}
		return Result{Body: body}
	}
	return Result{}
}

func (g *Guard) ScanOutputChunk(ctx context.Context, snap *snapshot.Snapshot, tenantID int64, model, path, requestID string, accum []byte) (block bool, rewrite func(string) string) {
	if !IsCompletionPath(path) {
		return false, nil
	}
	eng := g.compile(snap)
	if eng == nil {
		return false, nil
	}
	rules := eng.matching(tenantID, model, true)
	if len(rules) == 0 {
		return false, nil
	}
	text := ExtractOutputText(path, "text/event-stream", accum)
	res, _ := g.apply(ctx, snap, eng, rules, requestID, tenantID, text, true)
	if !res.OK() {
		return true, nil
	}
	return false, func(s string) string {
		return eng.replaceAll(s, rules)
	}
}

func (g *Guard) apply(ctx context.Context, snap *snapshot.Snapshot, eng *engine, rules []compiledRule, requestID string, tenantID int64, text string, output bool) (Result, string) {
	if text == "" && !output {
		return Result{}, text
	}
	cur := text
	run := func(want string) Result {
		for _, rule := range rules {
			if rule.snap.Kind == KindModelReview || rule.snap.Action != want {
				continue
			}
			spans := eng.spans(rule, cur)
			if len(spans) == 0 {
				continue
			}
			if res := g.act(rule, requestID, tenantID, output, &cur, spans); !res.OK() {
				return res
			}
		}
		return Result{}
	}
	if res := run(ActionBlock); !res.OK() {
		return res, cur
	}
	_ = run(ActionReplace)
	_ = run(ActionAlert)
	if !output {
		for _, rule := range rules {
			if rule.snap.Kind != KindModelReview {
				continue
			}
			if res := g.review(ctx, snap, rule, requestID, tenantID, cur); !res.OK() {
				return res, cur
			}
		}
	}
	return Result{}, cur
}

func (e *engine) spans(rule compiledRule, text string) []HitSpan {
	switch rule.snap.Kind {
	case KindKeyword:
		return e.matchKeyword(rule, text)
	case KindRegex:
		if rule.re == nil {
			return nil
		}
		idxs := rule.re.FindAllStringIndex(text, -1)
		if len(idxs) == 0 {
			return nil
		}
		out := make([]HitSpan, 0, len(idxs))
		for _, idx := range idxs {
			out = append(out, HitSpan{Start: idx[0], End: idx[1]})
		}
		return out
	default:
		return nil
	}
}

func (e *engine) matchKeyword(rule compiledRule, text string) []HitSpan {
	id := rule.listID
	if id == 0 {
		id = rule.extra.WordlistID
	}
	m := e.ac[id]
	if m == nil {
		return nil
	}
	return m.Find(text)
}

func (g *Guard) act(rule compiledRule, requestID string, tenantID int64, output bool, text *string, spans []HitSpan) Result {
	g.note(requestID, tenantID, rule.snap.ID, rule.snap.Action, rule.snap.Kind, output)
	switch rule.snap.Action {
	case ActionBlock:
		code := httperr.CodeContentBlocked
		msg := "request blocked by content safety"
		if output {
			code = httperr.CodeOutputBlocked
			msg = "response blocked by content safety"
		}
		return Result{Code: code, Msg: msg}
	case ActionReplace:
		repl := rule.extra.Replace
		if repl == "" {
			repl = "***"
		}
		*text = ReplaceSpans(*text, spans, repl)
		return Result{}
	default:
		log.Printf("safety_alert request_id=%s rule_id=%d kind=%s", requestID, rule.snap.ID, rule.snap.Kind)
		return Result{}
	}
}

func (g *Guard) review(ctx context.Context, snap *snapshot.Snapshot, rule compiledRule, requestID string, tenantID int64, text string) Result {
	if g.Reviewer == nil || rule.extra.ReviewChannelID <= 0 {
		return onReviewFailure(timeoutPolicyOf(rule.extra))
	}
	if ctx == nil {
		ctx = context.Background()
	}
	risky, err := g.Reviewer.Review(ctx, snap, rule.extra.ReviewChannelID, rule.extra.ReviewModel, text, reviewTimeout(rule.extra))
	if err != nil {
		return onReviewFailure(timeoutPolicyOf(rule.extra))
	}
	if !risky {
		return Result{}
	}
	g.note(requestID, tenantID, rule.snap.ID, rule.snap.Action, rule.snap.Kind, false)
	if rejectOnRisk(rule) {
		return Result{Code: httperr.CodeContentRisky, Msg: "request rejected as risky content"}
	}
	log.Printf("safety_alert request_id=%s rule_id=%d kind=%s", requestID, rule.snap.ID, rule.snap.Kind)
	return Result{}
}

func onReviewFailure(policy string) Result {
	if policy == TimeoutFailClosed {
		return Result{Code: httperr.CodeContentRisky, Msg: "content review unavailable"}
	}
	return Result{}
}

func rejectOnRisk(rule compiledRule) bool {
	if strings.ToLower(strings.TrimSpace(rule.extra.OnRisk)) == "alert" {
		return false
	}
	if rule.snap.Action == ActionAlert {
		return false
	}
	return true
}

func (g *Guard) note(requestID string, tenantID, ruleID int64, action, kind string, output bool) {
	if g == nil || g.Hits == nil || requestID == "" {
		return
	}
	g.Hits.Record(Hit{
		RequestID: requestID,
		TenantID:  tenantID,
		RuleID:    ruleID,
		Action:    action,
		Kind:      kind,
		Output:    output,
		At:        time.Now().UTC().Format(time.RFC3339Nano),
	})
}

func (g *Guard) compile(snap *snapshot.Snapshot) *engine {
	if g == nil {
		return nil
	}
	ver := "0"
	if snap != nil {
		ver = snap.Version
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.eng != nil && g.ver == ver {
		return g.eng
	}
	eng := buildEngine(snap)
	g.eng = eng
	g.ver = ver
	return eng
}

func buildEngine(snap *snapshot.Snapshot) *engine {
	eng := &engine{inputOff: map[int64]bool{}, ac: map[int64]*Matcher{}}
	if snap == nil {
		return eng
	}
	wordsByList := map[int64][]string{}
	for _, w := range snap.SafetyWords {
		if strings.TrimSpace(w.Word) == "" {
			continue
		}
		wordsByList[w.ListID] = append(wordsByList[w.ListID], w.Word)
	}
	for id, words := range wordsByList {
		eng.ac[id] = NewMatcher(words)
	}
	for _, raw := range snap.SafetyRules {
		cr := compiledRule{snap: raw, extra: parseExtra(raw.Extra)}
		if cr.extra.InputEnabled != nil && !*cr.extra.InputEnabled {
			if raw.Scope == "global" {
				eng.globalOff = true
			}
			if raw.Scope == "tenant" {
				eng.inputOff[raw.ScopeID] = true
			}
		}
		switch raw.Kind {
		case KindRegex:
			pat := strings.TrimSpace(cr.extra.Pattern)
			if pat == "" {
				continue
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				log.Printf("safety_rule %d invalid regex: %v", raw.ID, err)
				continue
			}
			cr.re = re
		case KindKeyword:
			cr.listID = cr.extra.WordlistID
		}
		eng.rules = append(eng.rules, cr)
	}
	return eng
}

func (e *engine) inputEnabled(tenantID int64) bool {
	if e == nil {
		return true
	}
	if e.globalOff {
		return false
	}
	if tenantID > 0 && e.inputOff[tenantID] {
		return false
	}
	return true
}

func (e *engine) matching(tenantID int64, model string, output bool) []compiledRule {
	if e == nil {
		return nil
	}
	out := make([]compiledRule, 0)
	for _, r := range e.rules {
		if output && !r.snap.CheckOutput {
			continue
		}
		if !output && r.snap.CheckOutput && r.snap.Kind != KindModelReview {
			// check_output-only keyword/regex still apply to input unless that's the only flag;
			// input runs all non-output-exclusive rules. A rule with check_output=1 also
			// checks input unless extra.input_enabled is false (already handled).
		}
		if !ruleApplies(r.snap, tenantID, model) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func ruleApplies(r snapshot.SafetyRule, tenantID int64, model string) bool {
	switch r.Scope {
	case "global":
		if r.PublicModel != "" && r.PublicModel != model {
			return false
		}
		return true
	case "tenant":
		if r.ScopeID != tenantID {
			return false
		}
		if r.PublicModel != "" && r.PublicModel != model {
			return false
		}
		return true
	case "model":
		if r.PublicModel == "" || r.PublicModel == model {
			return true
		}
		return false
	default:
		return false
	}
}

func parseExtra(raw json.RawMessage) ruleExtra {
	var extra ruleExtra
	if len(raw) == 0 {
		return extra
	}
	_ = json.Unmarshal(raw, &extra)
	return extra
}

func (e *engine) replaceAll(text string, rules []compiledRule) string {
	cur := text
	for _, rule := range rules {
		if rule.snap.Action != ActionReplace {
			continue
		}
		repl := rule.extra.Replace
		if repl == "" {
			repl = "***"
		}
		spans := e.spans(rule, cur)
		if len(spans) > 0 {
			cur = ReplaceSpans(cur, spans, repl)
		}
	}
	return cur
}
