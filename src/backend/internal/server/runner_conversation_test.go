package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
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
	owner  string
	key    string
}

func newConversationTestDevice(api http.Handler) runnerConversationTestDevice {
	return runnerConversationTestDevice{
		api:    api,
		device: runner.Device{ID: uuid.NewString(), Name: "测试设备", OS: "linux", Arch: "amd64"},
		owner:  rand.Text(),
		key:    rand.Text(),
	}
}

func (d runnerConversationTestDevice) devicePath() string { return "/api/v1/runners/" + d.device.ID }
func (d runnerConversationTestDevice) jobPath() string    { return d.devicePath() + "/conversation" }

func (d runnerConversationTestDevice) request(method, path, body string) *http.Request {
	return httptest.NewRequest(method, "https://chat.example"+path, strings.NewReader(body))
}

func (d runnerConversationTestDevice) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.api.ServeHTTP(w, r)
	return w
}

func (d runnerConversationTestDevice) asBrowser(method, subpath, body string) *httptest.ResponseRecorder {
	r := d.request(method, d.jobPath()+subpath, body)
	r.Header.Set(runnerControlHeader, d.key)
	return d.serve(r)
}

func (d runnerConversationTestDevice) asOwner(method, path, body string) *httptest.ResponseRecorder {
	r := d.request(method, path, body)
	r.Header.Set(runner.CatalogKeyHeader, d.owner)
	return d.serve(r)
}

func (d runnerConversationTestDevice) heartbeat(t *testing.T) {
	t.Helper()
	body, err := json.Marshal(d.device)
	if err != nil {
		t.Fatal(err)
	}
	wantRunnerConversationCode(t, d.asOwner(http.MethodPost, "/api/v1/runners/heartbeat", string(body)), http.StatusNoContent)
}

func (d runnerConversationTestDevice) catalog(body, hash string) *httptest.ResponseRecorder {
	r := d.request(http.MethodPut, d.devicePath()+"/catalog", body)
	r.Header.Set(runner.CatalogKeyHeader, d.owner)
	if hash != "" {
		r.Header.Set(runnerControlHashHeader, hash)
	}
	return d.serve(r)
}

func (d runnerConversationTestDevice) digest() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(d.key)))
}

func (d runnerConversationTestDevice) register(t *testing.T) {
	t.Helper()
	d.heartbeat(t)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, d.digest()), http.StatusNoContent)
}

func (d runnerConversationTestDevice) release(t *testing.T) {
	t.Helper()
	wantRunnerConversationCode(t, d.asOwner(http.MethodDelete, d.devicePath(), ""), http.StatusNoContent)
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

func TestRunnerConversationAuthorizationAndScope(t *testing.T) {
	api := newDummySandboxWith(t, true).server.Handler()
	d := newConversationTestDevice(api)
	other := newConversationTestDevice(api)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, d.digest()), http.StatusNotFound)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", conversationTuple), http.StatusNotFound)
	d.heartbeat(t)
	defer d.release(t)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, "not-a-digest"), http.StatusBadRequest)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", conversationTuple), http.StatusForbidden)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, d.digest()), http.StatusNoContent)
	other.register(t)
	defer other.release(t)

	wrong := d
	wrong.key, wrong.owner = other.key, other.owner
	wantRunnerConversationCode(t, wrong.asBrowser(http.MethodPost, "", conversationTuple), http.StatusForbidden)
	wantRunnerConversationCode(t, wrong.asOwner(http.MethodGet, d.jobPath()+"/next", ""), http.StatusForbidden)
	wantRunnerConversationCode(t, wrong.catalog(conversationCatalog, other.digest()), http.StatusForbidden)
	wrong.key = d.digest()
	wantRunnerConversationCode(t, wrong.asBrowser(http.MethodPost, "", conversationTuple), http.StatusForbidden)
	for _, req := range []string{
		strings.Replace(conversationTuple, `"p1"`, `"p2"`, 1),
		strings.Replace(conversationTuple, `"s1"`, `"not-found"`, 1),
		strings.Replace(conversationTuple, `"omp"`, `"codex"`, 1),
	} {
		wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", req), http.StatusNotFound)
	}
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", strings.TrimSuffix(conversationTuple, `}`)+`,"cwd":"/tmp/private"}`), http.StatusBadRequest)

	job := runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
	wantRunnerConversationCode(t, other.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, other.asOwner(http.MethodPut, other.jobPath()+job+"/result", conversationResult), http.StatusNotFound)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusOK)
	wantRunnerConversationCode(t, d.catalog(strings.Replace(conversationCatalog, `[{"id":"s1"}]`, `[]`, 1), d.digest()), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.asOwner(http.MethodGet, d.jobPath()+"/next", ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, d.digest()), http.StatusNoContent)

	job = runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
	rotated := d
	rotated.key = rand.Text()
	wantRunnerConversationCode(t, rotated.catalog(conversationCatalog, rotated.digest()), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusForbidden)
	wantRunnerConversationCode(t, rotated.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, ""), http.StatusNoContent)
	wantRunnerConversationCode(t, rotated.asBrowser(http.MethodPost, "", conversationTuple), http.StatusForbidden)
}

