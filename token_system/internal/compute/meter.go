package compute

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"token_system/internal/usage"
)

type MeterClient struct {
	Base string
	HTTP *http.Client
}

func NewMeterClient(base string) *MeterClient {
	return &MeterClient{
		Base: strings.TrimRight(strings.TrimSpace(base), "/"),
		HTTP: &http.Client{Timeout: 8 * time.Second},
	}
}

func (c *MeterClient) Report(ctx context.Context, ev usage.Event) error {
	if c == nil || c.Base == "" {
		return fmt.Errorf("metering client not configured")
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/internal/v1/usage/report", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode >= 300 {
		return fmt.Errorf("metering report %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
