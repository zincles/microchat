package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const (
	managementCatalog = `{"remote_control":true,"workspace_management":true,"agents":` + conversationAgents + `}`
	browseRoots       = `{"action":"browse"}`
	browsePage        = `{"action":"browse","directory":"token_one","before":"page_one"}`
	addWorkspace      = `{"action":"add_workspace","agent_id":"codex","directory":"token_one"}`
	removeWorkspace   = `{"action":"remove_workspace","agent_id":"omp","workspace_id":"p1"}`
	createSession     = `{"action":"create","agent_id":"omp","workspace_id":"p2"}`
	renameSession     = `{"action":"rename","agent_id":"omp","workspace_id":"p1","session_id":"s1","title":"新会话名"}`
	historySession    = `{"action":"history","agent_id":"omp","workspace_id":"p1","session_id":"s1","before":"older"}`
)

func TestRunnerManagementAuthorization(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.register(t)
	defer d.release(t)
	readDevice := func() runnerView {
		t.Helper()
		w := d.serve(d.browserRequest(http.MethodGet, "/api/v1/runners", ""))
		wantRunnerConversationCode(t, w, http.StatusOK)
		return decodeBody[[]runnerView](t, w)[0]
	}
	if readDevice().WorkspaceManagement {
		t.Fatal("旧版 Runner 未上报能力")
	}
	for _, req := range []string{browseRoots, addWorkspace, removeWorkspace} {
		wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", req), http.StatusNotFound)
	}
	wrong := d
	wrong.owner = "not-the-runner-registration-key"
	wantRunnerConversationCode(t, wrong.catalog(managementCatalog), http.StatusForbidden)
	if readDevice().WorkspaceManagement {
		t.Fatal("错误的登记密钥绕过了目录登记权限")
	}
	wantRunnerConversationCode(t, d.catalog(strings.Replace(managementCatalog, `"remote_control":true,`, "", 1)), http.StatusNoContent)
	if view := readDevice(); view.WorkspaceManagement || view.RemoteControl || len(view.Agents) != 2 {
		t.Fatalf("旧版 Runner 的管理元数据不得开启远程控制: %+v", view)
	}
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", browseRoots), http.StatusForbidden)
	wantRunnerConversationCode(t, d.catalog(managementCatalog), http.StatusNoContent)
	if view := readDevice(); !view.WorkspaceManagement || !view.RemoteControl {
		t.Fatal("未公开 Runner 上报的 Linux 管理能力")
	}
	view := decodeBody[[]runnerView](t, d.serve(d.request(http.MethodGet, "/api/v1/runners", "")))
	if len(view) != 1 || len(view[0].Agents) != 2 || view[0].WorkspaceManagement || view[0].RemoteControl {
		t.Fatalf("未授权连接不应看到操作能力，也不能丢失目录: %+v", view)
	}
	for _, req := range []string{browseRoots, browsePage, addWorkspace, removeWorkspace, createSession, renameSession, historySession} {
		wantRunnerConversationCode(t, d.asOwner(http.MethodPost, d.jobPath(), req), http.StatusForbidden)
	}
	for _, req := range []string{
		`{"action":"exec","agent_id":"omp","workspace_id":"p1","session_id":"s1"}`,
		`{"action":"browse","agent_id":"omp"}`,
		`{"action":"browse","directory":"/private/project"}`,
		`{"action":"browse","before":"page_one"}`,
		`{"action":"browse","directory":"` + strings.Repeat("x", runnerDirectoryTokenMax+1) + `"}`,
		`{"action":"create","agent_id":"omp","workspace_id":"p1","session_id":"s1"}`,
		`{"action":"create","agent_id":"omp","workspace_id":"p1","prompt":"执行"}`,
		`{"action":"remove_workspace","agent_id":"omp","workspace_id":"p1","session_id":"s1"}`,
		`{"action":"add_workspace","agent_id":"omp","directory":"roots"}`,
		`{"action":"add_workspace","agent_id":"omp","directory":"token_one","before":"page_one"}`,
		`{"action":"rename","agent_id":"omp","workspace_id":"p1","session_id":"s1","title":" "}`,
		`{"action":"history","agent_id":"omp","workspace_id":"p1","session_id":"s1","model":"m"}`,
		`{"agent_id":"omp","workspace_id":"p1","session_id":"s1","before":"older"}`,
	} {
		wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", req), http.StatusUnprocessableEntity)
	}
	for _, req := range []string{
		strings.Replace(renameSession, `"p1"`, `"p2"`, 1),
		strings.Replace(historySession, `"s1"`, `"private-session"`, 1),
		strings.Replace(createSession, `"p2"`, `"private-project"`, 1),
		strings.Replace(removeWorkspace, `"omp"`, `"codex"`, 1),
		strings.Replace(addWorkspace, `"codex"`, `"private-agent"`, 1),
	} {
		wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", req), http.StatusNotFound)
	}
	job := runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", browseRoots))
	d.device.OS = "windows"
	d.heartbeat(t)
	if readDevice().WorkspaceManagement {
		t.Fatal("非 Linux 设备不应暴露文件夹管理能力")
	}
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
	for _, req := range []string{browseRoots, addWorkspace, removeWorkspace} {
		wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", req), http.StatusNotFound)
	}
}

