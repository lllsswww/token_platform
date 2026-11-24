package gpuwork

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const (
	// LabelTenant, LabelInstance, LabelOrder and LabelSKU are the four keys
	// the collector, the reconciler and cleanup share. See the control-plane
	// plan §9.3.
	LabelTenant   = "token-platform/tenant-id"
	LabelInstance = "token-platform/instance-id"
	LabelOrder    = "token-platform/order-id"
	LabelSKU      = "token-platform/sku"

	DefaultImage                = "vllm/vllm-openai:v0.32.0"
	DefaultPort                 = 8000
	DefaultGPULabel             = "nvidia.com/gpu.product"
	DefaultModelRoot            = "/models"
	DefaultGPUMemoryUtilization = 0.9
	DefaultCPU                  = "4"
	DefaultMemory               = "32Gi"
	DefaultShmGi                = 8
)

var (
	dns1123    = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	labelValue = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$`)
)

// Request is one vLLM replica. The agent fills it from a gpu.deploy task.
// Storage volumes and RDMA are not part of this object: those are later
// batches. The model path is still passed to vLLM so the later volume lands
// on the path the process already reads.
type Request struct {
	InstanceID           string
	TenantID             int64
	SKU                  string
	OrderID              string
	Model                string
	GPUCount             int
	GPUType              string
	APIKey               string
	Image                string
	ModelRoot            string
	GPUNodeLabel         string
	Port                 int
	GPUMemoryUtilization float64
	CPU                  string
	Memory               string
	ShmGi                int
	PriorityClass        string
}

// Workload is the Namespace, Deployment and Service for one replica.
type Workload struct {
	Namespace  string
	Name       string
	NSObject   map[string]any
	Deployment map[string]any
	Service    map[string]any
	Result     Result
}

// Result is what the agent writes back. The platform stores it on the
// resource instance. api_key is the per-replica key the gateway forwards.
type Result struct {
	Provider      string `json:"provider"`
	Endpoint      string `json:"endpoint"`
	Namespace     string `json:"namespace"`
	Service       string `json:"service"`
	Deployment    string `json:"deployment"`
	EngineVersion string `json:"engine_version"`
	APIKey        string `json:"api_key"`
	ServedModel   string `json:"served_model"`
}

// Prepare fills the defaults the cluster template uses and checks the names
// Kubernetes will accept. It does not talk to the API.
func Prepare(in Request) (Request, error) {
	in.InstanceID = strings.TrimSpace(in.InstanceID)
	in.Model = strings.TrimSpace(in.Model)
	in.GPUType = strings.TrimSpace(in.GPUType)
	in.SKU = strings.TrimSpace(in.SKU)
	in.OrderID = strings.TrimSpace(in.OrderID)
	in.Image = strings.TrimSpace(in.Image)
	in.ModelRoot = strings.TrimSpace(in.ModelRoot)
	in.GPUNodeLabel = strings.TrimSpace(in.GPUNodeLabel)
	in.CPU = strings.TrimSpace(in.CPU)
	in.Memory = strings.TrimSpace(in.Memory)
	in.PriorityClass = strings.TrimSpace(in.PriorityClass)
	if in.Image == "" {
		in.Image = DefaultImage
	}
	if in.ModelRoot == "" {
		in.ModelRoot = DefaultModelRoot
	}
	if in.GPUNodeLabel == "" {
		in.GPUNodeLabel = DefaultGPULabel
	}
	if in.Port == 0 {
		in.Port = DefaultPort
	}
	if in.GPUMemoryUtilization == 0 {
		in.GPUMemoryUtilization = DefaultGPUMemoryUtilization
	}
	if in.CPU == "" {
		in.CPU = DefaultCPU
	}
	if in.Memory == "" {
		in.Memory = DefaultMemory
	}
	if in.ShmGi == 0 {
		in.ShmGi = DefaultShmGi
	}
	if in.GPUCount <= 0 {
		in.GPUCount = 1
	}
	if in.APIKey == "" {
		key, err := newKey()
		if err != nil {
			return Request{}, err
		}
		in.APIKey = key
	}
	if in.TenantID <= 0 {
		return Request{}, fmt.Errorf("tenant_id is required")
	}
	if in.InstanceID == "" || len(in.InstanceID) > 63 || !dns1123.MatchString(in.InstanceID) {
		return Request{}, fmt.Errorf("instance id %q is not a DNS-1123 name", in.InstanceID)
	}
	ns := Namespace(in.TenantID)
	if len(ns) > 63 || !dns1123.MatchString(ns) {
		return Request{}, fmt.Errorf("namespace %q is not a DNS-1123 name", ns)
	}
	if in.Model == "" {
		return Request{}, fmt.Errorf("model is required")
	}
	if in.Port < 1 || in.Port > 65535 {
		return Request{}, fmt.Errorf("port %d is out of range", in.Port)
	}
	if in.GPUMemoryUtilization <= 0 || in.GPUMemoryUtilization > 1 {
		return Request{}, fmt.Errorf("gpu memory utilization must be in (0, 1]")
	}
	if in.ShmGi < 1 {
		return Request{}, fmt.Errorf("shm must be at least 1Gi")
	}
	return in, nil
}

// Namespace is the tenant namespace in one cluster: t-<tenant id>.
func Namespace(tenantID int64) string {
	return "t-" + strconv.FormatInt(tenantID, 10)
}

// Build is the Deployment and Service for one replica, replicas=1.
func Build(in Request) (Workload, error) {
	in, err := Prepare(in)
	if err != nil {
		return Workload{}, err
	}
	ns := Namespace(in.TenantID)
	labels := map[string]string{
		LabelTenant:   strconv.FormatInt(in.TenantID, 10),
		LabelInstance: in.InstanceID,
		LabelOrder:    labelOrHash(in.OrderID),
		LabelSKU:      labelOrHash(in.SKU),
	}
	selector := map[string]string{LabelInstance: in.InstanceID}
	meta := map[string]any{"name": in.InstanceID, "labels": labels}
	util := strconv.FormatFloat(in.GPUMemoryUtilization, 'f', -1, 64)
	modelPath := path.Join(in.ModelRoot, in.Model)
	args := []string{
		"--model", modelPath,
		"--served-model-name", in.Model,
		"--tensor-parallel-size", strconv.Itoa(in.GPUCount),
		"--gpu-memory-utilization", util,
		"--api-key", in.APIKey,
	}
	container := map[string]any{
		"name":            "vllm",
		"image":           in.Image,
		"imagePullPolicy": "IfNotPresent",
		"args":            args,
		"ports": []any{map[string]any{
			"name":          "http",
			"containerPort": in.Port,
		}},
		"resources": map[string]any{
			"requests": resourceQty(in),
			"limits":   resourceQty(in),
		},
		"volumeMounts": []any{map[string]any{
			"name":      "shm",
			"mountPath": "/dev/shm",
		}},
		"startupProbe":   probe(in.Port, 10, 90),
		"readinessProbe": probe(in.Port, 10, 3),
		"livenessProbe":  probe(in.Port, 30, 10),
		"securityContext": map[string]any{
			"privileged":               false,
			"allowPrivilegeEscalation": false,
		},
	}
	podSpec := map[string]any{
		"automountServiceAccountToken":  false,
		"terminationGracePeriodSeconds": 120,
		"containers":                    []any{container},
		"volumes": []any{map[string]any{
			"name": "shm",
			"emptyDir": map[string]any{
				"medium":    "Memory",
				"sizeLimit": fmt.Sprintf("%dGi", in.ShmGi),
			},
		}},
		"tolerations": []any{map[string]any{
			"key":      "nvidia.com/gpu",
			"operator": "Exists",
			"effect":   "NoSchedule",
		}},
	}
	if in.GPUType != "" {
		podSpec["nodeSelector"] = map[string]string{in.GPUNodeLabel: labelOrHash(in.GPUType)}
	}
	if in.PriorityClass != "" {
		podSpec["priorityClassName"] = in.PriorityClass
	}
	deploy := map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   meta,
		"spec": map[string]any{
			"replicas": 1,
			"selector": map[string]any{"matchLabels": selector},
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels},
				"spec":     podSpec,
			},
		},
	}
	svc := map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata":   map[string]any{"name": in.InstanceID, "labels": labels},
		"spec": map[string]any{
			"type":     "ClusterIP",
			"selector": selector,
			"ports": []any{map[string]any{
				"name":       "http",
				"port":       in.Port,
				"targetPort": in.Port,
			}},
		},
	}
	nsObj := map[string]any{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata": map[string]any{
			"name":   ns,
			"labels": map[string]string{LabelTenant: strconv.FormatInt(in.TenantID, 10)},
		},
	}
	return Workload{
		Namespace:  ns,
		Name:       in.InstanceID,
		NSObject:   nsObj,
		Deployment: deploy,
		Service:    svc,
		Result: Result{
			Provider:      "vllm",
			Endpoint:      fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", in.InstanceID, ns, in.Port),
			Namespace:     ns,
			Service:       in.InstanceID,
			Deployment:    in.InstanceID,
			EngineVersion: engineVersion(in.Image),
			APIKey:        in.APIKey,
			ServedModel:   in.Model,
		},
	}, nil
}

func resourceQty(in Request) map[string]any {
	return map[string]any{
		"cpu":            in.CPU,
		"memory":         in.Memory,
		"nvidia.com/gpu": strconv.Itoa(in.GPUCount),
	}
}

func probe(port, period, failures int) map[string]any {
	return map[string]any{
		"httpGet": map[string]any{
			"path": "/health",
			"port": port,
		},
		"periodSeconds":    period,
		"timeoutSeconds":   5,
		"failureThreshold": failures,
	}
}

func engineVersion(image string) string {
	if i := strings.LastIndex(image, ":"); i >= 0 && i < len(image)-1 && !strings.Contains(image[i+1:], "/") {
		return image[i+1:]
	}
	return "v0.32.0"
}

func labelOrHash(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "none"
	}
	if len(v) <= 63 && labelValue.MatchString(v) {
		return v
	}
	sum := sha256.Sum256([]byte(v))
	return "h-" + hex.EncodeToString(sum[:8])
}

func newKey() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
