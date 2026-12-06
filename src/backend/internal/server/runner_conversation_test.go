package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"microchat/internal/runner"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
)

const (
	conversationAgents  = `[{"id":"omp","name":"OMP","status":"ready","workspaces":[{"id":"p1","name":"项目一","sessions":[{"id":"s1"}]},{"id":"p2","name":"项目二","sessions":[]}]},{"id":"codex","name":"Codex","status":"not_shared"}]`
	conversationCatalog = `{"agents":` + conversationAgents + `}`
	conversationTuple   = `{"agent_id":"omp","workspace_id":"p1","session_id":"s1"}`
	conversationPrompt  = `{"agent_id":"omp","workspace_id":"p1","session_id":"s1","prompt":"继续聊天","model":"local/model"}`
	conversationResult  = `{"result":{"messages":[{"role":"user","text":"继续聊天"},{"role":"assistant","text":"回复"}],"models":[{"id":"local/model","name":"Local model"}],"model":"local/model"}}`
	conversationAsk     = `{"id":"ask-1","title":"原生工具请求","detail":"命令详情","options":[{"id":"once","label":"允许一次"},{"id":"deny","label":"拒绝"}]}`
	conversationVote    = `{"id":"ask-1","option_id":"once"}`
)

type runnerConversationTestDevice struct {
	api    http.Handler
	device runner.Device
}

func newConversationTestDevice(api http.Handler) runnerConversationTestDevice {
	return runnerConversationTestDevice{
		api:    api,
		device: runner.Device{ID: uuid.NewString(), Name: "测试设备", OS: "linux", Arch: "amd64"},
	}
}

func (d runnerConversationTestDevice) devicePath() string { return "/api/v1/runners/" + d.device.ID }
func (d runnerConversationTestDevice) jobPath() string    { return d.devicePath() + "/conversation" }

func (d runnerConversationTestDevice) request(method, path, body string) *http.Request {
	return httptest.NewRequest(method, "http://chat.example"+path, strings.NewReader(body))
}

func (d runnerConversationTestDevice) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.api.ServeHTTP(w, r)
	return w
}

func (d runnerConversationTestDevice) conversation(method, subpath, body string) *httptest.ResponseRecorder {
	return d.call(method, d.jobPath()+subpath, body)
}

func (d runnerConversationTestDevice) call(method, path, body string) *httptest.ResponseRecorder {
	return d.serve(d.request(method, path, body))
}

func (d runnerConversationTestDevice) heartbeat(t *testing.T) {
	t.Helper()
	body, err := json.Marshal(d.device)
	if err != nil {
		t.Fatal(err)
	}
	wantRunnerConversationCode(t, d.call(http.MethodPost, "/api/v1/runners/heartbeat", string(body)), http.StatusNoContent)
}

func (d runnerConversationTestDevice) catalog(body string) *httptest.ResponseRecorder {
	return d.call(http.MethodPut, d.devicePath()+"/catalog", body)
}

func (d runnerConversationTestDevice) register(t *testing.T) {
	t.Helper()
	d.heartbeat(t)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
}

func (d runnerConversationTestDevice) release(t *testing.T) {
	t.Helper()
	wantRunnerConversationCode(t, d.call(http.MethodDelete, d.devicePath(), ""), http.StatusNoContent)
}

func wantRunnerConversationCode(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("HTTP %d，预期 %d：%s", w.Code, want, w.Body)
	}
	if want >= 400 {
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || envelope.Error.Code == "" || envelope.Error.Message == "" {
			t.Fatalf("缺少标准错误体：%s (%v)", w.Body, err)
		}
	}
}

func runnerConversationTestJob(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	wantRunnerConversationCode(t, w, http.StatusAccepted)
	id := decodeBody[struct {
		ID string `json:"id"`
	}](t, w).ID
	if _, err := uuid.Parse(id); err != nil {
		t.Fatalf("无效的任务 ID %q", id)
	}
	return "/" + id
}

