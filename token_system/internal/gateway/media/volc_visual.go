package media

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	volcVersion = "2022-08-31"
	volcSubmit  = "CVSync2AsyncSubmitTask"
	volcQuery   = "CVSync2AsyncGetResult"
	jimengKey   = "jimeng_t2i_v40"
)

// PollEvery is the interval between Jimeng result queries.
var PollEvery = 2 * time.Second

// volcNow is the clock used for the Volcengine signature.
var volcNow = func() time.Time { return time.Now().UTC() }

type VolcError struct {
	HTTP      int
	Code      int
	Message   string
	Retryable bool
}

func (e *VolcError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("volc code %d", e.Code)
}

type volcEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type volcData struct {
	TaskID string   `json:"task_id"`
	Status string   `json:"status"`
	URLs   []string `json:"image_urls"`
	Binary []string `json:"binary_data_base64"`
}

// ImageInput is the normalized image request sent to Jimeng 4.0.
// Binary is raw base64 (no data: prefix) for local reference files.
type ImageInput struct {
	ReqKey    string
	Prompt    string
	ImageURLs []string
	Binary    []string
	Width     int
	Height    int
	N         int
}

// GenerateImage submits a Jimeng task and polls until it finishes or ctx ends.
// The credential is an Access Key ID and a Secret Access Key, signed as Volcengine HMAC-SHA256.
func GenerateImage(ctx context.Context, httpClient *http.Client, baseURL, credential string, in ImageInput) ([]string, error) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	reqKey := strings.TrimSpace(in.ReqKey)
	if reqKey == "" {
		reqKey = jimengKey
	}
	body := map[string]any{
		"req_key":      reqKey,
		"prompt":       in.Prompt,
		"force_single": in.N <= 1,
	}
	if len(in.ImageURLs) > 0 {
		body["image_urls"] = in.ImageURLs
	}
	if len(in.Binary) > 0 {
		body["binary_data_base64"] = in.Binary
	}
	if in.Width > 0 && in.Height > 0 {
		body["width"] = in.Width
		body["height"] = in.Height
	}
	var taskID string
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, time.Duration(attempt)*200*time.Millisecond); err != nil {
				return nil, err
			}
		}
		env, raw, err := postVolc(ctx, httpClient, baseURL, credential, volcSubmit, body)
		if err != nil {
			return nil, err
		}
		if env.Code != 10000 {
			ve := classifyVolc(env.Code, env.Message)
			last = ve
			if ve.Retryable {
				continue
			}
			return nil, ve
		}
		var data volcData
		if len(raw) > 0 && string(raw) != "null" {
			_ = json.Unmarshal(raw, &data)
		}
		taskID = strings.TrimSpace(data.TaskID)
		if taskID == "" {
			return nil, &VolcError{HTTP: http.StatusBadGateway, Code: env.Code, Message: "上游没有返回 task_id"}
		}
		break
	}
	if taskID == "" {
		if last != nil {
			return nil, last
		}
		return nil, &VolcError{HTTP: http.StatusBadGateway, Message: "上游没有返回 task_id"}
	}
	query := map[string]any{
		"req_key":  reqKey,
		"task_id":  taskID,
		"req_json": `{"return_url":true}`,
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		env, raw, err := postVolc(ctx, httpClient, baseURL, credential, volcQuery, query)
		if err != nil {
			return nil, err
		}
		if env.Code != 10000 {
			return nil, classifyVolc(env.Code, env.Message)
		}
		var data volcData
		if len(raw) == 0 || string(raw) == "null" {
			return nil, &VolcError{HTTP: http.StatusBadGateway, Code: env.Code, Message: "上游没有返回结果"}
		}
		if err := json.Unmarshal(raw, &data); err != nil {
			return nil, &VolcError{HTTP: http.StatusBadGateway, Message: "上游结果无法解析"}
		}
		switch data.Status {
		case "done":
			out := append([]string{}, data.URLs...)
			for _, b64 := range data.Binary {
				if strings.TrimSpace(b64) == "" {
					continue
				}
				out = append(out, "data:image/png;base64,"+b64)
			}
			if len(out) == 0 {
				return nil, &VolcError{HTTP: http.StatusBadGateway, Message: "任务完成但没有图片"}
			}
			return out, nil
		case "in_queue", "generating", "":
			if err := sleepCtx(ctx, PollEvery); err != nil {
				return nil, err
			}
		case "not_found", "expired":
			return nil, &VolcError{HTTP: http.StatusBadGateway, Message: "任务不存在或已过期"}
		default:
			return nil, &VolcError{HTTP: http.StatusBadGateway, Message: "未知任务状态 " + data.Status}
		}
	}
}

func postVolc(ctx context.Context, httpClient *http.Client, baseURL, credential, action string, body any) (volcEnvelope, json.RawMessage, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return volcEnvelope{}, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, volcActionURL(baseURL, action), bytes.NewReader(raw))
	if err != nil {
		return volcEnvelope{}, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	ak, sk, ok := splitVolcCredential(credential)
	if strings.TrimSpace(credential) != "" && !ok {
		return volcEnvelope{}, nil, &VolcError{HTTP: http.StatusBadRequest, Message: "即梦渠道要填两行密钥：第一行 Access Key ID，第二行 Secret Access Key。现在只存了一个密钥，无法签名。"}
	}
	if ok {
		signVolc(req, raw, ak, sk, volcNow())
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return volcEnvelope{}, nil, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return volcEnvelope{}, nil, err
	}
	var env volcEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		if msg := volcMetaMessage(payload); msg != "" {
			return volcEnvelope{}, nil, &VolcError{HTTP: http.StatusBadGateway, Message: msg}
		}
		return volcEnvelope{}, nil, &VolcError{HTTP: http.StatusBadGateway, Message: "上游响应不是 JSON"}
	}
	if env.Code == 0 && strings.TrimSpace(env.Message) == "" {
		if msg := volcMetaMessage(payload); msg != "" {
			return volcEnvelope{}, nil, &VolcError{HTTP: statusFromUpstream(resp.StatusCode), Message: msg}
		}
	}
	if env.Code != 10000 {
		return env, nil, nil
	}
	return env, env.Data, nil
}

