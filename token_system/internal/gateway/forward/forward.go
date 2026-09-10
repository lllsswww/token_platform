package forward

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/httperr"

	"github.com/gin-gonic/gin"
)

type Forwarder struct {
	Client  *http.Client
	Timeout time.Duration
}

func New(timeout time.Duration) *Forwarder {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &Forwarder{
		Timeout: timeout,
		Client: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				MaxIdleConns:        128,
				MaxIdleConnsPerHost: 32,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

func (f *Forwarder) Handle(c *gin.Context) {
	rid := gwctx.RequestID(c)
	target, ok := gwctx.Target(c)
	if !ok {
		httperr.ModelNotFound(c, rid)
		return
	}

	body := gwctx.RawBody(c)
	if target.UpstreamModel != "" && target.UpstreamModel != gwctx.PublicModel(c) {
		rewritten, err := rewriteModel(body, target.UpstreamModel)
		if err == nil {
			body = rewritten
		}
	}

	timeout := f.Timeout
	if target.TimeoutMs > 0 {
		timeout = time.Duration(target.TimeoutMs) * time.Millisecond
	}
	url := strings.TrimRight(target.BaseURL, "/") + "/chat/completions"
	ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
	defer cancel()

	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		httperr.Write(c, http.StatusBadGateway, httperr.CodeBadGateway, "failed to build upstream request", rid)
		return
	}
	copyHeaders(c.Request.Header, upReq.Header)
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("Content-Length", strconv.Itoa(len(body)))
	upReq.ContentLength = int64(len(body))
	if target.Credential != "" {
		upReq.Header.Set("Authorization", "Bearer "+target.Credential)
	} else {
		upReq.Header.Del("Authorization")
	}
	upReq.Header.Set("X-Request-Id", rid)
	upReq.Header.Set("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
	for k, v := range target.ExtraHeaders {
		if k == "" {
			continue
		}
		upReq.Header.Set(k, v)
	}

	resp, err := f.Client.Do(upReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			httperr.Write(c, http.StatusGatewayTimeout, httperr.CodeGatewayTimeout, "upstream timeout", rid)
			return
		}
		httperr.Write(c, http.StatusBadGateway, httperr.CodeBadGateway, "upstream unreachable", rid)
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		if skipHopHeader(k) {
			continue
		}
		for _, v := range vs {
			c.Writer.Header().Add(k, v)
		}
	}
	c.Header("X-Request-Id", rid)
	c.Header("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
	c.Status(resp.StatusCode)

	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			_, _ = c.Writer.Write(buf[:n])
			if flusher, ok := c.Writer.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return
			}
			break
		}
	}
}

func rewriteModel(raw []byte, upstreamModel string) ([]byte, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	obj["model"] = upstreamModel
	return json.Marshal(obj)
}

func copyHeaders(src http.Header, dst http.Header) {
	for k, vs := range src {
		if skipHopHeader(k) || strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Host") {
			continue
		}
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}

func skipHopHeader(k string) bool {
	switch http.CanonicalHeaderKey(k) {
	case "Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
		"Te", "Trailer", "Transfer-Encoding", "Upgrade", "Accept-Encoding":
		return true
	default:
		return false
	}
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}
