package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

const (
	runnerConversationBase      = "/api/v1/runners/{runner_id}/conversation"
	runnerConversationQueueTTL  = time.Minute
	runnerConversationActiveTTL = 15 * time.Minute
	runnerConversationResultTTL = 2 * time.Minute
	runnerConversationJobLimit  = 32
	runnerConversationResultMax = 4 << 20
	runnerConversationPromptMax = 64 << 10
	runnerApprovalLimit         = 128
)

type runnerConversationApproval struct {
	ID      string                 `json:"id"`
	Title   string                 `json:"title"`
	Detail  string                 `json:"detail,omitempty"`
	Options []runnerApprovalOption `json:"options"`
}

type runnerApprovalOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type runnerApprovalDecision struct {
	ID       string `json:"id"`
	OptionID string `json:"option_id"`
}

type runnerConversationStatus struct {
	State    string                      `json:"state"`
	Result   *runnerConversationResult   `json:"result,omitempty"`
	Error    string                      `json:"error,omitempty"`
	Approval *runnerConversationApproval `json:"approval,omitempty"`
	Stream   *runnerConversationStream   `json:"stream,omitempty"`
}

type runnerConversationJob struct {
	id         string
	connection *runnerConnection
	request    runnerConversationRequest
	status     runnerConversationStatus
	claimed    bool
	expiresAt  time.Time
	timer      *time.Timer
	approval   *runnerConversationApproval
	submission *runnerConversationSubmission
	decision   string
	seen       map[string]struct{}
	stream     strings.Builder
}

type runnerConversationReply struct {
	status  int
	body    any
	code    string
	message string
}

func conversationError(status int, code, message string) runnerConversationReply {
	return runnerConversationReply{status: status, code: code, message: message}
}

func unknownRunnerJob() runnerConversationReply {
	return conversationError(http.StatusNotFound, "not_found", "Runner 任务不存在或已失效")
}

func (s *Server) registerRunnerConversationRoutes() {
	s.mux.HandleFunc("POST "+runnerConversationBase, s.queueRunnerConversation)
	s.mux.HandleFunc("POST "+runnerConversationRequestPath, s.prepareRunnerConversation)
	s.mux.HandleFunc("PUT "+runnerConversationRequestPath, s.recoverRunnerConversation)
	s.mux.HandleFunc("GET "+runnerConversationBase+"/{job_id}", s.getRunnerConversation)
	s.mux.HandleFunc("POST "+runnerConversationBase+"/{job_id}/approval", s.decideRunnerApproval)
	s.mux.HandleFunc("GET "+runnerConversationBase+"/next", s.claimRunnerConversation)
	s.mux.HandleFunc("PUT "+runnerConversationBase+"/{job_id}/result", s.completeRunnerConversation)
	s.mux.HandleFunc("PUT "+runnerConversationBase+"/{job_id}/stream", s.putRunnerConversationStream)
	s.mux.HandleFunc("PUT "+runnerConversationBase+"/{job_id}/approval", s.putRunnerApproval)
	s.mux.HandleFunc("GET "+runnerConversationBase+"/{job_id}/approval", s.takeRunnerApproval)
}

func (s *Server) removeRunnerJobLocked(job *runnerConversationJob) {
	job.timer.Stop()
	delete(s.runners.conversation, job.id)
	job.stream.Reset()
	if job.submission != nil {
		job.submission.expiresAt = time.Now().Add(runnerConversationSubmissionTTL)
	}
	if job.connection.active == job {
		job.connection.active = nil
	}
}

// 登记换代或下线时，旧任务不能再被领取、批准或读取。
func (s *Server) clearRunnerJobsLocked(entry *runnerConnection) {
	for _, job := range s.runners.conversation {
		if job.connection == entry {
			s.removeRunnerJobLocked(job)
		}
	}
}

func (s *Server) pruneRunnerJobsLocked(entry *runnerConnection) {
	for _, job := range s.runners.conversation {
		if job.connection != entry || job.request.sharedBy(entry) {
			continue
		}
		// 取消共享或删除会话的快照可能先到。只保留已领取的任务与不含原生数据的成功回执。
		if job.claimed && job.status.State != "failed" && job.request.acceptsUnsharedReceipt(entry) {
			continue
		}
		s.removeRunnerJobLocked(job)
	}
}

