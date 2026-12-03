package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRemoteCodexReadProjectsLegacyTranscript(t *testing.T) {
	path := fakeCodexRollout(t, `{"payload":{"type":"user_message","message":"Question\nDetails"},"type":"event_msg"}`,
		`{"type":"response_item","payload":{"role":"user","content":[{"text":"private context"}]}}`,
		`{"type":"event_msg","payload":{"type":"agent_message","message":"Answer"}}`)
	frames := fmt.Sprintf(`{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","path":%q,"model":"previous","modelProvider":"gateway"}}}
{"id":3,"result":{"data":[{"id":"decorative-id","model":"local-model","displayName":"Local Model"}],"nextCursor":"next"}}
{"id":4,"result":{"data":[{"id":"another","model":"other","displayName":"Other"}]}}`, path)
	rpc, outbound := fakeRemoteCodex(t, frames)
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.SessionID != "thread" || view.Model != "previous" || view.Before != "" ||
		!reflect.DeepEqual(view.Models, []remoteModel{{ID: "local-model", Name: "Local Model"}, {ID: "other", Name: "Other"}}) {
		t.Fatalf("view = %#v", view)
	}
	if msgs := view.Messages; len(msgs) != 2 || msgs[0].Role != "user" || msgs[0].Text != "Question\nDetails" || msgs[1].Role != "assistant" || msgs[1].Text != "Answer" || msgs[0].ID == "" || msgs[0].ID == msgs[1].ID {
		t.Fatalf("messages = %v", msgs)
	}
	requests := outbound.String()
	for _, part := range []string{`"modelProvider":"gateway"`, `"cursor":"next"`, `"includeTurns":false`} {
		if !strings.Contains(requests, part) {
			t.Fatalf("missing %s in %s", part, requests)
		}
	}
	if strings.Contains(requests, "thread/resume") || strings.Contains(requests, "turn/start") || strings.Contains(requests, `"includeTurns":true`) {
		t.Fatalf("history read changed the native session: %s", requests)
	}
}

func TestRemoteCodexReadsPaginatedTranscript(t *testing.T) {
	const frames = `{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","historyMode":"paginated"}}}
{"id":3,"result":{"data":[]}}
{"id":4,"result":{"data":[{"turnId":"turn","item":{"id":"answer","type":"agentMessage","text":"second"}}],"nextCursor":"older"}}
{"id":5,"result":{"data":[{"turnId":"turn","item":{"id":"question","type":"userMessage","content":[{"type":"text","text":"first"}]}}]}}`
	rpc, outbound := fakeRemoteCodex(t, frames)
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread"}, nil, nil)
	if err != nil || len(view.Messages) != 2 || view.Messages[0].Role != "user" || view.Messages[0].Text != "first" || view.Messages[1].Role != "assistant" || view.Messages[1].Text != "second" || view.Messages[0].ID == view.Messages[1].ID || !strings.Contains(outbound.String(), `"sortDirection":"desc","limit":1`) || strings.Contains(outbound.String(), `"includeTurns":true`) {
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
			view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread", Model: "unlisted", Prompt: "hello"}, nil, nil)
			if err == nil || !strings.Contains(err.Error(), tc.Error) || len(view.Messages) != 0 || strings.Contains(outbound.String(), "thread/resume") {
				t.Fatalf("view = %+v, err = %v, requests = %s", view, err, outbound)
			}
		})
	}
}

