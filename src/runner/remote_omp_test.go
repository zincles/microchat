package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestOMPRemoteConfig(t *testing.T) {
	state := ompRemoteState{view: remoteView{SessionID: "saved"}}
	for _, update := range []string{
		`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"private"}}`,
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"persisted separately"}}`,
		`{"sessionUpdate":"config_option_update","configOptions":[{"id":"mode","category":"mode","type":"select","currentValue":"default","options":[{"value":"default","name":"Default"}]},{"id":"engine","category":"model","type":"select","currentValue":"local/model","options":[{"value":"local/model","name":"Model"}]},{"id":"effort","category":"thought_level","type":"select","currentValue":"high","options":[{"value":"off","name":"Off"},{"value":"high","name":"高"}]}]}`,
	} {
		if err := state.notify("session/update", json.RawMessage(`{"sessionId":"saved","update":`+update+`}`)); err != nil {
			t.Fatal(err)
		}
	}
	if len(state.view.Messages) != 0 {
		t.Fatal("ACP 通知不应成为历史来源")
	}
	if state.modelConfig != "engine" || state.view.Model != "local/model" || !reflect.DeepEqual(state.view.Models, []remoteModel{{ID: "local/model", Name: "Model"}}) {
		t.Fatalf("model config = %q, view = %#v", state.modelConfig, state.view)
	}
	if state.thinkingConfig != "effort" || state.view.Thinking != "high" || !reflect.DeepEqual(state.view.ThinkingLevels, []remoteOption{{ID: "off", Label: "Off"}, {ID: "high", Label: "高"}}) {
		t.Fatalf("thinking config = %q, view = %#v", state.thinkingConfig, state.view)
	}
	if err := state.notify("session/update", json.RawMessage(`{"sessionId":"other","update":{"sessionUpdate":"session_info_update"}}`)); err == nil {
		t.Fatal("accepted another session's update")
	}
	if err := state.notify("session/update", json.RawMessage(`{"sessionId":"saved","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"effort","category":"thought_level","type":"select","currentValue":"off","options":[{"value":"off","name":"Off"}]}]}}`)); err != nil {
		t.Fatal(err)
	}
	if state.view.Thinking != "off" || len(state.view.ThinkingLevels) != 1 || state.view.ThinkingLevels[0].ID != "off" || len(state.view.Models) != 0 {
		t.Fatalf("stale capabilities were retained: %#v", state.view)
	}
}

func TestOMPRemotePreviewOnlyPublishesAssistantText(t *testing.T) {
	state := ompRemoteState{view: remoteView{SessionID: "saved"}}
	update := func(kind, content string) json.RawMessage {
		return json.RawMessage(`{"sessionId":"saved","update":{"sessionUpdate":"` + kind + `","content":` + content + `}}`)
	}
	if err := state.notify("session/update", update("agent_message_chunk", `{"type":"text","text":"replayed"}`)); err != nil {
		t.Fatal(err)
	}
	var preview strings.Builder
	for _, event := range []json.RawMessage{
		update("user_message_chunk", `{"type":"text","text":"prompt"}`),
		update("agent_thought_chunk", `{"type":"text","text":"private reasoning"}`),
		update("tool_call_update", `{"type":"text","text":"tool output"}`),
		update("agent_message_chunk", `{"type":"image","text":"not text"}`),
		update("agent_message_chunk", `{"type":"text","text":42}`),
		update("agent_message_chunk", `{"type":"text","text":"回"}`),
		update("agent_message_chunk", `{"type":"text","text":"答"}`),
	} {
		if err := state.notifyPrompt("session/update", event, func(text string) { preview.WriteString(text) }); err != nil {
			t.Fatal(err)
		}
	}
	if preview.String() != "回答" || len(state.view.Messages) != 0 {
		t.Fatalf("unexpected ACP preview %q or stored messages %+v", preview.String(), state.view.Messages)
	}
}

func TestOMPRemoteRejectsNativeCommands(t *testing.T) {
	cwd := t.TempDir()
	for _, text := range []string{"/new", "　!local command", "\uFEFF /rename"} {
		if _, err := remoteOMP(t.Context(), "", cwd, remoteRequest{Prompt: text}, nil, nil); err == nil || !strings.Contains(err.Error(), "不接受 OMP 命令") {
			t.Fatalf("native command was not rejected: %v", err)
		}
	}
}

