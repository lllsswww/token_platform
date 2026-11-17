package compute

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

	"token_system/internal/store"
)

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

func (c *Client) Health(ctx context.Context) (bool, error) {
	var out struct {
		OK    bool `json:"ok"`
		Ready bool `json:"ready"`
	}
	if err := c.do(ctx, http.MethodGet, "/healthz", nil, &out); err != nil {
		return false, err
	}
	return out.OK || out.Ready, nil
}

func (c *Client) Allocate(ctx context.Context, model string, hints Hints) (store.ComputeInstance, error) {
	var out store.ComputeInstance
	err := c.do(ctx, http.MethodPost, "/v1/allocate", allocateBody{
		Model:      model,
		PoolID:     hints.PoolID,
		GPUCount:   hints.GPUCount,
		GPUType:    hints.GPUType,
		Exclusive:  hints.Exclusive,
		ClusterRef: hints.ClusterRef,
	}, &out)
	return out, err
}

func (c *Client) Release(ctx context.Context, instanceID string) (store.ComputeInstance, error) {
	var out store.ComputeInstance
	err := c.do(ctx, http.MethodPost, "/v1/release", map[string]string{"instance_id": instanceID}, &out)
	return out, err
}

func (c *Client) Sample(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/sample", map[string]any{}, nil)
}

func (c *Client) ListInstances(ctx context.Context, model, status string) ([]store.ComputeInstance, error) {
	q := url.Values{}
	if strings.TrimSpace(model) != "" {
		q.Set("model", strings.TrimSpace(model))
	}
	if strings.TrimSpace(status) != "" {
		q.Set("status", strings.TrimSpace(status))
	}
	path := "/v1/instances"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var wrap struct {
		Items []store.ComputeInstance `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &wrap); err != nil {
		return nil, err
	}
	return wrap.Items, nil
}

func (c *Client) FindRunning(ctx context.Context, model string) (store.ComputeInstance, error) {
	items, err := c.ListInstances(ctx, model, store.InstRunning)
	if err != nil {
		return store.ComputeInstance{}, err
	}
	for _, in := range items {
		if in.Model == model && in.Status == store.InstRunning {
			return in, nil
		}
	}
	return store.ComputeInstance{}, ErrInstanceNotFound
}

func (c *Client) do(ctx context.Context, method, path string, body, dest any) error {
	if c == nil || c.Base == "" {
		return fmt.Errorf("compute client not configured")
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
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var wrap struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &wrap)
		if wrap.Error != "" {
			return fmt.Errorf("%s", wrap.Error)
		}
		return fmt.Errorf("compute %s: %s", res.Status, strings.TrimSpace(string(raw)))
	}
	if dest == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}
