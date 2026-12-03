package server

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"microchat/internal/runner"
)

func (s *Server) putRunnerCatalog(w http.ResponseWriter, r *http.Request) {
	if !runnerSameOrigin(w, r) {
		return
	}
	id := r.PathValue("runner_id")
	s.runners.mu.Lock()
	entry := s.runners.byID[id]
	online := entry != nil && entry.onlineAt(time.Now())
	s.runners.mu.Unlock()
	if !online {
		writeError(w, http.StatusNotFound, "not_found", "Runner 不在线")
		return
	}
	var snapshot runner.Catalog
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, runner.CatalogLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snapshot); err != nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid", "无效的 Runner 目录请求")
		return
	}
	if !runner.ValidCatalog(snapshot.Agents) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "无效的 Runner 智能体目录")
		return
	}

	s.runners.mu.Lock()
	// 只提交给仍然在线的这次登记。连接换代后由 Runner 再上报。
	if s.runners.byID[id] != entry || !entry.onlineAt(time.Now()) {
		s.runners.mu.Unlock()
		writeError(w, http.StatusNotFound, "not_found", "Runner 登记已变更")
		return
	}
	changed := entry.workspaceManagement != snapshot.WorkspaceManagement || !runner.EqualCatalog(entry.agents, snapshot.Agents)
	if changed {
		entry.agents = snapshot.Agents
		entry.workspaceManagement = snapshot.WorkspaceManagement
		s.pruneRunnerJobsLocked(entry)
	}
	s.runners.mu.Unlock()
	if changed {
		s.live.PublishRunnersChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}
