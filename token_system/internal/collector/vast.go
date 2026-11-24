package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"

	"token_system/internal/inventory"
)

const gib = 1024 * 1024 * 1024

// VAST reads cluster capacity, directory quotas and (when no endpoint is
// configured) the protocols VIP. It never creates a view, a quota or a PVC.
type VAST struct {
	api      apiClient
	identity StorageIdentity
}

// StorageIdentity is the platform name of the one storage target. VAST does
// not know the fabric, so the operator supplies it. Endpoint may be empty
// here; Read fills it from the protocols VIP pool.
type StorageIdentity struct {
	StorageClass string
	Protocol     string
	Fabric       string
	NetworkID    string
	Endpoint     string
}

func newVAST(cfg VASTConfig) *VAST {
	return &VAST{
		api: apiClient{
			BaseURL:  cfg.URL,
			Username: cfg.Username,
			Password: cfg.Password,
			Token:    cfg.Token,
			Client:   tlsClient(cfg.Insecure),
		},
		identity: StorageIdentity{
			StorageClass: cfg.StorageClass,
			Protocol:     cfg.Protocol,
			Fabric:       cfg.Fabric,
			NetworkID:    cfg.NetworkID,
			Endpoint:     cfg.Endpoint,
		},
	}
}

// Read performs the GETs for one round and maps them to one storage target.
func (v *VAST) Read(ctx context.Context) (Storage, error) {
	if v == nil {
		return Storage{}, errNotConfigured
	}
	clusters, err := v.list(ctx, "/api/clusters/")
	if err != nil {
		return Storage{}, err
	}
	if len(clusters) != 1 {
		return Storage{}, fmt.Errorf("vast clusters: got %d, want 1", len(clusters))
	}
	quotas, err := v.list(ctx, "/api/quotas/")
	if err != nil {
		return Storage{}, err
	}
	id := v.identity
	if id.Endpoint == "" {
		pools, err := v.list(ctx, "/api/vippools/")
		if err != nil {
			return Storage{}, err
		}
		ip, err := ProtocolVIP(pools)
		if err != nil {
			return Storage{}, err
		}
		id.Endpoint = ip
	}
	return MapStorage(clusters[0], quotas, id)
}

func (v *VAST) list(ctx context.Context, path string) ([]json.RawMessage, error) {
	first := v.api.BaseURL + path
	base, err := url.Parse(first)
	if err != nil {
		return nil, err
	}
	var all []json.RawMessage
	next := first
	for page := 0; page < 20 && next != ""; page++ {
		if page > 0 {
			if err := sameOrigin(base, next); err != nil {
				return nil, err
			}
		}
		body, err := v.api.get(ctx, next)
		if err != nil {
			return nil, err
		}
		items, nxt, err := decodeList(body)
		if err != nil {
			return nil, fmt.Errorf("vast %s: %w", path, err)
		}
		all = append(all, items...)
		next = nxt
	}
	if next != "" {
		return nil, fmt.Errorf("vast %s: list did not finish within 20 pages", path)
	}
	return all, nil
}

