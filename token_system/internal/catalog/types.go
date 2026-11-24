package catalog

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

const (
	TypeToken   = "token"
	TypeCompute = "compute"
	TypeStorage = "storage"
	TypeNetwork = "network"

	StatusOnSale  = "on_sale"
	StatusOffSale = "off_sale"

	AudienceAll        = "all"
	AudienceEnterprise = "enterprise"
	AudiencePersonal   = "personal"

	BillMetered      = "metered"
	BillSubscription = "subscription"

	RelMustBind = "must_bind"
	RelContains = "contains"

	InstCreating   = "CREATING"
	InstRunning    = "RUNNING"
	InstReleased   = "RELEASED"
	InstFailed     = "FAILED"
	InstCompensate = "COMPENSATE"

	JobPending      = "PENDING"
	JobProvisioning = "PROVISIONING"
	JobActive       = "ACTIVE"
	JobFailed       = "FAILED"
	JobRolledBack   = "ROLLED_BACK"
	JobPartial      = "PARTIAL"

	// Saga step kinds (batch 6A). A provision step is one resource of the plan.
	StepKindCheck     = "check"
	StepKindCluster   = "cluster"
	StepKindProvision = "provision"
	StepKindBind      = "bind"
	StepKindSettle    = "settle"

	StepRunning   = "running"
	StepSucceeded = "succeeded"
	StepFailed    = "failed"

	// Compensation is a column of the step, not a second row.
	StepCompensateOK     = "succeeded"
	StepCompensateFailed = "failed"

	BundleStandard = "standard"
	BundleCustom   = "custom"

	ScenarioGeneral  = "general"
	ScenarioActive   = "active"
	ScenarioDisabled = "disabled"
)

type SKU struct {
	ID            int64
	SKUCode       string
	Name          string
	ResourceType  string
	DeliveryMode  string
	SpecJSON      json.RawMessage
	BillingMode   string
	BillUnit      string
	Status        string
	Audience      string
	DeliveryReady bool
	EffectiveFrom time.Time
	HasFrom       bool
	EffectiveTo   time.Time
	HasTo         bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Price         *DisplayPrice
	PriceStatus   string
	BindHints     []BindHint
	Inventory     *InventoryView
	Refs          *SKURefs
	Deletable     bool
}

type SKURefs struct {
	Bundles   int `json:"bundles"`
	Mappings  int `json:"mappings"`
	Instances int `json:"instances"`
	Live      int `json:"live"`
	Orders    int `json:"orders"`
}

type DisplayPrice struct {
	Currency     string `json:"currency"`
	UnitPrice    string `json:"unit_price,omitempty"`
	InputPrice   string `json:"input_price,omitempty"`
	OutputPrice  string `json:"output_price,omitempty"`
	Version      int    `json:"version,omitempty"`
	BillingMode  string `json:"billing_mode,omitempty"`
	PriceHint    string `json:"price_hint,omitempty"`
	HasPublished bool   `json:"has_published"`
}

type BindHint struct {
	Relation    string `json:"relation"`
	TargetCode  string `json:"target_sku_code"`
	TargetName  string `json:"target_name"`
	TargetType  string `json:"target_type"`
	BindingRule string `json:"binding_rule,omitempty"`
	Hint        string `json:"hint"`
}

type InventoryView struct {
	Kind      string `json:"kind"`
	Capacity  int    `json:"capacity"`
	Used      int    `json:"used"`
	Available int    `json:"available"`
	Unlimited bool   `json:"unlimited,omitempty"`
	// Source is "report" when the numbers come from collector reports
	// (INVENTORY_SOURCE=report); empty for the legacy counters.
	Source string `json:"source,omitempty"`
	// State is empty when Available is live. unreported / stale / unavailable
	// mean the stock is unknown, which is not the same as sold out.
	State   string                `json:"state,omitempty"`
	Targets []InventoryTargetView `json:"targets,omitempty"`
}

