package server

import (
	"context"
	"errors"
	"net/http"

	"microchat/internal/claw"
	"microchat/internal/model"
	"microchat/internal/store"
	"microchat/internal/turn"
)

type CreateClawReq struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Provider    *string `json:"provider"`
	Model       *string `json:"model"`
}

type UpdateClawReq struct {
	Name            *string `json:"name"`
	Description     *string `json:"description"`
	Provider        *string `json:"provider"`
	Model           *string `json:"model"`
	ScheduleEnabled *bool   `json:"schedule_enabled"`
	ScheduleMinutes *int    `json:"schedule_minutes"`
	WakePrompt      *string `json:"wake_prompt"`
	PromptTemplate  *string `json:"prompt_template"`
	ResetSchedule   *bool   `json:"reset_schedule"`
}

type ClawPromptPreviewReq struct {
	Template *string `json:"template"`
}

type ClawMessageReq struct {
	Content *string `json:"content"`
}

type ClawWakeReq struct {
	Prompt *string `json:"prompt"`
}

type ClawWebhookReq struct {
	Message *string `json:"message"`
}

type ClawFileWriteReq struct {
	Content *string `json:"content"`
}

type ClawRenameReq struct {
	Path    *string `json:"path"`
	NewPath *string `json:"new_path"`
}

func writeClawWorkspaceError(w http.ResponseWriter, err error) {
	var invalid store.InvalidError
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "工作区路径不存在")
	case errors.Is(err, claw.ErrEntryExists):
		writeError(w, http.StatusConflict, "conflict", "工作区已存在同名文件或文件夹")
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, "invalid", invalid.Error())
	default:
		writeStoreError(w, err)
	}
}

func (s *Server) requireClaw(w http.ResponseWriter, r *http.Request) (*model.Claw, bool) {
	clawValue, err := s.claws.Get(r.PathValue("claw_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "Claw 不存在")
			return nil, false
		}
		writeStoreError(w, err)
		return nil, false
	}
	return clawValue, true
}

func writeClawAcceptError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, turn.ErrRerollBusy):
		writeError(w, http.StatusConflict, "conflict", "这个 Claw 正在重摇，先选一版或退出重摇")
	case errors.Is(err, turn.ErrBusy):
		writeError(w, http.StatusConflict, "conflict", "这个 Claw 还在运行，等它结束或先停止")
	default:
		writeStoreError(w, err)
	}
}

func (s *Server) listClaws(w http.ResponseWriter, r *http.Request) {
	claws, err := s.claws.List()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, claws)
}

func (s *Server) createClaw(w http.ResponseWriter, r *http.Request) {
	var req CreateClawReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil {
		missingField(w, "name")
		return
	}
	description := ""
	if req.Description != nil {
		description = *req.Description
	}
	provider, modelID := "", ""
	if req.Provider != nil {
		provider = *req.Provider
	}
	if req.Model != nil {
		modelID = *req.Model
	}
	created, err := s.claws.Create(*req.Name, description, provider, modelID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) updateClaw(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	var req UpdateClawReq
	if !decodeJSON(w, r, &req) {
		return
	}
	updated, err := s.claws.Update(r.PathValue("claw_id"), claw.Update{
		Name: req.Name, Description: req.Description, Provider: req.Provider, Model: req.Model,
		ScheduleEnabled: req.ScheduleEnabled,
		ScheduleMinutes: req.ScheduleMinutes, WakePrompt: req.WakePrompt,
		PromptTemplate: req.PromptTemplate, ResetSchedule: req.ResetSchedule,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) deleteClaw(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	if err := s.claws.Delete(r.PathValue("claw_id")); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listClawMessages(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	messages, err := s.claws.Messages(r.PathValue("claw_id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeMessageList(w, messages)
}

func (s *Server) sendClawMessage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	var req ClawMessageReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Content == nil {
		missingField(w, "content")
		return
	}
	accepted, err := s.claws.Send(r.Context(), r.PathValue("claw_id"), *req.Content)
	if err != nil {
		writeClawAcceptError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) wakeClaw(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	var req ClawWakeReq
	if !decodeJSON(w, r, &req) {
		return
	}
	prompt := ""
	if req.Prompt != nil {
		prompt = *req.Prompt
	}
	accepted, err := s.claws.Wake(r.Context(), r.PathValue("claw_id"), prompt)
	if err != nil {
		writeClawAcceptError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) listClawRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	runs, err := s.claws.Runs(r.PathValue("claw_id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) listClawWorkspace(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	files, err := s.claws.Files(r.PathValue("claw_id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, files)
}

func (s *Server) readClawFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	file, err := s.claws.ReadFile(r.PathValue("claw_id"), r.PathValue("path"))
	if err != nil {
		writeClawWorkspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, file)
}

func (s *Server) createClawFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	var req ClawFileWriteReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Content == nil {
		missingField(w, "content")
		return
	}
	file, err := s.claws.CreateFile(r.PathValue("claw_id"), r.PathValue("path"), *req.Content)
	if err != nil {
		writeClawWorkspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, file)
}

func (s *Server) createClawDir(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	entry, err := s.claws.CreateDir(r.PathValue("claw_id"), r.PathValue("path"))
	if err != nil {
		writeClawWorkspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) deleteClawPath(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	if err := s.claws.DeletePath(r.PathValue("claw_id"), r.PathValue("path")); err != nil {
		writeClawWorkspaceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) renameClawPath(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	var req ClawRenameReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Path == nil {
		missingField(w, "path")
		return
	}
	if req.NewPath == nil {
		missingField(w, "new_path")
		return
	}
	clean, err := s.claws.Rename(r.PathValue("claw_id"), *req.Path, *req.NewPath)
	if err != nil {
		writeClawWorkspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": clean})
}

func (s *Server) writeClawFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireClaw(w, r); !ok {
		return
	}
	var req ClawFileWriteReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Content == nil {
		missingField(w, "content")
		return
	}
	file, err := s.claws.WriteFile(r.PathValue("claw_id"), r.PathValue("path"), *req.Content)
	if err != nil {
		writeClawWorkspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, file)
}

func (s *Server) getClawPrompt(w http.ResponseWriter, r *http.Request) {
	clawValue, ok := s.requireClaw(w, r)
	if !ok {
		return
	}
	view, err := s.claws.PreviewPrompt(clawValue, nil)
	if err != nil {
		writeClawWorkspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) previewClawPrompt(w http.ResponseWriter, r *http.Request) {
	clawValue, ok := s.requireClaw(w, r)
	if !ok {
		return
	}
	var req ClawPromptPreviewReq
	if !decodeJSON(w, r, &req) {
		return
	}
	view, err := s.claws.PreviewPrompt(clawValue, req.Template)
	if err != nil {
		writeClawWorkspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) clawWebhook(w http.ResponseWriter, r *http.Request) {
	var req ClawWebhookReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Message == nil {
		missingField(w, "message")
		return
	}
	accepted, err := s.claws.Webhook(r.Context(), r.PathValue("claw_id"), r.Header.Get("X-Claw-Token"), *req.Message)
	if err != nil {
		if errors.Is(err, claw.ErrUnauthorized) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Claw webhook 令牌无效")
			return
		}
		writeClawAcceptError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, accepted)
}

// RunClawScheduler 由进程入口在后台启动；测试可直接调用清空的 Tick。
func (s *Server) RunClawScheduler(ctx context.Context) {
	s.claws.Run(ctx)
}