func TestRunnerConversationScope(t *testing.T) {
	api := newDummySandboxWith(t, true).server.Handler()
	d := newConversationTestDevice(api)
	other := newConversationTestDevice(api)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", conversationTuple), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNotFound)
	d.heartbeat(t)
	defer d.release(t)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", conversationTuple), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
	other.register(t)
	defer other.release(t)

	for _, req := range []string{
		strings.Replace(conversationTuple, `"p1"`, `"p2"`, 1),
		strings.Replace(conversationTuple, `"s1"`, `"not-found"`, 1),
		strings.Replace(conversationTuple, `"omp"`, `"codex"`, 1),
	} {
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", req), http.StatusNotFound)
	}
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", strings.TrimSuffix(conversationTuple, `}`)+`,"cwd":"/tmp/private"}`), http.StatusBadRequest)

	job := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
	wantRunnerConversationCode(t, other.conversation(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, other.conversation(http.MethodPut, job+"/result", conversationResult), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusOK)
	wantRunnerConversationCode(t, d.catalog(strings.Replace(conversationCatalog, `[{"id":"s1"}]`, `[]`, 1)), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)

	job = runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusOK)
	wantRunnerConversationCode(t, d.catalog(`{"agents":[]}`), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", conversationResult), http.StatusNotFound)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
}

func TestRunnerConversationRefreshCatalog(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.heartbeat(t)
	defer d.release(t)
	const refresh = `{"action":"refresh_catalog"}`
	for _, extra := range []string{`"agent_id":"omp"`, `"workspace_id":"p1"`, `"session_id":"s1"`, `"prompt":"刷新"`} {
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", `{"action":"refresh_catalog",`+extra+`}`), http.StatusUnprocessableEntity)
	}
	job := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", refresh))
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", refresh), http.StatusConflict)
	w := d.conversation(http.MethodGet, "/next", "")
	wantRunnerConversationCode(t, w, http.StatusOK)
	if got := decodeBody[map[string]string](t, w); len(got) != 2 || got["id"] != strings.TrimPrefix(job, "/") || got["action"] != "refresh_catalog" {
		t.Fatalf("设备刷新领取体不符：%s", w.Body)
	}
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
	for _, invalid := range []string{`{"result":{"session_id":"s1"}}`, `{"result":{"read_only":true}}`, `{"result":{"messages":[]}}`} {
		wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", invalid), http.StatusUnprocessableEntity)
	}
	wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", `{"result":{"sync_pending":true}}`), http.StatusNoContent)
	if got := getManagementResult(t, d, job); !got.SyncPending {
		t.Fatalf("刷新回执不符：%+v", got)
	}
}

func TestRunnerConversationDeleteCatalogBeforeResult(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.heartbeat(t)
	defer d.release(t)
	const shared = `{"agents":[{"id":"omp","name":"OMP","status":"ready","workspaces":[{"id":"p1","name":"项目一","sessions":[{"id":"s1"}]}]},{"id":"codex","name":"Codex","status":"not_shared"}]}`
	const deleted = `{"agents":[{"id":"omp","name":"OMP","status":"not_shared"},{"id":"codex","name":"Codex","status":"not_shared"}]}`
	const remove = `{"action":"delete","agent_id":"omp","workspace_id":"p1","session_id":"s1"}`
	wantRunnerConversationCode(t, d.catalog(shared), http.StatusNoContent)
	for _, invalid := range []string{
		`{"action":"delete","agent_id":"omp","workspace_id":"p1"}`,
		strings.TrimSuffix(remove, `}`) + `,"title":"不得改名"}`,
	} {
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", invalid), http.StatusUnprocessableEntity)
	}
	for _, outside := range []string{
		strings.Replace(remove, `"omp"`, `"codex"`, 1),
		strings.Replace(remove, `"p1"`, `"p2"`, 1),
		strings.Replace(remove, `"s1"`, `"s2"`, 1),
	} {
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", outside), http.StatusNotFound)
	}
	unclaimed := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", remove))
	wantRunnerConversationCode(t, d.catalog(deleted), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, unclaimed, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.catalog(shared), http.StatusNoContent)

	job, result := claimManagementJob(t, d, remove)
	wantRunnerConversationCode(t, d.catalog(deleted), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", remove), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", `{"action":"refresh_catalog"}`), http.StatusConflict)
	for _, invalid := range []string{
		`{"result":{"messages":[{"role":"assistant","text":"不得披露原生内容"}]}}`,
		`{"result":{"session_id":"s1"}}`,
		`{"result":{"read_only":true}}`,
	} {
		wantRunnerConversationCode(t, d.call(http.MethodPut, result, invalid), http.StatusUnprocessableEntity)
	}
	wantRunnerConversationCode(t, d.call(http.MethodPut, result, `{"result":{}}`), http.StatusNoContent)
	w := d.conversation(http.MethodGet, job, "")
	wantRunnerConversationCode(t, w, http.StatusOK)
	if got := decodeBody[struct {
		State  string                     `json:"state"`
		Result map[string]json.RawMessage `json:"result"`
	}](t, w); got.State != "done" || got.Result == nil || len(got.Result) != 0 {
		t.Fatalf("删除回执不符：%s", w.Body)
	}

	wantRunnerConversationCode(t, d.catalog(shared), http.StatusNoContent)
	failed, failedResult := claimManagementJob(t, d, remove)
	wantRunnerConversationCode(t, d.catalog(deleted), http.StatusNoContent)
	wantRunnerConversationCode(t, d.call(http.MethodPut, failedResult, `{"error":"不能转发的本机错误正文"}`), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, failed, ""), http.StatusNotFound)
}

