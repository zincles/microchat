package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const workspaceSessionAddress = `"agent_id":"omp","workspace_id":"p1","session_id":"s1"`

func workspaceSessionRequest(action, params string) string {
	return `{"action":"` + action + `",` + workspaceSessionAddress + params + `}`
}

func TestRunnerWorkspaceReadScope(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.heartbeat(t)
	defer d.release(t)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)

	for _, req := range []string{
		workspaceSessionRequest("session_info", `,"prompt":""`),
		workspaceSessionRequest("session_info", `,"file_path":null`),
		workspaceSessionRequest("session_info", `,"session_id":"s1"`),
		`{"action":"session_info","agent_id":"omp","workspace_id":"p1"}`,
		workspaceSessionRequest("workspace_files", `,"file_path":"/private"`),
		workspaceSessionRequest("workspace_files", `,"file_path":"dir/../leaf"`),
		workspaceSessionRequest("workspace_files", `,"file_path":"dir//leaf"`),
		workspaceSessionRequest("workspace_files", `,"file_path":"dir\\leaf"`),
		workspaceSessionRequest("workspace_files", `,"file_path":"dir/\u0000"`),
		workspaceSessionRequest("workspace_files", `,"file_path":"dir/\ud800"`),
		workspaceSessionRequest("workspace_files", `,"file_path":"`+strings.Repeat("a/", runnerWorkspacePathMax/2)+`a"`),
		workspaceSessionRequest("workspace_files", `,"before":"`+strings.Repeat("a", runnerWorkspaceNameMax+1)+`"`),
		workspaceSessionRequest("workspace_files", `,"before":"dir/leaf"`),
		workspaceSessionRequest("workspace_file", `,"file_path":""`),
		workspaceSessionRequest("workspace_file", `,"file_path":"file","before":""`),
		workspaceSessionRequest("history", `,"file_path":"file"`),
	} {
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", req), http.StatusUnprocessableEntity)
	}
	for _, action := range []string{"session_info", "workspace_files", "workspace_file"} {
		params := ""
		if action == "workspace_file" {
			params = `,"file_path":"file"`
		}
		req := workspaceSessionRequest(action, params)
		for _, pair := range [][2]string{{`"p1"`, `"p2"`}, {`"s1"`, `"private-session"`}, {`"omp"`, `"codex"`}} {
			wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", strings.Replace(req, pair[0], pair[1], 1)), http.StatusNotFound)
		}
	}

	var unicodeRequest runnerConversationRequest
	if err := json.Unmarshal([]byte(workspaceSessionRequest("workspace_file", `,"file_path":"\ud83d\ude42"`)), &unicodeRequest); err != nil ||
		!unicodeRequest.valid() || unicodeRequest.FilePath != "🙂" {
		t.Fatalf("拒绝成对的 Unicode 代理码点: %v", err)
	}
	job, result := claimManagementJob(t, d, workspaceSessionRequest("session_info", ""))
	rejected := d.call(http.MethodPut, result, `{"result":{"info":{"path":"/private/project","turns":0,"credential":"private-value"}}}`)
	wantRunnerConversationCode(t, rejected, http.StatusBadRequest)
	if strings.Contains(rejected.Body.String(), "private-value") || strings.Contains(rejected.Body.String(), "/private/project") {
		t.Fatal("拒绝结果时泄露了原始数据")
	}
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
	wantRunnerConversationCode(t, d.call(http.MethodPut, result, `{"result":{"info":{"path":"/private/project","turns":0}}}`), http.StatusNoContent)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
	if info := getManagementResult(t, d, job).Info; info == nil || info.Path != "/private/project" || info.Turns != 0 {
		t.Fatalf("错误的会话信息: %+v", info)
	}
	wantRunnerConversationCode(t, d.catalog(strings.Replace(conversationCatalog, `[{"id":"s1"}]`, `[]`, 1)), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
}

