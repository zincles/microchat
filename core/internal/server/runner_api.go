package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"sync"

	"microchat/internal/runner"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type runnerConnection struct {
	device runner.Device
	cancel context.CancelFunc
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
	s.runners.mu.Unlock()
	if previous != nil {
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
