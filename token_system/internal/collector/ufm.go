package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"token_system/internal/inventory"
)

// Signaling rate per lane, in Mbps. FDR is 14.0625 Gbps, rounded to the
// nearest Mbps. The inventory field is this link capacity, not the live
// counter rate.
var laneMbps = map[string]int{
	"SDR":   2500,
	"DDR":   5000,
	"QDR":   10000,
	"FDR10": 10312,
	"FDR":   14063,
	"EDR":   25000,
	"HDR":   50000,
	"NDR":   100000,
	"XDR":   200000,
}

// UFM reads one history telemetry sample. It does not create or edit a PKey.
type UFM struct {
	api       apiClient
	fabric    string
	networkID string
}

func newUFM(cfg UFMConfig) *UFM {
	return &UFM{
		api: apiClient{
			BaseURL:  cfg.URL,
			Username: cfg.Username,
			Password: cfg.Password,
			Token:    cfg.Token,
			Client:   tlsClient(cfg.Insecure),
		},
		fabric:    cfg.Fabric,
		networkID: cfg.NetworkID,
	}
}

// Read GETs the documented history session and folds every host port into
// one network target.
func (u *UFM) Read(ctx context.Context) (Network, error) {
	if u == nil {
		return Network{}, errNotConfigured
	}
	// Brackets stay literal: the UFM guide writes attributes=[...].
	rawURL := u.api.BaseURL + "/ufmRest/telemetry?type=history&membersType=Port" +
		"&attributes=[Infiniband_MBInRate,Infiniband_MBOutRate]" +
		"&function=RAW&result_format=Port&start_time=-5min&end_time=-0min"
	body, err := u.api.get(ctx, rawURL)
	if err != nil {
		return Network{}, err
	}
	return MapNetwork(body, u.fabric, u.networkID)
}

type ufmMember struct {
	GUID          string   `json:"guid"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Path          string   `json:"path"`
	PhysicalState string   `json:"physical_state"`
	LogicalState  string   `json:"logical_state"`
	ActiveSpeed   string   `json:"active_speed"`
	ActiveWidth   string   `json:"active_width"`
	EnabledSpeed  []string `json:"enabled_speed"`
	EnabledWidth  []string `json:"enabled_width"`
	Number        int      `json:"number"`
	Peer          string   `json:"peer"`
}

// MapNetwork folds one telemetry document into a single network target.
//
// Host ports (description or path contains computer, host or hca) are the
// allocatable NICs. The switch end of the same cable is not added again.
// When the sample names no host, each cable is counted once.
//
// bandwidth_mbps is active_speed × active_width. Infiniband_MBInRate must be
// present on every counted port; its value is not the sellable bandwidth.
// A down port still contributes its enabled speed and makes the target
// unhealthy, so the platform stops selling the fabric without zeroing the
// recorded capacity. A missing speed or a missing rate omits the class.
func MapNetwork(body []byte, fabric, networkID string) (Network, error) {
	fabric = strings.TrimSpace(fabric)
	networkID = strings.TrimSpace(networkID)
	if fabric == "" || networkID == "" {
		return Network{}, fmt.Errorf("network target is missing fabric or network_id")
	}
	ports, members, err := latestTelemetry(body)
	if err != nil {
		return Network{}, err
	}
	counted := countPorts(members)
	if len(counted) == 0 {
		return Network{}, fmt.Errorf("ufm telemetry has no ports")
	}
	total := 0
	healthy := true
	for _, m := range counted {
		stats, ok := statsFor(m, ports)
		if !ok {
			return Network{}, fmt.Errorf("ufm port %s has no counters", portLabel(m))
		}
		raw, ok := stats["Infiniband_MBInRate"]
		if !ok {
			return Network{}, fmt.Errorf("ufm port %s is missing Infiniband_MBInRate", portLabel(m))
		}
		if err := finiteNumber(raw); err != nil {
			return Network{}, fmt.Errorf("ufm port %s Infiniband_MBInRate: %w", portLabel(m), err)
		}
		up := linkUp(m)
		mbps, err := portMbps(m, up)
		if err != nil {
			return Network{}, fmt.Errorf("ufm port %s: %w", portLabel(m), err)
		}
		if total > math.MaxInt-mbps {
			return Network{}, fmt.Errorf("ufm bandwidth does not fit")
		}
		total += mbps
		if !up {
			healthy = false
		}
	}
	if total <= 0 {
		return Network{}, fmt.Errorf("ufm telemetry has no link capacity")
	}
	return Network{
		Fabric:        fabric,
		NetworkID:     networkID,
		BandwidthMbps: total,
		Healthy:       healthy,
		Accounting:    inventory.AccountingQuota,
	}, nil
}

func latestTelemetry(body []byte) (map[string]map[string]json.RawMessage, []ufmMember, error) {
	var doc struct {
		Data    map[string]json.RawMessage `json:"data"`
		Members []ufmMember                `json:"members"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, nil, fmt.Errorf("ufm telemetry: %w", err)
	}
	if len(doc.Data) == 0 {
		return nil, nil, fmt.Errorf("ufm telemetry has no sample")
	}
	if doc.Members == nil {
		return nil, nil, fmt.Errorf("ufm telemetry is missing members")
	}
	keys := make([]string, 0, len(doc.Data))
	for k := range doc.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sample struct {
		Port map[string]struct {
			Statistics map[string]json.RawMessage `json:"statistics"`
		} `json:"Port"`
		Lower map[string]struct {
			Statistics map[string]json.RawMessage `json:"statistics"`
		} `json:"port"`
	}
	if err := json.Unmarshal(doc.Data[keys[len(keys)-1]], &sample); err != nil {
		return nil, nil, fmt.Errorf("ufm telemetry sample: %w", err)
	}
	src := sample.Port
	if len(src) == 0 {
		src = sample.Lower
	}
	if len(src) == 0 {
		return nil, nil, fmt.Errorf("ufm telemetry sample has no ports")
	}
	out := make(map[string]map[string]json.RawMessage, len(src))
	for k, v := range src {
		out[k] = v.Statistics
	}
	return out, doc.Members, nil
}