func TestRemoteCodexSendsToExistingThreadWithNativeApproval(t *testing.T) {
	const frames = `{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","modelProvider":"gateway"}}}
{"id":3,"result":{"data":[{"id":"picker-id","model":"local-model","supportedReasoningEfforts":[{"reasoningEffort":"xhigh"}]}]}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"previous","itemId":"saved","delta":"replayed on resume"}}
{"id":4,"result":{"thread":{"id":"thread","cwd":"/work"},"cwd":"/work","modelProvider":"gateway"}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"previous","itemId":"saved","delta":"replayed before confirmation"}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"first","delta":"进度\n"}}
{"method":"turn/started","params":{"threadId":"thread","turn":{"id":"turn","status":"inProgress"}}}
{"id":5,"result":{"turn":{"id":"turn","status":"inProgress"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"other-thread","turnId":"turn","itemId":"first","delta":"foreign thread"}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"previous","itemId":"first","delta":"foreign turn"}}
{"method":"item/reasoning/textDelta","params":{"threadId":"thread","turnId":"turn","itemId":"first","delta":"private reasoning"}}
{"method":"item/commandExecution/outputDelta","params":{"threadId":"thread","turnId":"turn","itemId":"first","delta":"private tool output"}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"second","delta":"\n答"}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"second","delta":"案"}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"third","delta":"完"}}
{"method":"turn/completed","params":{"threadId":"other-thread","turn":{"id":"turn","status":"completed"}}}
{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"other-turn","status":"completed"}}}
{"id":"native/1","method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn","networkApprovalContext":{"host":"example.test","protocol":"https"},"availableDecisions":["cancel",{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"host":"example.test","action":"allow"}}}]}}
{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"turn","status":"completed"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"second","delta":"late"}}
{"id":6,"result":{"thread":{"id":"thread","cwd":"/work","historyMode":"paginated","model":"local-model","reasoningEffort":"xhigh"}}}
{"id":7,"result":{"data":[{"turnId":"turn","item":{"id":"reply","type":"agentMessage","text":"latest native reply"}}]}}`
	rpc, outbound := fakeRemoteCodex(t, frames)
	calls := 0
	var preview strings.Builder
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread", Model: "local-model", Thinking: "xhigh", Prompt: "Hello"}, func(approval remoteApproval) (string, error) {
		calls++
		if approval.ID == "" || len(approval.Options) != 2 || approval.Options[0].Label != "取消" || !strings.Contains(approval.Options[1].Label, "example.test") || !strings.Contains(approval.Detail, "https") {
			t.Fatalf("native approval not relayed exactly: %+v", approval)
		}
		return approval.Options[1].ID, nil
	}, func(text string) { preview.WriteString(text) })
	if err != nil || calls != 1 || view.Thinking != "xhigh" || len(view.Messages) != 1 || view.Messages[0].Role != "assistant" || view.Messages[0].Text != "latest native reply" || !reflect.DeepEqual(view.ThinkingLevels, []remoteOption{{ID: "xhigh", Label: "xhigh"}}) {
		t.Fatalf("view = %+v, err = %v, approvals = %d", view, err, calls)
	}
	if preview.String() != "进度\n\n答案\n\n完" {
		t.Fatalf("unexpected live preview: %q", preview.String())
	}
	for _, frame := range []string{
		`{"id":4,"method":"thread/resume","params":{"threadId":"thread","excludeTurns":true}}`,
		`{"id":5,"method":"turn/start","params":{"threadId":"thread","input":[{"type":"text","text":"Hello","text_elements":[]}],"model":"local-model","effort":"xhigh"}}`,
		`{"id":"native/1","result":{"decision":{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"host":"example.test","action":"allow"}}}}}`,
	} {
		if !strings.Contains(outbound.String(), frame+"\n") {
			t.Fatalf("missing %s in requests: %s", frame, outbound)
		}
	}
}

func TestRemoteCodexDoesNotPublishBeforeTurnConfirmation(t *testing.T) {
	const frames = `{"method":"turn/started","params":{"threadId":"thread","turn":{"id":"previous","status":"inProgress"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"previous","itemId":"reply","delta":"not this send"}}
{"id":1,"result":{"turn":{"id":"current","status":"inProgress"}}}`
	rpc, _ := fakeRemoteCodex(t, frames)
	published := false
	err := sendCodexTurn(rpc, remoteRequest{SessionID: "thread", Prompt: "Hello"}, nil, func(string) { published = true })
	if err == nil || published {
		t.Fatalf("unconfirmed turn published = %t, err = %v", published, err)
	}
}

func TestRemoteCodexKeepsProviderDiagnosticsLocal(t *testing.T) {
	const frames = `{"id":1,"result":{"turn":{"id":"turn","status":"inProgress"}}}
{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"turn","status":"failed","error":{"message":"private provider response"}}}}`
	rpc, _ := fakeRemoteCodex(t, frames)
	err := sendCodexTurn(rpc, remoteRequest{SessionID: "thread", Prompt: "Hello"}, nil, nil)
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
	scanner := bufio.NewScanner(strings.NewReader(frames))
	scanner.Buffer(nil, 2<<20)
	return &stdioRPC{ctx: t.Context(), send: json.NewEncoder(out), frames: scanner, omitVersion: true}, out
}

func fakeCodexRollout(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	data := `{"type":"session_meta","payload":{"id":"thread","cwd":"/work"}}` + "\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
