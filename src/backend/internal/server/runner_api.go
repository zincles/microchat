package server

import (
	"cmp"
	"context"
	"crypto/subtle"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"microchat/internal/runner"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const runnerLease = 45 * time.Second

type runnerConnection struct {
	device              runner.Device
	key                 string
	agents              []runner.Agent
	workspaceManagement bool
	cancel              context.CancelFunc
	expiresAt           time.Time
	timer               *time.Timer
	control             *runnerControl
}

func (entry *runnerConnection) canManageWorkspaces() bool {
	return entry.workspaceManagement && entry.device.OS == "linux"
}

type runnerConnections struct {
	mu             sync.Mutex
	byID           map[string]*runnerConnection
	conversation   map[string]*runnerConversationJob
	trustedProxies []netip.Prefix
}

func (entry *runnerConnection) owns(key string) bool {
	return subtle.ConstantTimeCompare([]byte(entry.key), []byte(key)) == 1
}

func (s *Server) connectRunner(w http.ResponseWriter, r *http.Request) {
	key, ok := runnerKey(w, r)
	if !ok {
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(runner.MessageLimit)

	handshake, endHandshake := context.WithTimeout(r.Context(), runner.HandshakeTimeout)
	defer endHandshake()
	var device runner.Device
	if err := wsjson.Read(handshake, conn, &device); err != nil || !device.Valid() {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid runner information")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	entry := &runnerConnection{device: device, key: key, cancel: cancel}
	s.runners.mu.Lock()
	if s.runners.byID == nil {
		s.runners.byID = make(map[string]*runnerConnection)
	}
	previous := s.runners.byID[device.ID]
	if previous != nil {
		if !previous.owns(key) {
			s.runners.mu.Unlock()
			_ = conn.Close(websocket.StatusPolicyViolation, "runner registration key mismatch")
			return
		}
		entry.agents = previous.agents
		s.clearRunnerControlLocked(previous)
	}
	s.runners.byID[device.ID] = entry
	if previous != nil && previous.timer != nil {
		previous.timer.Stop()
	}
	s.runners.mu.Unlock()
	if previous != nil && previous.cancel != nil {
		previous.cancel()
	}
	defer s.disconnectRunner(entry)
	s.live.PublishRunnersChanged()

	if err := wsjson.Write(handshake, conn, device.ID); err != nil {
		return
	}
	endHandshake()
	_ = runner.Maintain(ctx, conn)
}

func (s *Server) disconnectRunner(entry *runnerConnection) {
	id := entry.device.ID
	s.runners.mu.Lock()
	// 重连替换旧连接后，旧连接的收尾不能把新连接摘掉。
	removed := s.runners.byID[id] == entry
	if removed {
		s.clearRunnerControlLocked(entry)
		delete(s.runners.byID, id)
	}
	s.runners.mu.Unlock()
	if removed {
		s.live.PublishRunnersChanged()
	}
}

func (s *Server) runnerHeartbeat(w http.ResponseWriter, r *http.Request) {
	if !localRequest(r) {
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 心跳须为同源请求")
		return
	}
	key, ok := runnerKey(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, runner.MessageLimit)
	var device runner.Device
	if !decodeJSON(w, r, &device) {
		return
	}
	if !device.Valid() {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "无效的 Runner 设备信息")
		return
	}

	s.runners.mu.Lock()
	if s.runners.byID == nil {
		s.runners.byID = make(map[string]*runnerConnection)
	}
	entry := s.runners.byID[device.ID]
	now := time.Now()
	if entry != nil && !entry.owns(key) {
		s.runners.mu.Unlock()
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 登记密钥不匹配")
		return
	}
	var cancel context.CancelFunc
	changed := entry == nil || entry.device != device
	if entry == nil || entry.cancel != nil || !entry.onlineAt(now) {
		next := &runnerConnection{key: key}
		if entry != nil {
			cancel = entry.cancel
			changed = changed || entry.workspaceManagement || entry.control != nil
			next.agents = entry.agents
			s.clearRunnerControlLocked(entry)
			if entry.timer != nil {
				entry.timer.Stop()
			}
		}
		entry = next
		s.runners.byID[device.ID] = entry
		entry.timer = time.AfterFunc(runnerLease, func() { s.expireRunner(device.ID, entry) })
	}
	managed := entry.canManageWorkspaces()
	entry.device = device
	if managed && !entry.canManageWorkspaces() {
		s.pruneRunnerJobsLocked(entry)
	}
	entry.expiresAt = now.Add(runnerLease)
	s.runners.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if changed {
		s.live.PublishRunnersChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) expireRunner(id string, entry *runnerConnection) {
	s.runners.mu.Lock()
	if s.runners.byID[id] != entry {
		s.runners.mu.Unlock()
		return
	}
	if remaining := time.Until(entry.expiresAt); remaining > 0 {
		entry.timer.Reset(remaining)
		s.runners.mu.Unlock()
		return
	}
	s.clearRunnerControlLocked(entry)
	delete(s.runners.byID, id)
	s.runners.mu.Unlock()
	s.live.PublishRunnersChanged()
}

func (s *Server) releaseRunner(w http.ResponseWriter, r *http.Request) {
	if !localRequest(r) {
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 下线须为同源请求")
		return
	}
	id := r.PathValue("runner_id")
	s.runners.mu.Lock()
	entry := s.runners.byID[id]
	if entry != nil && !entry.owns(r.Header.Get(runner.CatalogKeyHeader)) {
		s.runners.mu.Unlock()
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 登记密钥不匹配")
		return
	}
	removed := entry != nil && entry.timer != nil
	if removed {
		s.clearRunnerControlLocked(entry)
		entry.timer.Stop()
		delete(s.runners.byID, id)
	}
	s.runners.mu.Unlock()
	if removed {
		s.live.PublishRunnersChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}

type runnerView struct {
	runner.Device
	Agents              []runner.Agent `json:"agents"`
	WorkspaceManagement bool           `json:"workspace_management,omitempty"`
	RemoteControl       bool           `json:"remote_control,omitempty"`
}

func (s *Server) listRunners(w http.ResponseWriter, r *http.Request) {
	browserAccess := s.browserRunnerAccess(r)
	s.runners.mu.Lock()
	now := time.Now()
	devices := make([]runnerView, 0, len(s.runners.byID))
	for _, entry := range s.runners.byID {
		available := browserAccess && entry.control != nil && entry.onlineAt(now)
		devices = append(devices, runnerView{
			Device:              entry.device,
			Agents:              entry.agents,
			WorkspaceManagement: available && entry.canManageWorkspaces(),
			RemoteControl:       available,
		})
	}
	s.runners.mu.Unlock()
	slices.SortFunc(devices, func(a, b runnerView) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, devices)
}