type SKUDTO struct {
	ID            int64           `json:"id"`
	SKUCode       string          `json:"sku_code"`
	Name          string          `json:"name"`
	ResourceType  string          `json:"resource_type"`
	DeliveryMode  string          `json:"delivery_mode"`
	Spec          json.RawMessage `json:"spec,omitempty"`
	BillingMode   string          `json:"billing_mode"`
	BillUnit      string          `json:"bill_unit"`
	BillUnitLabel string          `json:"bill_unit_label,omitempty"`
	Status        string          `json:"status"`
	Audience      string          `json:"audience"`
	DeliveryReady bool            `json:"delivery_ready"`
	EffectiveFrom string          `json:"effective_from,omitempty"`
	EffectiveTo   string          `json:"effective_to,omitempty"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
	Price         *DisplayPrice   `json:"price,omitempty"`
	PriceStatus   string          `json:"price_status,omitempty"`
	BindHints     []BindHint      `json:"bind_hints,omitempty"`
	Inventory     *InventoryView  `json:"inventory,omitempty"`
	Refs          *SKURefs        `json:"refs,omitempty"`
	Deletable     bool            `json:"deletable"`
}

func NormalizeAudience(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AudienceEnterprise:
		return AudienceEnterprise
	case AudiencePersonal:
		return AudiencePersonal
	default:
		return AudienceAll
	}
}

func VisibleToTenant(status, audience, kind string) bool {
	if status != StatusOnSale {
		return false
	}
	audience = NormalizeAudience(audience)
	if audience == AudienceAll {
		return true
	}
	if kind == "" {
		kind = AudienceEnterprise
	}
	return audience == kind
}

func (s SKU) ToDTO() SKUDTO {
	dto := SKUDTO{
		ID:            s.ID,
		SKUCode:       s.SKUCode,
		Name:          s.Name,
		ResourceType:  s.ResourceType,
		DeliveryMode:  s.DeliveryMode,
		Spec:          s.SpecJSON,
		BillingMode:   s.BillingMode,
		BillUnit:      s.BillUnit,
		BillUnitLabel: BillUnitLabel(s.BillUnit),
		Status:        s.Status,
		Audience:      NormalizeAudience(s.Audience),
		DeliveryReady: s.DeliveryReady,
		CreatedAt:     s.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:     s.UpdatedAt.Format(time.RFC3339Nano),
		Price:         s.Price,
		PriceStatus:   s.PriceStatus,
		BindHints:     s.BindHints,
		Inventory:     s.Inventory,
		Refs:          s.Refs,
		Deletable:     s.Deletable,
	}
	if s.HasFrom {
		dto.EffectiveFrom = s.EffectiveFrom.Format(time.RFC3339Nano)
	}
	if s.HasTo {
		dto.EffectiveTo = s.EffectiveTo.Format(time.RFC3339Nano)
	}
	return dto
}

type Spec struct {
	GPUType       string   `json:"gpu_type,omitempty"`
	GPUCount      int      `json:"gpu_count,omitempty"`
	PoolID        int64    `json:"pool_id,omitempty"`
	Model         string   `json:"model,omitempty"`
	Models        []string `json:"models,omitempty"`
	PublicModel   string   `json:"public_model,omitempty"`
	CapacityGB    int      `json:"capacity_gb,omitempty"`
	BandwidthMbps int      `json:"bandwidth_mbps,omitempty"`
	Stock         *int     `json:"stock,omitempty"`
	ClusterRef    string   `json:"cluster_ref,omitempty"`
	StorageClass  string   `json:"storage_class,omitempty"`
	Fabric        string   `json:"fabric,omitempty"`
	NetworkID     string   `json:"network_id,omitempty"`
	// EnforceModels publishes spec models as a gateway allow-list.
	// Left unset, a token SKU does not narrow tenants who could already call every model.
	EnforceModels bool `json:"enforce_models,omitempty"`
}

func ParseSpec(raw json.RawMessage) Spec {
	var s Spec
	if len(raw) == 0 {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	return s
}

// EnforcedModels is the gateway allow-list for this spec.
// An empty result means the instance adds no extra model restriction.
func (s Spec) EnforcedModels() []string {
	if !s.EnforceModels {
		return nil
	}
	return s.ModelNames()
}

func (s Spec) ModelNames() []string {
	out := make([]string, 0, len(s.Models)+2)
	seen := map[string]struct{}{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	add(s.PublicModel)
	add(s.Model)
	for _, m := range s.Models {
		add(m)
	}
	return out
}

type Mapping struct {
	ID           int64  `json:"id"`
	SourceSKUID  int64  `json:"source_sku_id"`
	SourceCode   string `json:"source_sku_code"`
	SourceName   string `json:"source_name,omitempty"`
	TargetSKUID  int64  `json:"target_sku_id"`
	TargetCode   string `json:"target_sku_code"`
	TargetName   string `json:"target_name,omitempty"`
	TargetType   string `json:"target_type,omitempty"`
	RelationType string `json:"relation_type"`
	BindingRule  string `json:"binding_rule,omitempty"`
	Enabled      bool   `json:"enabled"`
}

type Bundle struct {
	ID              int64
	Name            string
	BundleType      string
	DurationMonths  int
	HasDuration     bool
	PriceMode       string
	Status          string
	TenantTier      string
	ScenarioCode    string
	ScenarioName    string
	ScenarioSummary string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Items           []BundleItem
	BindHints       []BindHint
}

type BundleItem struct {
	ID          int64
	BundleID    int64
	SKUID       int64
	SKUCode     string
	SKUName     string
	Type        string
	Quantity    decimal.Decimal
	BindingRule string
	Price       decimal.Decimal
	HasPrice    bool
}

type BundleDTO struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	BundleType      string          `json:"bundle_type"`
	DurationMonths  int             `json:"duration_months,omitempty"`
	PriceMode       string          `json:"price_mode"`
	Status          string          `json:"status"`
	TenantTier      string          `json:"tenant_tier,omitempty"`
	ScenarioCode    string          `json:"scenario_code"`
	ScenarioName    string          `json:"scenario_name,omitempty"`
	ScenarioSummary string          `json:"scenario_summary,omitempty"`
	CreatedAt       string          `json:"created_at"`
	UpdatedAt       string          `json:"updated_at"`
	Items           []BundleItemDTO `json:"items,omitempty"`
	BindHints       []BindHint      `json:"bind_hints,omitempty"`
	DisplayTotal    string          `json:"display_total,omitempty"`
}

type BundleItemDTO struct {
	SKUID       int64  `json:"sku_id"`
	SKUCode     string `json:"sku_code"`
	SKUName     string `json:"sku_name,omitempty"`
	Type        string `json:"resource_type,omitempty"`
	Quantity    string `json:"quantity"`
	BindingRule string `json:"binding_rule,omitempty"`
	Price       string `json:"price,omitempty"`
}

func (b Bundle) ToDTO() BundleDTO {
	dto := BundleDTO{
		ID:              b.ID,
		Name:            b.Name,
		BundleType:      b.BundleType,
		PriceMode:       b.PriceMode,
		Status:          b.Status,
		TenantTier:      b.TenantTier,
		ScenarioCode:    b.ScenarioCode,
		ScenarioName:    b.ScenarioName,
		ScenarioSummary: b.ScenarioSummary,
		CreatedAt:       b.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:       b.UpdatedAt.Format(time.RFC3339Nano),
		Items:           make([]BundleItemDTO, 0, len(b.Items)),
		BindHints:       b.BindHints,
	}
	if b.HasDuration {
		dto.DurationMonths = b.DurationMonths
	}
	for _, it := range b.Items {
		row := BundleItemDTO{
			SKUID:       it.SKUID,
			SKUCode:     it.SKUCode,
			SKUName:     it.SKUName,
			Type:        it.Type,
			Quantity:    it.Quantity.String(),
			BindingRule: it.BindingRule,
		}
		if it.HasPrice {
			row.Price = it.Price.StringFixed(8)
		}
		dto.Items = append(dto.Items, row)
	}
	if dto.ScenarioCode == "" {
		dto.ScenarioCode = ScenarioGeneral
	}
	return dto
}

type Scenario struct {
	Code          string
	Name          string
	Summary       string
	RequiredTypes []string
	Sort          int
	Status        string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type ScenarioDTO struct {
	Code          string   `json:"code"`
	Name          string   `json:"name"`
	Summary       string   `json:"summary"`
	RequiredTypes []string `json:"required_types"`
	Sort          int      `json:"sort"`
	Status        string   `json:"status"`
}

type ScenarioWrite struct {
	Code          string   `json:"code"`
	Name          string   `json:"name"`
	Summary       string   `json:"summary"`
	RequiredTypes []string `json:"required_types"`
	Sort          int      `json:"sort"`
	Status        string   `json:"status"`
}

func (s Scenario) ToDTO() ScenarioDTO {
	types := s.RequiredTypes
	if types == nil {
		types = []string{}
	}
	return ScenarioDTO{
		Code:          s.Code,
		Name:          s.Name,
		Summary:       s.Summary,
		RequiredTypes: types,
		Sort:          s.Sort,
		Status:        s.Status,
	}
}

type PlanItem struct {
	SKUID        int64           `json:"sku_id"`
	SKUCode      string          `json:"sku_code"`
	Name         string          `json:"name,omitempty"`
	ResourceType string          `json:"resource_type"`
	BillingMode  string          `json:"billing_mode"`
	Quantity     decimal.Decimal `json:"-"`
	QuantityStr  string          `json:"quantity"`
	UnitPrice    decimal.Decimal `json:"-"`
	Amount       decimal.Decimal `json:"-"`
	UnitPriceStr string          `json:"unit_price,omitempty"`
	AmountStr    string          `json:"amount,omitempty"`
	OrderItemID  int64           `json:"order_item_id,omitempty"`
	SpecJSON     json.RawMessage `json:"spec,omitempty"`
	AutoBound    bool            `json:"auto_bound,omitempty"`
}

type Instance struct {
	InstanceID       string
	ProvisioningID   string
	OrderItemID      int64
	TenantID         int64
	SKUCode          string
	SKUName          string
	ResourceType     string
	SpecJSON         json.RawMessage
	Status           string
	BoundInstanceIDs []string
	ReleasedAt       time.Time
	HasReleased      bool
	CreatedAt        time.Time
	UpdatedAt        time.Time
	Bindings         []Binding
	// ClusterRef is derived, not stored: the cluster in the spec, or the
	// cluster of the compute pool for a GPU instance. Filled by the list and
	// get queries only.
	ClusterRef string
}

type Binding struct {
	ID             int64  `json:"id"`
	InstanceID     string `json:"instance_id"`
	BindType       string `json:"bind_type"`
	BindInstanceID string `json:"bind_instance_id"`
	BindRule       string `json:"bind_rule,omitempty"`
	ProductForm    string `json:"product_form,omitempty"`
	Status         string `json:"status"`
}

type InstanceDTO struct {
	InstanceID       string          `json:"instance_id"`
	ProvisioningID   string          `json:"provisioning_id"`
	OrderItemID      int64           `json:"order_item_id,omitempty"`
	TenantID         int64           `json:"tenant_id"`
	SKUCode          string          `json:"sku_code"`
	SKUName          string          `json:"sku_name,omitempty"`
	ResourceType     string          `json:"resource_type"`
	Spec             json.RawMessage `json:"spec,omitempty"`
	Status           string          `json:"status"`
	ClusterRef       string          `json:"cluster_ref,omitempty"`
	BoundInstanceIDs []string        `json:"bound_instance_ids,omitempty"`
	ReleasedAt       string          `json:"released_at,omitempty"`
	CreatedAt        string          `json:"created_at"`
	UpdatedAt        string          `json:"updated_at"`
	Bindings         []Binding       `json:"bindings,omitempty"`
}

func (i Instance) ToDTO() InstanceDTO {
	dto := InstanceDTO{
		InstanceID:       i.InstanceID,
		ProvisioningID:   i.ProvisioningID,
		OrderItemID:      i.OrderItemID,
		TenantID:         i.TenantID,
		SKUCode:          i.SKUCode,
		SKUName:          i.SKUName,
		ResourceType:     i.ResourceType,
		Spec:             i.SpecJSON,
		Status:           i.Status,
		ClusterRef:       i.ClusterRef,
		BoundInstanceIDs: i.BoundInstanceIDs,
		CreatedAt:        i.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:        i.UpdatedAt.Format(time.RFC3339Nano),
		Bindings:         i.Bindings,
	}
	if i.HasReleased {
		dto.ReleasedAt = i.ReleasedAt.Format(time.RFC3339Nano)
	}
	return dto
}

type Job struct {
	ProvisioningID string
	OrderID        string
	TenantID       int64
	PlanJSON       json.RawMessage
	Status         string
	RetryCount     int
	RollbackReason string
	// ClusterRef is the cluster every resource of the order was placed in
	// (batch 1G). Empty for jobs from before 1G, or while it is not yet decided.
	ClusterRef  string
	StartedAt   time.Time
	HasStarted  bool
	FinishedAt  time.Time
	HasFinished bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Instances   []Instance
	// Steps is filled only for the detail read. List queries leave it nil.
	Steps []Step
}

type JobDTO struct {
	ProvisioningID string          `json:"provisioning_id"`
	OrderID        string          `json:"order_id"`
	TenantID       int64           `json:"tenant_id"`
	Plan           json.RawMessage `json:"plan,omitempty"`
	Status         string          `json:"status"`
	RetryCount     int             `json:"retry_count"`
	RollbackReason string          `json:"rollback_reason,omitempty"`
	ClusterRef     string          `json:"cluster_ref,omitempty"`
	StartedAt      string          `json:"started_at,omitempty"`
	FinishedAt     string          `json:"finished_at,omitempty"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	Instances      []InstanceDTO   `json:"instances,omitempty"`
	Steps          []StepDTO       `json:"steps,omitempty"`
}

