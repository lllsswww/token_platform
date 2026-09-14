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
}

type PayResult struct {
	PaymentNo string
	Status    string
	Settled   bool
}

type CallbackReq struct {
	Body      []byte
	Signature string
	Secret    string
}

type PaymentProvider interface {
	Charge(ctx context.Context, p Payment) (PayIntent, error)
	Confirm(ctx context.Context, paymentNo string) (PayResult, error)
	Callback(ctx context.Context, in CallbackReq) (PayResult, error)
}

// ManualProvider is the phase-09 PSP: admin confirms arrival. HMAC callback is reserved for a later PSP.
type ManualProvider struct{}

func (ManualProvider) Charge(_ context.Context, p Payment) (PayIntent, error) {
	return PayIntent{PaymentNo: p.PaymentNo, PSP: PSPManual, Status: PayCreated}, nil
}

func (ManualProvider) Confirm(_ context.Context, paymentNo string) (PayResult, error) {
	return PayResult{PaymentNo: paymentNo, Status: PayPaid, Settled: true}, nil
}

func (ManualProvider) Callback(_ context.Context, in CallbackReq) (PayResult, error) {
	if strings.TrimSpace(in.Secret) != "" && !VerifyHMAC(in.Secret, in.Body, in.Signature) {
		return PayResult{}, ErrCallbackUnsupported
	}
	return PayResult{}, ErrCallbackUnsupported
}

func VerifyHMAC(secret string, body []byte, sig string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	got := strings.TrimSpace(strings.TrimPrefix(sig, "sha256="))
	return hmac.Equal([]byte(want), []byte(got))
}
