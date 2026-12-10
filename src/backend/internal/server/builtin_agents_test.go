package server

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"microchat/internal/config"
	"microchat/internal/model"
)

func TestBuiltinAgentCatalogAndCopy(t *testing.T) {
	box := newDummySandbox(t)
	get := call(box.server, http.MethodGet, "/api/v1/agents", "")
	catalog := decodeBody[agentsView](t, get)
	if len(catalog.Agents) != 2 || catalog.Agents[0].ID != "default" || catalog.Agents[1].ID != "roleplayer" {
		t.Fatalf("内置智能体目录：%s", get.Body.String())
	}
	for _, entry := range catalog.Agents {
		if !entry.Builtin || entry.Hidden {
			t.Fatalf("%s 应标记为可用的内置智能体", entry.ID)
		}
		path := "/api/v1/agents/" + entry.ID
		for _, method := range []string{http.MethodPatch, http.MethodDelete} {
			if rec := call(box.server, method, path, `{"name":"改名","make_default":true}`); rec.Code != http.StatusBadRequest {
				t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body.String())
			}
		}
	}

	events, unsubscribe := box.server.live.Subscribe()
	defer unsubscribe()
	rp := catalog.Agents[1].Agent
	if rp.Name != "RolePlayer" || rp.PrependState == nil || !*rp.PrependState || len(rp.Abilities) != 2 {
		t.Fatalf("RolePlayer 能力未迁入：%+v", rp)
	}
	if !reflect.DeepEqual(rp.Segments, []string{config.StateLangSyntaxSegmentID, config.StateLangRolePlaySegmentID}) {
		t.Fatalf("RolePlayer 应按顺序引用语法与使用说明：%v", rp.Segments)
	}
	title, compact := rp.Abilities["title"], rp.Abilities["compact"]
	if title.Enabled == nil || !*title.Enabled || compact.Enabled == nil || !*compact.Enabled ||
		!reflect.DeepEqual(compact.Segments, []string{config.CompactRPTemplateSegmentID}) {
		t.Fatalf("RolePlayer 起标题或压缩配置发生变化：%+v", rp.Abilities)
	}
	var hiddenTag string
	for _, hidden := range []bool{true, false, true} {
		body := `{"hidden":false}`
		if hidden {
			body = `{"hidden":true}`
		}
		vis := call(box.server, http.MethodPut, "/api/v1/agents/roleplayer/visibility", body)
		if vis.Code != http.StatusOK || vis.Body.Len() != 0 {
			t.Fatalf("设置可见性 = %d %s", vis.Code, vis.Body.String())
		}
		select {
		case event := <-events:
			if event.Name != "agents_changed" {
				t.Fatalf("可见性事件：%+v", event)
			}
		default:
			t.Fatal("缺少可见性变更事件")
		}
		oldTag := get.Header().Get("ETag")
		req := httptest.NewRequest(http.MethodGet, "/api/v1/agents", nil)
		req.Header.Set("If-None-Match", oldTag)
		get = httptest.NewRecorder()
		box.server.Handler().ServeHTTP(get, req)
		row := decodeBody[agentsView](t, get).Agents[1]
		if get.Code != http.StatusOK || !row.Builtin || row.Hidden != hidden || get.Header().Get("ETag") == oldTag {
			t.Fatalf("可见性未进入目录快照：%d hidden=%t tag=%q", get.Code, row.Hidden, get.Header().Get("ETag"))
		}
		if hidden && hiddenTag != "" && hiddenTag != get.Header().Get("ETag") {
			t.Fatal("相同快照应有相同 ETag")
		}
		if hidden {
			hiddenTag = get.Header().Get("ETag")
		}
	}

	copied := call(box.server, http.MethodPost, "/api/v1/agents/roleplayer/copy", "")
	if copied.Code != http.StatusCreated {
		t.Fatalf("复制隐藏的助手 = %d %s", copied.Code, copied.Body.String())
	}
	copy := decodeBody[agentView](t, copied)
	if id, err := uuid.Parse(copy.ID); err != nil || id.Version() != 7 || copy.Builtin || copy.Hidden {
		t.Fatalf("副本应是独立的自定义 UUIDv7：%+v", copy)
	}
	rp.ID = copy.ID
	rp.Name += "（副本）"
	if !reflect.DeepEqual(copy.Agent, rp) {
		t.Fatal("副本与内置定义不一致")
	}
	for _, id := range []string{"default", "roleplayer"} {
		if rec := call(box.server, http.MethodPatch, "/api/v1/agents/"+copy.ID, `{"new_id":"`+id+`"}`); rec.Code != http.StatusConflict {
			t.Fatalf("保留 ID %s = %d %s", id, rec.Code, rec.Body.String())
		}
	}
	if rec := call(box.server, http.MethodPatch, "/api/v1/agents/"+copy.ID, `{"system_prompt":"副本的提示词"}`); rec.Code != http.StatusOK {
		t.Fatalf("编辑副本 = %d %s", rec.Code, rec.Body.String())
	}
	persisted, err := config.LoadAgents(box.server.paths)
	if err != nil || len(persisted.Agents) != 1 || persisted.Agents[0].ID != copy.ID || persisted.Agents[0].SystemPrompt != "副本的提示词" || !reflect.DeepEqual(persisted.HiddenBuiltinAgents, []string{"roleplayer"}) {
		t.Fatalf("文件应只保存自定义定义及隐藏 ID：%+v, %v", persisted, err)
	}
	if builtin, ok := persisted.Resolve("roleplayer"); !ok || builtin.SystemPrompt != rp.SystemPrompt {
		t.Fatal("编辑副本改动了内置定义")
	}
}