func TestRunnerOperationsRejectCrossOrigin(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.register(t)
	defer d.release(t)
	job := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationPrompt))

	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/v1/runners", ""},
		{http.MethodGet, runner.ConnectPath, ""},
		{http.MethodPost, "/api/v1/runners/heartbeat", ""},
		{http.MethodDelete, d.devicePath(), ""},
		{http.MethodPut, d.devicePath()+"/catalog", conversationCatalog},
		{http.MethodPost, d.jobPath(), conversationPrompt},
		{http.MethodGet, d.jobPath()+job, ""},
		{http.MethodGet, d.jobPath()+"/next", ""},
		{http.MethodHead, d.jobPath()+"/next", ""},
		{http.MethodPut, d.jobPath()+job+"/result", conversationResult},
		{http.MethodPut, d.jobPath()+job+"/stream", `{"from":0,"text":"回复"}`},
		{http.MethodPut, d.jobPath()+job+"/approval", conversationAsk},
		{http.MethodPost, d.jobPath()+job+"/approval", conversationVote},
		{http.MethodGet, d.jobPath()+job+"/approval", ""},
		{http.MethodHead, d.jobPath()+job+"/approval", ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			r := d.request(tc.method, tc.path, tc.body)
			r.Header.Set("Origin", "http://cross-origin.example")
			wantRunnerConversationCode(t, d.serve(r), http.StatusForbidden)
			r = d.request(tc.method, tc.path, tc.body)
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			wantRunnerConversationCode(t, d.serve(r), http.StatusForbidden)
		})
	}

	sameOrigin := d.request(http.MethodGet, d.jobPath()+"/next", "")
	sameOrigin.Header.Set("Origin", "http://chat.example")
	sameOrigin.Header.Set("Sec-Fetch-Site", "same-origin")
	wantRunnerConversationCode(t, d.serve(sameOrigin), http.StatusOK)
}

