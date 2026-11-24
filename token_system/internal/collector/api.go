package collector

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxAPIBody = 8 << 20

// apiClient issues GET requests only. VAST and UFM writes (views, quotas,
// PKeys) are not this batch.
type apiClient struct {
	BaseURL  string
	Username string
	Password string
	Token    string
	Client   *http.Client
}

func tlsClient(insecure bool) *http.Client {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if insecure {
		tlsCfg.InsecureSkipVerify = true
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
	}
}

func (a apiClient) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if t := strings.TrimSpace(a.Token); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	} else if strings.TrimSpace(a.Username) != "" {
		req.SetBasicAuth(a.Username, a.Password)
	}
	client := a.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxAPIBody {
		return nil, fmt.Errorf("GET %s: response exceeds 8MiB", requestPath(rawURL))
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("GET %s: status %d", requestPath(rawURL), resp.StatusCode)
	}
	return body, nil
}

func requestPath(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Path == "" {
		return rawURL
	}
	return u.Path
}

func sameOrigin(base *url.URL, next string) error {
	n, err := url.Parse(next)
	if err != nil {
		return fmt.Errorf("list next url: %w", err)
	}
	if n.Scheme != "http" && n.Scheme != "https" {
		return fmt.Errorf("list next url is not http(s)")
	}
	if !strings.EqualFold(n.Host, base.Host) {
		return fmt.Errorf("list next url leaves %s", base.Host)
	}
	return nil
}