func (req runnerConversationRequest) acceptsUnsharedReceipt(entry *runnerConnection) bool {
	switch req.Action {
	case "delete":
		// 删掉最后一个会话时，工作区也可能消失，Agent 可能变为未共享。
		return req.canManageAgent(entry.agents)
	case "remove_workspace":
		return entry.canManageWorkspaces() && req.canManageAgent(entry.agents)
	default:
		return false
	}
}

func (s *Server) runnerJobLocked(entry *runnerConnection, id string) *runnerConversationJob {
	job := s.runners.conversation[id]
	if job == nil || job.connection != entry {
		return nil
	}
	if !time.Now().Before(job.expiresAt) {
		s.removeRunnerJobLocked(job)
		return nil
	}
	return job
}

func (s *Server) expireRunnerJob(job *runnerConversationJob) {
	s.runners.mu.Lock()
	if s.runners.conversation[job.id] == job && !time.Now().Before(job.expiresAt) {
		s.removeRunnerJobLocked(job)
	}
	s.runners.mu.Unlock()
}

func (s *Server) reserveRunnerJobLocked() bool {
	if len(s.runners.conversation) < runnerConversationJobLimit {
		return true
	}
	var oldest *runnerConversationJob
	now := time.Now()
	for _, job := range s.runners.conversation {
		if !now.Before(job.expiresAt) {
			s.removeRunnerJobLocked(job)
			return true
		}
		if job.connection.active != job && (oldest == nil || job.expiresAt.Before(oldest.expiresAt)) {
			oldest = job
		}
	}
	if oldest == nil {
		return false
	}
	s.removeRunnerJobLocked(oldest)
	return true
}

// 在锁外读有界请求体，提交前确认仍是同一次在线登记；响应也在解锁后写出。
func (s *Server) handleRunnerConversation(w http.ResponseWriter, r *http.Request, into any, limit int64,
	apply func(*runnerConnection) runnerConversationReply) {
	w.Header().Set("Cache-Control", "no-store")
	if !runnerSameOrigin(w, r) {
		return
	}

	id := r.PathValue("runner_id")
	s.runners.mu.Lock()
	entry := s.runners.byID[id]
	if entry == nil || !entry.onlineAt(time.Now()) {
		s.runners.mu.Unlock()
		writeError(w, http.StatusNotFound, "not_found", "Runner 不在线")
		return
	}
	if into != nil {
		s.runners.mu.Unlock()
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
		dec.DisallowUnknownFields()
		var trailing json.RawMessage
		if err := dec.Decode(into); err != nil || dec.Decode(&trailing) != io.EOF {
			writeError(w, http.StatusBadRequest, "invalid", "无效的 Runner 远程控制请求")
			return
		}
		s.runners.mu.Lock()
		if s.runners.byID[id] != entry || !entry.onlineAt(time.Now()) {
			s.runners.mu.Unlock()
			writeError(w, http.StatusNotFound, "not_found", "Runner 登记已变更")
			return
		}
	}
	reply := apply(entry)
	s.runners.mu.Unlock()
	switch {
	case reply.code != "":
		writeError(w, reply.status, reply.code, reply.message)
	case reply.status == http.StatusNoContent:
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, reply.status, reply.body)
	}
}

