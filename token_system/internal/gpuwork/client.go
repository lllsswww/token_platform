package gpuwork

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
)

// Client talks to the Kubernetes API of the cluster the agent runs in.
// The platform does not use it and does not keep a kubeconfig.
type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
	// Poll is how often Deploy checks readiness. Zero means one second.
	Poll time.Duration
}

// Deploy creates the tenant Namespace if it is missing, then the Deployment
// and Service. A second call with the same name does not create another
// replica. If the replica is not ready before ctx ends, both objects are
// deleted and the error says so.
func (c *Client) Deploy(ctx context.Context, in Request) (Result, error) {
	w, err := Build(in)
	if err != nil {
		return Result{}, err
	}
	if err := c.ensureNamespace(ctx, w.NSObject); err != nil {
		return Result{}, err
	}
	if err := c.ensure(ctx, deployCollection(w.Namespace), deployItem(w.Namespace, w.Name), w.Deployment); err != nil {
		c.removeWorkload(w.Namespace, w.Name)
		return Result{}, err
	}
	if err := c.ensure(ctx, serviceCollection(w.Namespace), serviceItem(w.Namespace, w.Name), w.Service); err != nil {
		c.removeWorkload(w.Namespace, w.Name)
		return Result{}, err
	}
	if err := c.waitReady(ctx, w.Namespace, w.Name); err != nil {
		if derr := c.removeWorkload(w.Namespace, w.Name); derr != nil {
			return Result{}, fmt.Errorf("推理副本在截止时间前没有就绪（删除半成品失败：%v）", derr)
		}
		return Result{}, fmt.Errorf("推理副本在截止时间前没有就绪，已删除半成品工作负载")
	}
	return w.Result, nil
}

// Release deletes the Deployment and Service. Missing objects are success.
// The tenant Namespace is left in place: another replica of the same tenant
// may still use it.
func (c *Client) Release(ctx context.Context, tenantID int64, instanceID string) error {
	instanceID = strings.TrimSpace(instanceID)
	if tenantID <= 0 || instanceID == "" {
		return fmt.Errorf("tenant_id and instance id are required")
	}
	ns := Namespace(tenantID)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := c.delete(ctx, deployItem(ns, instanceID)); err != nil {
		return err
	}
	return c.delete(ctx, serviceItem(ns, instanceID))
}

func (c *Client) ensureNamespace(ctx context.Context, obj map[string]any) error {
	code, body, err := c.do(ctx, http.MethodPost, "/api/v1/namespaces", obj)
	if err != nil {
		return fmt.Errorf("namespace: %w", err)
	}
	if code == http.StatusConflict || (code >= 200 && code < 300) {
		return nil
	}
	return fmt.Errorf("namespace: %s", shortBody(code, body))
}

func (c *Client) ensure(ctx context.Context, collection, item string, obj map[string]any) error {
	code, body, err := c.do(ctx, http.MethodGet, item, nil)
	if err != nil {
		return err
	}
	if code >= 200 && code < 300 {
		return nil
	}
	if code != http.StatusNotFound {
		return fmt.Errorf("%s", shortBody(code, body))
	}
	code, body, err = c.do(ctx, http.MethodPost, collection, obj)
	if err != nil {
		return err
	}
	if code == http.StatusConflict || (code >= 200 && code < 300) {
		return nil
	}
	return fmt.Errorf("%s", shortBody(code, body))
}

func (c *Client) waitReady(ctx context.Context, ns, name string) error {
	poll := c.Poll
	if poll <= 0 {
		poll = time.Second
	}
	for {
		ready, err := c.ready(ctx, ns, name)
		if err != nil {
			return err
		}
		if ready {
			return nil
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (c *Client) ready(ctx context.Context, ns, name string) (bool, error) {
	code, body, err := c.do(ctx, http.MethodGet, deployItem(ns, name), nil)
	if err != nil {
		return false, err
	}
	if code == http.StatusNotFound {
		return false, nil
	}
	if code < 200 || code >= 300 {
		return false, fmt.Errorf("%s", shortBody(code, body))
	}
	var got struct {
		Status struct {
			ReadyReplicas int `json:"readyReplicas"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		return false, err
	}
	return got.Status.ReadyReplicas >= 1, nil
}

// removeWorkload deletes the half-finished Deployment and Service. It uses
// its own deadline so a cancelled deploy context can still clean up.
func (c *Client) removeWorkload(ns, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var errs []string
	if err := c.delete(ctx, deployItem(ns, name)); err != nil {
		errs = append(errs, err.Error())
	}
	if err := c.delete(ctx, serviceItem(ns, name)); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (c *Client) delete(ctx context.Context, item string) error {
	code, body, err := c.do(ctx, http.MethodDelete, item, nil)
	if err != nil {
		return err
	}
	if code == http.StatusNotFound || (code >= 200 && code < 300) {
		return nil
	}
	return fmt.Errorf("%s", shortBody(code, body))
}

func (c *Client) do(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(raw)
	}
	base := strings.TrimRight(strings.TrimSpace(c.Base), "/")
	if base == "" {
		return 0, nil, fmt.Errorf("kubernetes api url is empty")
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, r)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if t := strings.TrimSpace(c.Token); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return res.StatusCode, nil, err
	}
	return res.StatusCode, payload, nil
}

func deployCollection(ns string) string {
	return "/apis/apps/v1/namespaces/" + url.PathEscape(ns) + "/deployments"
}

func deployItem(ns, name string) string {
	return deployCollection(ns) + "/" + url.PathEscape(name)
}

func serviceCollection(ns string) string {
	return "/api/v1/namespaces/" + url.PathEscape(ns) + "/services"
}

func serviceItem(ns, name string) string {
	return serviceCollection(ns) + "/" + url.PathEscape(name)
}

func shortBody(code int, body []byte) string {
	text := strings.TrimSpace(string(body))
	if len(text) > 180 {
		text = text[:180]
	}
	if text == "" {
		return fmt.Sprintf("kubernetes api status %d", code)
	}
	return fmt.Sprintf("kubernetes api status %d: %s", code, text)
}