// Step is one row of provisioning_step: the start, the outcome and, when the
// Saga rolls the step back, the compensation result.
type Step struct {
	ID               int64
	ProvisioningID   string
	Seq              int
	Attempt          int
	Kind             string
	ResourceType     string
	SKUCode          string
	Name             string
	Status           string
	ErrorMessage     string
	CompensateStatus string
	CompensateError  string
	StartedAt        time.Time
	FinishedAt       time.Time
	HasFinished      bool
}

type StepDTO struct {
	Seq              int    `json:"seq"`
	Attempt          int    `json:"attempt"`
	Kind             string `json:"kind"`
	ResourceType     string `json:"resource_type,omitempty"`
	SKUCode          string `json:"sku_code,omitempty"`
	Name             string `json:"name"`
	Status           string `json:"status"`
	ErrorMessage     string `json:"error_message,omitempty"`
	CompensateStatus string `json:"compensate_status,omitempty"`
	CompensateError  string `json:"compensate_error,omitempty"`
	StartedAt        string `json:"started_at"`
	FinishedAt       string `json:"finished_at,omitempty"`
}

func (st Step) ToDTO() StepDTO {
	dto := StepDTO{
		Seq:              st.Seq,
		Attempt:          st.Attempt,
		Kind:             st.Kind,
		ResourceType:     st.ResourceType,
		SKUCode:          st.SKUCode,
		Name:             st.Name,
		Status:           st.Status,
		ErrorMessage:     st.ErrorMessage,
		CompensateStatus: st.CompensateStatus,
		CompensateError:  st.CompensateError,
		StartedAt:        st.StartedAt.Format(time.RFC3339Nano),
	}
	if st.HasFinished {
		dto.FinishedAt = st.FinishedAt.Format(time.RFC3339Nano)
	}
	return dto
}