func TestRunnerWorkspaceReadEnvelopes(t *testing.T) {
	entry := `{"name":"b","kind":"file","size":0}`
	for _, tc := range []struct {
		action, params, valid string
		invalid              []string
	}{
		{"session_info", "", `{"info":{"path":"/project","turns":0,"updated_at":"2026-12-04T12:00:00Z"}}`, []string{
			`{"info":{"path":"/project"}}`, `{"info":{"path":"project","turns":0}}`,
			`{"info":{"path":"/project","turns":-1}}`, `{"info":{"path":"/project","turns":null}}`,
			`{"info":{"path":"/project","turns":0,"updated_at":"private-metadata"}}`,
			`{"info":{"path":"/project","turns":0,"credential":"private-value"}}`,
			`{"info":{"path":"/project","turns":0},"models":null}`,
			`{"info":{"path":"/project","turns":0},"messages":[]}`,
			`{"info":{"path":"/project","turns":0},"model":""}`,
			`{"info":{"path":"/project","turns":0},"read_only":false}`,
			`{"info":{"path":"/wrong","path":"/project","turns":0}}`,
			`{"info":{"Path":"/project","turns":0}}`,
			`{"files":{"path":"","entries":[]}}`,
		}},
		{"workspace_files", `,"before":"a"`, `{"files":{"path":"","entries":[` + entry + `]}}`, []string{
			`{"files":{"entries":[]}}`, `{"files":{"path":"","entries":null}}`,
			`{"files":{"path":"wrong","entries":[]}}`,
			`{"files":{"path":"","entries":[` + entry + `,` + entry + `]}}`,
			`{"files":{"path":"","entries":[` + strings.Replace(entry, `"b"`, `"a"`, 1) + `]}}`,
			`{"files":{"path":"","entries":[` + strings.Replace(entry, `"b"`, `"dir/leaf"`, 1) + `]}}`,
			`{"files":{"path":"","entries":[` + strings.Replace(entry, `"size":0`, `"size":-1`, 1) + `]}}`,
			`{"files":{"path":"","entries":[` + entry + `],"next":"c"}}`,
			`{"files":{"path":"","entries":[` + strings.TrimSuffix(strings.Repeat(entry+",", runnerDirectoryPageMax+1), ",") + `]}}`,
		}},
		{"workspace_file", `,"file_path":"dir/leaf"`, `{"file":{"path":"dir/leaf","kind":"text","text":""}}`, []string{
			`{"file":{"path":"dir/leaf","kind":"text"}}`,
			`{"file":{"path":"dir/leaf","kind":"text","text":null}}`,
			`{"file":{"path":"dir/leaf","kind":"binary","text":""}}`,
			`{"file":{"path":"dir/leaf","kind":"binary","truncated":false}}`,
			`{"file":{"path":"dir/leaf","kind":"text","text":"\u0000"}}`,
			`{"file":{"path":"dir/leaf","kind":"text","text":"\ud800"}}`,
			`{"file":{"path":"other","kind":"binary"}}`,
			`{"file":{"path":"dir/leaf","kind":"text","text":"` + strings.Repeat("界", runnerWorkspaceTextMax/3+1) + `"}}`,
		}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			var req runnerConversationRequest
			if err := json.Unmarshal([]byte(workspaceSessionRequest(tc.action, tc.params)), &req); err != nil || !req.valid() {
				t.Fatalf("无效的测试请求: %v", err)
			}
			for i, body := range tc.invalid {
				var result runnerConversationResult
				if err := json.Unmarshal([]byte(body), &result); err == nil && result.validFor(req) {
					t.Errorf("接受了无效的结果 %d", i)
				}
			}
			var result runnerConversationResult
			if err := json.Unmarshal([]byte(tc.valid), &result); err != nil || !result.validFor(req) {
				t.Fatalf("拒绝了有效结果: %v", err)
			}
			result.normalize(tc.action)
			body, err := json.Marshal(result)
			if err != nil || string(body) != tc.valid {
				t.Fatalf("结果格式已改变: %s (%v)", body, err)
			}
		})
	}

	files := runnerWorkspaceFiles{Entries: make([]runnerWorkspaceEntry, runnerDirectoryPageMax)}
	for i := range files.Entries {
		files.Entries[i] = runnerWorkspaceEntry{Name: fmt.Sprintf("file-%02d", i), Kind: "file"}
	}
	files.Next = files.Entries[len(files.Entries)-1].Name
	if !files.validFor(runnerConversationRequest{}) {
		t.Fatal("拒绝了完整的有效分页")
	}
	text := strings.Repeat("x", runnerWorkspaceTextMax)
	if !(runnerWorkspaceFile{Path: "x", Kind: "text", Text: &text}).validFor(runnerConversationRequest{FilePath: "x"}) {
		t.Fatal("拒绝了恰好达到字节上限的预览")
	}
}