func TestRunnerConversationTransport(t *testing.T) {
	t.Setenv("MICROCHAT_RUNNER_TRUSTED_PROXIES", "203.0.113.7, 192.0.2.128/25, 2001:db8:1::/48")
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.register(t)
	defer d.release(t)

	for _, tc := range []struct {
		name, origin, peer, proto, forwardedFor, site string
		want                                         int
	}{
		{name: "TLS", origin: "https://chat.example", want: 404},
		{name: "cross site", origin: "https://chat.example", site: "cross-site", want: 403},
		{name: "nonloopback cleartext", origin: "http://chat.example", want: 403},
		{name: "spoofed HTTPS", origin: "http://chat.example", proto: "https", want: 403},
		{name: "direct loopback", origin: "http://127.0.0.1:8080", peer: "127.0.0.1:34567", want: 404},
		{name: "loopback remote Host", origin: "http://chat.example", peer: "127.0.0.1:34567", want: 403},
		{name: "insecure forwarded client", origin: "http://127.0.0.1:8080", peer: "127.0.0.1:34567", forwardedFor: "203.0.113.12", want: 403},
		{name: "loopback TLS proxy", origin: "http://chat.example", peer: "[::1]:34567", proto: "https", want: 404},
		{name: "loopback proxy uses HTTP", origin: "http://localhost:8080", peer: "[::1]:34567", proto: "http", want: 403},
		{name: "trusted proxy IP", origin: "http://chat.example", peer: "203.0.113.7:34567", proto: "https", want: 404},
		{name: "trusted proxy CIDR", origin: "http://chat.example", peer: "192.0.2.129:34567", proto: "https", want: 404},
		{name: "trusted proxy IPv6 CIDR", origin: "http://chat.example", peer: "[2001:db8:1::8]:34567", proto: "https", want: 404},
		{name: "untrusted neighbor", origin: "http://chat.example", peer: "203.0.113.8:34567", proto: "https", want: 403},
		{name: "appended protocol", origin: "http://chat.example", peer: "203.0.113.7:34567", proto: "https,http", want: 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tc.origin+d.jobPath()+"/missing", nil)
			if tc.peer != "" {
				r.RemoteAddr = tc.peer
			}
			r.Header.Set(runnerControlHeader, d.key)
			if tc.proto != "" {
				r.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			r.Header.Set("X-Forwarded-For", tc.forwardedFor)
			r.Header.Set("Sec-Fetch-Site", tc.site)
			wantRunnerConversationCode(t, d.serve(r), tc.want)
		})
	}
}

