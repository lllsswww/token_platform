package billing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"token_system/internal/httperr"
)

type RPC interface {
	Freeze(ctx context.Context, in FreezeReq) (FreezeReply, error)
	Release(ctx context.Context, in ReleaseReq) (bool, error)
	EnsureAccount(ctx context.Context, tenantID int64) error
}

type Client struct {
	Base string
	HTTP *http.Client
}

func NewClient(base string) *Client {
	return &Client{
		Base: strings.TrimRight(strings.TrimSpace(base), "/"),
		HTTP: &http.Client{Timeout: 8 * time.Second},
	}
}

func (c *Client) Freeze(ctx context.Context, in FreezeReq) (FreezeReply, error) {
	var out FreezeReply
	err := c.do(ctx, http.MethodPost, "/rpc/Freeze", in, &out)
	return out, err
}

func (c *Client) Release(ctx context.Context, in ReleaseReq) (bool, error) {
	var out struct {
		Released bool `json:"released"`
	}
	err := c.do(ctx, http.MethodPost, "/rpc/Release", in, &out)
	return out.Released, err
}

func (c *Client) EnsureAccount(ctx context.Context, tenantID int64) error {
	return c.do(ctx, http.MethodPost, "/rpc/EnsureAccount", map[string]any{"tenant_id": tenantID}, nil)
}

func (c *Client) Get(ctx context.Context, path string, q url.Values, dest any) error {
	u := c.Base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	return c.round(req, dest)
}

func (c *Client) Post(ctx context.Context, path string, body any, dest any) error {
	return c.do(ctx, http.MethodPost, path, body, dest)
}

func (c *Client) PostRaw(ctx context.Context, path string, body []byte, hdr http.Header, dest any) error {
	if c == nil || c.Base == "" {
		return fmt.Errorf("billing client not configured")
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+path, rdr)
	if err != nil {
		return err
	}
	for k, vs := range hdr {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.round(req, dest)
}

func (c *Client) Put(ctx context.Context, path string, body any, dest any) error {
	return c.do(ctx, http.MethodPut, path, body, dest)
}

func (c *Client) Delete(ctx context.Context, path string, dest any) error {
	return c.do(ctx, http.MethodDelete, path, nil, dest)
}

func (c *Client) do(ctx context.Context, method, path string, body, dest any) error {
	if c == nil || c.Base == "" {
		return fmt.Errorf("billing client not configured")
	}
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.round(req, dest)
}

func (c *Client) round(req *http.Request, dest any) error {
	cli := c.HTTP
	if cli == nil {
		cli = http.DefaultClient
	}
	res, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode >= 300 {
		var wrap struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &wrap)
		msg := strings.TrimSpace(wrap.Error)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		rpc := RPCError{Status: res.StatusCode, Code: wrap.Code, Message: msg}
		switch res.StatusCode {
		case http.StatusPaymentRequired:
			if wrap.Code == "ORDER_PAYMENT_REQUIRED" {
				return rpc
			}
			if wrap.Code == httperr.CodeBudgetExceeded || wrap.Code == "BUDGET_EXCEEDED" {
				return fmt.Errorf("%w: %s", ErrBudgetExceeded, msg)
			}
			return fmt.Errorf("%w: %s", ErrInsufficientBalance, msg)
		case http.StatusTooManyRequests:
			if wrap.Code == httperr.CodeBudgetExceeded || wrap.Code == "BUDGET_EXCEEDED" {
				return fmt.Errorf("%w: %s", ErrBudgetExceeded, msg)
			}
			return rpc
		case http.StatusForbidden:
			if wrap.Code == "CREDIT_LIMIT_EXCEEDED" {
				return fmt.Errorf("%w: %s", ErrCreditLimitExceeded, msg)
			}
			return fmt.Errorf("%w: %s", ErrAccountSuspended, msg)
		case http.StatusGone:
			return fmt.Errorf("%w: %s", ErrTestTopupDisabled, msg)
		default:
			if strings.Contains(strings.ToLower(msg), "price") {
				return fmt.Errorf("%w: %s", ErrPriceUnavailable, msg)
			}
			if wrap.Code != "" || res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusConflict || res.StatusCode == http.StatusNotFound {
				return rpc
			}
			return fmt.Errorf("billing rpc %s: %s", res.Status, msg)
		}
	}
	if dest == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

type RPCError struct {
	Status  int
	Code    string
	Message string
}

func (e RPCError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return http.StatusText(e.Status)
}

type NoopRPC struct{}

func (NoopRPC) Freeze(context.Context, FreezeReq) (FreezeReply, error) { return FreezeReply{}, nil }
func (NoopRPC) Release(context.Context, ReleaseReq) (bool, error)      { return false, nil }
func (NoopRPC) EnsureAccount(context.Context, int64) error             { return nil }
