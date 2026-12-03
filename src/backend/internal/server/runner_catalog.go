package server

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"microchat/internal/runner"
)

func runnerKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	key := r.Header.Get(runner.CatalogKeyHeader)
	if key != "" && (len(key) < 26 || len(key) > 128) {
		writeError(w, http.StatusBadRequest, "invalid", "无效的 Runner 登记密钥")
		return "", false
	}
	return key, true
}

func (s *Server) putRunnerCatalog(w http.ResponseWriter, r *http.Request) {
	key, ok := runnerKey(w, r)
	if !ok {
		return
	}
	if key == "" || !localRequest(r) {
		writeError(w, http.StatusForbidden, "unauthorized", "需要 Runner 登记密钥及同源请求")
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
	if !entry.owns(key) {
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 登记密钥不匹配")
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
	}
	controlChanged := (entry.control != nil) != snapshot.RemoteControl
	s.updateRunnerControlLocked(entry, snapshot.RemoteControl, changed)
	s.runners.mu.Unlock()
	if changed || controlChanged {
		s.live.PublishRunnersChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}