// decodeList accepts a JSON array or a VAST page {"results":[...],"next":...}.
// An empty array is a successful read of nothing.
func decodeList(body []byte) ([]json.RawMessage, string, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil, "", fmt.Errorf("empty body")
	}
	if body[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, "", err
		}
		if items == nil {
			items = []json.RawMessage{}
		}
		return items, "", nil
	}
	var page struct {
		Results []json.RawMessage `json:"results"`
		Next    *string           `json:"next"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, "", err
	}
	if page.Results == nil {
		return nil, "", fmt.Errorf("list is not an array or a results page")
	}
	next := ""
	if page.Next != nil {
		next = strings.TrimSpace(*page.Next)
	}
	return page.Results, next, nil
}

// MapStorage builds the one storage target.
//
// capacity_total_gb is the cluster usable capacity (physical_space_wo_overhead,
// or usable_capacity_bytes). capacity_free_gb is what is still physically
// free. Directory hard_limit values are checked and then dropped: they are
// allocations, and the platform already subtracts holds. Summing them into
// the total would sell the allocated amount as the pool.
//
// A quota that lacks hard_limit, or lacks both used_capacity and
// used_effective_capacity, is a missing field: the whole class is omitted.
// An empty quota list is a cluster that has no directory quota yet.
func MapStorage(cluster json.RawMessage, quotas []json.RawMessage, id StorageIdentity) (Storage, error) {
	id.StorageClass = strings.TrimSpace(id.StorageClass)
	id.Protocol = strings.TrimSpace(id.Protocol)
	id.Fabric = strings.TrimSpace(id.Fabric)
	id.NetworkID = strings.TrimSpace(id.NetworkID)
	id.Endpoint = strings.TrimSpace(id.Endpoint)
	if id.StorageClass == "" || id.Protocol == "" || id.Fabric == "" || id.NetworkID == "" || id.Endpoint == "" {
		return Storage{}, fmt.Errorf("storage target is missing storage_class, protocol, fabric, network_id or endpoint")
	}
	fields, err := objectFields(cluster)
	if err != nil {
		return Storage{}, fmt.Errorf("vast cluster: %w", err)
	}
	total, free, err := clusterBytes(fields)
	if err != nil {
		return Storage{}, err
	}
	state, ok, err := jsonString(fields, "state")
	if err != nil {
		return Storage{}, err
	}
	if !ok || strings.TrimSpace(state) == "" {
		return Storage{}, fmt.Errorf("vast cluster is missing state")
	}
	if err := requireQuotas(quotas); err != nil {
		return Storage{}, err
	}
	totalGB, err := bytesToGB(total)
	if err != nil {
		return Storage{}, err
	}
	freeGB, err := bytesToGB(free)
	if err != nil {
		return Storage{}, err
	}
	encrypted, _, err := jsonBool(fields, "enable_encryption")
	if err != nil {
		return Storage{}, err
	}
	return Storage{
		StorageClass:    id.StorageClass,
		Protocol:        id.Protocol,
		Fabric:          id.Fabric,
		NetworkID:       id.NetworkID,
		Endpoint:        id.Endpoint,
		CapacityTotalGB: totalGB,
		CapacityFreeGB:  freeGB,
		Replication:     1,
		Encrypted:       encrypted,
		Reachable:       strings.EqualFold(strings.TrimSpace(state), "ONLINE"),
		Accounting:      inventory.AccountingQuota,
	}, nil
}

func clusterBytes(fields map[string]json.RawMessage) (total, free int64, err error) {
	total, okT, err := jsonInt(fields, "physical_space_wo_overhead")
	if err != nil {
		return 0, 0, err
	}
	used, okU, err := jsonInt(fields, "physical_space_in_use_wo_overhead")
	if err != nil {
		return 0, 0, err
	}
	if okT || okU {
		if !okT || !okU {
			return 0, 0, fmt.Errorf("vast cluster is missing physical_space_wo_overhead or physical_space_in_use_wo_overhead")
		}
		if used < 0 || total < 0 || used > total {
			return 0, 0, fmt.Errorf("vast cluster physical capacity is inconsistent")
		}
		return total, total - used, nil
	}
	total, okT, err = jsonInt(fields, "usable_capacity_bytes")
	if err != nil {
		return 0, 0, err
	}
	free, okF, err := jsonInt(fields, "free_usable_capacity")
	if err != nil {
		return 0, 0, err
	}
	if !okT || !okF || total < 0 || free < 0 || free > total {
		return 0, 0, fmt.Errorf("vast cluster is missing usable capacity")
	}
	return total, free, nil
}

func requireQuotas(quotas []json.RawMessage) error {
	if quotas == nil {
		return fmt.Errorf("vast quotas were not read")
	}
	for i, raw := range quotas {
		fields, err := objectFields(raw)
		if err != nil {
			return fmt.Errorf("vast quota %d: %w", i, err)
		}
		hard, ok, err := jsonInt(fields, "hard_limit")
		if err != nil {
			return err
		}
		if !ok || hard < 0 {
			return fmt.Errorf("vast quota %d is missing hard_limit", i)
		}
		used, okUsed, err := jsonInt(fields, "used_capacity")
		if err != nil {
			return err
		}
		eff, okEff, err := jsonInt(fields, "used_effective_capacity")
		if err != nil {
			return err
		}
		if !okUsed && !okEff {
			return fmt.Errorf("vast quota %d is missing used capacity", i)
		}
		if (okUsed && used < 0) || (okEff && eff < 0) {
			return fmt.Errorf("vast quota %d used capacity is negative", i)
		}
	}
	return nil
}

// ProtocolVIP returns the first address of a PROTOCOLS VIP pool. Any other
// pool is used only when none is marked PROTOCOLS.
func ProtocolVIP(pools []json.RawMessage) (string, error) {
	var anyIP, protoIP string
	for i, raw := range pools {
		fields, err := objectFields(raw)
		if err != nil {
			return "", fmt.Errorf("vast vip pool %d: %w", i, err)
		}
		role, _, err := jsonString(fields, "role")
		if err != nil {
			return "", err
		}
		ip, err := firstVIP(fields["ip_ranges"])
		if err != nil {
			return "", fmt.Errorf("vast vip pool %d: %w", i, err)
		}
		if ip == "" {
			continue
		}
		if anyIP == "" {
			anyIP = ip
		}
		if strings.EqualFold(strings.TrimSpace(role), "PROTOCOLS") && protoIP == "" {
			protoIP = ip
		}
	}
	if protoIP != "" {
		return protoIP, nil
	}
	if anyIP != "" {
		return anyIP, nil
	}
	return "", fmt.Errorf("vast vip pool has no address")
}

func firstVIP(raw json.RawMessage) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return "", nil
	}
	var pairs [][]string
	if err := json.Unmarshal(raw, &pairs); err == nil {
		for _, pair := range pairs {
			if len(pair) > 0 && strings.TrimSpace(pair[0]) != "" {
				return strings.TrimSpace(pair[0]), nil
			}
		}
		return "", nil
	}
	var objs []struct {
		Start string `json:"start_ip"`
	}
	if err := json.Unmarshal(raw, &objs); err != nil {
		return "", fmt.Errorf("ip_ranges is not a range list")
	}
	for _, o := range objs {
		if ip := strings.TrimSpace(o.Start); ip != "" {
			return ip, nil
		}
	}
	return "", nil
}

func objectFields(raw json.RawMessage) (map[string]json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("empty object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var fields map[string]json.RawMessage
	if err := dec.Decode(&fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, fmt.Errorf("empty object")
	}
	return fields, nil
}

func jsonInt(fields map[string]json.RawMessage, key string) (int64, bool, error) {
	raw, ok := fields[key]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return 0, false, nil
	}
	n, err := decodeNumber(raw)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", key, err)
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > math.MaxInt64 {
		return 0, false, fmt.Errorf("%s is not a capacity", key)
	}
	if i, err := n.Int64(); err == nil {
		return i, true, nil
	}
	return int64(f), true, nil
}

func jsonString(fields map[string]json.RawMessage, key string) (string, bool, error) {
	raw, ok := fields[key]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return "", false, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false, fmt.Errorf("%s: %w", key, err)
	}
	return s, true, nil
}

func jsonBool(fields map[string]json.RawMessage, key string) (bool, bool, error) {
	raw, ok := fields[key]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return false, false, nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, false, fmt.Errorf("%s: %w", key, err)
	}
	return b, true, nil
}

func decodeNumber(raw json.RawMessage) (json.Number, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var n json.Number
	if err := dec.Decode(&n); err != nil {
		return "", err
	}
	return n, nil
}

func bytesToGB(n int64) (int, error) {
	if n < 0 {
		return 0, fmt.Errorf("negative capacity")
	}
	gb := n / gib
	if gb > int64(math.MaxInt) {
		return 0, fmt.Errorf("capacity does not fit")
	}
	return int(gb), nil
}
