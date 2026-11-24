package collector

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"token_system/internal/inventory"
)

const (
	DefaultInterval = 15 * time.Second
	DefaultURL      = "http://127.0.0.1:8084/v1/inventory"
)

// Config is one collector process: a single cluster, Prometheus for DCGM, and
// the Kubernetes API for Node and Pod. VAST and UFM are optional. Leaving
// them out keeps the previous behaviour: this process reports only gpus.
type Config struct {
	ClusterRef      string            `yaml:"cluster_ref"`
	URL             string            `yaml:"url"`
	Interval        time.Duration     `yaml:"interval"`
	PrometheusURL   string            `yaml:"prometheus_url"`
	PrometheusToken string            `yaml:"prometheus_token"`
	Kubeconfig      string            `yaml:"kubeconfig"`
	ModelMap        map[string]string `yaml:"model_map"`
	VAST            *VASTConfig       `yaml:"vast,omitempty"`
	UFM             *UFMConfig        `yaml:"ufm,omitempty"`
}

// VASTConfig is a read-only VMS client plus the platform identity of the one
// storage target this cluster sells. Credentials stay in the cluster; the
// platform process never reads this file.
type VASTConfig struct {
	URL          string `yaml:"url"`
	Username     string `yaml:"username"`
	Password     string `yaml:"password"`
	Token        string `yaml:"token"`
	Insecure     bool   `yaml:"insecure"`
	StorageClass string `yaml:"storage_class"`
	Protocol     string `yaml:"protocol"`
	Fabric       string `yaml:"fabric"`
	NetworkID    string `yaml:"network_id"`
	Endpoint     string `yaml:"endpoint"`
}

// UFMConfig is a read-only telemetry client. Fabric and NetworkID name the
// one network target. This batch does not create or edit a PKey.
type UFMConfig struct {
	URL       string `yaml:"url"`
	Username  string `yaml:"username"`
	Password  string `yaml:"password"`
	Token     string `yaml:"token"`
	Insecure  bool   `yaml:"insecure"`
	Fabric    string `yaml:"fabric"`
	NetworkID string `yaml:"network_id"`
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
	c.URL = strings.TrimSpace(c.URL)
	c.PrometheusURL = strings.TrimRight(strings.TrimSpace(c.PrometheusURL), "/")
	c.PrometheusToken = strings.TrimSpace(c.PrometheusToken)
	c.Kubeconfig = strings.TrimSpace(c.Kubeconfig)
	if c.VAST != nil {
		v := c.VAST
		v.URL = strings.TrimRight(strings.TrimSpace(v.URL), "/")
		v.Username = strings.TrimSpace(v.Username)
		v.Token = strings.TrimSpace(v.Token)
		v.StorageClass = strings.TrimSpace(v.StorageClass)
		v.Protocol = strings.TrimSpace(v.Protocol)
		v.Fabric = strings.TrimSpace(v.Fabric)
		v.NetworkID = strings.TrimSpace(v.NetworkID)
		v.Endpoint = strings.TrimSpace(v.Endpoint)
		if v.Protocol == "" {
			v.Protocol = "nfs"
		}
	}
	if c.UFM != nil {
		u := c.UFM
		u.URL = strings.TrimRight(strings.TrimSpace(u.URL), "/")
		u.Username = strings.TrimSpace(u.Username)
		u.Token = strings.TrimSpace(u.Token)
		u.Fabric = strings.TrimSpace(u.Fabric)
		u.NetworkID = strings.TrimSpace(u.NetworkID)
	}
	if c.URL == "" {
		c.URL = DefaultURL
	}
	if c.Interval == 0 {
		c.Interval = DefaultInterval
	}
	if len(c.ModelMap) == 0 {
		c.ModelMap = nil
	}
}

// Validate rejects a config that would push stale or anonymous-cluster data.
func (c Config) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if c.ClusterRef == "" {
		bad("cluster_ref is required")
	}
	if c.Interval < time.Second {
		bad("interval must be at least 1s, got %s", c.Interval)
	}
	if c.Interval >= inventory.DefaultMaxAge {
		bad("interval %s is not shorter than the %s freshness window, data would always look stale", c.Interval, inventory.DefaultMaxAge)
	}
	if u, err := url.Parse(c.PrometheusURL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		bad("prometheus_url must be an http(s) URL")
	}
	for k, v := range c.ModelMap {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			bad("model_map entries need a dcgm name and a gpu_type")
		}
	}
	if c.VAST != nil {
		v := c.VAST
		if err := httpURL("vast.url", v.URL); err != nil {
			bad("%s", err.Error())
		}
		if err := authConfigured("vast", v.Username, v.Password, v.Token); err != nil {
			bad("%s", err.Error())
		}
		if v.StorageClass == "" || v.Fabric == "" || v.NetworkID == "" {
			bad("vast needs storage_class, fabric and network_id")
		}
	}
	if c.UFM != nil {
		u := c.UFM
		if err := httpURL("ufm.url", u.URL); err != nil {
			bad("%s", err.Error())
		}
		if err := authConfigured("ufm", u.Username, u.Password, u.Token); err != nil {
			bad("%s", err.Error())
		}
		if u.Fabric == "" || u.NetworkID == "" {
			bad("ufm needs fabric and network_id")
		}
	}
	return errors.Join(errs...)
}

func httpURL(name, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("%s must be an http(s) URL", name)
	}
	return nil
}

func authConfigured(name, user, password, token string) error {
	if strings.TrimSpace(token) != "" {
		return nil
	}
	if strings.TrimSpace(user) != "" && password != "" {
		return nil
	}
	return fmt.Errorf("%s needs a token or a username and password", name)
}
