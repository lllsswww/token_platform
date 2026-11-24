package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// PlanAdditionalPurchase checks an order that must stay on an existing
// instance's cluster. It does not write the order or the anchor row, and it
// does not create anything in a cluster. The caller stores the returned row
// on purchase_anchor after the order number is known.
//
// When placement is on (report-mode stock or node-level GPUs) the original
// cluster is the only candidate. If it cannot sell the order, the error is
// ErrAnchorShort ("原集群资源不足") and names no cluster. Another cluster
// that could sell the same order is not chosen.
func (s *Service) PlanAdditionalPurchase(ctx context.Context, in BindToRequest, plan []PlanItem, byCode map[string]SKU) (PurchaseAnchor, error) {
	if s == nil || s.Store == nil {
		return PurchaseAnchor{}, fmt.Errorf("%w: 要追加的实例不存在", ErrNotFound)
	}
	inst, err := s.Store.GetInstance(ctx, in.AnchorInstanceID)
	if err != nil {
		if isNoRows(err) {
			return PurchaseAnchor{}, fmt.Errorf("%w: 要追加的实例不存在", ErrNotFound)
		}
		return PurchaseAnchor{}, err
	}
	var facts *placementFacts
	pools := []poolFact{}
	if s.placementActive() {
		f, err := s.placementFacts(ctx)
		if err != nil {
			return PurchaseAnchor{}, err
		}
		facts = &f
		pools = f.Pools
	} else if s.Store.DB != nil {
		pools, err = s.loadPoolFacts(ctx)
		if err != nil {
			return PurchaseAnchor{}, err
		}
	}
	return decideBind(inst, in, placementItems(plan, byCode), pools, facts)
}

// decideBind is PlanAdditionalPurchase without the database. facts is nil when
// orders are not placed by cluster; the anchor is still recorded and no other
// cluster is consulted.
func decideBind(inst Instance, in BindToRequest, items []placementItem, pools []poolFact, facts *placementFacts) (PurchaseAnchor, error) {
	if inst.Status != InstRunning {
		return PurchaseAnchor{}, fmt.Errorf("%w: 要追加的实例不在运行中", ErrInvalid)
	}
	in.AnchorCluster = inst.ClusterRef
	in.AnchorTenantID = inst.TenantID
	anchor, err := PlanBindTo(in)
	if err != nil {
		return PurchaseAnchor{}, err
	}
	pinned, err := specCluster(items, pools)
	if err != nil {
		return PurchaseAnchor{}, err
	}
	if pinned != "" && !sameCluster(pinned, anchor.ClusterRef) {
		return PurchaseAnchor{}, fmt.Errorf("%w: 追加购买只能落在原实例所在的集群", ErrInvalid)
	}
	if facts == nil {
		return anchor, nil
	}
	if err := placementOnAnchor(items, *facts, anchor.ClusterRef); err != nil {
		return PurchaseAnchor{}, err
	}
	return anchor, nil
}

// placementOnAnchor refuses the order when the anchor cluster cannot sell it.
// chooseCluster's own error names clusters; that text is dropped.
func placementOnAnchor(items []placementItem, f placementFacts, cluster string) error {
	_, err := chooseCluster(items, f, cluster)
	if errors.Is(err, ErrNoJointCluster) {
		return ErrAnchorShort
	}
	return err
}

// specCluster is the cluster an order's SKUs already name, using the same
// rule as planCluster. Pools supply a GPU pool's cluster when the spec only
// has a pool id.
func specCluster(items []placementItem, pools []poolFact) (string, error) {
	anchor := ""
	remember := func(ref string) error {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return nil
		}
		if anchor == "" {
			anchor = ref
			return nil
		}
		if !sameCluster(anchor, ref) {
			return fmt.Errorf("%w: cluster_ref conflict", ErrInvalid)
		}
		return nil
	}
	for _, it := range items {
		if it.Type != TypeCompute {
			continue
		}
		ref := strings.TrimSpace(it.Spec.ClusterRef)
		if ref == "" && it.Spec.PoolID > 0 {
			for _, p := range pools {
				if p.ID == it.Spec.PoolID {
					ref = p.Cluster
					break
				}
			}
		}
		if err := remember(ref); err != nil {
			return "", err
		}
	}
	for _, it := range items {
		if it.Type == TypeCompute {
			continue
		}
		if err := remember(it.Spec.ClusterRef); err != nil {
			return "", err
		}
	}
	return anchor, nil
}

// pinAnchorCluster is the cluster a paid order is provisioned in. An order
// with no purchase anchor keeps the cluster its SKUs already named. An
// anchored order stays on that cluster; a SKU pinned somewhere else is refused
// without naming either cluster.
func pinAnchorCluster(planned, anchored string, found bool) (string, error) {
	if !found {
		return planned, nil
	}
	if planned != "" && !sameCluster(planned, anchored) {
		return "", fmt.Errorf("%w: 追加购买只能落在原实例所在的集群", ErrInvalid)
	}
	return strings.TrimSpace(anchored), nil
}
