package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRemoteCodexCreatesAndRenamesWithoutStartingTurn(t *testing.T) {
	path := fakeCodexRollout(t)
	frames := fmt.Sprintf(`{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work"},"cwd":"/work","model":"native","modelProvider":"gateway","reasoningEffort":"high"}}
{"id":3,"result":{"data":[{"model":"native","supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}}
{"id":4,"result":{}}
{"id":5,"result":{"thread":{"id":"thread","cwd":"/work","path":%q,"name":"新会话"}}}`, path)
	rpc, outbound := fakeRemoteCodex(t, frames)
	view, err := readOrSendCodex(rpc, "/work", remoteRequest{Action: "create"}, nil, nil)
	if err != nil || view.SessionID != "thread" || view.Title != "新会话" || view.Model != "native" || view.Thinking != "high" || len(view.Messages) != 0 {
		t.Fatalf("create view = %+v, err = %v", view, err)
	}
	requests := outbound.String()
	if !strings.Contains(requests, `"method":"thread/start","params":{"cwd":"/work","historyMode":"paginated","ephemeral":false}`) ||
		!strings.Contains(requests, `"method":"thread/name/set","params":{"threadId":"thread","name":"新会话"}`) || strings.Contains(requests, `"method":"turn/start"`) {
		t.Fatalf("create requests = %s", requests)
	}

	rpc, outbound = fakeRemoteCodex(t, `{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","name":"新会话"}}}
{"id":3,"result":{}}
{"id":4,"result":{"thread":{"id":"thread","cwd":"/work","name":"新名称"}}}`)
	view, err = readOrSendCodex(rpc, "/work", remoteRequest{Action: "rename", SessionID: "thread", Title: "新名称"}, nil, nil)
	if err != nil || view.SessionID != "thread" || view.Title != "新名称" ||
		!strings.Contains(outbound.String(), `"method":"thread/name/set","params":{"threadId":"thread","name":"新名称"}`) || strings.Contains(outbound.String(), `"method":"thread/resume"`) {
		t.Fatalf("rename view = %+v, requests = %s, err = %v", view, outbound, err)
	}
}

func TestRemoteCodexSettingsUseNativeEffortCatalog(t *testing.T) {
	const frames = `{"id":1,"result":{}}
{"id":2,"result":{"thread":{"id":"thread","cwd":"/work","modelProvider":"gateway","model":"old"}}}
{"id":3,"result":{"data":[{"model":"new","supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}}
{"id":4,"result":{"thread":{"id":"thread","cwd":"/work"},"cwd":"/work","model":"old","modelProvider":"gateway"}}
{"id":5,%s}
{"id":6,"result":{"thread":{"id":"thread","cwd":"/work","historyMode":"paginated","model":"%s","reasoningEffort":"%s"}}}
{"id":7,"result":{"data":[]}}`
	for _, tc := range []struct{ name, response, model, effort string }{
		{"persisted", `"result":{}`, "new", "high"},
		{"deferred", `"error":{"code":-32601}`, "old", "low"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rpc, outbound := fakeRemoteCodex(t, fmt.Sprintf(frames, tc.response, tc.model, tc.effort))
			view, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread", Model: "new", Thinking: "high"}, nil, nil)
			if err != nil || view.Model != "new" || view.Thinking != "high" || len(view.ThinkingLevels) != 1 ||
				!strings.Contains(outbound.String(), `"method":"thread/settings/update","params":{"threadId":"thread","model":"new","effort":"high"}`) || strings.Contains(outbound.String(), `"method":"turn/start"`) {
				t.Fatalf("view = %+v, err = %v, requests = %s", view, err, outbound)
			}
		})
	}
	rpc, outbound := fakeRemoteCodex(t, fmt.Sprintf(frames, `"result":{}`, "new", "high"))
	if _, err := readOrSendCodex(rpc, "/work", remoteRequest{SessionID: "thread", Model: "new", Thinking: "unsupported"}, nil, nil); err == nil || strings.Contains(outbound.String(), `"method":"thread/resume"`) {
		t.Fatalf("unsupported native effort: err = %v, requests = %s", err, outbound)
	}
}

