package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	Base string
	HTTP *http.Client
}

func NewClient(base string) *Client {
	return &Client{
		Base: strings.TrimRight(strings.TrimSpace(base), "/"),
		HTTP: &http.Client{Timeout: 120 * time.Second},
	}
}

func (c *Client) Index(ctx context.Context, documentID int64) error {
	if c == nil || c.Base == "" {
		return fmt.Errorf("ai client not configured")
	}
	raw, _ := json.Marshal(map[string]int64{"document_id": documentID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/internal/v1/index", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("index: %s %s", res.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

func (c *Client) Health(ctx context.Context) (bool, error) {
	if c == nil || c.Base == "" {
		return false, fmt.Errorf("ai client not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/healthz", nil)
	if err != nil {
		return false, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	return res.StatusCode == 200, nil
}
