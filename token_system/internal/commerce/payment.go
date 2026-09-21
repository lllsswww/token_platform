package commerce

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

type PayIntent struct {
	PaymentNo string
	PSP       string
	Status    string
	PayURL    string
	QRCode    string
	PSPTxnID  string
}

type PayResult struct {
	PaymentNo string
	Status    string
	Settled   bool
	Paid      bool
	PSPTxnID  string
}

type RefundCmd struct {
	PaymentNo string
	RefundNo  string
	Amount    string
	Currency  string
}

type CallbackReq struct {
	Body      []byte
	Signature string
	PSP       string
}

type PaymentProvider interface {
	Charge(ctx context.Context, p Payment) (PayIntent, error)
	Confirm(ctx context.Context, paymentNo string) (PayResult, error)
	Callback(ctx context.Context, in CallbackReq) (PayResult, error)
	Refund(ctx context.Context, in RefundCmd) (PayResult, error)
}

type ProviderRegistry struct {
	Default string
	byName  map[string]PaymentProvider
}

func NewProviderRegistry(defaultPSP string, providers map[string]PaymentProvider) *ProviderRegistry {
	out := &ProviderRegistry{
		Default: NormalizePSP(defaultPSP),
		byName:  map[string]PaymentProvider{},
	}
	if out.Default == "" {
		out.Default = PSPWeChat
	}
	for name, p := range providers {
		if p == nil {
			continue
		}
		out.byName[NormalizePSP(name)] = p
	}
	if _, ok := out.byName[PSPManual]; !ok {
		out.byName[PSPManual] = ManualProvider{}
	}
	return out
}

func (r *ProviderRegistry) For(psp string) PaymentProvider {
	name := NormalizePSP(psp)
	if r == nil {
		if name == PSPManual {
			return ManualProvider{}
		}
		return ManualProvider{}
	}
	if name == "" {
		name = r.Default
	}
	if p, ok := r.byName[name]; ok && p != nil {
		return p
	}
	if p, ok := r.byName[r.Default]; ok && p != nil {
		return p
	}
	return ManualProvider{}
}

func NormalizePSP(psp string) string {
	switch strings.ToLower(strings.TrimSpace(psp)) {
	case PSPManual, "offline", "bank":
		return PSPManual
	case PSPWeChat, "wx", "weixin", "wechatpay":
		return PSPWeChat
	case PSPAlipay, "ali", "alipaypay":
		return PSPAlipay
	case "":
		return ""
	default:
		return strings.ToLower(strings.TrimSpace(psp))
	}
}

// ManualProvider is the phase-09 PSP: admin confirms arrival. Kept for intranet/reconciliation.
type ManualProvider struct{}

func (ManualProvider) Charge(_ context.Context, p Payment) (PayIntent, error) {
	return PayIntent{PaymentNo: p.PaymentNo, PSP: PSPManual, Status: PayCreated}, nil
}

func (ManualProvider) Confirm(_ context.Context, paymentNo string) (PayResult, error) {
	return PayResult{PaymentNo: paymentNo, Status: PayPaid, Paid: true, Settled: true}, nil
}

func (ManualProvider) Callback(_ context.Context, _ CallbackReq) (PayResult, error) {
	return PayResult{}, ErrCallbackUnsupported
}

func (ManualProvider) Refund(_ context.Context, in RefundCmd) (PayResult, error) {
	return PayResult{PaymentNo: in.PaymentNo, Status: PayRefunded, Paid: true, Settled: true}, nil
}

func VerifyHMAC(secret string, body []byte, sig string) bool {
	if strings.TrimSpace(secret) == "" || len(body) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	got := strings.TrimSpace(strings.TrimPrefix(sig, "sha256="))
	return hmac.Equal([]byte(want), []byte(got))
}

func SignHMAC(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
