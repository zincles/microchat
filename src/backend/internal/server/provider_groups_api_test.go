package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"microchat/internal/config"
	"microchat/internal/store"
)

func TestProviderGroupsPreserveChannelsAndModels(t *testing.T) {
	s, st := newProvidersServer(t, `{"providers":[{"id":"responses","vendor":"custom","protocol":"openai-response","base_url":"https://openai.example/v1","api_key":"response-key"},{"id":"gemini","vendor":"custom","protocol":"gemini-generate-content","base_url":"https://gemini.example","api_key":"gemini-key"}]}`)
	for _, id := range []string{"responses", "gemini"} {
		if _, _, _, err := st.RefreshDiscovered(id, []store.Discovered{{UpstreamID: "shared"}}, 1); err != nil {
			t.Fatal(err)
		}
	}
	session, err := st.CreateSession("responses", "shared", "", "已有会话")
	if err != nil {
		t.Fatal(err)
	}
	check := func(code int, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := call(s, method, "/api/v1"+path, body)
		if r.Code != code {
			t.Fatalf("%s %s 得到 %d，期望 %d：%s", method, path, r.Code, code, r.Body)
		}
		return r
	}
	group := decodeBody[config.ProviderGroup](t, check(201, "POST", "/provider-groups", `{"name":"  中转站  ","provider_ids":["responses","gemini"]}`))
	if group.Name != "中转站" || group.ID == "" {
		t.Fatalf("创建组回执：%+v", group)
	}
	models := func() []ModelListItem { return decodeBody[[]ModelListItem](t, check(200, "GET", "/models", "")) }
	items := models()
	if len(items) != 2 || items[0].Provider == items[1].Provider {
		t.Fatalf("同名模型应按实际渠道分别列出：%+v", items)
	}
	for _, model := range items {
		if model.Group == nil || *model.Group != group || model.UpstreamID != "shared" {
			t.Fatalf("模型的渠道组或标识有误：%+v", model)
		}
	}
	path := "/provider-groups/" + group.ID
	check(400, "PATCH", path, `{"parent_id":"other"}`)
	check(422, "PATCH", path, fmt.Sprintf(`{"provider_ids":[%q]}`, group.ID))
	check(422, "PATCH", path, `{"provider_ids":["responses","responses"]}`)
	check(422, "POST", "/provider-groups", `{"name":"中转站"}`)
	check(422, "POST", "/providers", `{"id":"invalid","vendor":"dummy","group_id":"missing"}`)
	created := decodeBody[ProviderView](t, check(201, "POST", "/providers", fmt.Sprintf(`{"id":"third","vendor":"dummy","group_id":%q}`, group.ID)))
	if created.Group == nil || *created.Group != group {
		t.Fatalf("在组内新建渠道回执缺少归属：%+v", created)
	}
	other := decodeBody[config.ProviderGroup](t, check(201, "POST", "/provider-groups", `{"name":"第二组","provider_ids":["gemini"]}`))
	check(200, "PATCH", path, `{"name":"统一网关","provider_ids":["responses"]}`)
	// 渠道改名与回滚都要保留目录和成员关系。
	check(200, "PATCH", "/providers/third", `{"new_id":"third-renamed"}`)
	if _, _, _, err := st.RefreshDiscovered("occupied", []store.Discovered{{UpstreamID: "shared"}}, 2); err != nil {
		t.Fatal(err)
	}
	check(409, "PATCH", "/providers/responses", `{"new_id":"occupied"}`)
	groups := decodeBody[[]config.ProviderGroup](t, check(200, "GET", "/provider-groups", ""))
	if len(groups) != 2 || groups[0].ID != group.ID || groups[0].Name != "统一网关" {
		t.Fatalf("重命名或回滚后目录不匹配：%+v", groups)
	}
	views := decodeBody[[]ProviderView](t, check(200, "GET", "/providers", ""))
	if len(views) != 3 || views[0].Group == nil || views[0].Group.ID != group.ID || views[1].Group == nil || *views[1].Group != other || views[2].Group != nil {
		t.Fatalf("移入、移出和回滚后归属不匹配：%+v", views)
	}
	check(204, "DELETE", path, "")
	check(204, "DELETE", "/provider-groups/"+other.ID, "")
	for _, model := range models() {
		if model.Group != nil {
			t.Fatalf("解散后模型仍有组：%+v", model)
		}
	}
	for _, spec := range []struct{ id, key string }{{"responses", "response-key"}, {"gemini", "gemini-key"}} {
		key := check(200, "GET", "/providers/"+spec.id+"/api-key", "")
		if !strings.Contains(key.Body.String(), spec.key) {
			t.Fatalf("渠道 %q 的密钥受分组影响", spec.id)
		}
		if row, err := st.GetModel(spec.id, "shared"); err != nil || row == nil {
			t.Fatalf("实际渠道 %q 的模型丢失：%v", spec.id, err)
		}
	}
	if current, err := st.GetSession(session.ID); err != nil || current.Provider != "responses" || current.Model != "shared" {
		t.Fatalf("已有会话的渠道或模型被改变：%+v %v", current, err)
	}
	if got := check(200, "GET", "/provider-groups", ""); !json.Valid(got.Body.Bytes()) || got.Body.String() != "[]" {
		t.Fatalf("空目录应为数组：%s", got.Body)
	}
}
