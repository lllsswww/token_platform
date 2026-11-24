// Package agentrun is the cluster-side worker for gpu.deploy and gpu.release.
// It claims those two kinds from the platform and creates or deletes one vLLM
// Deployment and Service. Storage and network tasks are left for a later
// batch. The default provisioning path does not run this process.
package agentrun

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
	"unicode/utf8"

	"token_system/internal/clustertask"
	"token_system/internal/gpuwork"
)

// Options is one agent loop. Kube is the cluster this process runs in.
type Options struct {
	BaseURL  string
	Token    string
	Owner    string
	Once     bool
	Interval time.Duration
	Kube     *gpuwork.Client
	Template gpuwork.Request
	HTTP     *http.Client
	Log      func(string, ...any)
}

// Run claims gpu.deploy and gpu.release until the context ends.
func Run(ctx context.Context, opt Options) error {
	if opt.Interval <= 0 {
		opt.Interval = 2 * time.Second
	}
	if opt.HTTP == nil {
		opt.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if opt.Kube == nil {
		return fmt.Errorf("agent: kubernetes client is required")
	}
	base := strings.TrimRight(strings.TrimSpace(opt.BaseURL), "/")
	if base == "" || strings.TrimSpace(opt.Token) == "" {
		return fmt.Errorf("agent: url and token are required")
	}
	for {
		if err := heartbeat(ctx, opt.HTTP, base, opt.Token, opt.Owner); err != nil && opt.Log != nil {
			opt.Log("agent: heartbeat: %v", err)
		}
		task, replay, err := claim(ctx, opt.HTTP, base, opt.Token, opt.Owner)
		if err != nil {
			return err
		}
		if task != nil && !replay && task.Status == clustertask.StatusClaimed {
			if err := finish(ctx, opt, base, task); err != nil {
				return err
			}
		}
		if opt.Once {
			return nil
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

func finish(ctx context.Context, opt Options, base string, task *clustertask.Task) error {
	outputs, fail := perform(ctx, opt.Kube, opt.Template, *task)
	body := map[string]any{"owner": opt.Owner}
	if fail != "" {
		body["status"] = clustertask.StatusFailed
		body["error"] = clip(fail, 400)
	} else {
		body["status"] = clustertask.StatusSucceeded
		body["outputs"] = outputs
	}
	return post(ctx, opt.HTTP, base+"/agent/v1/tasks/"+url.PathEscape(task.TaskID)+"/result", opt.Token, body, nil)
}

func perform(ctx context.Context, kube *gpuwork.Client, tmpl gpuwork.Request, task clustertask.Task) (map[string]any, string) {
	switch task.Kind {
	case clustertask.KindGPUDeploy:
		return performDeploy(ctx, kube, tmpl, task)
	case clustertask.KindGPURelease:
		return performRelease(ctx, kube, task)
	default:
		return nil, "本代理只执行 gpu.deploy 和 gpu.release"
	}
}

func performDeploy(ctx context.Context, kube *gpuwork.Client, tmpl gpuwork.Request, task clustertask.Task) (map[string]any, string) {
	var p struct {
		InstanceID     string `json:"instance_id"`
		TenantID       int64  `json:"tenant_id"`
		SKU            string `json:"sku_code"`
		OrderID        string `json:"order_id"`
		ProvisioningID string `json:"provisioning_id"`
		Model          string `json:"model"`
		GPUCount       int    `json:"gpu_count"`
		GPUType        string `json:"gpu_type"`
	}
	if err := json.Unmarshal(task.Params, &p); err != nil {
		return nil, "任务参数不是 JSON 对象"
	}
	order := strings.TrimSpace(p.OrderID)
	if order == "" {
		order = strings.TrimSpace(p.ProvisioningID)
	}
	req := tmpl
	req.InstanceID = p.InstanceID
	req.TenantID = p.TenantID
	req.SKU = p.SKU
	req.OrderID = order
	req.Model = p.Model
	req.GPUCount = p.GPUCount
	req.GPUType = p.GPUType
	runCtx := ctx
	cancel := func() {}
	if !task.DeadlineAt.IsZero() {
		runCtx, cancel = context.WithDeadline(ctx, task.DeadlineAt)
	}
	defer cancel()
	got, err := kube.Deploy(runCtx, req)
	if err != nil {
		return nil, err.Error()
	}
	raw, err := json.Marshal(got)
	if err != nil {
		return nil, "回写结果无法编码"
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, "回写结果无法编码"
	}
	return out, ""
}

func performRelease(ctx context.Context, kube *gpuwork.Client, task clustertask.Task) (map[string]any, string) {
	var p struct {
		InstanceID string `json:"instance_id"`
		TenantID   int64  `json:"tenant_id"`
	}
	if err := json.Unmarshal(task.Params, &p); err != nil {
		return nil, "任务参数不是 JSON 对象"
	}
	if p.TenantID <= 0 {
		return nil, "任务缺少 tenant_id，不能确定租户 Namespace"
	}
	if err := kube.Release(ctx, p.TenantID, p.InstanceID); err != nil {
		return nil, err.Error()
	}
	return map[string]any{
		"provider":   "vllm",
		"namespace":  gpuwork.Namespace(p.TenantID),
		"deployment": strings.TrimSpace(p.InstanceID),
		"deleted":    true,
	}, ""
}

func claim(ctx context.Context, client *http.Client, base, token, owner string) (*clustertask.Task, bool, error) {
	var out struct {
		Task   *clustertask.Task `json:"task"`
		Replay bool              `json:"replay"`
	}
	err := post(ctx, client, base+"/agent/v1/tasks/claim", token, map[string]any{
		"owner":    owner,
		"wait_sec": 0,
		"kinds":    []string{clustertask.KindGPUDeploy, clustertask.KindGPURelease},
	}, &out)
	return out.Task, out.Replay, err
}

func heartbeat(ctx context.Context, client *http.Client, base, token, owner string) error {
	return post(ctx, client, base+"/agent/v1/heartbeat", token, map[string]any{"owner": owner}, nil)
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
		return fmt.Errorf("agent: %s: %s", res.Status, bytes.TrimSpace(payload))
	}
	if dst == nil || len(bytes.TrimSpace(payload)) == 0 {
		return nil
	}
	return json.Unmarshal(payload, dst)
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for r := 0; r < n && i < len(s); r++ {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i]
}
