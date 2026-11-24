package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Round is one collect pass. A class count of 0 means that key is absent.
// A configured source that failed sets the matching error and is omitted;
// it is not sent as [].
type Round struct {
	GPUs       int
	Storage    int
	Network    int
	GPUErr     error
	StorageErr error
	NetworkErr error
}

// Post is false when every class was omitted. The body is then only
// cluster_ref and must not be sent.
func (r Round) Post() bool {
	return r.GPUs > 0 || r.Storage > 0 || r.Network > 0
}

// MarshalReport builds one inventory POST body.
//
// A nil slice omits that key (absent, not null and not []). A non-nil empty
// slice is refused: pushing [] would mark every existing row of that class
// gone. observed_at is never present: the platform stamps its own clock.
func MarshalReport(cluster string, gpus []GPU, storage []Storage, network []Network) ([]byte, error) {
	cluster = strings.TrimSpace(cluster)
	if cluster == "" {
		return nil, fmt.Errorf("cluster_ref is required")
	}
	ref, err := json.Marshal(cluster)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(`{"cluster_ref":`)
	buf.Write(ref)
	if err := writeClass(&buf, "gpus", gpus); err != nil {
		return nil, err
	}
	if err := writeClass(&buf, "storage", storage); err != nil {
		return nil, err
	}
	if err := writeClass(&buf, "network", network); err != nil {
		return nil, err
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func writeClass[T any](buf *bytes.Buffer, key string, rows []T) error {
	if rows == nil {
		return nil
	}
	if len(rows) == 0 {
		return fmt.Errorf("%s would be an empty array", key)
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	if string(raw) == "null" || string(raw) == "[]" {
		return fmt.Errorf("%s would be empty", key)
	}
	buf.WriteString(`,"`)
	buf.WriteString(key)
	buf.WriteString(`":`)
	buf.Write(raw)
	return nil
}

// Collect reads every configured source once. A source that is not configured
// is skipped. A source that fails, or that cannot be mapped, is omitted and
// recorded on Round; other classes are still posted. The caller must not
// send the body when Round.Post is false. An empty DCGM vector is not a
// successful "zero cards" report: that is also how a down exporter looks,
// and pushing [] would mark every card unhealthy. The same rule applies to
// an empty VAST or UFM result.
func Collect(ctx context.Context, cluster string, overrides map[string]string, src Sources) ([]byte, Round, error) {
	var round Round
	if src == nil {
		return nil, round, fmt.Errorf("collector sources are not configured")
	}
	gpus, err := readGPUs(ctx, overrides, src)
	if err != nil {
		round.GPUErr = err
	} else if len(gpus) == 0 {
		round.GPUErr = fmt.Errorf("dcgm reported no gpus")
	} else {
		round.GPUs = len(gpus)
	}
	storage, err := takeStorage(ctx, src)
	if err != nil {
		round.StorageErr = err
	} else {
		round.Storage = len(storage)
	}
	network, err := takeNetwork(ctx, src)
	if err != nil {
		round.NetworkErr = err
	} else {
		round.Network = len(network)
	}
	if round.GPUs == 0 {
		gpus = nil
	}
	if round.Storage == 0 {
		storage = nil
	}
	if round.Network == 0 {
		network = nil
	}
	body, err := MarshalReport(cluster, gpus, storage, network)
	if err != nil {
		return nil, round, err
	}
	if !round.Post() {
		return body, round, errors.Join(round.GPUErr, round.StorageErr, round.NetworkErr)
	}
	return body, round, nil
}

func takeStorage(ctx context.Context, src Sources) ([]Storage, error) {
	rows, err := src.Storage(ctx)
	if errors.Is(err, errNotConfigured) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("vast reported no storage target")
	}
	return rows, nil
}

func takeNetwork(ctx context.Context, src Sources) ([]Network, error) {
	rows, err := src.Network(ctx)
	if errors.Is(err, errNotConfigured) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("ufm reported no network target")
	}
	return rows, nil
}

func readGPUs(ctx context.Context, overrides map[string]string, src Sources) ([]GPU, error) {
	if src == nil {
		return nil, fmt.Errorf("collector sources are not configured")
	}
	snap, err := src.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := src.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	pods, err := src.Pods(ctx)
	if err != nil {
		return nil, err
	}
	return MapGPUs(snap.Cards, nodes, pods, overrides)
}

// Pusher posts one freshly built body. It does not retry and does not keep the body.
type Pusher struct {
	URL    string
	Token  string
	Client *http.Client
}

// Push sends body once.
func (p *Pusher) Push(ctx context.Context, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if t := strings.TrimSpace(p.Token); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("inventory endpoint answered %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