func TestRunnerConversationOneShotAndApprovals(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.register(t)
	defer d.release(t)
	next := d.jobPath() + "/next"
	wantRunnerConversationCode(t, d.call(http.MethodGet, next, ""), http.StatusNoContent)

	responses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { responses <- d.conversation(http.MethodPost, "", conversationPrompt) }()
	}
	a, b := <-responses, <-responses
	if a.Code == http.StatusConflict {
		a, b = b, a
	}
	job := runnerConversationTestJob(t, a)
	wantRunnerConversationCode(t, b, http.StatusConflict)
	resultURL := d.jobPath() + job + "/result"
	approvalURL := d.jobPath() + job + "/approval"
	wantRunnerConversationCode(t, d.call(http.MethodPut, approvalURL, conversationAsk), http.StatusConflict)
	wantRunnerConversationCode(t, d.call(http.MethodPut, resultURL, conversationResult), http.StatusConflict)
	wantRunnerConversationCode(t, d.call(http.MethodHead, next, ""), http.StatusMethodNotAllowed)
	for range 2 {
		go func() { responses <- d.call(http.MethodGet, next, "") }()
	}
	a, b = <-responses, <-responses
	if a.Code == http.StatusNoContent {
		a, b = b, a
	}
	wantRunnerConversationCode(t, a, http.StatusOK)
	wantRunnerConversationCode(t, b, http.StatusNoContent)
	type claimRequest runnerConversationRequest
	item := decodeBody[struct {
		ID string `json:"id"`
		claimRequest
	}](t, a)
	if "/"+item.ID != job || item.AgentID != "omp" || item.WorkspaceID != "p1" || item.SessionID != "s1" || item.Prompt != "继续聊天" || item.Model != "local/model" {
		t.Fatalf("工作内容与浏览器请求不符：%s", a.Body)
	}
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", conversationTuple), http.StatusConflict)

	wantRunnerConversationCode(t, d.conversation(http.MethodPost, job+"/approval", conversationVote), http.StatusConflict)
	wantRunnerConversationCode(t, d.call(http.MethodPut, approvalURL, conversationAsk), http.StatusNoContent)
	wantRunnerConversationCode(t, d.call(http.MethodPut, approvalURL, strings.Replace(conversationAsk, "ask-1", "ask-2", 1)), http.StatusConflict)
	status := func() runnerConversationStatus {
		t.Helper()
		w := d.conversation(http.MethodGet, job, "")
		wantRunnerConversationCode(t, w, http.StatusOK)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("未禁止缓存会话状态")
		}
		return decodeBody[runnerConversationStatus](t, w)
	}
	if pending := status(); pending.State != "pending" || pending.Approval == nil || pending.Approval.ID != "ask-1" || len(pending.Approval.Options) != 2 {
		t.Fatalf("待审批状态不符：%+v", pending)
	}
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, job+"/approval", strings.Replace(conversationVote, "ask-1", "injected", 1)), http.StatusConflict)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, job+"/approval", strings.Replace(conversationVote, "once", "always", 1)), http.StatusUnprocessableEntity)
	wantRunnerConversationCode(t, d.call(http.MethodGet, approvalURL, ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.call(http.MethodPut, resultURL, conversationResult), http.StatusConflict)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, job+"/approval", conversationVote), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, job+"/approval", strings.Replace(conversationVote, "once", "deny", 1)), http.StatusConflict)
	if got := status(); got.Approval != nil || got.State != "pending" {
		t.Fatalf("已决定但未领取的审批仍然可用：%+v", got)
	}
	wantRunnerConversationCode(t, d.call(http.MethodHead, approvalURL, ""), http.StatusMethodNotAllowed)
	vote := d.call(http.MethodGet, approvalURL, "")
	wantRunnerConversationCode(t, vote, http.StatusOK)
	if got := decodeBody[runnerApprovalDecision](t, vote); got.ID != "ask-1" || got.OptionID != "once" {
		t.Fatalf("审批结果不符：%s", vote.Body)
	}
	wantRunnerConversationCode(t, d.call(http.MethodGet, approvalURL, ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.call(http.MethodPut, approvalURL, conversationAsk), http.StatusConflict)

	wantRunnerConversationCode(t, d.call(http.MethodPut, resultURL, `{"result":{},"error":"同时包含结果和错误"}`), http.StatusUnprocessableEntity)
	wantRunnerConversationCode(t, d.call(http.MethodPut, resultURL, conversationResult), http.StatusNoContent)
	wantRunnerConversationCode(t, d.call(http.MethodPut, resultURL, `{"error":"覆盖结果"}`), http.StatusConflict)
	if got := status(); got.State != "done" || got.Result == nil || len(got.Result.Messages) != 2 || got.Result.Messages[1].Text != "回复" || got.Result.Model != "local/model" || len(got.Result.Models) != 1 {
		t.Fatalf("会话结果不符：%+v", got)
	}
	second := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
	wantRunnerConversationCode(t, d.call(http.MethodGet, next, ""), http.StatusOK)
	wantRunnerConversationCode(t, d.conversation(http.MethodPut, second+"/result", `{"error":"原生会话不可用"}`), http.StatusNoContent)
	w := d.conversation(http.MethodGet, second, "")
	wantRunnerConversationCode(t, w, http.StatusOK)
	if got := decodeBody[runnerConversationStatus](t, w); got.State != "failed" || got.Error != "原生会话不可用" {
		t.Fatalf("错误结果不符：%s", w.Body)
	}
	if got := status(); got.State != "done" {
		t.Fatalf("下一次任务覆盖了尚可读取的结果：%+v", got)
	}
}

func TestRunnerConversationRegistrationReplacement(t *testing.T) {
	api := newDummySandboxWith(t, true).server.Handler()
	d := newConversationTestDevice(api)
	d.register(t)
	job := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusOK)
	w := httptest.NewServer(api)
	defer w.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, w.URL+runner.ConnectPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, d.device); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := wsjson.Read(ctx, conn, &id); err != nil || id != d.device.ID {
		t.Fatalf("替换登记回执 %q，错误 %v", id, err)
	}
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", conversationResult), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", conversationTuple), http.StatusNotFound)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
	job = runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
	d.heartbeat(t) // 从 WebSocket 切回 HTTP 后必须重新上报目录。
	defer d.release(t)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, "", conversationTuple), http.StatusNotFound)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
}

