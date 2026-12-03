package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRemoteCodexReadProjectsLegacyTranscript(t *testing.T) {
	const frames = `{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","model":"previous","modelProvider":"gateway","turns":[]}}}
{"id":3,"result":{"data":[{"id":"decorative-id","model":"local-model","displayName":"Local Model"}],"nextCursor":"next"}}
{"id":4,"result":{"data":[{"id":"another","model":"other","displayName":"Other"}]}}
{"id":5,"result":{"thread":{"id":"thread","cwd":"/work","turns":[{"items":[{"type":"userMessage","content":[{"type":"text","text":"Question"},{"type":"localImage","path":"/not-for-web"},{"type":"text","text":"Details"}]},{"type":"reasoning","text":"private"},{"type":"agentMessage","text":"Answer"},{"type":"commandExecution","aggregatedOutput":"tool data"}]}]}}}`
	rpc, outbound := fakeRemoteCodex(t, frames)
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := remoteView{
		Messages: []remoteMessage{{"user", "Question\nDetails"}, {"assistant", "Answer"}},
		Models:   []remoteModel{{"local-model", "Local Model"}, {"other", "Other"}},
		Model:    "previous",
	}
	if !reflect.DeepEqual(view, want) {
		t.Fatalf("view = %#v; want %#v", view, want)
	}
	requests := outbound.String()
	for _, part := range []string{`"modelProvider":"gateway"`, `"cursor":"next"`, `"includeTurns":true`} {
		if !strings.Contains(requests, part) {
			t.Fatalf("missing %s in %s", part, requests)
		}
	}
	if strings.Contains(requests, "thread/resume") || strings.Contains(requests, "turn/start") {
		t.Fatalf("history read changed the native session: %s", requests)
	}
}

func TestRemoteCodexReadsPaginatedTranscript(t *testing.T) {
	const frames = `{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","historyMode":"paginated"}}}
{"id":3,"result":{"data":[]}}
{"id":4,"result":{"data":[{"item":{"type":"agentMessage","text":"second"}}],"nextCursor":"older"}}
{"id":5,"result":{"data":[{"item":{"type":"userMessage","content":[{"type":"text","text":"first"}]}}]}}`
	rpc, outbound := fakeRemoteCodex(t, frames)
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread"}, nil)
	want := []remoteMessage{{"user", "first"}, {"assistant", "second"}}
	if err != nil || !reflect.DeepEqual(view.Messages, want) || !strings.Contains(outbound.String(), `"sortDirection":"desc"`) || strings.Contains(outbound.String(), `"includeTurns":true`) {
		t.Fatalf("view = %+v, err = %v, requests = %s", view, err, outbound)
	}
}

func TestRemoteCodexRejectsWrongWorkspaceOrModel(t *testing.T) {
	for _, tc := range []struct {
		Name   string
		Frames string
		Error  string
	}{
		{"workspace", `{"id":2,"result":{"thread":{"id":"thread","cwd":"/unshared"}}}`, "不在指定工作区"},
		{"model", `{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","model":"unlisted"}}}
{"id":3,"result":{"data":[{"id":"unlisted","model":"local-model"}]}}`, "不在本机 Codex"},
	} {
		t.Run(tc.Name, func(t *testing.T) {
			rpc, outbound := fakeRemoteCodex(t, "{\"id\":1,\"result\":{}}\n"+tc.Frames)
			view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread", Model: "unlisted", Prompt: "hello"}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.Error) || len(view.Messages) != 0 || strings.Contains(outbound.String(), "thread/resume") {
				t.Fatalf("view = %+v, err = %v, requests = %s", view, err, outbound)
			}
		})
	}
}

