package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
)

func prepareRunnerTestTicket(t *testing.T, d runnerConversationTestDevice, requestID string) string {
	t.Helper()
	w := d.call(http.MethodPost, d.devicePath()+"/conversation-requests/"+requestID, "")
	wantRunnerConversationCode(t, w, http.StatusOK)
	ticket := decodeBody[struct{ Ticket string }](t, w).Ticket
	if _, err := uuid.Parse(ticket); err != nil {
		t.Fatalf("无效的 Runner 受理凭证：%q", ticket)
	}
	return ticket
}

func recoverRunnerTestSubmission(d runnerConversationTestDevice, requestID, ticket string) *httptest.ResponseRecorder {
	return d.call(http.MethodPut, d.devicePath()+"/conversation-requests/"+requestID+"?ticket="+ticket, "")
}

func TestRunnerConversationSubmissionDeduplicates(t *testing.T) {
	d := newConversationTestDevice(newDummySandbox(t).server.Handler())
	d.register(t)
	defer d.release(t)
	requestID := uuid.NewString()
	path := d.devicePath() + "/conversation-requests/" + requestID
	crossOrigin := d.request(http.MethodPost, path, "")
	crossOrigin.Header.Set("Origin", "http://other.example")
	wantRunnerConversationCode(t, d.serve(crossOrigin), http.StatusForbidden)
	ticket := prepareRunnerTestTicket(t, d, requestID)
	if repeat := prepareRunnerTestTicket(t, d, requestID); repeat != ticket {
		t.Fatalf("重复准备换了凭证：%s != %s", repeat, ticket)
	}
	query := "?request_id=" + requestID + "&ticket=" + ticket

	// 并发的 HTTP 提交共用一个任务，原生侧只领取一次。
	const concurrent = 8
	responses := make(chan *httptest.ResponseRecorder, concurrent)
	for range concurrent {
		go func() { responses <- d.conversation(http.MethodPost, query, conversationPrompt) }()
	}
	job := runnerConversationTestJob(t, <-responses)
	for range concurrent - 1 {
		if received := runnerConversationTestJob(t, <-responses); received != job {
			t.Fatalf("重复提交换了任务：%s != %s", received, job)
		}
	}
	conflicting := strings.Replace(conversationPrompt, "继续聊天", "另一条消息", 1)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, query, conflicting), http.StatusConflict)
	busyID := uuid.NewString()
	busyTicket := prepareRunnerTestTicket(t, d, busyID)
	busyQuery := "?request_id=" + busyID + "&ticket=" + busyTicket
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, busyQuery, conversationTuple), http.StatusConflict)
	// 同登记的心跳不会丢失回执。来源校验也覆盖只恢复回执的请求。
	d.heartbeat(t)
	crossOrigin = d.request(http.MethodPut, path+"?ticket="+ticket, "")
	crossOrigin.Header.Set("Origin", "http://other.example")
	wantRunnerConversationCode(t, d.serve(crossOrigin), http.StatusForbidden)
	if recovered := runnerConversationTestJob(t, recoverRunnerTestSubmission(d, requestID, ticket)); recovered != job {
		t.Fatalf("恢复返回了不同任务：%s != %s", recovered, job)
	}
	claimed := d.conversation(http.MethodGet, "/next", "")
	wantRunnerConversationCode(t, claimed, http.StatusOK)
	if got := decodeBody[struct {
		ID     string
		Prompt string
	}](t, claimed); "/"+got.ID != job || got.Prompt != "继续聊天" {
		t.Fatalf("领取了不同的任务：%+v", got)
	}
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodPut, job+"/result", conversationResult), http.StatusNoContent)
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, busyQuery, conversationTuple), http.StatusConflict)
	wantRunnerConversationCode(t, recoverRunnerTestSubmission(d, busyID, busyTicket), http.StatusConflict)
	const reordered = `{"model":"local/model","prompt":"继续聊天","session_id":"s1","workspace_id":"p1","agent_id":"omp"}`
	if received := runnerConversationTestJob(t, d.conversation(http.MethodPost, query, reordered)); received != job {
		t.Fatalf("完成后的重复提交换了任务：%s != %s", received, job)
	}
	wantRunnerConversationCode(t, d.conversation(http.MethodPost, query, conflicting), http.StatusConflict)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
}

