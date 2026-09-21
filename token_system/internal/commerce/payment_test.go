package commerce

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func TestNormalizePSP(t *testing.T) {
	if NormalizePSP("wx") != PSPWeChat || NormalizePSP("alipay") != PSPAlipay || NormalizePSP("manual") != PSPManual {
		t.Fatalf("normalize failed")
	}
}

func TestProviderRegistrySelectsByPSP(t *testing.T) {
	wx := NewWeChatProvider("secret", "http://cb", true)
	ali := NewAlipayProvider("secret", "http://cb", true)
	reg := NewProviderRegistry(PSPWeChat, map[string]PaymentProvider{
		PSPManual: ManualProvider{},
		PSPWeChat: wx,
		PSPAlipay: ali,
	})
	if _, ok := reg.For("wechat").(*HMACProvider); !ok {
		t.Fatal("wechat")
	}
	if _, ok := reg.For("alipay").(*HMACProvider); !ok {
		t.Fatal("alipay")
	}
	if _, ok := reg.For("manual").(ManualProvider); !ok {
		t.Fatal("manual")
	}
}

func TestHMACCallbackRejectsBadSignature(t *testing.T) {
	p := NewWeChatProvider("secret", "http://cb", true)
	body, _ := json.Marshal(map[string]string{"payment_no": "PAY1", "status": "PAID"})
	_, err := p.Callback(nil, CallbackReq{Body: body, Signature: "deadbeef"})
	if !errors.Is(err, ErrPaymentSignInvalid) {
		t.Fatalf("got %v", err)
	}
}

func TestHMACCallbackAcceptsSignedPaid(t *testing.T) {
	p := NewWeChatProvider("secret", "http://cb", true)
	body, _ := json.Marshal(map[string]string{"payment_no": "PAY1", "status": "PAID", "psp_txn_id": "wx-1"})
	got, err := p.Callback(nil, CallbackReq{Body: body, Signature: SignHMAC("secret", body)})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Paid || got.PaymentNo != "PAY1" || got.PSPTxnID != "wx-1" {
		t.Fatalf("%+v", got)
	}
	confirm, err := p.Confirm(nil, "PAY1")
	if err != nil || !confirm.Paid {
		t.Fatalf("confirm %+v %v", confirm, err)
	}
}

func TestManualCallbackUnsupported(t *testing.T) {
	_, err := ManualProvider{}.Callback(nil, CallbackReq{Body: []byte(`{}`)})
	if !errors.Is(err, ErrCallbackUnsupported) {
		t.Fatalf("%v", err)
	}
}

func TestMapErrorPaymentCodes(t *testing.T) {
	status, code, _ := MapError(ErrPaymentSignInvalid)
	if status != http.StatusBadRequest || code != "PAYMENT_SIGN_INVALID" {
		t.Fatalf("%d %s", status, code)
	}
	status, code, _ = MapError(ErrPaymentIdempotentReplay)
	if status != http.StatusConflict || code != "PAYMENT_IDEMPOTENT_REPLAY" {
		t.Fatalf("replay %d %s", status, code)
	}
	status, code, _ = MapError(ErrRefundNotAllowed)
	if status != http.StatusConflict || code != "REFUND_NOT_ALLOWED" {
		t.Fatalf("refund %d %s", status, code)
	}
}

func TestRefundNotAllowedForResourceOrder(t *testing.T) {
	o := Order{Items: []OrderItem{{SKUCode: "GPU-A100"}}}
	if !isResourceOrder(o) {
		t.Fatal("resource")
	}
	bal := Order{Items: []OrderItem{{SKUCode: SKUBalance}}}
	if isResourceOrder(bal) {
		t.Fatal("balance should be refundable")
	}
}

func TestHMACChargeReturnsPayURL(t *testing.T) {
	p := NewWeChatProvider("secret", "http://127.0.0.1:8081/api/v1/payments/callback", true)
	intent, err := p.Charge(nil, Payment{PaymentNo: "PAYABC"})
	if err != nil {
		t.Fatal(err)
	}
	if intent.PSP != PSPWeChat || intent.Status != PayPaying || intent.PayURL == "" {
		t.Fatalf("%+v", intent)
	}
}

func TestVerifyHMACIgnoresRequestSecret(t *testing.T) {
	if VerifyHMAC("", []byte("x"), SignHMAC("attacker", []byte("x"))) {
		t.Fatal("empty server secret must not verify")
	}
}