func (j Job) ToDTO() JobDTO {
	dto := JobDTO{
		ProvisioningID: j.ProvisioningID,
		OrderID:        j.OrderID,
		TenantID:       j.TenantID,
		Plan:           j.PlanJSON,
		Status:         j.Status,
		RetryCount:     j.RetryCount,
		RollbackReason: j.RollbackReason,
		ClusterRef:     j.ClusterRef,
		CreatedAt:      j.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:      j.UpdatedAt.Format(time.RFC3339Nano),
		Instances:      make([]InstanceDTO, 0, len(j.Instances)),
	}
	if j.HasStarted {
		dto.StartedAt = j.StartedAt.Format(time.RFC3339Nano)
	}
	if j.HasFinished {
		dto.FinishedAt = j.FinishedAt.Format(time.RFC3339Nano)
	}
	for _, inst := range j.Instances {
		dto.Instances = append(dto.Instances, inst.ToDTO())
	}
	if len(j.Steps) > 0 {
		dto.Steps = make([]StepDTO, len(j.Steps))
		for i, st := range j.Steps {
			dto.Steps[i] = st.ToDTO()
		}
	}
	return dto
}

type TenantScope struct {
	TenantID int64    `json:"tenant_id"`
	Models   []string `json:"models,omitempty"`
}

// ListFilter narrows the job and instance lists. Status may hold several
// comma separated values ("FAILED,PARTIAL"). From and To apply to both lists:
// From is inclusive and To exclusive, both on created_at. Query is a
// case-insensitive substring: of the order id or the provisioning id for jobs,
// of the instance id or the provisioning id for instances. SKUCode and Cluster
// only apply to instances (ResourceType too): SKUCode is an exact match, Cluster
// is the cluster the instance lives in (see instanceWhere).
type ListFilter struct {
	TenantID     int64
	Status       string
	ResourceType string
	SKUCode      string
	Cluster      string
	From         time.Time
	To           time.Time
	Query        string
	Page         int
	PageSize     int
}

// JobStats is the number of provisioning jobs per status over the whole table
// (or over one tenant), not over a page.
type JobStats struct {
	Total    int            `json:"total"`
	ByStatus map[string]int `json:"by_status"`
}

func (f ListFilter) LimitOffset() (int, int) {
	page := f.Page
	if page < 1 {
		page = 1
	}
	size := f.PageSize
	if size < 1 {
		size = 50
	}
	if size > 200 {
		size = 200
	}
	return size, (page - 1) * size
}
