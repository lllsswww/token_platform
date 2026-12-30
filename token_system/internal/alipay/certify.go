// Package alipay calls the Alipay open platform for legal-person face checks.
// An empty app id means the channel is not configured; callers keep the previous path.
package alipay

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const defaultGateway = "https://openapi.alipay.com/gateway.do"

var shanghai = time.FixedZone("CST", 8*3600)

// Client signs requests with the merchant private key and checks Alipay's response signature.
type Client struct {
	AppID      string
	PrivateKey *rsa.PrivateKey
	PublicKey  *rsa.PublicKey
	Gateway    string
	HTTP       *http.Client
}

// NewFaceClient returns (nil, nil) when every credential is empty.
// A partial set is a configuration error so the process does not pretend the channel is off.
func NewFaceClient(appID, privateKey, publicKey, gateway string) (*Client, error) {
	appID = strings.TrimSpace(appID)
	privateKey = strings.TrimSpace(privateKey)
	publicKey = strings.TrimSpace(publicKey)
	gateway = strings.TrimSpace(gateway)
	if appID == "" && privateKey == "" && publicKey == "" {
		return nil, nil
	}
	if appID == "" || privateKey == "" || publicKey == "" {
		return nil, errors.New("alipay face: ALIPAY_APP_ID, ALIPAY_PRIVATE_KEY and ALIPAY_PUBLIC_KEY must all be set")
	}
	priv, err := parsePrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	pub, err := parsePublicKey(publicKey)
	if err != nil {
		return nil, err
	}
	if gateway == "" {
		gateway = defaultGateway
	}
	return &Client{
		AppID:      appID,
		PrivateKey: priv,
		PublicKey:  pub,
		Gateway:    gateway,
		HTTP:       &http.Client{Timeout: 15 * time.Second},
	}, nil
}

// StartFace opens a FACE certification and returns the certify id plus the URL the legal person opens in Alipay.
func (c *Client) StartFace(ctx context.Context, orderNo, name, certNo, returnURL string) (string, string, error) {
	if strings.TrimSpace(returnURL) == "" {
		returnURL = "https://www.alipay.com"
	}
	biz, err := json.Marshal(map[string]any{
		"outer_order_no": orderNo,
		"biz_code":       "FACE",
		"identity_param": map[string]string{
			"identity_type": "CERT_INFO",
			"cert_type":     "IDENTITY_CARD",
			"cert_name":     name,
			"cert_no":       certNo,
		},
		"merchant_config": map[string]string{"return_url": returnURL},
	})
	if err != nil {
		return "", "", err
	}
	body, err := c.post(ctx, "alipay.user.certify.open.initialize", string(biz))
	if err != nil {
		return "", "", err
	}
	raw, err := verifyNode(body, "alipay_user_certify_open_initialize_response", c.PublicKey)
	if err != nil {
		return "", "", err
	}
	var out struct {
		Code      string `json:"code"`
		Msg       string `json:"msg"`
		SubMsg    string `json:"sub_msg"`
		CertifyID string `json:"certify_id"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return "", "", err
	}
	if out.Code != "10000" || out.CertifyID == "" {
		return "", "", fmt.Errorf("alipay initialize: %s %s", out.Code, firstNonEmpty(out.SubMsg, out.Msg))
	}
	link, err := c.signedURL("alipay.user.certify.open.certify", fmt.Sprintf(`{"certify_id":%q}`, out.CertifyID))
	if err != nil {
		return "", "", err
	}
	return out.CertifyID, link, nil
}

// QueryFace reports whether Alipay has marked the certification passed.
// false with a nil error means the person has not passed yet.
func (c *Client) QueryFace(ctx context.Context, certifyID string) (bool, error) {
	biz := fmt.Sprintf(`{"certify_id":%q}`, certifyID)
	body, err := c.post(ctx, "alipay.user.certify.open.query", biz)
	if err != nil {
		return false, err
	}
	raw, err := verifyNode(body, "alipay_user_certify_open_query_response", c.PublicKey)
	if err != nil {
		return false, err
	}
	var out struct {
		Code   string `json:"code"`
		Msg    string `json:"msg"`
		SubMsg string `json:"sub_msg"`
		Passed string `json:"passed"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return false, err
	}
	if out.Code != "10000" {
		return false, fmt.Errorf("alipay query: %s %s", out.Code, firstNonEmpty(out.SubMsg, out.Msg))
	}
	return out.Passed == "T", nil
}

