package controlplane

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

func TestProviderCatalogChecked(t *testing.T) {
	if len(providerCatalog) == 0 {
		t.Fatal("empty catalog")
	}
	for _, p := range providerCatalog {
		if p.Code == "spark" {
			t.Fatal("spark has no documented lightweight GET")
		}
		if p.Code == "" || p.Name == "" || p.Site == "" || p.DocURL == "" || p.CheckedOn != providerCheckedOn {
			t.Fatalf("incomplete template %+v", p)
		}
		if strings.HasSuffix(p.BaseURL, "/") {
			t.Fatalf("%s base url has a trailing slash", p.Code)
		}
		if !strings.HasPrefix(p.BaseURL, "https://") {
			t.Fatalf("%s base %s", p.Code, p.BaseURL)
		}
		if p.ProbeURL != "" && !strings.HasPrefix(p.ProbeURL, "https://") {
			t.Fatalf("%s probe %s", p.Code, p.ProbeURL)
		}
	}
	if _, ok := providerByCode("spark"); ok {
		t.Fatal("spark must stay out of the catalog")
	}
	hy, ok := providerByCode("hunyuan")
	if !ok || !strings.Contains(hy.BaseURL, "tokenhub.tencentmaas.com/v1") {
		t.Fatalf("hunyuan base %s", hy.BaseURL)
	}
	pg, ok := providerByCode("pangu")
	if !ok || pg.AddressEditable || !strings.Contains(pg.BaseURL, "/openai/v1") || pg.ProbeURL != "https://api.modelarts-maas.com/v2/models" {
		t.Fatalf("pangu %+v", pg)
	}
	if len(pg.Models) == 0 || len(pg.Models) > 5 {
		t.Fatalf("pangu models %v", pg.Models)
	}
}

