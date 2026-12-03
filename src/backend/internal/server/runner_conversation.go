package server

import (
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"

	"microchat/internal/runner"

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

type runnerConversationRequest struct {
	AgentID     string `json:"agent_id"`
	WorkspaceID string `json:"workspace_id"`
	SessionID   string `json:"session_id"`
	Prompt      string `json:"prompt,omitempty"`
	Model       string `json:"model,omitempty"`
}

func (req runnerConversationRequest) sharedBy(agents []runner.Agent) bool {
	if req.AgentID != "omp" && req.AgentID != "codex" {
		return false
	}
	for _, agent := range agents {
		if agent.ID != req.AgentID || agent.Status != "ready" {
			continue
		}
		for _, workspace := range agent.Workspaces {
			if workspace.ID != req.WorkspaceID {
				continue
			}
			for _, session := range workspace.Sessions {
				if session.ID == req.SessionID {
					return true
				}
			}
			return false
		}
		return false
	}
	return false
}

type runnerConversationResult struct {
	Messages []runnerConversationMessage `json:"messages"`
	Models   []runnerConversationModel   `json:"models"`
	Model    string                      `json:"model,omitempty"`
}

type runnerConversationMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type runnerConversationModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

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
}

type runnerConversationJob struct {
	id        string
	owner     *runnerControl
	request   runnerConversationRequest
	status    runnerConversationStatus
	claimed   bool
	expiresAt time.Time
	timer     *time.Timer
	approval  *runnerConversationApproval
	decision  string
	seen      map[string]struct{}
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
	s.runners.trustedProxies = runnerTrustedProxies(os.Getenv("MICROCHAT_RUNNER_TRUSTED_PROXIES"))
	s.mux.HandleFunc("POST "+runnerConversationBase, s.queueRunnerConversation)
	s.mux.HandleFunc("GET "+runnerConversationBase+"/{job_id}", s.getRunnerConversation)
	s.mux.HandleFunc("POST "+runnerConversationBase+"/{job_id}/approval", s.decideRunnerApproval)
	s.mux.HandleFunc("GET "+runnerConversationBase+"/next", s.claimRunnerConversation)
	s.mux.HandleFunc("PUT "+runnerConversationBase+"/{job_id}/result", s.completeRunnerConversation)
	s.mux.HandleFunc("PUT "+runnerConversationBase+"/{job_id}/approval", s.putRunnerApproval)
	s.mux.HandleFunc("GET "+runnerConversationBase+"/{job_id}/approval", s.takeRunnerApproval)
}

func (s *Server) removeRunnerJobLocked(job *runnerConversationJob) {
	job.timer.Stop()
	delete(s.runners.conversation, job.id)
	if job.owner.active == job {
		job.owner.active = nil
	}
}

func (s *Server) runnerJobLocked(entry *runnerConnection, id string) *runnerConversationJob {
	job := s.runners.conversation[id]
	if job == nil || job.owner != entry.control {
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
		if job.owner.active != job && (oldest == nil || job.expiresAt.Before(oldest.expiresAt)) {
			oldest = job
		}
	}
	if oldest == nil {
		return false
	}
	s.removeRunnerJobLocked(oldest)
	return true
}

func (s *Server) queueRunnerConversation(w http.ResponseWriter, r *http.Request) {
	var req runnerConversationRequest
	s.handleRunnerConversation(w, r, false, &req, 6*runnerConversationPromptMax+4096, func(entry *runnerConnection) runnerConversationReply {
		if len(req.Prompt) > runnerConversationPromptMax || (req.Prompt != "" && strings.TrimSpace(req.Prompt) == "") ||
			(req.Model != "" && !validRunnerControlLabel(req.Model, 512)) {
			return conversationError(http.StatusUnprocessableEntity, "invalid", "无效的 Runner 消息或模型")
		}
		if !req.sharedBy(entry.agents) {
			return conversationError(http.StatusNotFound, "not_found", "该 Runner 会话未共享或已不可用")
		}
		if active := entry.control.active; active != nil && s.runnerJobLocked(entry, active.id) != nil {
			return conversationError(http.StatusConflict, "conflict", "该 Runner 已有待处理的会话任务")
		}
		if !s.reserveRunnerJobLocked() {
			return conversationError(http.StatusServiceUnavailable, "busy", "Runner 会话任务繁忙")
		}
		if s.runners.conversation == nil {
			s.runners.conversation = make(map[string]*runnerConversationJob)
		}
		job := &runnerConversationJob{
			id:        uuid.NewString(),
			owner:     entry.control,
			request:   req,
			status:    runnerConversationStatus{State: "pending"},
			expiresAt: time.Now().Add(runnerConversationQueueTTL),
		}
		s.runners.conversation[job.id] = job
		entry.control.active = job
		job.timer = time.AfterFunc(runnerConversationQueueTTL, func() { s.expireRunnerJob(job) })
		return runnerConversationReply{status: http.StatusAccepted, body: struct {
			ID string `json:"id"`
		}{job.id}}
	})
}

