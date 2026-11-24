package collector

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	saTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	saCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
)

type kubeSettings struct {
	Server   string
	Token    string
	CA       []byte
	Cert     []byte
	Key      []byte
	Insecure bool
}

// Open builds the Prometheus, Kubernetes and, when configured, VAST and UFM
// readers for one process. An empty kubeconfig uses the in-cluster service
// account. This does not dial any of those endpoints.
func Open(cfg Config) (Sources, error) {
	settings, err := loadKube(cfg.Kubeconfig)
	if err != nil {
		return nil, err
	}
	kube, err := kubeFrom(settings)
	if err != nil {
		return nil, err
	}
	out := &clients{
		prom: &Prom{BaseURL: cfg.PrometheusURL, Token: cfg.PrometheusToken},
		kube: kube,
	}
	if cfg.VAST != nil {
		out.vast = newVAST(*cfg.VAST)
	}
	if cfg.UFM != nil {
		out.ufm = newUFM(*cfg.UFM)
	}
	return out, nil
}

type clients struct {
	prom *Prom
	kube *Kube
	vast *VAST
	ufm  *UFM
}

func (c *clients) Snapshot(ctx context.Context) (Snapshot, error) {
	return c.prom.Snapshot(ctx)
}
func (c *clients) Nodes(ctx context.Context) ([]Node, error) { return c.kube.Nodes(ctx) }
func (c *clients) Pods(ctx context.Context) ([]Pod, error)   { return c.kube.Pods(ctx) }
func (c *clients) Storage(ctx context.Context) ([]Storage, error) {
	if c.vast == nil {
		return nil, errNotConfigured
	}
	one, err := c.vast.Read(ctx)
	if err != nil {
		return nil, err
	}
	return []Storage{one}, nil
}
func (c *clients) Network(ctx context.Context) ([]Network, error) {
	if c.ufm == nil {
		return nil, errNotConfigured
	}
	one, err := c.ufm.Read(ctx)
	if err != nil {
		return nil, err
	}
	return []Network{one}, nil
}

func loadKube(path string) (kubeSettings, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return inCluster()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return kubeSettings{}, fmt.Errorf("kubeconfig: %w", err)
	}
	return parseKubeconfig(data)
}

func inCluster() (kubeSettings, error) {
	host := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST"))
	port := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_PORT"))
	if host == "" || port == "" {
		return kubeSettings{}, fmt.Errorf("kubeconfig is empty and this process is not running in a cluster")
	}
	token, err := os.ReadFile(saTokenPath)
	if err != nil {
		return kubeSettings{}, fmt.Errorf("service account token: %w", err)
	}
	ca, err := os.ReadFile(saCAPath)
	if err != nil {
		return kubeSettings{}, fmt.Errorf("service account ca: %w", err)
	}
	return kubeSettings{
		Server: "https://" + host + ":" + port,
		Token:  strings.TrimSpace(string(token)),
		CA:     ca,
	}, nil
}

func kubeFrom(s kubeSettings) (*Kube, error) {
	client, err := httpClient(s)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(s.Server) == "" {
		return nil, fmt.Errorf("kubernetes api url is empty")
	}
	return &Kube{BaseURL: s.Server, Token: s.Token, Client: client}, nil
}

// DialKube is the Kubernetes API address, bearer token and HTTP client for
// one kubeconfig. An empty path uses the in-cluster service account. It does
// not dial. Client-certificate auth leaves the token empty and puts the cert
// on the HTTP client. The platform process does not call this.
func DialKube(kubeconfigPath string) (baseURL, token string, client *http.Client, err error) {
	settings, err := loadKube(kubeconfigPath)
	if err != nil {
		return "", "", nil, err
	}
	kube, err := kubeFrom(settings)
	if err != nil {
		return "", "", nil, err
	}
	return kube.BaseURL, kube.Token, kube.Client, nil
}