func claimManagementJob(t *testing.T, d runnerConversationTestDevice, body string) (string, string) {
	t.Helper()
	job := runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", body))
	w := d.asOwner(http.MethodGet, d.jobPath()+"/next", "")
	wantRunnerConversationCode(t, w, http.StatusOK)
	item := decodeBody[struct {
		ID string `json:"id"`
		runnerConversationRequest
	}](t, w)
	var request runnerConversationRequest
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		t.Fatal(err)
	}
	if "/"+item.ID != job || item.runnerConversationRequest != request {
		t.Fatalf("领取到错误的任务元组: %s", w.Body)
	}
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, d.jobPath()+job+"/approval", conversationAsk), http.StatusConflict)
	return job, d.jobPath() + job + "/result"
}

func getManagementResult(t *testing.T, d runnerConversationTestDevice, job string) runnerConversationResult {
	t.Helper()
	w := d.asBrowser(http.MethodGet, job, "")
	wantRunnerConversationCode(t, w, http.StatusOK)
	status := decodeBody[runnerConversationStatus](t, w)
	if status.State != "done" || status.Approval != nil || status.Result == nil {
		t.Fatalf("任务未完成: %s", w.Body)
	}
	return *status.Result
}

func TestRunnerManagementMutationAndScope(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.heartbeat(t)
	defer d.release(t)
	wantRunnerConversationCode(t, d.catalog(managementCatalog), http.StatusNoContent)

	job, result := claimManagementJob(t, d, createSession)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"title":"缺少标识"}}`), http.StatusUnprocessableEntity)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"session_id":"new","title":"新会话","thinking_levels":[{"id":"high","label":"高"}]}}`), http.StatusNoContent)
	if got := getManagementResult(t, d, job); got.SessionID != "new" || len(got.ThinkingLevels) != 1 {
		t.Fatalf("新建回执不符: %+v", got)
	}
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", `{"agent_id":"omp","workspace_id":"p2","session_id":"new"}`), http.StatusNotFound)

	job, result = claimManagementJob(t, d, renameSession)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"session_id":"other","title":"新会话名"}}`), http.StatusUnprocessableEntity)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"session_id":"s1","title":"新会话名","before":"leak"}}`), http.StatusUnprocessableEntity)
	renamedCatalog := strings.Replace(managementCatalog, `{"id":"s1"}`, `{"id":"s1","title":"新会话名"}`, 1)
	wantRunnerConversationCode(t, d.catalog(renamedCatalog), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"session_id":"s1","title":"新会话名"}}`), http.StatusNoContent)
	if got := getManagementResult(t, d, job); got.SessionID != "s1" || got.Title != "新会话名" {
		t.Fatalf("重命名回执不符: %+v", got)
	}

	addJob, addResult := claimManagementJob(t, d, addWorkspace)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, addResult, `{"result":{"directory":{"id":"token_one","name":"不应返回浏览结果","entries":[]}}}`), http.StatusUnprocessableEntity)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, addResult, `{"result":{}}`), http.StatusNoContent)
	getManagementResult(t, d, addJob)

	removedCatalog := strings.Replace(renamedCatalog, `"status":"ready","workspaces":[{"id":"p1","name":"项目一","sessions":[{"id":"s1","title":"新会话名"}]},{"id":"p2","name":"项目二","sessions":[]}]`, `"status":"not_shared"`, 1)
	unclaimed := runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", removeWorkspace))
	wantRunnerConversationCode(t, d.catalog(removedCatalog), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, unclaimed, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.asOwner(http.MethodGet, d.jobPath()+"/next", ""), http.StatusNoContent)

	wantRunnerConversationCode(t, d.catalog(renamedCatalog), http.StatusNoContent)
	removeJob, removeResult := claimManagementJob(t, d, removeWorkspace)
	wantRunnerConversationCode(t, d.catalog(removedCatalog), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, removeResult, `{"result":{"title":"不得披露内容"}}`), http.StatusUnprocessableEntity)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, removeResult, `{"result":{"sync_pending":true}}`), http.StatusNoContent)
	if got := getManagementResult(t, d, removeJob); !got.SyncPending || len(got.Messages) != 0 || got.Directory != nil {
		t.Fatalf("移除回执内容不符: %+v", got)
	}
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", removeWorkspace), http.StatusNotFound)
	wantRunnerConversationCode(t, d.catalog(renamedCatalog), http.StatusNoContent)
	failedJob, failedResult := claimManagementJob(t, d, removeWorkspace)
	wantRunnerConversationCode(t, d.catalog(removedCatalog), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, failedResult, `{"error":"不能转发的本机错误正文"}`), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, failedJob, ""), http.StatusNotFound)

	wantRunnerConversationCode(t, d.catalog(strings.Replace(removedCatalog, `"workspace_management":true`, `"workspace_management":false`, 1)), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, removeJob, ""), http.StatusNotFound)
}

func TestRunnerManagementBoundedPages(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.heartbeat(t)
	defer d.release(t)
	wantRunnerConversationCode(t, d.catalog(managementCatalog), http.StatusNoContent)
	job, result := claimManagementJob(t, d, `{"agent_id":"omp","workspace_id":"p1","session_id":"s1","model":"local/model","thinking":"high"}`)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"session_id":"s1","before":"older","messages":[{"id":"m2","role":"assistant","text":"最新回复"}],"model":"local/model","thinking":"high","models":[{"id":"local/model","name":"本地模型","thinking_levels":[{"id":"high","label":"高"}]}]}}`), http.StatusNoContent)
	if got := getManagementResult(t, d, job); got.Before != "older" || got.Thinking != "high" || len(got.Models) != 1 || len(got.Models[0].ThinkingLevels) != 1 {
		t.Fatalf("模型与思考档位未往返透传: %+v", got)
	}

	job, result = claimManagementJob(t, d, historySession)
	for _, bad := range []string{
		`{"result":{"before":"earlier","messages":[]}}`,
		`{"result":{"before":"older","messages":[{"id":"m1","role":"user","text":"重复的游标"}]}}`,
		`{"result":{"messages":[{"role":"user","text":"缺少消息标识"}]}}`,
		`{"result":{"messages":[{"id":"m1","role":"user","text":"一"},{"id":"m1","role":"assistant","text":"二"}]}}`,
		`{"result":{"model":"history must not carry model metadata"}}`,
		`{"result":{"messages":[{"id":"m1","role":"assistant","text":"` + strings.Repeat("x", runnerHistoryTextMax+1) + `"}]}}`,
	} {
		wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, bad), http.StatusUnprocessableEntity)
	}
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"before":"earlier","messages":[{"id":"m1","role":"assistant","text":"`+strings.Repeat("x", runnerHistoryTextMax)+`"}]}}`), http.StatusNoContent)
	if got := getManagementResult(t, d, job); got.Before != "earlier" || len(got.Messages) != 1 || got.Messages[0].ID != "m1" || len(got.Messages[0].Text) != runnerHistoryTextMax {
		t.Fatalf("历史页游标或文本被意外截断: 游标 %q、消息数 %d", got.Before, len(got.Messages))
	}

	job, result = claimManagementJob(t, d, browseRoots)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"directory":{"id":"roots","name":"工作机文件夹","entries":[{"id":"token_one","name":"用户目录"}]}}}`), http.StatusNoContent)
	if got := getManagementResult(t, d, job); got.Directory == nil || got.Directory.ID != "roots" || len(got.Directory.Entries) != 1 {
		t.Fatalf("文件夹入口不符: %+v", got)
	}

	job, result = claimManagementJob(t, d, browsePage)
	for _, bad := range []string{
		`{"result":{"directory":{"id":"other","name":"项目","entries":[]}}}`,
		`{"result":{"directory":{"id":"token_one","name":"/private/project","entries":[]}}}`,
		`{"result":{"directory":{"id":"token_one","name":"项目","entries":[{"id":"token_child","name":"子目录"}],"next":"page_one"}}}`,
		`{"result":{"directory":{"id":"token_one","name":"项目","entries":[]},"messages":[{"id":"m1","role":"user","text":"不得返回会话内容"}]}}`,
	} {
		wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, bad), http.StatusUnprocessableEntity)
	}
	entries := make([]string, runnerDirectoryPageMax+1)
	for i := range entries {
		entries[i] = fmt.Sprintf(`{"id":"token_child_%d","name":"目录 %d"}`, i, i)
	}
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"directory":{"id":"token_one","name":"项目","entries":[`+strings.Join(entries, ",")+`]}}}`), http.StatusUnprocessableEntity)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, result, `{"result":{"directory":{"id":"token_one","name":"项目","parent":"roots","entries":[{"id":"token_child","name":"子目录"}],"next":"page_two"}}}`), http.StatusNoContent)
	if got := getManagementResult(t, d, job); got.Directory == nil || got.Directory.Next != "page_two" || len(got.Directory.Entries) != 1 {
		t.Fatalf("文件夹页不符: %+v", got)
	}
}
