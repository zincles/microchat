package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"microchat/internal/chat"
	"microchat/internal/config"
	"microchat/internal/model"
)

func TestStartSessionCreatesAndAcceptsFirstMessage(t *testing.T) {
	box := newDummySandbox(t)
	body := `{"session":{"id":"01a00000-0000-7000-8000-0000000000a1","title":"单请求首发"},"content":"第一句"}`
	recorder := call(box.server, "POST", "/api/v1/sessions/start", body)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("首发该 202，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Session  model.Session `json:"session"`
		Accepted chat.Accepted `json:"accepted"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Session.ID != "01a00000-0000-7000-8000-0000000000a1" || response.Session.Title != "单请求首发" {
		t.Fatalf("响应缺会话信息：%+v", response.Session)
	}
	if response.Accepted.User == nil || response.Accepted.User.Content != "第一句" || response.Accepted.Turn.MessageID == nil {
		t.Fatalf("响应缺首条消息或生成回执：%+v", response.Accepted)
	}
	if duplicate := call(box.server, "POST", "/api/v1/sessions/start", body); duplicate.Code != http.StatusConflict {
		t.Fatalf("重复会话 ID 应返回 409：%d %s", duplicate.Code, duplicate.Body.String())
	}
	box.path = "/api/v1/sessions/" + response.Session.ID
	box.waitPhase(t, response.Session.ID, "idle")
	messages, err := box.store.ListMessages(response.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[0].Role != model.RoleUser || messages[0].Content != "第一句" || messages[1].Role != model.RoleAssistant {
		t.Fatalf("会话历史未完整落地：%+v", messages)
	}
}

func TestStartSessionValidatesBeforeCreating(t *testing.T) {
	box := newDummySandbox(t)
	before, err := box.store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	recorder := call(box.server, "POST", "/api/v1/sessions/start", `{"session":{"title":"不能留下"},"content":" "}`)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("空内容该 422，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	after, err := box.store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("参数校验失败前不该创建会话：before=%d after=%d", len(before), len(after))
	}
}

func TestStartSessionCleansUpAfterPreparationFailure(t *testing.T) {
	box := newDummySandbox(t)
	if err := config.SaveJSON(box.server.paths.Config("providers.json"), mustJSON(t, `{"providers":[{"id":"broken","vendor":"openai","local_tool_provider":"missing"}]}`)); err != nil {
		t.Fatal(err)
	}
	const id = "01a00000-0000-7000-8000-0000000000a1"
	recorder := call(box.server, "POST", "/api/v1/sessions/start", `{"session":{"id":"`+id+`","provider":"broken","model":"gpt-4o"},"content":"第一句"}`)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("装配失败应返回 500：%d %s", recorder.Code, recorder.Body.String())
	}
	if status := call(box.server, "GET", "/api/v1/sessions/"+id+"/status", ""); status.Code != http.StatusNotFound {
		t.Fatalf("装配失败后仍可读取会话：%d %s", status.Code, status.Body.String())
	}
}
