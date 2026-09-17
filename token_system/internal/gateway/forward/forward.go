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
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

const captureLimit = 8 << 20

type Forwarder struct {
	Client     *http.Client
	Timeout    time.Duration
	OnComplete func(usage.CompleteInfo)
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
	gwctx.SetGate(c, "forward")
	gwctx.Mark(c, "forward")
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
	if tid := gwctx.TenantID(c); tid > 0 {
		upReq.Header.Set("X-Tenant-Id", strconv.FormatInt(tid, 10))
	}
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

	capture := &limitedBuffer{limit: captureLimit}
	src := io.TeeReader(resp.Body, capture)
	buf := make([]byte, 32*1024)
	copyOK := true
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, werr := c.Writer.Write(buf[:n]); werr != nil {
				copyOK = false
				break
			}
			if flusher, ok := c.Writer.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				copyOK = false
			}
			break
		}
	}
	if copyOK && f.OnComplete != nil {
		latency := int64(0)
		if start := gwctx.StartAt(c); !start.IsZero() {
			latency = time.Since(start).Milliseconds()
		}
		stream := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
		f.OnComplete(usage.CompleteInfo{
			RequestID:       rid,
			TenantID:        gwctx.TenantID(c),
			TokenID:         gwctx.TokenID(c),
			Model:           gwctx.PublicModel(c),
			ChannelID:       target.ChannelID,
			StatusCode:      resp.StatusCode,
			LatencyMs:       latency,
			IsRetry:         gwctx.IsRetry(c),
			SourceIP:        c.ClientIP(),
			Body:            capture.bytes(),
			ContentType:     resp.Header.Get("Content-Type"),
			Stream:          stream,
			EstimatedTokens: gwctx.EstimatedTokens(c),
			RateWindow:      gwctx.RateWindow(c),
			CreatedAt:       time.Now().UTC(),
			InternalStep:    gwctx.InternalStep(c),
			ParentRequestID: gwctx.ParentRequestID(c),
		})
	}
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.truncated {
		return len(p), nil
	}
	remain := l.limit - l.buf.Len()
	if remain <= 0 {
		l.truncated = true
		return len(p), nil
	}
	if len(p) > remain {
		_, _ = l.buf.Write(p[:remain])
		l.truncated = true
		return len(p), nil
	}
	return l.buf.Write(p)
}

func (l *limitedBuffer) bytes() []byte {
	if l == nil {
		return nil
	}
	out := make([]byte, l.buf.Len())
	copy(out, l.buf.Bytes())
	return out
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
		if strings.EqualFold(k, "X-Internal-Key") || strings.EqualFold(k, "X-Parent-Request-Id") {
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
