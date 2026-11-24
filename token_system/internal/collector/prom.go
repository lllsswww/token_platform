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

const (
	metricFramebuffer = "DCGM_FI_DEV_FB_TOTAL"
	metricXID         = "DCGM_FI_DEV_XID_ERRORS"
	metricUtil        = "DCGM_FI_DEV_GPU_UTIL"
)

// Prom reads DCGM exporter series from a Prometheus instant query.
type Prom struct {
	BaseURL string
	Token   string
	Client  *http.Client
}

type sample struct {
	labels map[string]string
	value  float64
	nan    bool
}

// Snapshot queries framebuffer, XID and utilization. Framebuffer or XID
// failing returns an error so the round omits gpus. Utilization failing still
// returns the cards, with UtilKnown false, because pod requests remain the
// occupancy source.
func (p *Prom) Snapshot(ctx context.Context) (Snapshot, error) {
	fb, err := p.query(ctx, metricFramebuffer)
	if err != nil {
		return Snapshot{}, fmt.Errorf("dcgm framebuffer: %w", err)
	}
	xid, err := p.query(ctx, metricXID)
	if err != nil {
		return Snapshot{}, fmt.Errorf("dcgm xid: %w", err)
	}
	util, utilErr := p.query(ctx, metricUtil)
	snap, err := mergeDCGM(fb, xid, util, utilErr == nil)
	if err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

func (p *Prom) query(ctx context.Context, metric string) ([]sample, error) {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("prometheus url is empty")
	}
	u, err := url.Parse(base + "/api/v1/query")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("query", metric)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if t := strings.TrimSpace(p.Token); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("prometheus answered %d", resp.StatusCode)
	}
	return parseProm(body)
}

func parseProm(body []byte) ([]sample, error) {
	var raw struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("prometheus body: %w", err)
	}
	if raw.Status != "success" {
		if raw.Error == "" {
			raw.Error = raw.Status
		}
		return nil, fmt.Errorf("prometheus query failed: %s", raw.Error)
	}
	if raw.Data.ResultType != "vector" {
		return nil, fmt.Errorf("prometheus resultType %q, want vector", raw.Data.ResultType)
	}
	out := make([]sample, 0, len(raw.Data.Result))
	for _, row := range raw.Data.Result {
		if migSeries(row.Metric) {
			continue
		}
		val, nan, err := promValue(row.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, sample{labels: row.Metric, value: val, nan: nan})
	}
	return out, nil
}

func migSeries(labels map[string]string) bool {
	if labels == nil {
		return false
	}
	if strings.TrimSpace(labels["GPU_I_ID"]) != "" || strings.TrimSpace(labels["GPU_I_PROFILE"]) != "" {
		return true
	}
	return false
}

func promValue(pair []json.RawMessage) (float64, bool, error) {
	if len(pair) < 2 {
		return 0, false, fmt.Errorf("prometheus value is missing")
	}
	var s string
	if err := json.Unmarshal(pair[1], &s); err != nil {
		return 0, false, fmt.Errorf("prometheus value: %w", err)
	}
	if strings.EqualFold(s, "NaN") {
		return 0, true, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false, fmt.Errorf("prometheus value %q: %w", s, err)
	}
	if math.IsNaN(f) {
		return 0, true, nil
	}
	return f, false, nil
}

func mergeDCGM(fb, xid, util []sample, utilOK bool) (Snapshot, error) {
	byID := map[string]*Card{}
	order := make([]string, 0, len(fb))
	add := func(id string) *Card {
		if c, ok := byID[id]; ok {
			return c
		}
		c := &Card{UUID: id, UtilKnown: utilOK}
		byID[id] = c
		order = append(order, id)
		return c
	}
	for _, s := range fb {
		id := strings.TrimSpace(s.labels["UUID"])
		if id == "" {
			return Snapshot{}, fmt.Errorf("dcgm framebuffer series is missing UUID")
		}
		if _, ok := byID[id]; ok {
			return Snapshot{}, fmt.Errorf("dcgm reported %s twice", id)
		}
		c := add(id)
		c.ModelName = strings.TrimSpace(s.labels["modelName"])
		c.Hostname = strings.TrimSpace(s.labels["Hostname"])
		if s.nan {
			c.MemoryMiB = 0
		} else {
			c.MemoryMiB = s.value
		}
	}
	seenXID := map[string]bool{}
	for _, s := range xid {
		id := strings.TrimSpace(s.labels["UUID"])
		if id == "" {
			return Snapshot{}, fmt.Errorf("dcgm xid series is missing UUID")
		}
		if seenXID[id] {
			return Snapshot{}, fmt.Errorf("dcgm reported %s twice", id)
		}
		seenXID[id] = true
		c := byID[id]
		if c == nil {
			c = add(id)
			c.ModelName = strings.TrimSpace(s.labels["modelName"])
			c.Hostname = strings.TrimSpace(s.labels["Hostname"])
		}
		if s.nan {
			// A NaN health sample is not "no error".
			c.XID = -1
			continue
		}
		if s.value != 0 {
			c.XID = int64(s.value)
		}
	}
	if utilOK {
		seenUtil := map[string]bool{}
		for _, s := range util {
			id := strings.TrimSpace(s.labels["UUID"])
			if id == "" {
				continue
			}
			c := byID[id]
			if c == nil {
				continue
			}
			if seenUtil[id] {
				return Snapshot{}, fmt.Errorf("dcgm reported %s twice", id)
			}
			seenUtil[id] = true
			if !s.nan {
				c.Util = s.value
			}
			c.UtilKnown = true
		}
	}
	cards := make([]Card, 0, len(order))
	for _, id := range order {
		cards = append(cards, *byID[id])
	}
	return Snapshot{Cards: cards}, nil
}