func TestRunnerRegistrationReplacementRejectsInFlightBodies(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.register(t)
	t.Cleanup(func() { d.release(t) })

	start := func(method, path, body string) func() {
		t.Helper()
		started := make(chan struct{})
		resume := make(chan struct{})
		resumeRead := func() {
			select {
			case <-resume:
			default:
				close(resume)
			}
		}
		t.Cleanup(resumeRead)
		result := make(chan *httptest.ResponseRecorder, 1)
		r := httptest.NewRequest(method, "http://chat.example"+path, &blockedRunnerBody{
			Reader: strings.NewReader(body), started: started, resume: resume,
		})
		go func() { result <- d.serve(r) }()
		select {
		case <-started:
		case w := <-result:
			t.Fatalf("请求未读取登记对应的请求体：HTTP %d %s", w.Code, w.Body)
		case <-time.After(time.Second):
			t.Fatal("等待 Runner 读取请求体超时")
		}
		return func() {
			t.Helper()
			resumeRead()
			wantRunnerConversationCode(t, <-result, http.StatusNotFound)
		}
	}
	staleCatalog := start(http.MethodPut, d.devicePath()+"/catalog", `{"agents":[]}`)
	job := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationPrompt))
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusOK)
	wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/stream", `{"from":0,"text":"预览"}`), http.StatusNoContent)
	staleStream := start(http.MethodPut, d.jobPath()+job+"/stream", `{"from":6,"text":"继续"}`)
	staleJob := start(http.MethodPost, d.jobPath(), conversationTuple)
	d.release(t)
	d.register(t)
	staleCatalog()
	staleJob()
	staleStream()
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, job+"?from=6", ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
	runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
}

type blockedRunnerBody struct {
	io.Reader
	started chan struct{}
	resume  <-chan struct{}
}

func (body *blockedRunnerBody) Read(p []byte) (int, error) {
	if body.started != nil {
		close(body.started)
		<-body.resume
		body.started = nil
	}
	return body.Reader.Read(p)
}


func TestRunnerConversationLeaseAndExpiry(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	synctest.Test(t, func(t *testing.T) {
		d.register(t)
		advance := func(duration time.Duration) {
			for duration > 0 {
				step := min(duration, 30*time.Second)
				time.Sleep(step)
				duration -= step
				d.heartbeat(t)
			}
		}
		old := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
		advance(runnerConversationQueueTTL)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, old, ""), http.StatusNotFound)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)

		job := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationPrompt))
		advance(runnerConversationQueueTTL - time.Second)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusOK)
		advance(11 * time.Minute)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusOK)
		wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/stream", `{"from":0,"text":"预览"}`), http.StatusNoContent)
		advance(runnerConversationActiveTTL - 11*time.Minute)
		wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", conversationResult), http.StatusNotFound)

		job = runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusOK)
		wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", conversationResult), http.StatusNoContent)
		advance(runnerConversationResultTTL)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)

		job = runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
		time.Sleep(runnerLease)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNotFound)
		d.heartbeat(t)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
		wantRunnerConversationCode(t, d.catalog(conversationCatalog), http.StatusNoContent)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
		d.release(t)
	})
}

