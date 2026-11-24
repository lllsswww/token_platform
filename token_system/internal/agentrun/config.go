package agentrun

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"token_system/internal/gpuwork"
)

// Config is one cluster agent. The token is not in this file: the process
// takes it on the command line. An empty kubeconfig uses the in-cluster
// service account. The platform never reads this file and never stores a
// kubeconfig.
type Config struct {
	ClusterRef           string  `yaml:"cluster_ref"`
	PlatformURL          string  `yaml:"platform_url"`
	Kubeconfig           string  `yaml:"kubeconfig"`
	VLLMImage            string  `yaml:"vllm_image"`
	ModelRoot            string  `yaml:"model_root"`
	GPUNodeLabel         string  `yaml:"gpu_node_label"`
	ServicePort          int     `yaml:"service_port"`
	GPUMemoryUtilization float64 `yaml:"gpu_memory_utilization"`
	CPU                  string  `yaml:"cpu"`
	Memory               string  `yaml:"memory"`
	ShmGi                int     `yaml:"shm_gi"`
	PriorityClass        string  `yaml:"priority_class"`
}

// Parse reads and validates YAML. Unknown keys are errors.
func Parse(data []byte) (Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	c.normalize()
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Load is Parse on a file.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return Parse(data)
}

func (c *Config) normalize() {
	c.ClusterRef = strings.TrimSpace(c.ClusterRef)
	c.PlatformURL = strings.TrimRight(strings.TrimSpace(c.PlatformURL), "/")
	c.Kubeconfig = strings.TrimSpace(c.Kubeconfig)
	c.VLLMImage = strings.TrimSpace(c.VLLMImage)
	c.ModelRoot = strings.TrimSpace(c.ModelRoot)
	c.GPUNodeLabel = strings.TrimSpace(c.GPUNodeLabel)
	c.CPU = strings.TrimSpace(c.CPU)
	c.Memory = strings.TrimSpace(c.Memory)
	c.PriorityClass = strings.TrimSpace(c.PriorityClass)
	if c.VLLMImage == "" {
		c.VLLMImage = gpuwork.DefaultImage
	}
	if c.ModelRoot == "" {
		c.ModelRoot = gpuwork.DefaultModelRoot
	}
	if c.GPUNodeLabel == "" {
		c.GPUNodeLabel = gpuwork.DefaultGPULabel
	}
	if c.ServicePort == 0 {
		c.ServicePort = gpuwork.DefaultPort
	}
	if c.GPUMemoryUtilization == 0 {
		c.GPUMemoryUtilization = gpuwork.DefaultGPUMemoryUtilization
	}
	if c.CPU == "" {
		c.CPU = gpuwork.DefaultCPU
	}
	if c.Memory == "" {
		c.Memory = gpuwork.DefaultMemory
	}
	if c.ShmGi == 0 {
		c.ShmGi = gpuwork.DefaultShmGi
	}
}

// Validate rejects a config that would claim tasks for an unnamed cluster or
// post results to a URL that is not HTTP.
func (c Config) Validate() error {
	var errs []error
	if c.ClusterRef == "" {
		errs = append(errs, fmt.Errorf("cluster_ref is required"))
	}
	u, err := url.Parse(c.PlatformURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		errs = append(errs, fmt.Errorf("platform_url must be an http(s) URL"))
	}
	if c.ServicePort < 1 || c.ServicePort > 65535 {
		errs = append(errs, fmt.Errorf("service_port %d is out of range", c.ServicePort))
	}
	if c.GPUMemoryUtilization <= 0 || c.GPUMemoryUtilization > 1 {
		errs = append(errs, fmt.Errorf("gpu_memory_utilization must be in (0, 1]"))
	}
	if c.ShmGi < 1 {
		errs = append(errs, fmt.Errorf("shm_gi must be at least 1"))
	}
	return errors.Join(errs...)
}

// Template is the part of a replica that comes from the agent config rather
// than from the task.
func (c Config) Template() gpuwork.Request {
	return gpuwork.Request{
		Image:                c.VLLMImage,
		ModelRoot:            c.ModelRoot,
		GPUNodeLabel:         c.GPUNodeLabel,
		Port:                 c.ServicePort,
		GPUMemoryUtilization: c.GPUMemoryUtilization,
		CPU:                  c.CPU,
		Memory:               c.Memory,
		ShmGi:                c.ShmGi,
		PriorityClass:        c.PriorityClass,
	}
}