func TestConnectRejectsEmptyCredential(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/connect", (&Server{}).connectChannel)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/connect", strings.NewReader(`{"provider_code":"deepseek","credential":"  ","models":[{"id":"deepseek-chat"}]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "请填写密钥") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestProviderConflictIs400(t *testing.T) {
	status, ok := providerWriteStatus(store.ErrProviderExists)
	if !ok || status != http.StatusBadRequest {
		t.Fatalf("status %d ok %v", status, ok)
	}
	if _, ok := providerWriteStatus(errors.New("Error 1062: Duplicate entry")); ok {
		t.Fatal("a raw database error must not be treated as success; CreateChannel wraps it first")
	}
}

func TestArkRequiresUpstream(t *testing.T) {
	tpl, _ := providerByCode("ark")
	gotDefault, err := normalizeProviderModels(tpl, []providerModelIn{{ID: "doubao"}})
	if err != nil || gotDefault[0].Upstream != "doubao" {
		t.Fatalf("empty upstream equals the typed name: %v %+v", err, gotDefault)
	}
	gotEmpty, err := normalizeProviderModels(tpl, nil)
	if err != nil || len(gotEmpty) != 0 {
		t.Fatalf("empty ark models stay on the mapping page: %v %+v", err, gotEmpty)
	}
	got, err := normalizeProviderModels(tpl, []providerModelIn{{ID: "doubao", Upstream: "ep-abc"}})
	if err != nil || got[0].ID != "doubao" || got[0].Upstream != "ep-abc" {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestUpstreamDefaultsToIDAndKeepsSlash(t *testing.T) {
	tpl, _ := providerByCode("siliconflow")
	got, err := normalizeProviderModels(tpl, []providerModelIn{{ID: "deepseek-ai/DeepSeek-V3"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].ID != "deepseek-ai/DeepSeek-V3" || got[0].Upstream != got[0].ID {
		t.Fatalf("%+v", got[0])
	}
	free, err := normalizeProviderModels(tpl, []providerModelIn{{ID: "my-typed-model"}})
	if err != nil || free[0].ID != "my-typed-model" || free[0].Upstream != "my-typed-model" {
		t.Fatalf("typed names are not limited to the template list: %v %+v", err, free)
	}
	if strings.Contains(got[0].ID, " ") {
		t.Fatal("slash id was rewritten")
	}
}

func TestProviderChannelUsesTemplate(t *testing.T) {
	tpl, _ := providerByCode("deepseek")
	ch, err := providerChannelFields(tpl, "", "enabled", "https://evil.example/v9")
	if err != nil {
		t.Fatal(err)
	}
	if ch.BaseURL != tpl.BaseURL || ch.TimeoutMs != 0 || ch.ChannelType != "openai_compat" || ch.ProviderCode != "deepseek" {
		t.Fatalf("%+v", ch)
	}
	if len(ch.ExtraHeaders) != 0 || len(ch.BreakerPolicy) != 0 {
		t.Fatalf("headers %v breaker %s", ch.ExtraHeaders, ch.BreakerPolicy)
	}
	if ch.HealthPath != "https://api.deepseek.com/models" {
		t.Fatalf("probe %s", ch.HealthPath)
	}
	if ch.Name != tpl.Name {
		t.Fatalf("name %s", ch.Name)
	}
	changes, _ := planRouteSync(nil, []providerModelIn{{ID: "deepseek-chat", Upstream: "deepseek-chat"}}, tpl)
	if len(changes) != 1 || changes[0].Op != "create" || changes[0].Upstream != "deepseek-chat" {
		t.Fatalf("%+v", changes)
	}
}

func TestRouteSyncThreeRules(t *testing.T) {
	tpl, _ := providerByCode("zhipu")
	id := tpl.Models[0]
	existing := []store.ModelRoute{
		{ID: 1, PublicModel: id, UpstreamModel: id, Status: "enabled", TenantID: 0},
		{ID: 2, PublicModel: tpl.Models[1], UpstreamModel: "renamed-on-route-page", Status: "enabled"},
		{ID: 3, PublicModel: "only-on-route-page", UpstreamModel: "x", Status: "enabled"},
		{ID: 4, PublicModel: id, UpstreamModel: id, Status: "enabled", TenantID: 9},
	}
	changes, notices := planRouteSync(existing, []providerModelIn{{ID: tpl.Models[2], Upstream: tpl.Models[2]}}, tpl)
	disabled := map[int64]bool{}
	var created routeChange
	for _, c := range changes {
		if c.Op == "create" {
			created = c
		}
		if c.Op == "disable" {
			disabled[c.ID] = true
		}
	}
	if created.PublicModel != tpl.Models[2] || created.Upstream != tpl.Models[2] {
		t.Fatalf("missing create %+v", changes)
	}
	if !disabled[1] || !disabled[2] || !disabled[3] {
		t.Fatalf("rows left off the form should disable, got %+v", changes)
	}
	for _, c := range changes {
		if c.ID == 4 {
			t.Fatalf("must not touch tenant route: %+v", c)
		}
	}
	if len(notices) != 0 {
		t.Fatalf("notices %v", notices)
	}
	_, notices = planRouteSync(existing, []providerModelIn{{ID: id, Upstream: "typed-differently"}}, tpl)
	if len(notices) != 1 || !strings.Contains(notices[0], "映射页") {
		t.Fatalf("changed upstream stays on the mapping page: %v", notices)
	}
}

func TestSharedModelStaysSuccessData(t *testing.T) {
	hits := sharedPublic([]store.ModelRoute{
		{PublicModel: "qwen-plus", ChannelID: 2, ChannelName: "已有GLM", Status: "enabled"},
		{PublicModel: "qwen-plus", ChannelID: 8, ChannelName: "本渠道", Status: "enabled"},
	}, 8, []string{"qwen-plus"})
	if len(hits) != 1 || len(hits[0].Channels) != 1 || hits[0].Channels[0] != "已有GLM" {
		t.Fatalf("%+v", hits)
	}
}