func (s *Server) queueRunnerConversation(w http.ResponseWriter, r *http.Request) {
	var req runnerConversationRequest
	var keyed runnerConversationKeyedRequest
	var body any = &req
	requestID, ticket, err := runnerConversationSubmissionKey(r.URL.RawQuery)
	if requestID != uuid.Nil {
		body = &keyed
	}
	s.handleRunnerConversation(w, r, body, 6*runnerConversationPromptMax+4096, func(entry *runnerConnection) runnerConversationReply {
		if err != nil {
			return invalidRunnerSubmission()
		}
		var submission *runnerConversationSubmission
		if requestID != uuid.Nil {
			req = keyed.request
			submission = entry.runnerSubmission(requestID, time.Now())
			if submission == nil || submission.ticket != ticket {
				return unknownRunnerSubmission()
			}
			if submission.closed {
				return rejectedRunnerConversation()
			}
			if submission.jobID == "" {
				// 一次提交已到达受理点。即使因忙碌等原因拒绝，迟到副本也不能再尝试入队。
				defer func() { submission.closed = submission.jobID == "" }()
			}
		}
		if !req.valid() {
			return conversationError(http.StatusUnprocessableEntity, "invalid", "无效的 Runner 操作参数")
		}
		if submission != nil && submission.jobID != "" {
			if submission.fingerprint != keyed.fingerprint {
				return conversationError(http.StatusConflict, "runner_request_conflict", "同一 Runner 请求 ID 的操作参数不同")
			}
			return acceptedRunnerConversation(submission.jobID)
		}
		if !req.sharedBy(entry) {
			return conversationError(http.StatusNotFound, "not_found", "该 Runner 操作未共享或已不可用")
		}
		if active := entry.active; active != nil && s.runnerJobLocked(entry, active.id) != nil {
			return conversationError(http.StatusConflict, "conflict", "该 Runner 已有待处理的会话任务")
		}
		if !s.reserveRunnerJobLocked() {
			return conversationError(http.StatusServiceUnavailable, "busy", "Runner 会话任务繁忙")
		}
		if s.runners.conversation == nil {
			s.runners.conversation = make(map[string]*runnerConversationJob)
		}
		job := &runnerConversationJob{
			id:         uuid.NewString(),
			connection: entry,
			request:    req,
			status:     runnerConversationStatus{State: "pending"},
			submission: submission,
			expiresAt:  time.Now().Add(runnerConversationQueueTTL),
		}
		s.runners.conversation[job.id] = job
		entry.active = job
		job.timer = time.AfterFunc(runnerConversationQueueTTL, func() { s.expireRunnerJob(job) })
		if submission != nil {
			submission.jobID = job.id
			submission.fingerprint = keyed.fingerprint
			submission.expiresAt = time.Time{} // 任务存续期间一直能恢复受理回执。
		}
		return acceptedRunnerConversation(job.id)
	})
}

func (s *Server) getRunnerConversation(w http.ResponseWriter, r *http.Request) {
	s.handleRunnerConversation(w, r, nil, 0, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		status := job.status
		if job.decision == "" {
			status.Approval = job.approval
		}
		from, valid := runnerConversationStreamCursor(r.URL.RawQuery)
		if !valid {
			return conversationError(http.StatusUnprocessableEntity, "invalid", "from 要是非负整数（字节偏移）")
		}
		status.Stream, valid = job.streamSince(from)
		if !valid {
			return conversationError(http.StatusConflict, "conflict", "Runner 会话预览偏移不匹配")
		}
		return runnerConversationReply{status: http.StatusOK, body: status}
	})
}

// GET 路由也匹配 HEAD；探测请求不能消耗任务或审批。
func runnerConsumptiveGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet {
		return true
	}
	w.Header().Set("Cache-Control", "no-store")
	if !runnerSameOrigin(w, r) {
		return false
	}
	w.Header().Set("Allow", http.MethodGet)
	writeError(w, http.StatusMethodNotAllowed, "invalid", "该接口仅支持 GET")
	return false
}

func (s *Server) claimRunnerConversation(w http.ResponseWriter, r *http.Request) {
	if !runnerConsumptiveGET(w, r) {
		return
	}
	s.handleRunnerConversation(w, r, nil, 0, func(entry *runnerConnection) runnerConversationReply {
		job := entry.active
		if job == nil || s.runnerJobLocked(entry, job.id) == nil || job.claimed {
			return runnerConversationReply{status: http.StatusNoContent}
		}
		job.claimed = true // 必须在写响应前消费；断网也不把发送操作重复投递。
		job.expiresAt = time.Now().Add(runnerConversationActiveTTL)
		job.timer.Reset(runnerConversationActiveTTL)
		return runnerConversationReply{status: http.StatusOK, body: struct {
			ID string `json:"id"`
			runnerConversationRequest
		}{job.id, job.request}}
	})
}