func TestOMPRemotePermission(t *testing.T) {
	params := json.RawMessage(`{"sessionId":"saved","toolCall":{"title":"Read\u001b path\u202e","rawInput":{"credentials":"private"}},"options":[{"optionId":"allow","name":"Allow this action","kind":"allow_once"},{"optionId":"deny","name":"Do not allow","kind":"reject_once"}]}`)
	called := false
	out, err := askOMPPermission("saved", params, func(approval remoteApproval) (string, error) {
		called = true
		if approval.ID == "" || approval.Detail != "Read path" || len(approval.Options) != 2 || approval.Options[1].ID == "deny" {
			t.Fatalf("approval = %#v", approval)
		}
		return approval.Options[1].ID, nil
	})
	if err != nil || !called {
		t.Fatalf("approval callback called=%t, err=%v", called, err)
	}
	data, err := json.Marshal(out)
	if err != nil || !strings.Contains(string(data), `"optionId":"deny"`) {
		t.Fatalf("native reply = %s, err=%v", data, err)
	}
	out, err = askOMPPermission("saved", params, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(out)
	if err != nil || string(data) != `{"outcome":{"outcome":"cancelled"}}` {
		t.Fatalf("native reply = %s, err=%v", data, err)
	}
}

func TestOMPRemoteNative(t *testing.T) {
	binary := os.Getenv("MICROCHAT_TEST_OMP")
	if binary == "" {
		t.Skip("set MICROCHAT_TEST_OMP to the local OMP executable")
	}
	root, cwd, home, tmp := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for key, value := range map[string]string{
		"HOME": home, "TMPDIR": tmp, "PI_CODING_AGENT_DIR": filepath.Join(root, "agent"),
		"XDG_CONFIG_HOME": filepath.Join(root, "config"), "XDG_STATE_HOME": filepath.Join(root, "state"),
		"XDG_CACHE_HOME": filepath.Join(root, "cache"), "XDG_DATA_HOME": filepath.Join(root, "data"),
		"OMP_PROFILE": "", "PI_PROFILE": "", "PI_SESSION_ORIGIN": "", "PI_CONFIG_DIR": ".omp",
		"OPENAI_API_KEY": "microchat-omp-test-unused-key",
	} {
		t.Setenv(key, value)
	}
	ctx := t.Context()
	call := func(req remoteRequest) remoteView {
		t.Helper()
		view, err := remoteOMP(ctx, binary, cwd, req, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	created := call(remoteRequest{Action: "create"})
	if created.SessionID == "" || len(created.Messages) != 0 || len(created.Models) == 0 || len(created.ThinkingLevels) == 0 {
		t.Fatalf("native creation returned incomplete metadata: id=%q model=%q thinking=%q", created.SessionID, created.Model, created.Thinking)
	}
	req := remoteRequest{SessionID: created.SessionID}
	if req.Model = "openai/gpt-5.4"; slices.ContainsFunc(created.Models, func(m remoteModel) bool { return m.ID == req.Model }) && req.Model != created.Model {
		changed := call(req)
		if changed.Model != req.Model || len(changed.ThinkingLevels) == 0 {
			t.Fatalf("OMP model config returned %q, %v", changed.Model, changed.ThinkingLevels)
		}
	}
	req.Model, req.Thinking = "", "off"
	if state := call(req); state.Thinking != req.Thinking {
		t.Fatalf("OMP thinking config returned %q", state.Thinking)
	}
	req.Thinking = "not-an-omp-effort"
	if _, err := remoteOMP(ctx, binary, cwd, req, nil, nil); err == nil {
		t.Fatal("accepted unadvertised effort")
	}
	// 原生保留完整标题，ACP 目录和网页采用该存档的短标题槽。
	title := strings.Repeat("网页名称", 20) + " /new"
	req.Action, req.Title, req.Thinking = "rename", title, ""
	renamed := call(req)
	if renamed.SessionID != created.SessionID || renamed.Title == "" || !strings.HasPrefix(title, renamed.Title) {
		t.Fatalf("OMP rename returned %#v", renamed)
	}
	req.Action, req.Title = "", ""
	if reopened := call(req); reopened.Title != renamed.Title || reopened.Thinking != "off" {
		t.Fatalf("OMP reopen returned title %q, thinking %q", reopened.Title, reopened.Thinking)
	}

	// 新会话物化后，拥有者持有原生 lease。历史读取不抢占，命名仍须拒绝。
	err := runStdioRPC(ctx, "OMP", binary, tmp, []string{"acp", "--no-tools", "--no-title"}, false, func(acp *stdioRPC) error {
		if _, err := initializeOMP(acp); err != nil {
			return err
		}
		var held ompRemoteConfig
		if err := acp.call("session/new", map[string]any{"cwd": cwd, "mcpServers": []struct{}{}}, &held, nil); err != nil {
			return err
		}
		call(remoteRequest{Action: "history", SessionID: held.SessionID})
		if _, err := remoteOMP(ctx, binary, cwd, remoteRequest{Action: "rename", SessionID: held.SessionID, Title: "不得改名"}, nil, nil); err == nil || !strings.Contains(err.Error(), "占用") {
			t.Fatalf("rename while natively owned: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