func (c *Client) post(ctx context.Context, method, biz string) ([]byte, error) {
	form, err := c.signedForm(method, biz)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Gateway, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("alipay http %d", resp.StatusCode)
	}
	return body, nil
}

func (c *Client) signedURL(method, biz string) (string, error) {
	form, err := c.signedForm(method, biz)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(c.Gateway)
	if err != nil {
		return "", err
	}
	u.RawQuery = form.Encode()
	return u.String(), nil
}

func (c *Client) signedForm(method, biz string) (url.Values, error) {
	params := map[string]string{
		"app_id":      c.AppID,
		"method":      method,
		"format":      "JSON",
		"charset":     "utf-8",
		"sign_type":   "RSA2",
		"timestamp":   time.Now().In(shanghai).Format("2006-01-02 15:04:05"),
		"version":     "1.0",
		"biz_content": biz,
	}
	sig, err := signParams(params, c.PrivateKey)
	if err != nil {
		return nil, err
	}
	params["sign"] = sig
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	return form, nil
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func signParams(params map[string]string, key *rsa.PrivateKey) (string, error) {
	sum := sha256.Sum256([]byte(canonical(params)))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

func canonical(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if k == "sign" || v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(params[k])
	}
	return b.String()
}

func verifyNode(body []byte, node string, pub *rsa.PublicKey) (string, error) {
	raw, err := rawJSONValue(body, node)
	if err != nil {
		return "", err
	}
	var wrap struct {
		Sign string `json:"sign"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return "", err
	}
	if wrap.Sign == "" {
		return "", errors.New("alipay response has no sign")
	}
	sig, err := base64.StdEncoding.DecodeString(wrap.Sign)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(raw))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return "", errors.New("alipay response signature rejected")
	}
	return raw, nil
}

func rawJSONValue(body []byte, key string) (string, error) {
	needle := []byte(`"` + key + `"`)
	i := indexBytes(body, needle)
	if i < 0 {
		return "", fmt.Errorf("alipay response missing %s", key)
	}
	rest := body[i+len(needle):]
	j := 0
	sawColon := false
	for j < len(rest) {
		c := rest[j]
		if c == ' ' || c == '\n' || c == '\r' || c == '\t' {
			j++
			continue
		}
		if c == ':' && !sawColon {
			sawColon = true
			j++
			continue
		}
		break
	}
	if !sawColon || j >= len(rest) {
		return "", errors.New("alipay response value missing")
	}
	raw, err := sliceJSON(rest[j:])
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func sliceJSON(b []byte) ([]byte, error) {
	if len(b) == 0 || (b[0] != '{' && b[0] != '[') {
		return nil, errors.New("alipay response value is not an object")
	}
	depth := 0
	inStr := false
	esc := false
	for i, c := range b {
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return b[:i+1], nil
			}
		}
	}
	return nil, errors.New("alipay response value is truncated")
}

func indexBytes(b, needle []byte) int {
	return strings.Index(string(b), string(needle))
}

func parsePrivateKey(raw string) (*rsa.PrivateKey, error) {
	der, err := decodeKey(raw)
	if err != nil {
		return nil, fmt.Errorf("alipay private key: %w", err)
	}
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("alipay private key is not RSA")
		}
		return rk, nil
	}
	k, err := x509.ParsePKCS1PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("alipay private key: %w", err)
	}
	return k, nil
}

func parsePublicKey(raw string) (*rsa.PublicKey, error) {
	der, err := decodeKey(raw)
	if err != nil {
		return nil, fmt.Errorf("alipay public key: %w", err)
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("alipay public key: %w", err)
	}
	rk, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("alipay public key is not RSA")
	}
	return rk, nil
}

func decodeKey(raw string) ([]byte, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, `\n`, "\n"))
	if strings.Contains(raw, "BEGIN") {
		block, _ := pem.Decode([]byte(raw))
		if block == nil {
			return nil, errors.New("pem decode failed")
		}
		return block.Bytes, nil
	}
	compact := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, raw)
	der, err := base64.StdEncoding.DecodeString(compact)
	if err != nil {
		return nil, err
	}
	if len(der) == 0 {
		return nil, errors.New("empty key")
	}
	return der, nil
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
