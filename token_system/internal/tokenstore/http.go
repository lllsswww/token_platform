package tokenstore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type HTTPSource struct {
	BaseURL    string
	Client     *http.Client
	LookupPath string
	TouchPath  string
}

func NewHTTP(baseURL string) *HTTPSource {
	return &HTTPSource{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		Client:     &http.Client{Timeout: 3 * time.Second},
		LookupPath: "/internal/v1/tokens/by-hash/",
		TouchPath:  "/internal/v1/tokens/",
	}
}

func (h *HTTPSource) GetByHash(ctx context.Context, hashHex string) (Record, error) {
	url := h.BaseURL + h.LookupPath + hashHex
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Record{}, err
	}
	resp, err := h.Client.Do(req)
	if err != nil {
		return Record{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound {
		return Record{}, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return Record{}, fmt.Errorf("token lookup status=%d", resp.StatusCode)
	}
	var rec Record
	if err := json.Unmarshal(body, &rec); err != nil {
		return Record{}, err
	}
	return rec, nil
}

func (h *HTTPSource) Invalidate(context.Context, string) error {
	return nil
}

func (h *HTTPSource) TouchLastUsed(ctx context.Context, tokenID int64) error {
	return h.postToken(ctx, tokenID, "/touch")
}

func (h *HTTPSource) ActivatePending(ctx context.Context, tokenID int64) error {
	return h.postToken(ctx, tokenID, "/activate-pending")
}

func (h *HTTPSource) postToken(ctx context.Context, tokenID int64, suffix string) error {
	url := h.BaseURL + h.TouchPath + strconv.FormatInt(tokenID, 10) + suffix
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	resp, err := h.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("token %s status=%d", suffix, resp.StatusCode)
	}
	return nil
}
