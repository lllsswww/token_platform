package billing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/shopspring/decimal"
)

const (
	FailChargeWaive     = "waive"
	FailChargeInputOnly = "input_only"
	AnomalySettled      = "settled"
)

// NormalizeFailChargePolicy defaults to a full waiver. input_only bills prompt
// tokens on a failed call and still releases the unused freeze.
func NormalizeFailChargePolicy(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case FailChargeInputOnly, "input", "input-only":
		return FailChargeInputOnly
	default:
		return FailChargeWaive
	}
}

// settleFromUsage decides Charge vs Release from the usage event.
// Failed events waive unless the tenant policy is input_only and prompt tokens exist.
// Incomplete 0-token events only Release. Client disconnect after 200 with captured tokens still Charges.
func settleFromUsage(fact UsageFact, hold Hold, policy string) (usageSettle, string) {
	if hold.Status != HoldActive {
		return settleSkip, ""
	}
	if !usageStatusOK(fact.StatusCode) {
		if NormalizeFailChargePolicy(policy) == FailChargeInputOnly && fact.PromptTokens > 0 {
			return settleCharge, "upstream_failed_input"
		}
		return settleRelease, "upstream_failed"
	}
	if fact.UsageIncomplete && fact.PromptTokens+fact.CompletionTokens == 0 {
		return settleRelease, "usage_incomplete"
	}
	return settleCharge, ""
}

// inputOnlyFact keeps prompt and cache meters. Completion, reasoning and tool calls are not billed.
func inputOnlyFact(fact UsageFact) UsageFact {
	fact.CompletionTokens = 0
	if fact.TotalTokens > fact.PromptTokens {
		fact.TotalTokens = fact.PromptTokens
	}
	fact.Extra = stripOutputExtra(fact.Extra)
	return fact
}

func stripOutputExtra(raw []byte) []byte {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return raw
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return raw
	}
	doc["reasoning_tokens"] = 0
	doc["tool_call_count"] = 0
	doc["tool_call_tokens"] = 0
	b, err := json.Marshal(doc)
	if err != nil {
		return raw
	}
	return b
}

// CollectableAmount is the part of a freeze gap that wallets plus cash/credit room can cover.
func CollectableAmount(gap, wallets, room decimal.Decimal) decimal.Decimal {
	if gap.LessThanOrEqual(zero) {
		return zero
	}
	if wallets.IsNegative() {
		wallets = zero
	}
	if room.IsNegative() {
		room = zero
	}
	cover := wallets.Add(room)
	if cover.GreaterThanOrEqual(gap) {
		return gap
	}
	if cover.LessThanOrEqual(zero) {
		return zero
	}
	return cover
}

// UpstreamTokenCost prices vendor usage in the same 元/1K unit as price_plan.
// A missing side is zero. The result is not a customer charge.
func UpstreamTokenCost(inputTok, outputTok int64, inputPrice, outputPrice decimal.Decimal) decimal.Decimal {
	if inputTok < 0 {
		inputTok = 0
	}
	if outputTok < 0 {
		outputTok = 0
	}
	if inputPrice.IsNegative() {
		inputPrice = zero
	}
	if outputPrice.IsNegative() {
		outputPrice = zero
	}
	unit := decimal.NewFromInt(TokenUnit)
	amt := decimal.NewFromInt(inputTok).Div(unit).Mul(inputPrice)
	amt = amt.Add(decimal.NewFromInt(outputTok).Div(unit).Mul(outputPrice))
	return amt.RoundBank(exp8)
}

func gapRequestID(requestID string) string {
	id := "gap:" + strings.TrimSpace(requestID)
	if len(id) <= 64 {
		return id
	}
	sum := sha256.Sum256([]byte(requestID))
	return "gap:" + hex.EncodeToString(sum[:])[:59]
}
