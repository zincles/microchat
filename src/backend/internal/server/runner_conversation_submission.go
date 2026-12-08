package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
)

const (
	runnerConversationRequestPath     = "/api/v1/runners/{runner_id}/conversation-requests/{request_id}"
	runnerConversationSubmissionTTL   = 2 * time.Minute
	runnerConversationSubmissionLimit = 128
)

// 凭证绑定到设备的本次登记。忘记条目后，旧凭证也随之失效；同一个浏览器 ID
// 即使再次准备，也只会得到新凭证，迟到的旧 HTTP 提交永远无法再次入队。
// 以下状态由 runners.mu 保护。任务存在时不设过期时间，移除后只保留回执和摘要。
type runnerConversationSubmission struct {
	ticket      uuid.UUID
	jobID       string
	fingerprint [sha256.Size]byte
	expiresAt   time.Time
	closed      bool
}

func (submission *runnerConversationSubmission) expired(now time.Time) bool {
	return !submission.expiresAt.IsZero() && !now.Before(submission.expiresAt)
}

func (entry *runnerConnection) runnerSubmission(id uuid.UUID, now time.Time) *runnerConversationSubmission {
	submission := entry.submissions[id]
	if submission != nil && submission.expired(now) {
		delete(entry.submissions, id)
		return nil
	}
	return submission
}

// 在锁外计算摘要，不必为去重继续保存原生请求正文。按解码后的字段判断同一负载。
type runnerConversationKeyedRequest struct {
	request     runnerConversationRequest
	fingerprint [sha256.Size]byte
}

func (keyed *runnerConversationKeyedRequest) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &keyed.request); err != nil {
		return err
	}
	canonical, err := json.Marshal(keyed.request)
	if err != nil {
		return err
	}
	keyed.fingerprint = sha256.Sum256(canonical)
	return nil
}

func runnerConversationSubmissionKey(query string) (id, ticket uuid.UUID, err error) {
	values, err := url.ParseQuery(query)
	if err != nil || !values.Has("request_id") && !values.Has("ticket") {
		return id, ticket, err
	}
	id, ticket = parseRunnerSubmissionID(values.Get("request_id")), parseRunnerSubmissionID(values.Get("ticket"))
	if len(values["request_id"]) != 1 || len(values["ticket"]) != 1 || id == uuid.Nil || ticket == uuid.Nil {
		return uuid.Nil, uuid.Nil, errors.New("invalid Runner submission key")
	}
	return id, ticket, nil
}

func parseRunnerSubmissionID(value string) uuid.UUID {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil
	}
	return id
}

func invalidRunnerSubmission() runnerConversationReply {
	return conversationError(http.StatusUnprocessableEntity, "invalid", "无效的 Runner 请求 ID 或受理凭证")
}

func unknownRunnerSubmission() runnerConversationReply {
	return conversationError(http.StatusGone, "runner_request_gone", "Runner 受理凭证已失效，无法确认受理结果")
}

func rejectedRunnerConversation() runnerConversationReply {
	return conversationError(http.StatusConflict, "runner_not_accepted", "Runner 请求已封口，未受理")
}

func acceptedRunnerConversation(id string) runnerConversationReply {
	return runnerConversationReply{status: http.StatusAccepted, body: struct {
		ID string `json:"id"`
	}{id}}
}

func (s *Server) prepareRunnerConversation(w http.ResponseWriter, r *http.Request) {
	s.handleRunnerConversation(w, r, nil, 0, func(entry *runnerConnection) runnerConversationReply {
		id := parseRunnerSubmissionID(r.PathValue("request_id"))
		if id == uuid.Nil {
			return invalidRunnerSubmission()
		}
		now := time.Now()
		submission := entry.runnerSubmission(id, now)
		if submission == nil {
			if len(entry.submissions) >= runnerConversationSubmissionLimit {
				for id, candidate := range entry.submissions {
					if candidate.expired(now) {
						delete(entry.submissions, id)
					}
				}
				if len(entry.submissions) >= runnerConversationSubmissionLimit {
					return conversationError(http.StatusServiceUnavailable, "busy", "Runner 受理凭证暂时用完，请稍后再试")
				}
			}
			if entry.submissions == nil {
				entry.submissions = make(map[uuid.UUID]*runnerConversationSubmission)
			}
			submission = &runnerConversationSubmission{ticket: uuid.New(), expiresAt: now.Add(runnerConversationSubmissionTTL)}
			entry.submissions[id] = submission
		}
		return runnerConversationReply{status: http.StatusOK, body: struct {
			Ticket uuid.UUID `json:"ticket"`
		}{submission.ticket}}
	})
}

func (s *Server) recoverRunnerConversation(w http.ResponseWriter, r *http.Request) {
	s.handleRunnerConversation(w, r, nil, 0, func(entry *runnerConnection) runnerConversationReply {
		id := parseRunnerSubmissionID(r.PathValue("request_id"))
		ticket := parseRunnerSubmissionID(r.URL.Query().Get("ticket"))
		if id == uuid.Nil || ticket == uuid.Nil {
			return invalidRunnerSubmission()
		}
		submission := entry.runnerSubmission(id, time.Now())
		if submission == nil || submission.ticket != ticket {
			return unknownRunnerSubmission()
		}
		if submission.jobID != "" {
			return acceptedRunnerConversation(submission.jobID)
		}
		// 读取未受理与封口同锁，仍在读取请求体的迟到 POST 无法越过封口入队。
		submission.closed = true
		return rejectedRunnerConversation()
	})
}
