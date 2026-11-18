// Package agentmock is the batch 5A proof that one cluster can pull a task
// and write the result back. It does not talk to Kubernetes.
package agentmock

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

	"token_system/internal/clustertask"
)

// Options controls one mock agent process.
type Options struct {
	BaseURL  string
	Token    string
	Owner    string
	Once     bool
	Interval time.Duration
	Client   *http.Client
}

// Run claims tasks and reports a mock result until the context ends. Once
// stops after a single claim, including an empty queue.
func Run(ctx context.Context, opt Options) error {
	if opt.Interval <= 0 {
		opt.Interval = 2 * time.Second
	}
	if opt.Client == nil {
		opt.Client = &http.Client{Timeout: 30 * time.Second}
	}
	base := strings.TrimRight(strings.TrimSpace(opt.BaseURL), "/")
	if base == "" || strings.TrimSpace(opt.Token) == "" {
		return fmt.Errorf("agentmock: url and token are required")
	}
	for {
		task, replay, err := claim(ctx, opt.Client, base, opt.Token, opt.Owner)
		if err != nil {
			return err
		}
		if task == nil || replay || task.Status != clustertask.StatusClaimed {
			if opt.Once {
				return nil
			}
		} else {
			body := map[string]any{
				"status": clustertask.StatusSucceeded,
				"owner":  opt.Owner,
				"outputs": map[string]any{
					"provider": "mock",
					"kind":     task.Kind,
					"task_id":  task.TaskID,
				},
			}
			if err := post(ctx, opt.Client, base+"/agent/v1/tasks/"+url.PathEscape(task.TaskID)+"/result", opt.Token, body, nil); err != nil {
				return err
			}
			if opt.Once {
				return nil
			}
		}
		timer := time.NewTimer(opt.Interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func claim(ctx context.Context, client *http.Client, base, token, owner string) (*clustertask.Task, bool, error) {
	var out struct {
		Task   *clustertask.Task `json:"task"`
		Replay bool              `json:"replay"`
	}
	err := post(ctx, client, base+"/agent/v1/tasks/claim", token, map[string]any{
		"owner":    owner,
		"wait_sec": 0,
	}, &out)
	return out.Task, out.Replay, err
}

func post(ctx context.Context, client *http.Client, endpoint, token string, body any, dst any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("agentmock: %s: %s", res.Status, bytes.TrimSpace(payload))
	}
	if dst == nil || len(bytes.TrimSpace(payload)) == 0 {
		return nil
	}
	return json.Unmarshal(payload, dst)
}
