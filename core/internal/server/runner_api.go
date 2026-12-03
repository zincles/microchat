package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"microchat/internal/runner"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const runnerLease = 45 * time.Second

type runnerConnection struct {
	device    runner.Device
	cancel    context.CancelFunc
	expiresAt time.Time
	timer     *time.Timer
}

type runnerConnections struct {
	mu   sync.Mutex
	byID map[string]*runnerConnection
}

func (s *Server) connectRunner(w http.ResponseWriter, r *http.Request) {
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
	entry := &runnerConnection{device: device, cancel: cancel}
	s.runners.mu.Lock()
	if s.runners.byID == nil {
		s.runners.byID = make(map[string]*runnerConnection)
	}
	previous := s.runners.byID[device.ID]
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
	var cancel context.CancelFunc
	changed := entry == nil || entry.device != device
	if entry == nil || entry.cancel != nil {
		if entry != nil {
			cancel = entry.cancel
		}
		entry = &runnerConnection{}
		s.runners.byID[device.ID] = entry
		entry.timer = time.AfterFunc(runnerLease, func() { s.expireRunner(device.ID, entry) })
	}
	entry.device = device
	entry.expiresAt = time.Now().Add(runnerLease)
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
	removed := entry != nil && entry.timer != nil
	if removed {
		entry.timer.Stop()
		delete(s.runners.byID, id)
	}
	s.runners.mu.Unlock()
	if removed {
		s.live.PublishRunnersChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listRunners(w http.ResponseWriter, _ *http.Request) {
	s.runners.mu.Lock()
	devices := make([]runner.Device, 0, len(s.runners.byID))
	for _, entry := range s.runners.byID {
		devices = append(devices, entry.device)
	}
	s.runners.mu.Unlock()
	slices.SortFunc(devices, func(a, b runner.Device) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, devices)
}