func countPorts(members []ufmMember) []ufmMember {
	var hosts []ufmMember
	for _, m := range members {
		if isHostPort(m) {
			hosts = append(hosts, m)
		}
	}
	if len(hosts) > 0 {
		return hosts
	}
	seen := map[string]bool{}
	var out []ufmMember
	for _, m := range members {
		a := portLabel(m)
		b := strings.TrimSpace(m.Peer)
		key := a
		if b != "" {
			key = a + "|" + b
			if a > b {
				key = b + "|" + a
			}
		}
		if a == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, m)
	}
	return out
}

func isHostPort(m ufmMember) bool {
	text := strings.ToLower(m.Description + " " + m.Path)
	if strings.Contains(text, "computer") || strings.Contains(text, "hca") {
		return true
	}
	// A role word, not the middle of a hostname such as ufm-host87.
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "host") || strings.Contains(text, "host ") || strings.Contains(text, "host:")
}

func portLabel(m ufmMember) string {
	if name := strings.TrimSpace(m.Name); name != "" {
		return name
	}
	if m.GUID != "" && m.Number > 0 {
		return fmt.Sprintf("%s_%d", m.GUID, m.Number)
	}
	return strings.TrimSpace(m.GUID)
}

func statsFor(m ufmMember, ports map[string]map[string]json.RawMessage) (map[string]json.RawMessage, bool) {
	keys := []string{strings.TrimSpace(m.Name), strings.TrimSpace(m.GUID)}
	if m.GUID != "" && m.Number > 0 {
		keys = append(keys, fmt.Sprintf("%s_%d", m.GUID, m.Number))
	}
	for _, k := range keys {
		if k == "" {
			continue
		}
		if s, ok := ports[k]; ok {
			return s, true
		}
	}
	return nil, false
}

func linkUp(m ufmMember) bool {
	return strings.EqualFold(strings.TrimSpace(m.PhysicalState), "Link Up") &&
		strings.EqualFold(strings.TrimSpace(m.LogicalState), "Active")
}

func portMbps(m ufmMember, up bool) (int, error) {
	speed, width := m.ActiveSpeed, m.ActiveWidth
	if !up {
		if strings.TrimSpace(speed) == "" {
			speed = fastestSpeed(m.EnabledSpeed)
		}
		if strings.TrimSpace(width) == "" {
			width = widest(m.EnabledWidth)
		}
	}
	return linkMbps(speed, width)
}

func linkMbps(speed, width string) (int, error) {
	lanes, ok := laneMbps[strings.ToUpper(strings.TrimSpace(speed))]
	if !ok {
		return 0, fmt.Errorf("unknown ib speed %q", strings.TrimSpace(speed))
	}
	w, err := parseWidth(width)
	if err != nil {
		return 0, err
	}
	if lanes > math.MaxInt/w {
		return 0, fmt.Errorf("link rate does not fit")
	}
	return lanes * w, nil
}

func parseWidth(raw string) (int, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, "x")
	if s == "" {
		return 0, fmt.Errorf("missing ib width")
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("unknown ib width %q", raw)
		}
		n = n*10 + int(r-'0')
	}
	if n <= 0 {
		return 0, fmt.Errorf("unknown ib width %q", raw)
	}
	return n, nil
}

func fastestSpeed(speeds []string) string {
	best := ""
	rate := -1
	for _, s := range speeds {
		n, ok := laneMbps[strings.ToUpper(strings.TrimSpace(s))]
		if ok && n > rate {
			rate = n
			best = s
		}
	}
	return best
}

func widest(widths []string) string {
	best := ""
	w := 0
	for _, raw := range widths {
		n, err := parseWidth(raw)
		if err == nil && n > w {
			w = n
			best = raw
		}
	}
	return best
}

func finiteNumber(raw json.RawMessage) error {
	if string(bytes.TrimSpace(raw)) == "null" {
		return fmt.Errorf("missing")
	}
	n, err := decodeNumber(raw)
	if err != nil {
		return err
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf("not a finite number")
	}
	return nil
}
