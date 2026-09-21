package commerce

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// HMACProvider is the WeChat / Alipay adapter. Sandbox signs callbacks with HMAC-SHA256;
// live mode posts Charge/Confirm/Refund to configured PSP URLs and still verifies notify HMAC.
type HMACProvider struct {
	Name      string
	Secret    string
	NotifyURL string
	ChargeURL string
	QueryURL  string
	RefundURL string
	Sandbox   bool
	HTTP      *http.Client
	book      sync.Map
}

type sandboxPay struct {
	Paid     bool
	Refunded bool
	PSPTxnID string
}

func NewWeChatProvider(secret, notifyURL string, sandbox bool) *HMACProvider {
	return &HMACProvider{Name: PSPWeChat, Secret: secret, NotifyURL: notifyURL, Sandbox: sandbox}
}

func NewAlipayProvider(secret, notifyURL string, sandbox bool) *HMACProvider {
	return &HMACProvider{Name: PSPAlipay, Secret: secret, NotifyURL: notifyURL, Sandbox: sandbox}
}

func (p *HMACProvider) name() string {
	if p != nil && strings.TrimSpace(p.Name) != "" {
		return NormalizePSP(p.Name)
	}
	return PSPWeChat
}

func (p *HMACProvider) secret() string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(p.Secret)
}

func (p *HMACProvider) http() *http.Client {
	if p != nil && p.HTTP != nil {
		return p.HTTP
	}
	return &http.Client{Timeout: 8 * time.Second}
}

func (p *HMACProvider) payURL(paymentNo string) string {
	base := strings.TrimRight(strings.TrimSpace(p.NotifyURL), "/")
	if base == "" {
		base = "http://127.0.0.1:8081/api/v1/payments/callback"
	}
	return fmt.Sprintf("%s/%s?out_trade_no=%s", base, p.name(), paymentNo)
}

func (p *HMACProvider) Charge(_ context.Context, pay Payment) (PayIntent, error) {
	intent := PayIntent{
		PaymentNo: pay.PaymentNo,
		PSP:       p.name(),
		Status:    PayPaying,
		PayURL:    p.payURL(pay.PaymentNo),
		QRCode:    p.payURL(pay.PaymentNo),
	}
	if !p.Sandbox && strings.TrimSpace(p.ChargeURL) != "" {
		var out struct {
			PayURL   string `json:"pay_url"`
			QRCode   string `json:"qr_code"`
			PSPTxnID string `json:"psp_txn_id"`
			Status   string `json:"status"`
		}
		if err := p.postJSON(p.ChargeURL, map[string]any{
			"payment_no": pay.PaymentNo,
			"amount":     pay.Amount.StringFixed(8),
			"currency":   pay.Currency,
			"notify_url": p.NotifyURL,
			"psp":        p.name(),
		}, &out); err != nil {
			return PayIntent{}, err
		}
		if out.PayURL != "" {
			intent.PayURL = out.PayURL
			intent.QRCode = out.PayURL
		}
		if out.QRCode != "" {
			intent.QRCode = out.QRCode
		}
		intent.PSPTxnID = out.PSPTxnID
		if out.Status != "" {
			intent.Status = out.Status
		}
	}
	return intent, nil
}

func (p *HMACProvider) Confirm(_ context.Context, paymentNo string) (PayResult, error) {
	paymentNo = strings.TrimSpace(paymentNo)
	if !p.Sandbox && strings.TrimSpace(p.QueryURL) != "" {
		var out struct {
			Status   string `json:"status"`
			PSPTxnID string `json:"psp_txn_id"`
			Paid     bool   `json:"paid"`
		}
		if err := p.postJSON(p.QueryURL, map[string]any{"payment_no": paymentNo, "psp": p.name()}, &out); err != nil {
			return PayResult{}, err
		}
		paid := out.Paid || strings.EqualFold(out.Status, PayPaid)
		return PayResult{PaymentNo: paymentNo, Status: statusOr(out.Status, paid), Paid: paid, PSPTxnID: out.PSPTxnID}, nil
	}
	if rec, ok := p.load(paymentNo); ok && rec.Paid {
		return PayResult{PaymentNo: paymentNo, Status: PayPaid, Paid: true, PSPTxnID: rec.PSPTxnID}, nil
	}
	return PayResult{PaymentNo: paymentNo, Status: PayPaying, Paid: false}, nil
}

