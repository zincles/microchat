package server

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"microchat/internal/runner"
)

const runnerAccessHeader = "X-MicroChat-Runner-Access"

type runnerControl struct {
	active *runnerConversationJob
}

func (entry *runnerConnection) onlineAt(now time.Time) bool {
	return entry.expiresAt.IsZero() || now.Before(entry.expiresAt)
}

// 取消远程控制或登记换代时，旧任务不能再被领取、批准或读取。
func (s *Server) clearRunnerControlLocked(entry *runnerConnection) {
	if entry.control == nil {
		return
	}
	for _, job := range s.runners.conversation {
		if job.owner == entry.control {
			s.removeRunnerJobLocked(job)
		}
	}
	entry.control = nil
}

func (s *Server) updateRunnerControlLocked(entry *runnerConnection, enabled, catalogChanged bool) {
	if !enabled {
		s.clearRunnerControlLocked(entry)
		return
	}
	if entry.control == nil {
		entry.control = &runnerControl{}
		return
	}
	if catalogChanged {
		s.pruneRunnerJobsLocked(entry)
	}
}

func (s *Server) pruneRunnerJobsLocked(entry *runnerConnection) {
	if entry.control == nil {
		return
	}
	for _, job := range s.runners.conversation {
		if job.owner != entry.control || job.request.sharedBy(entry) {
			continue
		}
		// 取消共享的快照可能先于回执到达。只保留已领取的移除任务及其无正文的成功回执。
		if job.request.Action == "remove_workspace" && job.claimed && job.status.State != "failed" &&
			entry.canManageWorkspaces() && job.request.canManageAgent(entry.agents) {
			continue
		}
		s.removeRunnerJobLocked(job)
	}
}

func runnerTrustedProxies(value string) []netip.Prefix {
	var prefixes []netip.Prefix
	for item := range strings.SplitSeq(value, ",") {
		item = strings.TrimSpace(item)
		if prefix, err := netip.ParsePrefix(item); err == nil {
			prefixes = append(prefixes, prefix.Masked())
		} else if addr, err := netip.ParseAddr(item); err == nil && addr.Zone() == "" {
			addr = addr.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	return prefixes
}

func (s *Server) secureRunnerOwner(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	peer := addr.Addr().Unmap()
	if proto := r.Header.Values("X-Forwarded-Proto"); len(proto) != 0 {
		// 代理必须覆盖（而不是追加）客户端的转发协议头。
		return len(proto) == 1 && strings.EqualFold(strings.TrimSpace(proto[0]), "https") &&
			(peer.IsLoopback() || s.isTrustedRunnerProxy(addr.Addr()))
	}
	if !peer.IsLoopback() || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-Host") != "" || r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	return loopbackRunnerHost(r.Host)
}

func (s *Server) isTrustedRunnerProxy(addr netip.Addr) bool {
	return slices.ContainsFunc(s.runners.trustedProxies, func(prefix netip.Prefix) bool {
		return prefix.Contains(addr) || prefix.Contains(addr.Unmap())
	})
}

func (s *Server) browserRunnerAccess(r *http.Request) bool {
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	if s.isTrustedRunnerProxy(addr.Addr()) && exactRunnerHeader(r, "X-Forwarded-Proto", "https") &&
		exactRunnerHeader(r, runnerAccessHeader, "1") {
		return true
	}
	if !addr.Addr().Unmap().IsLoopback() || !loopbackRunnerHost(r.Host) {
		return false
	}
	const forwardedPrefix = "X-Forwarded-"
	for name := range r.Header {
		if strings.EqualFold(name, "Forwarded") || strings.EqualFold(name, "X-Real-IP") ||
			strings.EqualFold(name, runnerAccessHeader) ||
			(len(name) >= len(forwardedPrefix) && strings.EqualFold(name[:len(forwardedPrefix)], forwardedPrefix)) {
			return false
		}
	}
	return true
}

func exactRunnerHeader(r *http.Request, name, value string) bool {
	values := r.Header.Values(name)
	return len(values) == 1 && values[0] == value
}

func loopbackRunnerHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	name, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return strings.EqualFold(host, "localhost") || (err == nil && name.Unmap().IsLoopback())
}

// 先验权，再在锁外读有界请求体，最后确认仍是同一次授权登记。
// 所有任务状态变化都在登记锁内，响应在解锁后写，慢客户端不占用 Runner 的锁。
func (s *Server) handleRunnerConversation(w http.ResponseWriter, r *http.Request, owner bool, into any, limit int64,
	apply func(*runnerConnection) runnerConversationReply) {
	w.Header().Set("Cache-Control", "no-store")
	if !localRequest(r) {
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 远程控制需要同源请求")
		return
	}
	var key string
	if owner {
		values := r.Header.Values(runner.CatalogKeyHeader)
		if !s.secureRunnerOwner(r) || len(values) != 1 || len(values[0]) < 26 || len(values[0]) > 128 {
			writeError(w, http.StatusForbidden, "unauthorized", "需要安全连接及有效的 Runner 登记密钥")
			return
		}
		key = values[0]
	} else if !s.browserRunnerAccess(r) {
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 远程控制需要直连回环或已认证的可信 HTTPS 代理")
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
	control := entry.control
	if control == nil || (owner && !entry.owns(key)) {
		s.runners.mu.Unlock()
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 远程控制未启用或登记密钥不匹配")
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
		if s.runners.byID[id] != entry || entry.control != control || !entry.onlineAt(time.Now()) {
			s.runners.mu.Unlock()
			writeError(w, http.StatusNotFound, "not_found", "Runner 授权登记已变更")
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
