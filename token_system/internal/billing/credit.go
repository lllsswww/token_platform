package billing

import (
	"errors"
	"strings"

	"github.com/shopspring/decimal"
	"token_system/internal/httperr"
)

const (
	ModePrepaid = "prepaid"
	ModePostpay = "postpay"
)

func NormalizeBillingMode(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), ModePostpay) {
		return ModePostpay
	}
	return ModePrepaid
}

func IsPostpay(mode string) bool {
	return NormalizeBillingMode(mode) == ModePostpay
}

// FreezeCreditRoom is added to spendable when judging Freeze. Prepaid and
// postpay with credit_limit<=0 stay at 0 (no overdraft).
func FreezeCreditRoom(mode string, creditLimit decimal.Decimal) decimal.Decimal {
	if IsPostpay(mode) && creditLimit.GreaterThan(zero) {
		return creditLimit
	}
	return decimal.Zero
}

func FreezeShortageErr(mode string, creditLimit decimal.Decimal) error {
	if FreezeCreditRoom(mode, creditLimit).GreaterThan(zero) {
		return ErrCreditLimitExceeded
	}
	return ErrInsufficientBalance
}

func RPCErrCode(err error) string {
	switch {
	case errors.Is(err, ErrInsufficientBalance):
		return httperr.CodeInsufficientBalance
	case errors.Is(err, ErrBudgetExceeded):
		return httperr.CodeBudgetExceeded
	case errors.Is(err, ErrCreditLimitExceeded):
		return httperr.CodeCreditLimitExceeded
	case errors.Is(err, ErrPriceUnavailable):
		return httperr.CodePriceUnavailable
	default:
		return ""
	}
}
