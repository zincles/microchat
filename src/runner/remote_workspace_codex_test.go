package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestWorkspaceReadCountsCodexItemsAcrossPages(t *testing.T) {
	var frames strings.Builder
	frames.WriteString(`{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","historyMode":"paginated","updatedAt":1}}}
{"id":3,"result":{"data":[{"turnId":"turn","item":{"id":"assistant","type":"agentMessage","text":"assistant"}}],"nextCursor":"first-user"}}
`)
	for i := range remotePageMessages + 2 {
		next := ""
		if i < remotePageMessages+1 {
			next = fmt.Sprintf("user%d", i)
		}
		fmt.Fprintf(&frames, `{"id":%d,"result":{"data":[{"turnId":"turn","item":{"id":"user%d","type":"userMessage","content":[{"type":"image"}]}}],"nextCursor":%q}}`+"\n", i+4, i, next)
	}
	rpc, out := fakeRemoteCodex(t, frames.String())
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread", Action: "session_info"}, nil, nil)
	if err != nil || view.Info == nil || view.Info.Turns != remotePageMessages+2 || view.Info.UpdatedAt != "1970-01-01T00:00:01Z" {
		t.Fatalf("info = %+v, error = %v", view.Info, err)
	}
	requests := out.String()
	if strings.Count(requests, `"method":"thread/items/list"`) != remotePageMessages+3 || !strings.Contains(requests, `"cursor":"first-user"`) ||
		strings.Contains(requests, `"includeTurns":true`) || strings.Contains(requests, "thread/resume") || strings.Contains(requests, "model/list") {
		t.Fatalf("unexpected native requests: %s", requests)
	}
}

func TestWorkspaceReadCountsCodexRolloutAfterRollback(t *testing.T) {
	path := fakeCodexRollout(t,
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"kept"}}`,
		`{"type":"event_msg","payload":{"type":"agent_message","message":"assistant"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete"}}`,
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"rolled back"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete"}}`,
		`{"type":"event_msg","payload":{"type":"thread_rolled_back","num_turns":1}}`,
		`{"type":"response_item","payload":{"role":"user","content":[{"text":"system context"}]}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"","images":["attachment"]}}`)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := f.WriteString(`{"type":"event_msg","payload":{"type":"user_message","message":"uncommitted"}}`)
	if err := f.Close(); err != nil || writeErr != nil {
		t.Fatalf("fixture append: %v, %v", writeErr, err)
	}
	frames := fmt.Sprintf(`{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","path":%q}}}`, path)
	rpc, _ := fakeRemoteCodex(t, frames)
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread", Action: "session_info"}, nil, nil)
	if err != nil || view.Info == nil || view.Info.Turns != 2 || view.Info.UpdatedAt != "" {
		t.Fatalf("info = %+v, error = %v", view.Info, err)
	}
}