func TestRunnerConversationOneShotAndApprovals(t *testing.T) {
	d := newConversationTestDevice(newDummySandboxWith(t, true).server.Handler())
	d.register(t)
	defer d.release(t)
	next := d.jobPath() + "/next"
	wantRunnerConversationCode(t, d.asOwner(http.MethodGet, next, ""), http.StatusNoContent)

	responses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { responses <- d.asBrowser(http.MethodPost, "", conversationPrompt) }()
	}
	a, b := <-responses, <-responses
	if a.Code == http.StatusConflict {
		a, b = b, a
	}
	job := runnerConversationTestJob(t, a)
	wantRunnerConversationCode(t, b, http.StatusConflict)
	resultURL := d.jobPath() + job + "/result"
	approvalURL := d.jobPath() + job + "/approval"
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, approvalURL, conversationAsk), http.StatusConflict)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, resultURL, conversationResult), http.StatusConflict)
	wantRunnerConversationCode(t, d.asOwner(http.MethodHead, next, ""), http.StatusMethodNotAllowed)
	for range 2 {
		go func() { responses <- d.asOwner(http.MethodGet, next, "") }()
	}
	a, b = <-responses, <-responses
	if a.Code == http.StatusNoContent {
		a, b = b, a
	}
	wantRunnerConversationCode(t, a, http.StatusOK)
	wantRunnerConversationCode(t, b, http.StatusNoContent)
	item := decodeBody[struct {
		ID string `json:"id"`
		runnerConversationRequest
	}](t, a)
	if "/"+item.ID != job || item.AgentID != "omp" || item.WorkspaceID != "p1" || item.SessionID != "s1" || item.Prompt != "继续聊天" || item.Model != "local/model" {
		t.Fatalf("工作内容与浏览器请求不符：%s", a.Body)
	}
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, "", conversationTuple), http.StatusConflict)

	wantRunnerConversationCode(t, d.asBrowser(http.MethodPut, job+"/approval", conversationAsk), http.StatusForbidden)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, job+"/approval", conversationVote), http.StatusConflict)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, approvalURL, conversationAsk), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, approvalURL, strings.Replace(conversationAsk, "ask-1", "ask-2", 1)), http.StatusConflict)
	status := func() runnerConversationStatus {
		t.Helper()
		w := d.asBrowser(http.MethodGet, job, "")
		wantRunnerConversationCode(t, w, http.StatusOK)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("未禁止缓存会话状态")
		}
		return decodeBody[runnerConversationStatus](t, w)
	}
	if pending := status(); pending.State != "pending" || pending.Approval == nil || pending.Approval.ID != "ask-1" || len(pending.Approval.Options) != 2 {
		t.Fatalf("待审批状态不符：%+v", pending)
	}
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, job+"/approval", strings.Replace(conversationVote, "ask-1", "injected", 1)), http.StatusConflict)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, job+"/approval", strings.Replace(conversationVote, "once", "always", 1)), http.StatusUnprocessableEntity)
	wrong := d
	wrong.key = rand.Text()
	wantRunnerConversationCode(t, wrong.asBrowser(http.MethodPost, job+"/approval", conversationVote), http.StatusForbidden)
	wantRunnerConversationCode(t, d.asOwner(http.MethodGet, approvalURL, ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, resultURL, conversationResult), http.StatusConflict)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, job+"/approval", conversationVote), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodPost, job+"/approval", strings.Replace(conversationVote, "once", "deny", 1)), http.StatusConflict)
	if got := status(); got.Approval != nil || got.State != "pending" {
		t.Fatalf("已决定但未领取的审批仍然可用：%+v", got)
	}
	wantRunnerConversationCode(t, d.asOwner(http.MethodHead, approvalURL, ""), http.StatusMethodNotAllowed)
	vote := d.asOwner(http.MethodGet, approvalURL, "")
	wantRunnerConversationCode(t, vote, http.StatusOK)
	if got := decodeBody[runnerApprovalDecision](t, vote); got.ID != "ask-1" || got.OptionID != "once" {
		t.Fatalf("审批结果不符：%s", vote.Body)
	}
	wantRunnerConversationCode(t, d.asOwner(http.MethodGet, approvalURL, ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, approvalURL, conversationAsk), http.StatusConflict)

	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, resultURL, `{"result":{},"error":"同时包含结果和错误"}`), http.StatusUnprocessableEntity)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, resultURL, conversationResult), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, resultURL, `{"error":"覆盖结果"}`), http.StatusConflict)
	if got := status(); got.State != "done" || got.Result == nil || len(got.Result.Messages) != 2 || got.Result.Messages[1].Text != "回复" || got.Result.Model != "local/model" || len(got.Result.Models) != 1 {
		t.Fatalf("会话结果不符：%+v", got)
	}
	second := runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
	wantRunnerConversationCode(t, d.asOwner(http.MethodGet, next, ""), http.StatusOK)
	wantRunnerConversationCode(t, d.asOwner(http.MethodPut, d.jobPath()+second+"/result", `{"error":"原生会话不可用"}`), http.StatusNoContent)
	w := d.asBrowser(http.MethodGet, second, "")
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
	job := runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
	w := httptest.NewServer(api)
	defer w.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	options := &websocket.DialOptions{HTTPHeader: http.Header{runner.CatalogKeyHeader: {d.owner}}}
	conn, _, err := websocket.Dial(ctx, w.URL+runner.ConnectPath, options)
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
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusForbidden)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, d.digest()), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
	job = runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
	d.heartbeat(t) // 同一拥有者从 WebSocket 切回 HTTP，必须重新上报授权。
	defer d.release(t)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusForbidden)
	wantRunnerConversationCode(t, d.catalog(conversationCatalog, d.digest()), http.StatusNoContent)
	wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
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
		old := runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
		advance(runnerConversationQueueTTL)
		wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, old, ""), http.StatusNotFound)
		wantRunnerConversationCode(t, d.asOwner(http.MethodGet, d.jobPath()+"/next", ""), http.StatusNoContent)

		job := runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
		advance(runnerConversationQueueTTL - time.Second)
		wantRunnerConversationCode(t, d.asOwner(http.MethodGet, d.jobPath()+"/next", ""), http.StatusOK)
		advance(11 * time.Minute)
		wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusOK)
		advance(runnerConversationActiveTTL - 11*time.Minute)
		wantRunnerConversationCode(t, d.asOwner(http.MethodPut, d.jobPath()+job+"/result", conversationResult), http.StatusNotFound)

		job = runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
		wantRunnerConversationCode(t, d.asOwner(http.MethodGet, d.jobPath()+"/next", ""), http.StatusOK)
		wantRunnerConversationCode(t, d.asOwner(http.MethodPut, d.jobPath()+job+"/result", conversationResult), http.StatusNoContent)
		advance(runnerConversationResultTTL)
		wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)

		job = runnerConversationTestJob(t, d.asBrowser(http.MethodPost, "", conversationTuple))
		time.Sleep(runnerLease)
		wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
		d.heartbeat(t)
		wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusForbidden)
		wantRunnerConversationCode(t, d.catalog(conversationCatalog, d.digest()), http.StatusNoContent)
		wantRunnerConversationCode(t, d.asBrowser(http.MethodGet, job, ""), http.StatusNotFound)
		d.release(t)
	})
}