func TestRemoteCodexNativeHugeItemResumesByStableID(t *testing.T) {
	text := strings.Repeat("大", remotePageBytes/2)
	const item = `{"turnId":"turn","item":{"id":"large","type":"agentMessage","text":%q}}`
	latestFrame := fmt.Sprintf(`{"id":1,"result":{"data":[`+item+`],"nextCursor":"older"}}`, text)
	thread := codexThread{ID: "thread", HistoryMode: "paginated"}
	rpc, _ := fakeRemoteCodex(t, latestFrame)
	latest, before, err := remoteCodexHistory(rpc, thread, "")
	if err != nil || before == "" {
		t.Fatalf("latest history: %q, %v", before, err)
	}

	const olderFrame = `{"id":1,"result":{"data":[` + item + `]}}
{"id":2,"result":{"data":[{"turnId":"turn","item":{"id":"previous","type":"agentMessage","text":"prior"}}]}}`
	rpc, outbound := fakeRemoteCodex(t, fmt.Sprintf(olderFrame, text))
	older, end, err := remoteCodexHistory(rpc, thread, before)
	if err != nil || end != "" || len(older) == 0 || older[0].Text != "prior" ||
		!strings.Contains(outbound.String(), `"method":"thread/items/read","params":{"threadId":"thread","turnId":"turn","itemIds":["large"]}`) ||
		!strings.Contains(outbound.String(), `"cursor":"older"`) {
		t.Fatalf("older: segments = %d, cursor = %q, err = %v, requests = %s", len(older), end, err, outbound)
	}
	assertCodexSegments(t, text, older[1:], latest)
	secondRPC, _ := fakeRemoteCodex(t, latestFrame)
	again, _, err := remoteCodexHistory(secondRPC, thread, "")
	if err != nil || len(again) != len(latest) || again[0].ID != latest[0].ID {
		t.Fatalf("unstable visible segment ID: %v", err)
	}
	foreign := codexThread{ID: "foreign", HistoryMode: "paginated"}
	if _, _, err := remoteCodexHistory(secondRPC, foreign, before); err != errCodexHistoryCursor {
		t.Fatalf("cross-thread cursor: %v", err)
	}
}

func TestRemoteCodexLegacyHugeRecordAndRolledBackTurns(t *testing.T) {
	text := strings.Repeat("大", remotePageBytes/2)
	path := fakeCodexRollout(t,
		`{"type":"event_msg","payload":{"type":"user_message","message":"kept"}}`,
		`{"type":"event_msg","payload":{"type":"agent_message","message":"old reply"}}`,
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"rolled back"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"another message in rolled back turn"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete"}}`,
		`{"type":"event_msg","payload":{"type":"thread_rolled_back","num_turns":1}}`,
		fmt.Sprintf(`{"type":"event_msg","payload":{"type":"agent_message","message":%q}}`, text))
	thread := codexThread{ID: "thread", CWD: "/work", Path: path}
	rpc, outbound := fakeRemoteCodex(t, "")
	latest, before, err := remoteCodexHistory(rpc, thread, "")
	if err != nil || before == "" {
		t.Fatalf("latest legacy history: cursor = %q, err = %v", before, err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.WriteString("{\"type\":\"event_msg\",\"payload\":{\"type\":\"agent_message\",\"message\":\"added later\"}}\n")
	if err := file.Close(); err != nil || writeErr != nil {
		t.Fatalf("append: %v, %v", writeErr, err)
	}
	older, before, err := remoteCodexHistory(rpc, thread, before)
	if err != nil || before != "" || len(older) < 2 || older[0].Text != "kept" || older[1].Text != "old reply" || outbound.Len() != 0 {
		t.Fatalf("older legacy history: segments = %d, cursor = %q, err = %v, requests = %s", len(older), before, err, outbound)
	}
	assertCodexSegments(t, text, older[2:], latest)
}

func TestRemoteCodexCatalogReadsNativeTitleForEmptyThread(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	home := t.TempDir()
	index := `{"id":"` + id + `","thread_name":"新会话"}` + "\n" + `{"id":"` + id + `","thread_name":"本机改名"}`
	if err := os.WriteFile(filepath.Join(home, "session_index.jsonl"), []byte(index), 0o600); err != nil {
		t.Fatal(err)
	}
	frames := `{"id":1,"result":{"thread":{"id":"` + id + `","cwd":"/work","originator":"microchat-runner","preview":"","name":"本机改名","path":"/private/rollout.jsonl","updatedAt":1}}}`
	rpc, outbound := fakeRemoteCodex(t, frames)
	listing := workspaceListing{project: "/work"}
	if err := listEmptyCodexThreads(rpc, &listing, home); err != nil {
		t.Fatal(err)
	}
	if items := listing.sessions(); len(items) != 1 || items[0].ID != id || items[0].Title != "本机改名" || strings.Contains(outbound.String(), "/private/") {
		t.Fatalf("empty listing = %+v, requests = %s", items, outbound)
	}
}

func assertCodexSegments(t *testing.T, text string, pages ...[]remoteMessage) {
	t.Helper()
	var all strings.Builder
	ids := make(map[string]bool)
	for _, page := range pages {
		bytes := 0
		for _, message := range page {
			if message.ID == "" || ids[message.ID] || !utf8.ValidString(message.Text) {
				t.Fatalf("bad segment id %q or invalid UTF-8", message.ID)
			}
			ids[message.ID] = true
			bytes += len(message.Text)
			all.WriteString(message.Text)
		}
		if bytes > remotePageBytes {
			t.Fatalf("page text = %d bytes", bytes)
		}
	}
	if all.String() != text {
		t.Fatalf("reassembled %d of %d bytes", all.Len(), len(text))
	}
}