func TestRemoteCodexSendsToExistingThreadWithNativeApproval(t *testing.T) {
	const frames = `{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","modelProvider":"gateway"}}}
{"id":3,"result":{"data":[{"id":"picker-id","model":"local-model"}]}}
{"id":4,"result":{"thread":{"id":"thread","cwd":"/work"},"cwd":"/work","modelProvider":"gateway"}}
{"id":5,"result":{"turn":{"id":"turn","status":"inProgress"}}}
{"method":"turn/completed","params":{"threadId":"other-thread","turn":{"id":"turn","status":"completed"}}}
{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"other-turn","status":"completed"}}}
{"id":"native/1","method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn","networkApprovalContext":{"host":"example.test","protocol":"https"},"availableDecisions":["cancel",{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"host":"example.test","action":"allow"}}}]}}
{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"turn","status":"completed"}}}
{"id":6,"result":{"thread":{"id":"thread","cwd":"/work","model":"local-model","turns":[{"items":[{"type":"agentMessage","text":"latest native reply"}]}]}}}`
	rpc, outbound := fakeRemoteCodex(t, frames)
	calls := 0
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread", Model: "local-model", Prompt: "Hello"}, func(approval remoteApproval) (string, error) {
		calls++
		if approval.ID == "" || len(approval.Options) != 2 || approval.Options[0].Label != "取消" || !strings.Contains(approval.Options[1].Label, "example.test") || !strings.Contains(approval.Detail, "https") {
			t.Fatalf("native approval not relayed exactly: %+v", approval)
		}
		return approval.Options[1].ID, nil
	})
	if err != nil || calls != 1 || !reflect.DeepEqual(view.Messages, []remoteMessage{{"assistant", "latest native reply"}}) {
		t.Fatalf("view = %+v, err = %v, approvals = %d", view, err, calls)
	}
	for _, frame := range []string{
		`{"id":4,"method":"thread/resume","params":{"threadId":"thread","excludeTurns":true}}`,
		`{"id":5,"method":"turn/start","params":{"threadId":"thread","input":[{"type":"text","text":"Hello","text_elements":[]}],"model":"local-model"}}`,
		`{"id":"native/1","result":{"decision":{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"host":"example.test","action":"allow"}}}}}`,
	} {
		if !strings.Contains(outbound.String(), frame+"\n") {
			t.Fatalf("missing %s in requests: %s", frame, outbound)
		}
	}
}

func TestRemoteCodexKeepsProviderDiagnosticsLocal(t *testing.T) {
	const frames = `{"id":1,"result":{"turn":{"id":"turn","status":"inProgress"}}}
{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"turn","status":"failed","error":{"message":"private provider response"}}}}`
	rpc, _ := fakeRemoteCodex(t, frames)
	err := sendCodexTurn(rpc, remoteRequest{SessionID: "thread", Prompt: "Hello"}, nil)
	if err == nil || !strings.Contains(err.Error(), "工作机") || strings.Contains(err.Error(), "private provider response") {
		t.Fatalf("remote error = %v", err)
	}
}

func TestRemoteCodexApprovalRejectsForeignTurnAndSecretAsk(t *testing.T) {
	for _, tc := range []struct {
		Method string
		Params json.RawMessage
	}{
		{"item/commandExecution/requestApproval", json.RawMessage(`{"threadId":"thread","turnId":"other","availableDecisions":["accept"]}`)},
		{"item/tool/requestUserInput", json.RawMessage(`{"threadId":"thread","turnId":"turn","questions":[{"id":"secret","isSecret":true}]}`)},
		{"item/permissions/requestApproval", json.RawMessage(`{"threadId":"thread","turnId":"turn"}`)},
	} {
		_, err := handleCodexApproval(tc.Method, tc.Params, "thread", "turn", func(remoteApproval) (string, error) {
			t.Fatal("unexpected approval prompt")
			return "", nil
		})
		if err == nil {
			t.Errorf("method %q did not fail visibly", tc.Method)
		}
	}
}

func fakeRemoteCodex(t *testing.T, frames string) (*stdioRPC, *bytes.Buffer) {
	t.Helper()
	out := new(bytes.Buffer)
	return &stdioRPC{ctx: t.Context(), send: json.NewEncoder(out), frames: bufio.NewScanner(strings.NewReader(frames)), omitVersion: true}, out
}
