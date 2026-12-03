package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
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

const (
	runnerControlHeader     = "X-MicroChat-Runner-Control"
	runnerControlHashHeader = "X-MicroChat-Runner-Control-Hash"
)

type runnerControl struct {
	digest [sha256.Size]byte
	active *runnerConversationJob
}

func (entry *runnerConnection) onlineAt(now time.Time) bool {
	return entry.expiresAt.IsZero() || now.Before(entry.expiresAt)
}

func readRunnerControlDigest(w http.ResponseWriter, r *http.Request) (*[sha256.Size]byte, bool) {
	values := r.Header.Values(runnerControlHashHeader)
	if len(values) == 0 || (len(values) == 1 && values[0] == "") {
		return nil, true
	}
	if len(values) == 1 && len(values[0]) == sha256.Size*2 {
		var digest [sha256.Size]byte
		if _, err := hex.Decode(digest[:], []byte(values[0])); err == nil {
			return &digest, true
		}
	}
	writeError(w, http.StatusBadRequest, "invalid", "无效的 Runner 远程控制密钥摘要")
	return nil, false
}

// 换密钥、取消共享或登记换代时，旧任务不能再被领取、批准或读取。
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

func (s *Server) updateRunnerControlLocked(entry *runnerConnection, digest *[sha256.Size]byte, catalogChanged bool) {
	if digest == nil {
		s.clearRunnerControlLocked(entry)
		return
	}
	if entry.control == nil || entry.control.digest != *digest {
		s.clearRunnerControlLocked(entry)
		entry.control = &runnerControl{digest: *digest}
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

func (s *Server) secureRunnerConversation(r *http.Request) bool {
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
			(peer.IsLoopback() || slices.ContainsFunc(s.runners.trustedProxies, func(prefix netip.Prefix) bool {
				return prefix.Contains(peer) || prefix.Contains(addr.Addr())
			}))
	}
	if !peer.IsLoopback() || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-Host") != "" || r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	host := r.Host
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
	if !localRequest(r) || !s.secureRunnerConversation(r) {
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 远程控制需要 HTTPS 或可信的回环连接及同源请求")
		return
	}
	header := runnerControlHeader
	if owner {
		header = runner.CatalogKeyHeader
	}
	values := r.Header.Values(header)
	if len(values) != 1 || len(values[0]) < 26 || len(values[0]) > 128 {
		writeError(w, http.StatusForbidden, "unauthorized", "需要有效的 Runner 远程控制凭证")
		return
	}
	key := values[0]
	var digest [sha256.Size]byte
	if !owner {
		digest = sha256.Sum256([]byte(key))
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
	if control == nil || (owner && !entry.owns(key)) || (!owner && subtle.ConstantTimeCompare(control.digest[:], digest[:]) != 1) {
		s.runners.mu.Unlock()
		writeError(w, http.StatusForbidden, "unauthorized", "Runner 远程控制未启用或凭证不匹配")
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
