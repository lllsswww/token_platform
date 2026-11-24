package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Kube reads Node and Pod lists. It only uses GET.
type Kube struct {
	BaseURL string
	Token   string
	Client  *http.Client
}

// Nodes lists every node, following continue tokens.
func (k *Kube) Nodes(ctx context.Context) ([]Node, error) {
	var out []Node
	err := k.eachPage(ctx, "/api/v1/nodes", func(body []byte) error {
		part, err := parseNodes(body)
		if err != nil {
			return err
		}
		out = append(out, part...)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("nodes: %w", err)
	}
	if out == nil {
		out = []Node{}
	}
	return out, nil
}

// Pods lists every pod and keeps those that request nvidia.com/gpu.
func (k *Kube) Pods(ctx context.Context) ([]Pod, error) {
	var out []Pod
	err := k.eachPage(ctx, "/api/v1/pods", func(body []byte) error {
		part, err := parsePods(body)
		if err != nil {
			return err
		}
		out = append(out, part...)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("pods: %w", err)
	}
	if out == nil {
		out = []Pod{}
	}
	return out, nil
}

func (k *Kube) eachPage(ctx context.Context, path string, take func([]byte) error) error {
	cont := ""
	for page := 0; page < 200; page++ {
		u, err := k.pageURL(path, cont)
		if err != nil {
			return err
		}
		body, next, err := k.get(ctx, u)
		if err != nil {
			return err
		}
		if err := take(body); err != nil {
			return err
		}
		if next == "" {
			return nil
		}
		if next == cont {
			return fmt.Errorf("list continue token did not advance")
		}
		cont = next
	}
	return fmt.Errorf("list did not end")
}

func (k *Kube) pageURL(path, cont string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(k.BaseURL), "/")
	if base == "" {
		return "", fmt.Errorf("kubernetes api url is empty")
	}
	u, err := url.Parse(base + path)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("limit", "500")
	if cont != "" {
		q.Set("continue", cont)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (k *Kube) get(ctx context.Context, rawURL string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	if t := strings.TrimSpace(k.Token); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	client := k.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode/100 != 2 {
		return nil, "", fmt.Errorf("kubernetes answered %d", resp.StatusCode)
	}
	next, err := listContinue(body)
	if err != nil {
		return nil, "", err
	}
	return body, next, nil
}

func listContinue(body []byte) (string, error) {
	var raw struct {
		Metadata struct {
			Continue string `json:"continue"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", fmt.Errorf("list body: %w", err)
	}
	return raw.Metadata.Continue, nil
}

func parseNodes(body []byte) ([]Node, error) {
	var raw struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec struct {
				Unschedulable bool `json:"unschedulable"`
				Taints        []struct {
					Key string `json:"key"`
				} `json:"taints"`
			} `json:"spec"`
			Status struct {
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("node list: %w", err)
	}
	out := make([]Node, 0, len(raw.Items))
	for _, item := range raw.Items {
		ready := false
		seen := false
		for _, c := range item.Status.Conditions {
			if c.Type == "Ready" {
				seen = true
				ready = c.Status == "True"
			}
		}
		if !seen {
			ready = false
		}
		unsched := item.Spec.Unschedulable
		for _, t := range item.Spec.Taints {
			if t.Key == "node.kubernetes.io/unschedulable" {
				unsched = true
			}
		}
		host := ""
		if item.Metadata.Labels != nil {
			host = item.Metadata.Labels["kubernetes.io/hostname"]
		}
		out = append(out, Node{
			Name:          item.Metadata.Name,
			Hostname:      host,
			Ready:         ready,
			Unschedulable: unsched,
		})
	}
	return out, nil
}

type k8sContainer struct {
	RestartPolicy string `json:"restartPolicy"`
	Resources     struct {
		Requests map[string]json.RawMessage `json:"requests"`
		Limits   map[string]json.RawMessage `json:"limits"`
	} `json:"resources"`
}

func parsePods(body []byte) ([]Pod, error) {
	var raw struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				NodeName       string         `json:"nodeName"`
				InitContainers []k8sContainer `json:"initContainers"`
				Containers     []k8sContainer `json:"containers"`
			} `json:"spec"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("pod list: %w", err)
	}
	out := make([]Pod, 0, len(raw.Items))
	for _, item := range raw.Items {
		n, err := podGPUCount(item.Spec.InitContainers, item.Spec.Containers)
		if err != nil {
			return nil, fmt.Errorf("pod %s: %w", item.Metadata.Name, err)
		}
		if n == 0 {
			continue
		}
		out = append(out, Pod{
			Name:     item.Metadata.Name,
			NodeName: item.Spec.NodeName,
			Phase:    item.Status.Phase,
			GPUs:     n,
		})
	}
	return out, nil
}

func podGPUCount(inits, apps []k8sContainer) (int, error) {
	initMax := 0
	sidecar := 0
	for _, c := range inits {
		n, err := containerGPUs(c)
		if err != nil {
			return 0, err
		}
		if strings.EqualFold(c.RestartPolicy, "Always") {
			sidecar += n
			continue
		}
		if n > initMax {
			initMax = n
		}
	}
	app := 0
	for _, c := range apps {
		n, err := containerGPUs(c)
		if err != nil {
			return 0, err
		}
		app += n
	}
	n := app
	if initMax > n {
		n = initMax
	}
	return n + sidecar, nil
}

func containerGPUs(c k8sContainer) (int, error) {
	raw, ok := c.Resources.Requests["nvidia.com/gpu"]
	if !ok {
		raw = c.Resources.Limits["nvidia.com/gpu"]
	}
	if len(raw) == 0 {
		return 0, nil
	}
	return parseGPUQuantity(raw)
}

func parseGPUQuantity(raw json.RawMessage) (int, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil {
			return 0, fmt.Errorf("gpu quantity %s", strings.TrimSpace(string(raw)))
		}
		if f != math.Trunc(f) || f < 0 {
			return 0, fmt.Errorf("gpu quantity %s is not a whole card", strings.TrimSpace(string(raw)))
		}
		return int(f), nil
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if strings.HasSuffix(s, "m") {
		whole := strings.TrimSuffix(s, "m")
		f, err := strconv.ParseFloat(whole, 64)
		if err != nil {
			return 0, fmt.Errorf("gpu quantity %q", s)
		}
		v := f / 1000
		if v != math.Trunc(v) || v < 0 {
			return 0, fmt.Errorf("gpu quantity %q is not a whole card", s)
		}
		return int(v), nil
	}
	if strings.ContainsAny(s, ".eE") {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || f != math.Trunc(f) || f < 0 {
			return 0, fmt.Errorf("gpu quantity %q is not a whole card", s)
		}
		return int(f), nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("gpu quantity %q", s)
	}
	return n, nil
}
