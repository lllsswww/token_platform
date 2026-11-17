package controlplane

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"token_system/internal/auth"
	"token_system/internal/redact"

	"github.com/gin-gonic/gin"
)

// provisioning jobs name the cluster the platform placed the order in. A
// tenant never reads that name, in any field; the platform reads all of it.
func TestTenantNeverReadsClusterNamesOfAJob(t *testing.T) {
	provNamed = true
	t.Cleanup(func() { provNamed = false })

	tid := int64(9)
	tenant := provServer(t, auth.DataScope{Type: "tenant", TenantID: &tid})
	for _, path := range []string{"/api/v1/provisioning", "/api/v1/provisioning/job-9"} {
		code, body := tenant(path)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d body %v", path, code, body)
		}
		raw := mustJSON(t, body)
		if strings.Contains(raw, "secret-cluster") || strings.Contains(raw, "cluster_ref") || strings.Contains(raw, redact.DetailMark) {
			t.Fatalf("%s: a tenant can read the cluster: %s", path, raw)
		}
		if !strings.Contains(raw, "没有任何集群能提供存储。") {
			t.Fatalf("%s: the public part of the reason is gone: %s", path, raw)
		}
		if !strings.Contains(raw, `\"gpu_count\":4`) && !strings.Contains(raw, `"gpu_count":4`) {
			t.Fatalf("%s: the plan lost more than the cluster: %s", path, raw)
		}
	}

	platform := provServer(t, auth.DataScope{Type: "platform"})
	code, body := platform("/api/v1/provisioning/job-9")
	if code != http.StatusOK {
		t.Fatalf("platform status %d", code)
	}
	if body["cluster_ref"] != "secret-cluster" || !strings.Contains(mustJSON(t, body), "集群 secret-cluster 缺 存储") {
		t.Fatalf("the platform must keep the detail: %v", body)
	}
}

func TestErrorTextForTenantsDropsPlatformDetail(t *testing.T) {
	msg := "没有任何集群能提供存储。" + redact.DetailMark + "集群 secret-cluster 缺 存储"
	tid := int64(9)
	for _, tc := range []struct {
		scope auth.DataScope
		want  bool // detail visible
	}{
		{auth.DataScope{Type: "tenant", TenantID: &tid}, false},
		{auth.DataScope{Type: "platform"}, true},
	} {
		get := errorServer(t, tc.scope, msg)
		code, body := get()
		if code != http.StatusBadRequest {
			t.Fatalf("status %d", code)
		}
		got, _ := body["error"].(string)
		if tc.want != strings.Contains(got, "secret-cluster") {
			t.Fatalf("scope %s: detail visible=%v, want %v: %q", tc.scope.Type, !tc.want, tc.want, got)
		}
		if body["code"] != "NO_JOINT_CLUSTER" {
			t.Fatalf("the code must survive: %v", body)
		}
	}
}

// errorServer mounts one route that fails with a catalog error, behind the
// identity of the given scope.
func errorServer(t *testing.T, scope auth.DataScope, msg string) func() (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ctxIdentity, auth.Identity{User: auth.UserInfo{ID: 1, Name: "x"}, DataScope: scope})
		c.Next()
	})
	r.GET("/fail", func(c *gin.Context) {
		failErrCode(c, http.StatusBadRequest, msg, "NO_JOINT_CLUSTER")
	})
	return func() (int, map[string]any) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/fail", nil))
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
