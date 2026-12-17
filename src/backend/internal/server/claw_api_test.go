package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"microchat/internal/claw"
	"microchat/internal/config"
	"microchat/internal/model"
)

func waitClawIdle(t *testing.T, server *Server, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !server.chat.Status(sessionID).Phase.IsBusy() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Claw 会话 %s 一直没结束", sessionID)
}

func TestClawLifecycleWorkspaceWakeAndWebhook(t *testing.T) {
	st, paths := newTestStore(t)
	if err := config.SaveJSON(paths.Config("providers.json"), mustJSON(t, `{"providers":[{"id":"dummy","vendor":"dummy"}]}`)); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, st, paths)

	created := call(server, http.MethodPost, "/api/v1/claws", `{"name":"阿爪","description":"长期助手"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("创建 Claw 失败：%d %s", created.Code, created.Body.String())
	}
	claw := decodeBody[model.Claw](t, created)
	if claw.ID == "" || claw.SessionID == "" || claw.Name != "阿爪" || claw.WebhookToken == "" || claw.ScheduleMinutes != 60 {
		t.Fatalf("Claw = %+v", claw)
	}
	if sessions := decodeBody[[]model.SessionView](t, call(server, http.MethodGet, "/api/v1/sessions", "")); len(sessions) != 0 {
		t.Fatalf("Claw 的隐藏会话不该出现在普通会话列表：%+v", sessions)
	}

	// 默认工作区与文件读写。
	files := decodeBody[[]model.ClawFile](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace", ""))
	if len(files) < 2 || files[0].Name != "AGENTS.md" || files[1].Name != "MEMORY.md" {
		t.Fatalf("默认工作区文件 = %+v", files)
	}
	written := call(server, http.MethodPut, "/api/v1/claws/"+claw.ID+"/workspace/notes.md", `{"content":"记住这句话"}`)
	if written.Code != http.StatusOK {
		t.Fatalf("写工作区文件失败：%d %s", written.Code, written.Body.String())
	}
	read := decodeBody[map[string]string](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace/notes.md", ""))
	if read["content"] != "记住这句话" {
		t.Fatalf("工作区读回 = %+v", read)
	}
	duplicate := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace/notes.md", `{"content":"覆盖"}`)
	if duplicate.Code != http.StatusConflict {
		t.Fatalf("新建同名文件应 409：%d %s", duplicate.Code, duplicate.Body.String())
	}
	read = decodeBody[map[string]string](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace/notes.md", ""))
	if read["content"] != "记住这句话" {
		t.Fatalf("新建同名文件不能覆盖已有内容：%+v", read)
	}
	createdFile := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace/new.md", `{"content":""}`)
	if createdFile.Code != http.StatusCreated {
		t.Fatalf("新建工作区文件失败：%d %s", createdFile.Code, createdFile.Body.String())
	}
	badName := call(server, http.MethodPut, "/api/v1/claws/"+claw.ID+"/workspace/bad%20name", `{"content":"x"}`)
	if badName.Code != http.StatusBadRequest {
		t.Fatalf("非法文件名应 400：%d %s", badName.Code, badName.Body.String())
	}

	// 改配置开启定时唤醒；下一次时间必须推进。
	patched := call(server, http.MethodPatch, "/api/v1/claws/"+claw.ID,
		`{"name":"阿爪二号","description":"已更新","schedule_enabled":true,"schedule_minutes":1,"wake_prompt":"检查待办"}`)
	if patched.Code != http.StatusOK {
		t.Fatalf("更新 Claw 失败：%d %s", patched.Code, patched.Body.String())
	}
	claw = decodeBody[model.Claw](t, patched)
	if claw.Name != "阿爪二号" || !claw.ScheduleEnabled || claw.ScheduleMinutes != 1 || claw.NextWakeAt == 0 || claw.WakePrompt != "检查待办" {
		t.Fatalf("更新后 Claw = %+v", claw)
	}

	// 定时调度：把时间推进到 NextWakeAt 之后，用 dummy 回话。
	server.claws.Tick(context.Background(), time.UnixMilli(claw.NextWakeAt+1000))
	waitClawIdle(t, server, claw.SessionID)
	runs := decodeBody[[]model.ClawRun](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/runs", ""))
	if len(runs) != 1 || runs[0].Source != "schedule" || runs[0].Status != "accepted" || runs[0].Prompt != "检查待办" {
		t.Fatalf("定时唤醒记录 = %+v", runs)
	}

	// Webhook：令牌错误拒绝；正确令牌进入同一会话。
	badWebhook := httptest.NewRequest(http.MethodPost, "/api/v1/claws/"+claw.ID+"/webhook", strings.NewReader(`{"message":"外部消息"}`))
	badWebhook.Header.Set("Content-Type", "application/json")
	badWebhook.Header.Set("X-Claw-Token", "wrong")
	badRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(badRecorder, badWebhook)
	if badRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("错误令牌应 401：%d %s", badRecorder.Code, badRecorder.Body.String())
	}
	goodWebhook := httptest.NewRequest(http.MethodPost, "/api/v1/claws/"+claw.ID+"/webhook", strings.NewReader(`{"message":"外部消息"}`))
	goodWebhook.Header.Set("Content-Type", "application/json")
	goodWebhook.Header.Set("X-Claw-Token", claw.WebhookToken)
	goodRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(goodRecorder, goodWebhook)
	if goodRecorder.Code != http.StatusAccepted {
		t.Fatalf("正确令牌应 202：%d %s", goodRecorder.Code, goodRecorder.Body.String())
	}
	waitClawIdle(t, server, claw.SessionID)
	runs = decodeBody[[]model.ClawRun](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/runs", ""))
	if len(runs) != 2 || runs[0].Source != "webhook" || runs[0].Status != "accepted" {
		t.Fatalf("Webhook 运行记录 = %+v", runs)
	}

	// 直接聊天也落到同一个隐藏会话。
	sent := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/messages", `{"content":"你好"}`)
	if sent.Code != http.StatusAccepted {
		t.Fatalf("Claw 消息失败：%d %s", sent.Code, sent.Body.String())
	}
	waitClawIdle(t, server, claw.SessionID)
	messages := decodeBody[[]model.Message](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/messages", ""))
	found := false
	for _, message := range messages {
		if message.Role == model.RoleUser && message.Content == "你好" {
			found = true
		}
	}
	if !found {
		t.Fatalf("消息列表没找到直接聊天：%+v", messages)
	}

	// 删除 Claw 会删除隐藏会话与工作区，并回报 404。
	removed := call(server, http.MethodDelete, "/api/v1/claws/"+claw.ID, "")
	if removed.Code != http.StatusNoContent {
		t.Fatalf("删除 Claw 失败：%d %s", removed.Code, removed.Body.String())
	}
	if session, err := st.GetSession(claw.SessionID); err != nil || session != nil {
		t.Fatalf("隐藏会话应随 Claw 删除：session=%+v err=%v", session, err)
	}
	if _, err := os.Stat(filepath.Join(paths.DataDir, "claws", claw.ID)); !os.IsNotExist(err) {
		t.Fatalf("工作区目录应随 Claw 删除：%v", err)
	}
	if code := call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/messages", "").Code; code != http.StatusNotFound {
		t.Fatalf("删除后应 404：%d", code)
	}
}

func TestClawWorkspaceFilesReachSystemPrompt(t *testing.T) {
	received := make(chan string, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		select {
		case received <- string(body):
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer stub.Close()
	st, paths := newTestStore(t)
	if err := config.SaveJSON(paths.Config("config.json"), map[string]any{
		"server":   map[string]any{"refresh_models_on_start": false},
		"defaults": map[string]any{"provider": "stub", "model": "m", "agent": "default"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveJSON(paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, st, paths)
	created := call(server, http.MethodPost, "/api/v1/claws", `{"name":"工作区测试"}`)
	claw := decodeBody[model.Claw](t, created)
	if got := call(server, http.MethodPut, "/api/v1/claws/"+claw.ID+"/workspace/AGENTS.md",
		`{"content":"工作区专用指令：先检查清单"}`); got.Code != http.StatusOK {
		t.Fatalf("写 AGENTS.md 失败：%d %s", got.Code, got.Body.String())
	}
	if got := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/messages", `{"content":"你好"}`); got.Code != http.StatusAccepted {
		t.Fatalf("发消息失败：%d %s", got.Code, got.Body.String())
	}
	waitClawIdle(t, server, claw.SessionID)
	select {
	case body := <-received:
		if !strings.Contains(body, "工作区专用指令：先检查清单") || !strings.Contains(body, "常驻 Claw 助手") {
			t.Fatalf("系统提示词缺少 Claw 基础说明或工作区文件：%s", body)
		}
	case <-time.After(3 * time.Second):
		messages := decodeBody[[]model.Message](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/messages", ""))
		t.Fatalf("上游没有收到请求；provider=%s model=%s status=%+v messages=%+v", claw.Provider, claw.Model, server.chat.Status(claw.SessionID), messages)
	}
}

func TestClawWorkspacesAreIsolatedPerClaw(t *testing.T) {
	st, paths := newTestStore(t)
	if err := config.SaveJSON(paths.Config("providers.json"), mustJSON(t, `{"providers":[{"id":"dummy","vendor":"dummy"}]}`)); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, st, paths)
	first := decodeBody[model.Claw](t, call(server, http.MethodPost, "/api/v1/claws", `{"name":"第一个"}`))
	second := decodeBody[model.Claw](t, call(server, http.MethodPost, "/api/v1/claws", `{"name":"第二个"}`))
	for _, item := range []struct {
		claw model.Claw
		body string
	}{
		{first, `{"content":"只属于第一个"}`},
		{second, `{"content":"只属于第二个"}`},
	} {
		got := call(server, http.MethodPut, "/api/v1/claws/"+item.claw.ID+"/workspace/notes.md", item.body)
		if got.Code != http.StatusOK {
			t.Fatalf("写工作区失败：%d %s", got.Code, got.Body.String())
		}
	}
	if got := decodeBody[map[string]string](t, call(server, http.MethodGet, "/api/v1/claws/"+first.ID+"/workspace/notes.md", ""))["content"]; got != "只属于第一个" {
		t.Fatalf("第一个工作区内容 = %q", got)
	}
	if got := decodeBody[map[string]string](t, call(server, http.MethodGet, "/api/v1/claws/"+second.ID+"/workspace/notes.md", ""))["content"]; got != "只属于第二个" {
		t.Fatalf("第二个工作区内容 = %q", got)
	}
	if first.ID == second.ID || first.SessionID == second.SessionID {
		t.Fatalf("每个 Claw 应有独立标识和隐藏会话：%+v %+v", first, second)
	}
	if filepath.Join(paths.DataDir, "claws", first.ID) == filepath.Join(paths.DataDir, "claws", second.ID) {
		t.Fatal("每个 Claw 应有独立工作区目录")
	}
	if removed := call(server, http.MethodDelete, "/api/v1/claws/"+first.ID, ""); removed.Code != http.StatusNoContent {
		t.Fatalf("删除第一个 Claw 失败：%d %s", removed.Code, removed.Body.String())
	}
	if got := decodeBody[map[string]string](t, call(server, http.MethodGet, "/api/v1/claws/"+second.ID+"/workspace/notes.md", ""))["content"]; got != "只属于第二个" {
		t.Fatalf("删除第一个 Claw 不应影响第二个工作区：%q", got)
	}
}

func TestClawWakeUpdatesLastWakeAt(t *testing.T) {
	st, paths := newTestStore(t)
	if err := config.SaveJSON(paths.Config("providers.json"), mustJSON(t, `{"providers":[{"id":"dummy","vendor":"dummy"}]}`)); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, st, paths)
	claw := decodeBody[model.Claw](t, call(server, http.MethodPost, "/api/v1/claws", `{"name":"唤醒时间"}`))
	if claw.LastWakeAt != 0 {
		t.Fatalf("新 Claw 不应有上次唤醒时间：%d", claw.LastWakeAt)
	}
	if got := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/wake", `{}`); got.Code != http.StatusAccepted {
		t.Fatalf("立即唤醒失败：%d %s", got.Code, got.Body.String())
	}
	waitClawIdle(t, server, claw.SessionID)
	list := decodeBody[[]model.Claw](t, call(server, http.MethodGet, "/api/v1/claws", ""))
	if len(list) != 1 || list[0].LastWakeAt == 0 {
		t.Fatalf("立即唤醒应更新上次唤醒时间：%+v", list)
	}
}

func TestClawWorkspaceManagerOperations(t *testing.T) {
	st, paths := newTestStore(t)
	if err := config.SaveJSON(paths.Config("providers.json"), mustJSON(t, `{"providers":[{"id":"dummy","vendor":"dummy"}]}`)); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, st, paths)
	claw := decodeBody[model.Claw](t, call(server, http.MethodPost, "/api/v1/claws", `{"name":"文件管理"}`))

	dir := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace-dirs/notes", "")
	if dir.Code != http.StatusCreated {
		t.Fatalf("新建目录失败：%d %s", dir.Code, dir.Body.String())
	}
	if duplicate := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace-dirs/notes", ""); duplicate.Code != http.StatusConflict {
		t.Fatalf("重复目录应 409：%d %s", duplicate.Code, duplicate.Body.String())
	}
	file := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace/notes/todo.md", `{"content":"第一版"}`)
	if file.Code != http.StatusCreated {
		t.Fatalf("新建嵌套文件失败：%d %s", file.Code, file.Body.String())
	}
	listed := decodeBody[[]model.ClawFile](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace", ""))
	foundDir, foundFile := false, false
	for _, entry := range listed {
		if entry.Path == "notes" && entry.Kind == "dir" {
			foundDir = true
		}
		if entry.Path == "notes/todo.md" && entry.Kind == "file" {
			foundFile = true
		}
	}
	if !foundDir || !foundFile {
		t.Fatalf("递归列表缺少目录/文件：%+v", listed)
	}

	renamed := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace-rename", `{"path":"notes/todo.md","new_path":"notes/done.md"}`)
	if renamed.Code != http.StatusOK {
		t.Fatalf("重命名失败：%d %s", renamed.Code, renamed.Body.String())
	}
	if old := call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace/notes/todo.md", ""); old.Code != http.StatusNotFound {
		t.Fatalf("旧路径应 404：%d", old.Code)
	}
	read := decodeBody[map[string]string](t, call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace/notes/done.md", ""))
	if read["content"] != "第一版" {
		t.Fatalf("重命名后内容不对：%+v", read)
	}
	conflict := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace-rename", `{"path":"notes/done.md","new_path":"AGENTS.md"}`)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("重命名到已有文件应 409：%d %s", conflict.Code, conflict.Body.String())
	}
	badPath := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace/notes/bad%20name.md", `{"content":"x"}`)
	if badPath.Code != http.StatusBadRequest {
		t.Fatalf("非法路径段应 400：%d %s", badPath.Code, badPath.Body.String())
	}

	if removed := call(server, http.MethodDelete, "/api/v1/claws/"+claw.ID+"/workspace/notes/done.md", ""); removed.Code != http.StatusNoContent {
		t.Fatalf("删除文件失败：%d %s", removed.Code, removed.Body.String())
	}
	if gone := call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace/notes/done.md", ""); gone.Code != http.StatusNotFound {
		t.Fatalf("删除后的文件应 404：%d", gone.Code)
	}
	if extra := call(server, http.MethodPost, "/api/v1/claws/"+claw.ID+"/workspace/notes/extra.md", `{"content":"会被一起删"}`); extra.Code != http.StatusCreated {
		t.Fatalf("新建待递归删除文件失败：%d %s", extra.Code, extra.Body.String())
	}
	if removed := call(server, http.MethodDelete, "/api/v1/claws/"+claw.ID+"/workspace/notes", ""); removed.Code != http.StatusNoContent {
		t.Fatalf("删除目录失败：%d %s", removed.Code, removed.Body.String())
	}
	if gone := call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace/notes/extra.md", ""); gone.Code != http.StatusNotFound {
		t.Fatalf("删除目录后内部文件应 404：%d", gone.Code)
	}
	if got := call(server, http.MethodGet, "/api/v1/claws/"+claw.ID+"/workspace", ""); got.Code != http.StatusOK {
		t.Fatalf("列表接口失败：%d", got.Code)
	}
}

func TestClawPromptTemplateAndPreview(t *testing.T) {
	received := make(chan string, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		select {
		case received <- string(body):
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer stub.Close()
	st, paths := newTestStore(t)
	if err := config.SaveJSON(paths.Config("config.json"), map[string]any{
		"server":   map[string]any{"refresh_models_on_start": false},
		"defaults": map[string]any{"provider": "dummy", "model": "dummy", "agent": "poison"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveJSON(paths.Config("agents.json"), map[string]any{
		"default_agent": "poison",
		"agents": []map[string]any{{
			"id": "poison", "name": "会污染 Claw 的智能体", "system_prompt": "SHOULD_NOT_APPEAR",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveJSON(paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"dummy","vendor":"dummy"},{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, st, paths)
	clawValue := decodeBody[model.Claw](t, call(server, http.MethodPost, "/api/v1/claws", `{"name":"模板测试"}`))
	if clawValue.Provider != "dummy" || clawValue.Model != "dummy" {
		t.Fatalf("Claw 默认渠道模型应取全局默认而不是 Agent：%+v", clawValue)
	}
	hidden, err := st.GetSession(clawValue.SessionID)
	if err != nil || hidden == nil || hidden.AgentID != "" {
		t.Fatalf("Claw 隐藏会话不应绑定 Agent：session=%+v err=%v", hidden, err)
	}

	defaultView := decodeBody[claw.PromptView](t, call(server, http.MethodGet, "/api/v1/claws/"+clawValue.ID+"/prompt", ""))
	if !strings.Contains(defaultView.Template, "{{base_prompt}}") || !strings.Contains(defaultView.Rendered, "# Claw 工作区") {
		t.Fatalf("默认提示词模板/预览不对：%+v", defaultView)
	}
	if !strings.Contains(defaultView.Rendered, "常驻 Claw 助手") || strings.Contains(defaultView.Rendered, "SHOULD_NOT_APPEAR") {
		t.Fatalf("Claw 默认提示词不应继承 Agent：%s", defaultView.Rendered)
	}
	if len(defaultView.Placeholders) == 0 {
		t.Fatal("提示词预览应返回可用占位符")
	}

	if bad := call(server, http.MethodPatch, "/api/v1/claws/"+clawValue.ID, `{"provider":"missing","model":"m"}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("不存在的渠道应 400：%d %s", bad.Code, bad.Body.String())
	}
	if bad := call(server, http.MethodPatch, "/api/v1/claws/"+clawValue.ID, `{"provider":"stub"}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("只改渠道应 400：%d %s", bad.Code, bad.Body.String())
	}
	targeted := decodeBody[model.Claw](t, call(server, http.MethodPatch, "/api/v1/claws/"+clawValue.ID,
		`{"provider":"stub","model":"m"}`))
	if targeted.Provider != "stub" || targeted.Model != "m" {
		t.Fatalf("Claw 独立渠道模型保存失败：%+v", targeted)
	}
	hidden, err = st.GetSession(clawValue.SessionID)
	if err != nil || hidden == nil || hidden.Provider != "stub" || hidden.Model != "m" || hidden.AgentID != "" {
		t.Fatalf("隐藏会话应同步 Claw 渠道模型且无 Agent：session=%+v err=%v", hidden, err)
	}

	if got := call(server, http.MethodPut, "/api/v1/claws/"+clawValue.ID+"/workspace/notes.md", `{"content":"笔记正文"}`); got.Code != http.StatusOK {
		t.Fatalf("写 notes.md 失败：%d %s", got.Code, got.Body.String())
	}
	if got := call(server, http.MethodPut, "/api/v1/claws/"+clawValue.ID+"/workspace/AGENTS.md", `{"content":"AGENT内容"}`); got.Code != http.StatusOK {
		t.Fatalf("写 AGENTS.md 失败：%d %s", got.Code, got.Body.String())
	}

	draft := "NAME={{claw_name}}\nBASE={{base_prompt}}\nAGENTS={{AGENTS.md}}\nNOTE={{workspace:notes.md}}\nTREE={{workspace_tree}}\nMISS={{workspace:none.md}}\nUNK={{nope}}\nUSER={{user_name}}"
	draftView := decodeBody[claw.PromptView](t, call(server, http.MethodPost, "/api/v1/claws/"+clawValue.ID+"/prompt/preview",
		`{"template":`+mustStringJSON(t, draft)+`}`))
	for _, want := range []string{"NAME=模板测试", "NOTE=笔记正文", "AGENTS=AGENT内容", "notes.md", "USER=你", "UNK={{nope}}"} {
		if !strings.Contains(draftView.Rendered, want) {
			t.Fatalf("草稿预览缺少 %q：%s", want, draftView.Rendered)
		}
	}
	warnings := strings.Join(draftView.Warnings, "\n")
	if !strings.Contains(warnings, "none.md") || !strings.Contains(warnings, "nope") {
		t.Fatalf("草稿预览缺少缺失文件/未知占位符告警：%+v", draftView.Warnings)
	}

	patched := call(server, http.MethodPatch, "/api/v1/claws/"+clawValue.ID,
		`{"prompt_template":`+mustStringJSON(t, draft)+`}`)
	if patched.Code != http.StatusOK {
		t.Fatalf("保存提示词模板失败：%d %s", patched.Code, patched.Body.String())
	}
	if got := decodeBody[model.Claw](t, patched); got.PromptTemplate != draft {
		t.Fatalf("保存后的提示词模板不对：%q", got.PromptTemplate)
	}

	if sent := call(server, http.MethodPost, "/api/v1/claws/"+clawValue.ID+"/messages", `{"content":"你好"}`); sent.Code != http.StatusAccepted {
		t.Fatalf("发消息失败：%d %s", sent.Code, sent.Body.String())
	}
	waitClawIdle(t, server, clawValue.SessionID)
	select {
	case body := <-received:
		for _, want := range []string{"NAME=模板测试", "AGENTS=AGENT内容", "NOTE=笔记正文", "常驻 Claw 助手", "UNK={{nope}}"} {
			if !strings.Contains(body, want) {
				t.Fatalf("上游请求缺少 %q：%s", want, body)
			}
		}
		if strings.Contains(body, "SHOULD_NOT_APPEAR") {
			t.Fatalf("Claw 上游请求不应带入 Agent 提示词：%s", body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("上游没有收到请求")
	}

	if cleared := call(server, http.MethodPatch, "/api/v1/claws/"+clawValue.ID, `{"prompt_template":""}`); cleared.Code != http.StatusOK {
		t.Fatalf("清空提示词模板失败：%d %s", cleared.Code, cleared.Body.String())
	}
	resetView := decodeBody[claw.PromptView](t, call(server, http.MethodGet, "/api/v1/claws/"+clawValue.ID+"/prompt", ""))
	if resetView.Template != claw.DefaultPromptTemplate {
		t.Fatalf("空模板应回落默认模板：%q", resetView.Template)
	}
}

func mustStringJSON(t *testing.T, value string) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestClawWebhookIsTheOnlyExemptPath(t *testing.T) {
	if !clawWebhookRequest(httptest.NewRequest(http.MethodPost, "/api/v1/claws/abc/webhook", nil)) {
		t.Fatal("webhook POST 应被识别")
	}
	if clawWebhookRequest(httptest.NewRequest(http.MethodGet, "/api/v1/claws/abc/webhook", nil)) {
		t.Fatal("webhook GET 不该绕过鉴权")
	}
	if clawWebhookRequest(httptest.NewRequest(http.MethodPost, "/api/v1/claws/abc/messages", nil)) {
		t.Fatal("其他 Claw 路径不该绕过鉴权")
	}
}