func TestRunnerConversationSubmissionRecoverySealsDelayedPost(t *testing.T) {
	d := newConversationTestDevice(newDummySandbox(t).server.Handler())
	d.register(t)
	defer d.release(t)
	requestID := uuid.NewString()
	ticket := prepareRunnerTestTicket(t, d, requestID)
	query := "?request_id=" + requestID + "&ticket=" + ticket
	started, resume := make(chan struct{}), make(chan struct{})
	result := make(chan *httptest.ResponseRecorder, 1)
	request := httptest.NewRequest(http.MethodPost, "http://chat.example"+d.jobPath()+query, &blockedRunnerBody{
		Reader: strings.NewReader(conversationPrompt), started: started, resume: resume,
	})
	go func() { result <- d.serve(request) }()
	defer close(resume)
	select {
	case <-started:
	case w := <-result:
		t.Fatalf("提交尚未读取请求体：HTTP %d %s", w.Code, w.Body)
	case <-time.After(time.Second):
		t.Fatal("等待读取 Runner 请求体超时")
	}
	for range 2 {
		w := recoverRunnerTestSubmission(d, requestID, ticket)
		wantRunnerConversationCode(t, w, http.StatusConflict)
		if !strings.Contains(w.Body.String(), "runner_not_accepted") {
			t.Fatalf("缺少未受理回执：%s", w.Body)
		}
	}
	resume <- struct{}{}
	wantRunnerConversationCode(t, <-result, http.StatusConflict)
	wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
}

func TestRunnerConversationSubmissionExpiresWithoutReplay(t *testing.T) {
	d := newConversationTestDevice(newDummySandbox(t).server.Handler())
	synctest.Test(t, func(t *testing.T) {
		d.register(t)
		defer d.release(t)
		advance := func(duration time.Duration) {
			for duration > 0 {
				step := min(duration, 30*time.Second)
				time.Sleep(step)
				duration -= step
				d.heartbeat(t)
			}
		}
		requestID := uuid.NewString()
		ticket := prepareRunnerTestTicket(t, d, requestID)
		query := "?request_id=" + requestID + "&ticket=" + ticket
		job := runnerConversationTestJob(t, d.conversation(http.MethodPost, query, conversationPrompt))
		advance(runnerConversationQueueTTL)
		synctest.Wait()
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, job, ""), http.StatusNotFound)
		if recovered := runnerConversationTestJob(t, recoverRunnerTestSubmission(d, requestID, ticket)); recovered != job {
			t.Fatalf("清理任务后未恢复原回执：%s != %s", recovered, job)
		}
		advance(runnerConversationSubmissionTTL)
		wantRunnerConversationCode(t, recoverRunnerTestSubmission(d, requestID, ticket), http.StatusGone)
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, query, conversationPrompt), http.StatusGone)
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, "?request_id="+requestID, conversationPrompt), http.StatusUnprocessableEntity)
		newTicket := prepareRunnerTestTicket(t, d, requestID)
		if newTicket == ticket {
			t.Fatal("重新准备复用了过期凭证")
		}
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, query, conversationPrompt), http.StatusGone)
		query = "?request_id=" + requestID + "&ticket=" + newTicket
		runnerConversationTestJob(t, d.conversation(http.MethodPost, query, conversationPrompt))
		d.release(t)
		d.register(t)
		wantRunnerConversationCode(t, recoverRunnerTestSubmission(d, requestID, newTicket), http.StatusGone)
		wantRunnerConversationCode(t, d.conversation(http.MethodPost, query, conversationPrompt), http.StatusGone)
		wantRunnerConversationCode(t, d.conversation(http.MethodGet, "/next", ""), http.StatusNoContent)
	})
}