func (s *Server) completeRunnerConversation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Result *runnerConversationResult `json:"result"`
		Error  string                    `json:"error"`
	}
	s.handleRunnerConversation(w, r, &req, runnerConversationResultMax, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		if job != entry.active || !job.claimed || (req.Result != nil && job.approval != nil) {
			return conversationError(http.StatusConflict, "conflict", "当前任务不能提交结果")
		}
		if (req.Result == nil) == (req.Error == "") || len(req.Error) > 4096 ||
			(req.Error != "" && strings.TrimSpace(req.Error) == "") || (req.Result != nil && !req.Result.validFor(job.request)) {
			return conversationError(http.StatusUnprocessableEntity, "invalid", "无效的 Runner 会话结果")
		}
		if req.Result == nil {
			if job.request.acceptsUnsharedReceipt(entry) && !job.request.sharedBy(entry) {
				// 共享已撤销，不能转发本机错误正文。
				s.removeRunnerJobLocked(job)
				return runnerConversationReply{status: http.StatusNoContent}
			}
			job.status = runnerConversationStatus{State: "failed", Error: req.Error}
		} else {
			req.Result.normalize(job.request.Action)
			job.status = runnerConversationStatus{State: "done", Result: req.Result}
		}
		job.request.Prompt, job.request.Model, job.request.Thinking = "", "", ""
		job.request.Title, job.request.Before, job.request.Directory = "", "", ""
		job.approval, job.decision, job.seen = nil, "", nil
		job.stream.Reset()
		entry.active = nil
		job.expiresAt = time.Now().Add(runnerConversationResultTTL)
		job.timer.Reset(runnerConversationResultTTL)
		return runnerConversationReply{status: http.StatusNoContent}
	})
}

func validRunnerControlLabel(s string, limit int) bool {
	return len(s) <= limit && strings.TrimSpace(s) != "" && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (a runnerConversationApproval) valid() bool {
	if !validRunnerControlLabel(a.ID, 128) || strings.TrimSpace(a.Title) == "" || len(a.Title) > 1024 || len(a.Options) == 0 || len(a.Options) > 32 {
		return false
	}
	for i, option := range a.Options {
		if !validRunnerControlLabel(option.ID, 128) || !validRunnerControlLabel(option.Label, 512) {
			return false
		}
		for _, prev := range a.Options[:i] {
			if prev.ID == option.ID {
				return false
			}
		}
	}
	return true
}

func (s *Server) putRunnerApproval(w http.ResponseWriter, r *http.Request) {
	var req runnerConversationApproval
	s.handleRunnerConversation(w, r, &req, 64<<10, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		if job != entry.active || !job.claimed || !job.request.sendsPrompt() || job.approval != nil {
			return conversationError(http.StatusConflict, "conflict", "当前任务不能发起审批")
		}
		if !req.valid() {
			return conversationError(http.StatusUnprocessableEntity, "invalid", "无效的 Runner 审批请求")
		}
		if _, seen := job.seen[req.ID]; seen || len(job.seen) >= runnerApprovalLimit {
			return conversationError(http.StatusConflict, "conflict", "Runner 审批已使用或超过次数限制")
		}
		if job.seen == nil {
			job.seen = make(map[string]struct{})
		}
		job.seen[req.ID] = struct{}{}
		job.approval = &req
		return runnerConversationReply{status: http.StatusNoContent}
	})
}

func (s *Server) decideRunnerApproval(w http.ResponseWriter, r *http.Request) {
	var req runnerApprovalDecision
	s.handleRunnerConversation(w, r, &req, 4096, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		if !job.request.sendsPrompt() || job.approval == nil || job.approval.ID != req.ID || job.decision != "" {
			return conversationError(http.StatusConflict, "conflict", "该 Runner 审批不存在或已处理")
		}
		for _, option := range job.approval.Options {
			if option.ID == req.OptionID {
				job.decision = req.OptionID
				return runnerConversationReply{status: http.StatusNoContent}
			}
		}
		return conversationError(http.StatusUnprocessableEntity, "invalid", "不支持的 Runner 审批选项")
	})
}

func (s *Server) takeRunnerApproval(w http.ResponseWriter, r *http.Request) {
	if !runnerConsumptiveGET(w, r) {
		return
	}
	s.handleRunnerConversation(w, r, nil, 0, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil || job != entry.active || !job.request.sendsPrompt() {
			return unknownRunnerJob()
		}
		if job.decision == "" {
			return runnerConversationReply{status: http.StatusNoContent}
		}
		decision := runnerApprovalDecision{ID: job.approval.ID, OptionID: job.decision}
		job.approval, job.decision = nil, ""
		return runnerConversationReply{status: http.StatusOK, body: decision}
	})
}
