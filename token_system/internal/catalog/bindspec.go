package catalog

import (
	"encoding/json"
	"fmt"
	"strings"

	"token_system/internal/inventory"
)

// PoolTarget is an active compute pool a GPU SKU can be sold against.
type PoolTarget struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	GPUType   string `json:"gpu_type"`
	Capacity  int    `json:"capacity"`
	Available int    `json:"available"`
}

// BindOnSaleSpec requires an on-sale SKU to point at a real platform resource.
// Token and GPU bind an enabled route model. GPU also binds an active compute pool.
// Storage and network have no pool table; they must carry the capacity or bandwidth
// the provisioner writes onto the instance, plus an explicit sellable stock.
// Unknown spec keys are kept. Off-sale writes do not call this.
func BindOnSaleSpec(resourceType string, raw json.RawMessage, models []string, pools []PoolTarget) (json.RawMessage, error) {
	return bindOnSaleSpec(resourceType, raw, models, pools, nil)
}

// BindOnSaleSpecReport is BindOnSaleSpec for INVENTORY_SOURCE=report. Storage and
// network SKUs no longer carry a stock counter; instead the spec must match at
// least one collector target (any freshness: a stale target is still a target).
// The targets come from the caller so this stays a pure function.
func BindOnSaleSpecReport(resourceType string, raw json.RawMessage, models []string, pools []PoolTarget, targets BindTargets) (json.RawMessage, error) {
	return bindOnSaleSpec(resourceType, raw, models, pools, &targets)
}

func bindOnSaleSpec(resourceType string, raw json.RawMessage, models []string, pools []PoolTarget, report *BindTargets) (json.RawMessage, error) {
	obj := specObject(raw)
	spec := ParseSpec(raw)
	switch resourceType {
	case TypeToken:
		asked := firstModel(spec)
		if asked == "" {
			return nil, fmt.Errorf("%w: Token SKU 必须关联一个已启用路由上的模型", ErrInvalid)
		}
		model := canonical(models, asked)
		if model == "" {
			return nil, fmt.Errorf("%w: 模型 %s 没有已启用的路由，请先到路由页启用后再上架", ErrInvalid, asked)
		}
		obj["public_model"] = model
		obj["model"] = model
		obj["models"] = []string{model}
	case TypeCompute:
		if spec.PoolID <= 0 {
			return nil, fmt.Errorf("%w: GPU SKU 必须关联一个启用中的算力资源池", ErrInvalid)
		}
		pool, ok := findPool(pools, spec.PoolID)
		if !ok {
			return nil, fmt.Errorf("%w: 算力资源池不存在或未启用", ErrInvalid)
		}
		if pool.Capacity <= 0 {
			return nil, fmt.Errorf("%w: 算力资源池容量为 0，不能作为商品关联", ErrInvalid)
		}
		if spec.GPUCount <= 0 || spec.GPUCount > pool.Capacity {
			return nil, fmt.Errorf("%w: GPU 数量必须是 1 到资源池容量 %d 之间的整数", ErrInvalid, pool.Capacity)
		}
		asked := firstModel(spec)
		if asked == "" {
			return nil, fmt.Errorf("%w: GPU SKU 必须关联已启用的模型，开通实例时使用这个模型", ErrInvalid)
		}
		model := canonical(models, asked)
		if model == "" {
			return nil, fmt.Errorf("%w: 模型 %s 没有已启用的路由，请先到路由页启用后再上架", ErrInvalid, asked)
		}
		obj["pool_id"] = pool.ID
		obj["gpu_type"] = pool.GPUType
		obj["gpu_count"] = spec.GPUCount
		obj["model"] = model
		obj["public_model"] = model
	case TypeStorage:
		if spec.CapacityGB <= 0 {
			return nil, fmt.Errorf("%w: 存储 SKU 必须填写大于 0 的容量（GB）", ErrInvalid)
		}
		obj["capacity_gb"] = spec.CapacityGB
		if report != nil {
			if !anyStorageTarget(report.Storage, spec) {
				return nil, fmt.Errorf("%w: 没有匹配的存储目标：集群里还没有上报符合这个商品（集群、存储类型、网络）的存储，请先接入采集器或手工上报后再上架", ErrInvalid)
			}
			break
		}
		if spec.Stock == nil || *spec.Stock < 0 {
			return nil, fmt.Errorf("%w: 存储 SKU 必须填写大于等于 0 的可售库存", ErrInvalid)
		}
		obj["stock"] = *spec.Stock
	case TypeNetwork:
		if spec.BandwidthMbps <= 0 {
			return nil, fmt.Errorf("%w: 网络 SKU 必须填写大于 0 的带宽（Mbps）", ErrInvalid)
		}
		obj["bandwidth_mbps"] = spec.BandwidthMbps
		if report != nil {
			if !anyNetworkTarget(report.Network, spec) {
				return nil, fmt.Errorf("%w: 没有匹配的网络目标：集群里还没有上报符合这个商品（集群、网络类型、网络标识）的网络，请先接入采集器或手工上报后再上架", ErrInvalid)
			}
			break
		}
		if spec.Stock == nil || *spec.Stock < 0 {
			return nil, fmt.Errorf("%w: 网络 SKU 必须填写大于等于 0 的可售库存", ErrInvalid)
		}
		obj["stock"] = *spec.Stock
	default:
		return nil, fmt.Errorf("%w: resource_type must be token/compute/storage/network", ErrInvalid)
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func anyStorageTarget(list []inventory.StorageTarget, spec Spec) bool {
	for _, t := range list {
		if inventory.MatchStorage(t, spec.ClusterRef, spec.StorageClass, spec.Fabric, spec.NetworkID) {
			return true
		}
	}
	return false
}

func anyNetworkTarget(list []inventory.NetworkTarget, spec Spec) bool {
	for _, t := range list {
		if inventory.MatchNetwork(t, spec.ClusterRef, spec.Fabric, spec.NetworkID) {
			return true
		}
	}
	return false
}

func firstModel(spec Spec) string {
	if v := strings.TrimSpace(spec.PublicModel); v != "" {
		return v
	}
	if v := strings.TrimSpace(spec.Model); v != "" {
		return v
	}
	for _, m := range spec.Models {
		if v := strings.TrimSpace(m); v != "" {
			return v
		}
	}
	return ""
}

func findPool(pools []PoolTarget, id int64) (PoolTarget, bool) {
	for _, p := range pools {
		if p.ID == id {
			return p, true
		}
	}
	return PoolTarget{}, false
}

func canonical(list []string, want string) string {
	want = strings.TrimSpace(want)
	if want == "" {
		return ""
	}
	for _, v := range list {
		if strings.EqualFold(strings.TrimSpace(v), want) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func specObject(raw json.RawMessage) map[string]any {
	obj := map[string]any{}
	if len(raw) == 0 || string(raw) == "null" {
		return obj
	}
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return map[string]any{}
	}
	return obj
}