func (p *HMACProvider) Callback(_ context.Context, in CallbackReq) (PayResult, error) {
	if !VerifyHMAC(p.secret(), in.Body, in.Signature) {
		return PayResult{}, ErrPaymentSignInvalid
	}
	var body struct {
		PaymentNo string `json:"payment_no"`
		OutTrade  string `json:"out_trade_no"`
		Status    string `json:"status"`
		PSPTxnID  string `json:"psp_txn_id"`
		TxnID     string `json:"transaction_id"`
	}
	if err := json.Unmarshal(in.Body, &body); err != nil {
		return PayResult{}, ErrPaymentSignInvalid
	}
	no := strings.TrimSpace(body.PaymentNo)
	if no == "" {
		no = strings.TrimSpace(body.OutTrade)
	}
	if no == "" {
		return PayResult{}, ErrPaymentSignInvalid
	}
	st := strings.ToUpper(strings.TrimSpace(body.Status))
	txn := strings.TrimSpace(body.PSPTxnID)
	if txn == "" {
		txn = strings.TrimSpace(body.TxnID)
	}
	paid := st == PayPaid || st == "SUCCESS" || st == "TRADE_SUCCESS"
	if paid {
		p.book.Store(no, sandboxPay{Paid: true, PSPTxnID: txn})
	}
	return PayResult{PaymentNo: no, Status: statusOr(st, paid), Paid: paid, PSPTxnID: txn}, nil
}

func (p *HMACProvider) Refund(_ context.Context, in RefundCmd) (PayResult, error) {
	if !p.Sandbox && strings.TrimSpace(p.RefundURL) != "" {
		var out struct {
			Status   string `json:"status"`
			PSPTxnID string `json:"psp_txn_id"`
		}
		if err := p.postJSON(p.RefundURL, map[string]any{
			"payment_no": in.PaymentNo,
			"refund_no":  in.RefundNo,
			"amount":     in.Amount,
			"currency":   in.Currency,
			"psp":        p.name(),
		}, &out); err != nil {
			return PayResult{}, err
		}
		return PayResult{PaymentNo: in.PaymentNo, Status: PayRefunded, Paid: true, PSPTxnID: out.PSPTxnID}, nil
	}
	rec, _ := p.load(in.PaymentNo)
	rec.Refunded = true
	p.book.Store(in.PaymentNo, rec)
	return PayResult{PaymentNo: in.PaymentNo, Status: PayRefunded, Paid: true, PSPTxnID: rec.PSPTxnID}, nil
}

func (p *HMACProvider) MarkPaid(paymentNo, txnID string) {
	if p == nil {
		return
	}
	p.book.Store(strings.TrimSpace(paymentNo), sandboxPay{Paid: true, PSPTxnID: txnID})
}

func (p *HMACProvider) load(paymentNo string) (sandboxPay, bool) {
	v, ok := p.book.Load(paymentNo)
	if !ok {
		return sandboxPay{}, false
	}
	rec, _ := v.(sandboxPay)
	return rec, true
}

func (p *HMACProvider) postJSON(rawURL string, payload, dest any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PSP-Signature", "sha256="+SignHMAC(p.secret(), body))
	res, err := p.http().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("psp http %s: %s", res.Status, strings.TrimSpace(string(raw)))
	}
	if dest == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

func statusOr(status string, paid bool) string {
	status = strings.ToUpper(strings.TrimSpace(status))
	if paid {
		return PayPaid
	}
	if status == "" {
		return PayPaying
	}
	return status
}