func TestHiddenBuiltinStillWorksInExistingSessions(t *testing.T) {
	box := newDummySandbox(t)
	created := call(box.server, http.MethodPost, "/api/v1/sessions", `{"agent_id":"roleplayer"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("建 RP 会话 = %d %s", created.Code, created.Body.String())
	}
	rp := decodeBody[model.Session](t, created)
	path := "/api/v1/sessions/" + rp.ID
	if _, err := box.store.InsertMessage(model.Message{ID: messageID(1), SessionID: rp.ID, Role: model.RoleAssistant, Content: "进入森林。\n<state>\n位置=森林\n</state>"}); err != nil {
		t.Fatal(err)
	}
	if rec := call(box.server, http.MethodPut, "/api/v1/agents/roleplayer/visibility", `{"hidden":true}`); rec.Code != http.StatusOK {
		t.Fatalf("隐藏 RP = %d %s", rec.Code, rec.Body.String())
	}
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/sessions", `{"agent_id":"roleplayer"}`},
		{http.MethodPost, "/api/v1/outgoing", `{"agent_id":"roleplayer","content":"继续"}`},
		{http.MethodPatch, box.path, `{"agent_id":"roleplayer"}`},
		{http.MethodPut, "/api/v1/config/defaults", `{"agent":"roleplayer"}`},
	} {
		rec := call(box.server, req.method, req.path, req.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "已隐藏") {
			t.Fatalf("%s %s = %d %s", req.method, req.path, rec.Code, rec.Body.String())
		}
	}
	got := call(box.server, http.MethodPost, path+"/outgoing", `{"content":"继续"}`)
	if got.Code != http.StatusOK {
		t.Fatalf("隐藏助手的会话预演 = %d %s", got.Code, got.Body.String())
	}
	payload := decodeBody[struct {
		Body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		} `json:"body"`
	}](t, got)
	messages := payload.Body.Messages
	if len(messages) != 3 || messages[0].Role != "system" || !strings.HasPrefix(messages[0].Content, "# SYSTEM PROMPT") ||
		messages[2].Role != "user" || messages[2].Content != "<current_state>\n位置 = 森林\n</current_state>\n\n继续" {
		t.Fatal("现有会话应继续使用隐藏助手的提示词并将当前状态注入用户消息")
	}
	var lastSegmentEnd int
	for _, id := range []string{config.StateLangSyntaxSegmentID, config.StateLangRolePlaySegmentID} {
		segment, ok := config.BuiltinSegmentByID(id)
		text := strings.TrimSpace(segment.Text)
		if !ok || text == "" || strings.Count(messages[0].Content, text) != 1 {
			t.Fatalf("出站系统提示词应包含完整片段 %q 一次", id)
		}
		offset := strings.Index(messages[0].Content, text)
		if offset < lastSegmentEnd {
			t.Fatalf("片段 %q 顺序错误", id)
		}
		lastSegmentEnd = offset + len(text)
	}
	if messages[1].Role != "assistant" || messages[1].Content != "进入森林。" ||
		!strings.HasSuffix(messages[0].Content, "\n\n当前变量:\n  位置 = 森林") {
		t.Fatal("历史状态块应从出站正文剔除，当前变量应只来自已存消息正文")
	}
	if rec := call(box.server, http.MethodPatch, path, `{"agent_id":"roleplayer","title":"仍可编辑"}`); rec.Code != http.StatusOK {
		t.Fatalf("已有会话保留隐藏助手 = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(box.server, http.MethodPost, path+"/copy", ""); rec.Code != http.StatusCreated || decodeBody[model.Session](t, rec).AgentID != rp.AgentID {
		t.Fatalf("复制隐藏助手会话 = %d %s", rec.Code, rec.Body.String())
	}
	imported := call(box.server, http.MethodPost, "/api/v1/sessions/import-json", `{"version":2,"agent_id":"roleplayer","messages":[{"role":"user","content":"继续"}]}`)
	if imported.Code != http.StatusCreated {
		t.Fatalf("导入隐藏助手会话 = %d %s", imported.Code, imported.Body.String())
	}
	result := decodeBody[struct {
		Session      model.Session `json:"session"`
		AgentMissing bool          `json:"agent_missing"`
	}](t, imported)
	if result.Session.AgentID != rp.AgentID || result.AgentMissing {
		t.Fatalf("导入应保留隐藏助手引用：%+v", result)
	}
	unknown := call(box.server, http.MethodPost, "/api/v1/sessions", `{"agent_id":"unknown"}`)
	if unknown.Code != http.StatusCreated || decodeBody[model.Session](t, unknown).AgentID != "unknown" {
		t.Fatalf("未知软引用原有行为改变 = %d %s", unknown.Code, unknown.Body.String())
	}
}

func TestBuiltinAgentVisibilityProtectsEffectiveDefault(t *testing.T) {
	box := newDummySandbox(t)
	for _, id := range []string{"default", "roleplayer"} {
		if id == "roleplayer" {
			if rec := call(box.server, http.MethodPut, "/api/v1/config/defaults", `{"agent":"roleplayer"}`); rec.Code != http.StatusOK {
				t.Fatalf("选择可用的内置默认助手 = %d %s", rec.Code, rec.Body.String())
			}
		}
		rec := call(box.server, http.MethodPut, "/api/v1/agents/"+id+"/visibility", `{"hidden":true}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "对话设置") {
			t.Fatalf("隐藏当前默认 %s = %d %s", id, rec.Code, rec.Body.String())
		}
	}
	custom := call(box.server, http.MethodPost, "/api/v1/agents", `{"name":"唯一自定义"}`)
	if custom.Code != http.StatusCreated {
		t.Fatalf("创建自定义助手 = %d %s", custom.Code, custom.Body.String())
	}
	path := "/api/v1/agents/" + decodeBody[config.Agent](t, custom).ID
	if rec := call(box.server, http.MethodPatch, path, `{"make_default":true}`); rec.Code != http.StatusOK {
		t.Fatalf("设自定义默认 = %d %s", rec.Code, rec.Body.String())
	}
	for _, id := range []string{"default", "roleplayer"} {
		if rec := call(box.server, http.MethodPut, "/api/v1/agents/"+id+"/visibility", `{"hidden":true}`); rec.Code != http.StatusOK {
			t.Fatalf("隐藏非默认 %s = %d %s", id, rec.Code, rec.Body.String())
		}
	}
	if rec := call(box.server, http.MethodDelete, path, ""); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "启用") {
		t.Fatalf("删除唯一可用助手 = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(box.server, http.MethodPut, "/api/v1/agents/roleplayer/visibility", `{"hidden":false}`); rec.Code != http.StatusOK {
		t.Fatalf("恢复内置助手 = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(box.server, http.MethodDelete, path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("删除可替换的默认助手 = %d %s", rec.Code, rec.Body.String())
	}
	created := call(box.server, http.MethodPost, "/api/v1/sessions", `{}`)
	if created.Code != http.StatusCreated || decodeBody[model.Session](t, created).AgentID != "roleplayer" {
		t.Fatalf("删除默认助手后应回退到可用的 RolePlayer = %d %s", created.Code, created.Body.String())
	}
}

func TestHandEditedHiddenDefaultCanBeRepaired(t *testing.T) {
	box := newDummySandbox(t)
	if err := config.SaveJSON(box.server.paths.Config("agents.json"), config.AgentsConfig{
		DefaultAgent: "roleplayer", HiddenBuiltinAgents: []string{"roleplayer"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, req := range []struct{ path, body string }{
		{"/api/v1/sessions", `{}`},
		{"/api/v1/outgoing", `{"content":"继续"}`},
	} {
		if rec := call(box.server, http.MethodPost, req.path, req.body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "对话设置") {
			t.Fatalf("%s 的手写隐藏默认应显式报错 = %d %s", req.path, rec.Code, rec.Body.String())
		}
	}
	if rec := call(box.server, http.MethodPut, "/api/v1/config/defaults", `{"agent":""}`); rec.Code != http.StatusOK {
		t.Fatalf("应能改回可用的默认助手 = %d %s", rec.Code, rec.Body.String())
	}
}