func (s *Server) getRunnerConversation(w http.ResponseWriter, r *http.Request) {
	s.handleRunnerConversation(w, r, false, nil, 0, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		status := job.status
		if job.decision == "" {
			status.Approval = job.approval
		}
		return runnerConversationReply{status: http.StatusOK, body: status}
	})
}

// GET 路由也匹配 HEAD；探测请求不能消耗任务或审批。
func runnerConsumptiveGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet {
		return true
	}
	w.Header().Set("Allow", http.MethodGet)
	w.Header().Set("Cache-Control", "no-store")
	writeError(w, http.StatusMethodNotAllowed, "invalid", "该接口仅支持 GET")
	return false
}

func (s *Server) claimRunnerConversation(w http.ResponseWriter, r *http.Request) {
	if !runnerConsumptiveGET(w, r) {
		return
	}
	s.handleRunnerConversation(w, r, true, nil, 0, func(entry *runnerConnection) runnerConversationReply {
		job := entry.control.active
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
	s.handleRunnerConversation(w, r, true, &req, runnerConversationResultMax, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		if job != entry.control.active || !job.claimed || (req.Result != nil && job.approval != nil) {
			return conversationError(http.StatusConflict, "conflict", "当前任务不能提交结果")
		}
		if (req.Result == nil) == (req.Error == "") || len(req.Error) > 4096 ||
			(req.Error != "" && strings.TrimSpace(req.Error) == "") || !validRunnerConversationResult(req.Result) {
			return conversationError(http.StatusUnprocessableEntity, "invalid", "无效的 Runner 会话结果")
		}
		if req.Result == nil {
			job.status = runnerConversationStatus{State: "failed", Error: req.Error}
		} else {
			if req.Result.Messages == nil {
				req.Result.Messages = []runnerConversationMessage{}
			}
			if req.Result.Models == nil {
				req.Result.Models = []runnerConversationModel{}
			}
			job.status = runnerConversationStatus{State: "done", Result: req.Result}
		}
		job.request.Prompt, job.request.Model = "", ""
		job.approval, job.decision, job.seen = nil, "", nil
		entry.control.active = nil
		job.expiresAt = time.Now().Add(runnerConversationResultTTL)
		job.timer.Reset(runnerConversationResultTTL)
		return runnerConversationReply{status: http.StatusNoContent}
	})
}

func validRunnerConversationResult(result *runnerConversationResult) bool {
	if result == nil {
		return true
	}
	if result.Model != "" && !validRunnerControlLabel(result.Model, 512) {
		return false
	}
	for _, msg := range result.Messages {
		if msg.Role != "user" && msg.Role != "assistant" {
			return false
		}
	}
	for _, model := range result.Models {
		if !validRunnerControlLabel(model.ID, 512) || !validRunnerControlLabel(model.Name, 512) {
			return false
		}
	}
	return true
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
	s.handleRunnerConversation(w, r, true, &req, 64<<10, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		if job != entry.control.active || !job.claimed || job.approval != nil {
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
	s.handleRunnerConversation(w, r, false, &req, 4096, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		if job.approval == nil || job.approval.ID != req.ID || job.decision != "" {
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
	s.handleRunnerConversation(w, r, true, nil, 0, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil || job != entry.control.active {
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