func statusFromUpstream(code int) int {
	if code >= 400 && code <= 599 {
		return code
	}
	return http.StatusBadGateway
}

func volcMetaMessage(payload []byte) string {
	var wrap struct {
		ResponseMetadata struct {
			Error struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
		} `json:"ResponseMetadata"`
	}
	if json.Unmarshal(payload, &wrap) != nil {
		return ""
	}
	msg := strings.TrimSpace(wrap.ResponseMetadata.Error.Message)
	code := strings.TrimSpace(wrap.ResponseMetadata.Error.Code)
	if msg == "" {
		return ""
	}
	if code != "" {
		return code + ": " + msg
	}
	return msg
}

func splitVolcCredential(raw string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	if strings.HasPrefix(raw, "{") {
		var obj struct {
			AccessKeyID     string `json:"access_key_id"`
			SecretAccessKey string `json:"secret_access_key"`
			AK              string `json:"ak"`
			SK              string `json:"sk"`
		}
		if json.Unmarshal([]byte(raw), &obj) == nil {
			ak := firstText(obj.AccessKeyID, obj.AK)
			sk := firstText(obj.SecretAccessKey, obj.SK)
			if ak != "" && sk != "" {
				return ak, sk, true
			}
		}
	}
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if strings.Contains(raw, "\n") {
		var lines []string
		for _, line := range strings.Split(raw, "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				lines = append(lines, line)
			}
		}
		if len(lines) >= 2 {
			return lines[0], lines[1], true
		}
	}
	if i := strings.Index(raw, ":"); i > 0 && strings.HasPrefix(raw[:i], "AK") {
		ak := strings.TrimSpace(raw[:i])
		sk := strings.TrimSpace(raw[i+1:])
		if ak != "" && sk != "" {
			return ak, sk, true
		}
	}
	return "", "", false
}

func firstText(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func signVolc(req *http.Request, body []byte, ak, sk string, now time.Time) {
	now = now.UTC()
	stamp := now.Format("20060102T150405Z")
	day := now.Format("20060102")
	payloadHash := sha256Hex(body)
	host := req.URL.Host
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Date", stamp)
	req.Header.Set("X-Content-Sha256", payloadHash)
	signedHeaders := "content-type;host;x-content-sha256;x-date"
	canonicalHeaders := "content-type:application/json\n" +
		"host:" + host + "\n" +
		"x-content-sha256:" + payloadHash + "\n" +
		"x-date:" + stamp + "\n"
	canonical := strings.Join([]string{
		req.Method,
		"/",
		req.URL.RawQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	scope := day + "/cn-north-1/cv/request"
	stringToSign := strings.Join([]string{
		"HMAC-SHA256",
		stamp,
		scope,
		sha256Hex([]byte(canonical)),
	}, "\n")
	key := hmacSHA256([]byte(sk), day)
	key = hmacSHA256(key, "cn-north-1")
	key = hmacSHA256(key, "cv")
	key = hmacSHA256(key, "request")
	sig := hex.EncodeToString(hmacSHA256(key, stringToSign))
	req.Header.Set("Authorization", fmt.Sprintf(
		"HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		ak, scope, signedHeaders, sig,
	))
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte(data))
	return m.Sum(nil)
}

func volcActionURL(baseURL, action string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "https://visual.volcengineapi.com?Action=" + action + "&Version=" + volcVersion
	}
	u.Path = "/"
	q := url.Values{}
	q.Set("Action", action)
	q.Set("Version", volcVersion)
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String()
}

func classifyVolc(code int, message string) *VolcError {
	out := &VolcError{Code: code, Message: message}
	switch code {
	case 50411, 50412, 50413, 50518:
		out.HTTP = http.StatusForbidden
	case 50511, 50519:
		out.HTTP = http.StatusForbidden
		out.Retryable = true
	case 50429, 50430:
		out.HTTP = http.StatusTooManyRequests
		out.Retryable = true
	case 50500, 50501:
		out.HTTP = http.StatusBadGateway
	default:
		out.HTTP = http.StatusBadGateway
	}
	if out.Message == "" {
		out.Message = fmt.Sprintf("上游错误 %d", code)
	}
	return out
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// RatioSize maps a page ratio to the documented 2K width and height.
func RatioSize(size string) (int, int, bool) {
	switch strings.TrimSpace(size) {
	case "", "auto":
		return 0, 0, true
	case "1:1":
		return 2048, 2048, true
	case "3:2":
		return 2496, 1664, true
	case "4:3":
		return 2304, 1728, true
	case "16:9":
		return 2560, 1440, true
	case "9:16":
		return 1440, 2560, true
	case "3:4":
		return 1728, 2304, true
	case "21:9":
		return 3024, 1296, true
	default:
		return 0, 0, false
	}
}