func TestRunnerConversationStream(t *testing.T) {
	api := newDummySandboxWith(t, true).server.Handler()
	d, other := newConversationTestDevice(api), newConversationTestDevice(api)
	d.register(t)
	defer d.release(t)
	other.register(t)
	defer other.release(t)

	job := runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationPrompt))
	put := func(body string, want int) {
		t.Helper()
		wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/stream", body), want)
	}
	appendText := func(from int, text string, want int) {
		t.Helper()
		body, err := json.Marshal(struct {
			From int    `json:"from"`
			Text string `json:"text"`
		}{from, text})
		if err != nil {
			t.Fatal(err)
		}
		put(string(body), want)
	}
	get := func(query string, want int) runnerConversationStatus {
		t.Helper()
		response := d.conversation(http.MethodGet, job+query, "")
		wantRunnerConversationCode(t, response, want)
		if want != http.StatusOK {
			return runnerConversationStatus{}
		}
		return decodeBody[runnerConversationStatus](t, response)
	}
	wantStream := func(query string, from int, text string) {
		t.Helper()
		status := get(query, http.StatusOK)
		if want := (runnerConversationStream{From: from, Next: from + len(text), Text: text}); status.Stream == nil || *status.Stream != want {
			t.Fatalf("%s：预览游标或字节内容不符，期望起点 %d 和 %d 字节", query, from, len(text))
		}
	}
	const firstBody = `{"from":0,"text":"甲\uD83D\uDE42\uFFFD"}`
	const first = "甲🙂�"
	put(firstBody, http.StatusConflict)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusOK)
	wantRunnerConversationCode(t, other.conversation(http.MethodPut, job+"/stream", firstBody), http.StatusNotFound)
	if got := get("", http.StatusOK); got.State != "pending" || got.Stream != nil {
		t.Fatalf("空预览不应返回增量：%+v", got)
	}
	for _, body := range []string{`{"from":0,"text":"\ud800"}`, `{"from":0,"text":"` + "\xff" + `"}`, `{"from":0,"text":"x","next":1}`, `{"from":0,"text":"x"} {}`} {
		put(body, http.StatusBadRequest)
	}
	for _, body := range []string{`{"text":"x"}`, `{"from":null,"text":"x"}`, `{"from":-1,"text":"x"}`, `{"from":0,"text":""}`} {
		put(body, http.StatusUnprocessableEntity)
	}
	for _, query := range []string{"?from=", "?from=-1", "?from=1.5", "?from=0&from=1", "?from=%ff"} {
		get(query, http.StatusUnprocessableEntity)
	}
	appendText(0, strings.Repeat("a", runnerConversationStreamChunkMax+1), http.StatusUnprocessableEntity)
	put(firstBody, http.StatusNoContent)
	wantStream("", 0, first)
	wantStream("?from=3", 3, "🙂�")
	get("?from=4", http.StatusConflict)
	get("?from=11", http.StatusConflict)
	if got := get("?from=10", http.StatusOK); got.Stream != nil {
		t.Fatalf("已读到末尾时不应返回增量：%+v", got)
	}
	appendText(11, "x", http.StatusConflict)
	appendText(4, "x", http.StatusConflict)
	appendText(3, "🙂�x", http.StatusConflict)
	appendText(0, "乙", http.StatusConflict)

	a := strings.Repeat("a", runnerConversationStreamChunkMax)
	appendText(len(first), a, http.StatusNoContent)
	firstPage := first + a + strings.Repeat("b", runnerConversationStreamDeltaMax-1-len(first)-len(a))
	appendText(len(first)+len(a), firstPage[len(first)+len(a):]+"界!", http.StatusNoContent)
	put(firstBody, http.StatusNoContent)
	wantStream("?from=0", 0, firstPage)
	wantStream("?from=65535", len(firstPage), "界!")
	end := len(firstPage) + len("界!")
	// JSON 转义不会提前耗尽正文限额。
	appendText(end, strings.Repeat("\x00", runnerConversationStreamChunkMax), http.StatusNoContent)
	for end += runnerConversationStreamChunkMax; end < runnerConversationStreamMax; {
		text := a[:min(len(a), runnerConversationStreamMax-end)]
		appendText(end, text, http.StatusNoContent)
		end += len(text)
	}
	appendText(end, "x", http.StatusUnprocessableEntity)
	put(firstBody, http.StatusNoContent)
	if got := get("?from=524288", http.StatusOK); got.Stream != nil {
		t.Fatalf("达到大小限制时不应重复返回增量：%+v", got)
	}

	wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", conversationResult), http.StatusNoContent)
	put(firstBody, http.StatusConflict)
	if got := get("?from=524288", http.StatusOK); got.State != "done" || got.Stream != nil || got.Result == nil ||
		len(got.Result.Messages) != 2 || got.Result.Messages[1].Text != "回复" {
		t.Fatalf("完成后应返回原生结果而非预览：%+v", got)
	}

	job = runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationPrompt))
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusOK)
	put(firstBody, http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", `{"error":"原生会话失败"}`), http.StatusNoContent)
	put(firstBody, http.StatusConflict)
	if got := get("?from=10", http.StatusOK); got.State != "failed" || got.Stream != nil || got.Error != "原生会话失败" {
		t.Fatalf("失败后不应保留预览：%+v", got)
	}

	job = runnerConversationTestJob(t, d.conversation(http.MethodPost, "", conversationTuple))
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusOK)
	put(firstBody, http.StatusConflict)
	if got := get("", http.StatusOK); got.Stream != nil {
		t.Fatalf("非发送任务不应产生预览：%+v", got)
	}
}
