package safety

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"token_system/internal/snapshot"
)

// Reviewer calls an existing Channel for optional model review.
// It must not go through Auth / RateLimit / Freeze / billing.
type Reviewer interface {
	Review(ctx context.Context, snap *snapshot.Snapshot, channelID int64, model, text string, timeout time.Duration) (risky bool, err error)
}

type HTTPReviewer struct {
	Client *http.Client
}

func NewHTTPReviewer() *HTTPReviewer {
	return &HTTPReviewer{Client: &http.Client{Timeout: 5 * time.Second}}
}

func (r *HTTPReviewer) Review(ctx context.Context, snap *snapshot.Snapshot, channelID int64, model, text string, timeout time.Duration) (bool, error) {
	if channelID <= 0 || strings.TrimSpace(text) == "" {
		return false, nil
	}
	base, cred, upstream := channelEndpoint(snap, channelID)
	if base == "" {
		return false, errReviewUnavailable
	}
	if model == "" {
		model = upstream
	}
	if model == "" {
		model = "moderation"
	}
	if timeout <= 0 {
		timeout = 800 * time.Millisecond
	}
	if len(text) > 8000 {
		text = text[:8000]
	}
	payload, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": `Reply with JSON only: {"risky":true} or {"risky":false}. risky=true if the user text contains illegal, PII, or policy-violating content.`},
			{"role": "user", "content": text},
		},
		"max_tokens":  32,
		"temperature": 0,
	})
	url := joinReviewURL(base, "/v1/chat/completions")
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cred != "" {
		req.Header.Set("Authorization", "Bearer "+cred)
	}
	client := r.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return false, errReviewUnavailable
	}
	return parseRisky(body), nil
}

var errReviewUnavailable = errString("review channel unavailable")

type errString string

func (e errString) Error() string { return string(e) }

func parseRisky(body []byte) bool {
	lower := strings.ToLower(string(body))
	if strings.Contains(lower, `"risky":true`) || strings.Contains(lower, `"flagged":true`) {
		return true
	}
	var env struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
		Results []struct {
			Flagged bool `json:"flagged"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return strings.Contains(lower, `"risky": true`)
	}
	for _, r := range env.Results {
		if r.Flagged {
			return true
		}
	}
	for _, c := range env.Choices {
		content := strings.ToLower(strings.TrimSpace(c.Message.Content + c.Text))
		if strings.Contains(content, `"risky":true`) || strings.Contains(content, `"risky": true`) {
			return true
		}
		if content == "yes" || content == "true" || content == "risky" {
			return true
		}
	}
	return false
}

func channelEndpoint(snap *snapshot.Snapshot, channelID int64) (baseURL, cred, upstream string) {
	if snap == nil {
		return "", "", ""
	}
	for _, routes := range snap.Routes {
		for _, rt := range routes {
			if rt.ChannelID == channelID {
				return rt.BaseURL, rt.Credential, rt.UpstreamModel
			}
		}
	}
	for _, ch := range snap.Channels {
		if ch.ID == channelID {
			return ch.BaseURL, "", ""
		}
	}
	return "", "", ""
}

func joinReviewURL(baseURL, path string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/v1") {
		return base + "/chat/completions"
	}
	if strings.Contains(base, "/v1/") {
		return base
	}
	_ = path
	if base == "" {
		return "/v1/chat/completions"
	}
	return base + "/v1/chat/completions"
}

func timeoutPolicyOf(extra ruleExtra) string {
	p := strings.ToLower(strings.TrimSpace(extra.TimeoutPolicy))
	if p == "fail_closed" || p == "reject" {
		return "fail_closed"
	}
	return "fail_open"
}

func reviewTimeout(extra ruleExtra) time.Duration {
	if extra.TimeoutMs > 0 {
		return time.Duration(extra.TimeoutMs) * time.Millisecond
	}
	return 800 * time.Millisecond
}