func httpClient(s kubeSettings) (*http.Client, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if s.Insecure {
		tlsCfg.InsecureSkipVerify = true
	}
	if len(s.CA) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(s.CA) {
			return nil, fmt.Errorf("cluster CA is not PEM")
		}
		tlsCfg.RootCAs = pool
	}
	if len(s.Cert) > 0 || len(s.Key) > 0 {
		cert, err := tls.X509KeyPair(s.Cert, s.Key)
		if err != nil {
			return nil, fmt.Errorf("client certificate: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
	}, nil
}

type kubeconfigFile struct {
	CurrentContext string `yaml:"current-context"`
	Clusters       []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server   string `yaml:"server"`
			CAData   string `yaml:"certificate-authority-data"`
			CAFile   string `yaml:"certificate-authority"`
			Insecure bool   `yaml:"insecure-skip-tls-verify"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Token    string     `yaml:"token"`
			CertData string     `yaml:"client-certificate-data"`
			KeyData  string     `yaml:"client-key-data"`
			CertFile string     `yaml:"client-certificate"`
			KeyFile  string     `yaml:"client-key"`
			Exec     *yaml.Node `yaml:"exec"`
			AuthProv *yaml.Node `yaml:"auth-provider"`
		} `yaml:"user"`
	} `yaml:"users"`
	Contexts []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster string `yaml:"cluster"`
			User    string `yaml:"user"`
		} `yaml:"context"`
	} `yaml:"contexts"`
}

func parseKubeconfig(data []byte) (kubeSettings, error) {
	var file kubeconfigFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return kubeSettings{}, fmt.Errorf("kubeconfig: %w", err)
	}
	if len(file.Contexts) == 0 || len(file.Clusters) == 0 || len(file.Users) == 0 {
		return kubeSettings{}, fmt.Errorf("kubeconfig needs a context, a cluster and a user")
	}
	ctxName := strings.TrimSpace(file.CurrentContext)
	if ctxName == "" {
		if len(file.Contexts) != 1 {
			return kubeSettings{}, fmt.Errorf("kubeconfig has no current-context")
		}
		ctxName = file.Contexts[0].Name
	}
	var clusterName, userName string
	found := false
	for _, c := range file.Contexts {
		if c.Name == ctxName {
			clusterName = c.Context.Cluster
			userName = c.Context.User
			found = true
			break
		}
	}
	if !found {
		return kubeSettings{}, fmt.Errorf("kubeconfig context %q was not found", ctxName)
	}
	var cluster *struct {
		Server   string
		CAData   string
		CAFile   string
		Insecure bool
	}
	for i := range file.Clusters {
		if file.Clusters[i].Name == clusterName {
			c := file.Clusters[i].Cluster
			cluster = &struct {
				Server   string
				CAData   string
				CAFile   string
				Insecure bool
			}{c.Server, c.CAData, c.CAFile, c.Insecure}
			break
		}
	}
	if cluster == nil {
		return kubeSettings{}, fmt.Errorf("kubeconfig cluster %q was not found", clusterName)
	}
	var token, certData, keyData, certFile, keyFile string
	var hasExec bool
	foundUser := false
	for _, u := range file.Users {
		if u.Name == userName {
			foundUser = true
			token = u.User.Token
			certData = u.User.CertData
			keyData = u.User.KeyData
			certFile = u.User.CertFile
			keyFile = u.User.KeyFile
			hasExec = u.User.Exec != nil || u.User.AuthProv != nil
			break
		}
	}
	if !foundUser {
		return kubeSettings{}, fmt.Errorf("kubeconfig user %q was not found", userName)
	}
	if hasExec && strings.TrimSpace(token) == "" && certData == "" && certFile == "" {
		return kubeSettings{}, fmt.Errorf("kubeconfig user auth is not a token or client certificate")
	}
	out := kubeSettings{
		Server:   strings.TrimSpace(cluster.Server),
		Token:    strings.TrimSpace(token),
		Insecure: cluster.Insecure,
	}
	if out.Server == "" {
		return kubeSettings{}, fmt.Errorf("kubeconfig cluster has no server")
	}
	var err error
	if out.CA, err = loadPEM(cluster.CAData, cluster.CAFile, "cluster CA"); err != nil {
		return kubeSettings{}, err
	}
	if out.Cert, err = loadPEM(certData, certFile, "client certificate"); err != nil {
		return kubeSettings{}, err
	}
	if out.Key, err = loadPEM(keyData, keyFile, "client key"); err != nil {
		return kubeSettings{}, err
	}
	if out.Token == "" && len(out.Cert) == 0 {
		return kubeSettings{}, fmt.Errorf("kubeconfig user auth is not a token or client certificate")
	}
	return out, nil
}

func loadPEM(inline, path, what string) ([]byte, error) {
	inline = strings.TrimSpace(inline)
	path = strings.TrimSpace(path)
	if inline != "" {
		inline = strings.Map(func(r rune) rune {
			switch r {
			case '\n', '\r', ' ', '\t':
				return -1
			default:
				return r
			}
		}, inline)
		raw, err := base64.StdEncoding.DecodeString(inline)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		return raw, nil
	}
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return raw, nil
}
