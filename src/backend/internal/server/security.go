package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"microchat/internal/config"
	"microchat/internal/runner"
	"microchat/internal/store"
)

const (
	securityAPI        = "/api/v1/config/security"
	logoutAPI          = "/api/v1/auth/logout"
	securityCookie     = "mc_access"
	cookieLifetime     = 30 * 24 * time.Hour
	streamAuthInterval = 2 * time.Second
)

type AccessGate struct {
	mu                sync.RWMutex
	settings          config.SecuritySettings
	path              string
	store             *store.Store
	loginMu           sync.Mutex
	loginFailures     int
	loginBlockedUntil time.Time
}

func NewAccessGate(paths config.Paths, st *store.Store) (*AccessGate, error) {
	cfg, err := config.LoadSecurity(paths)
	if err != nil {
		return nil, err
	}
	return &AccessGate{settings: cfg, path: paths.Config(config.SecurityFile), store: st}, nil
}

func (g *AccessGate) Handler(api, web http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.RLock()
		settings := g.settings
		g.mu.RUnlock()

		token, hasToken := sessionToken(r)
		var tokenHash []byte
		if hasToken {
			tokenHash = token[:]
		}
		state, userID, username, err := g.store.AuthAccess(r.Context(), tokenHash, time.Now())
		if err != nil {
			denyAccess(w, settings.Unauthorized)
			return
		}
		if state.RequiresLogin() {
			if clawWebhookRequest(r) {
				api.ServeHTTP(w, r)
				return
			}
			if r.URL.EscapedPath() == settings.Entrance && (r.Method == http.MethodGet || r.Method == http.MethodPost || r.Method == http.MethodHead) {
				g.login(w, r, settings, state.MultiUser)
				return
			}
			if userID == "" || !safeMethod(r.Method) && !localRequest(r) {
				denyAccess(w, settings.Unauthorized)
				return
			}
		} else {
			userID, username = "", ""
		}
		w.Header().Set("Cache-Control", "private, no-store")
		if state.RequiresLogin() && r.URL.Path == logoutAPI {
			g.logout(w, r, token)
			return
		}
		if r.URL.Path == securityAPI {
			g.serveSettings(w, r, newSecurityView(settings, state, userID, username), tokenHash)
			return
		}
		if r.Method == http.MethodGet && longLivedRequest(r.URL.Path) {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			go g.watchSession(ctx, cancel, tokenHash, userID)
			r = r.WithContext(ctx)
		}
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") || web == nil {
			api.ServeHTTP(w, r)
			return
		}
		web.ServeHTTP(w, r)
	})
}

func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// clawWebhookRequest：外部消息入口自带每 Claw 的令牌，由 API handler 校验；
// 允许它在开启站点登录时绕过 Cookie 闸门，但只限这一条 POST 路径。
func clawWebhookRequest(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	path := r.URL.Path
	if !strings.HasPrefix(path, "/api/v1/claws/") || !strings.HasSuffix(path, "/webhook") {
		return false
	}
	middle := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/claws/"), "/webhook")
	return middle != "" && !strings.Contains(middle, "/")
}

func localRequest(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return (site == "" || site == "same-origin" || site == "none") && sameOrigin(r)
}

func denyAccess(w http.ResponseWriter, mode string) {
	switch mode {
	case "404":
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNotFound)
	case "403":
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
	default:
		// net/http 会中止 HTTP/1 连接或 HTTP/2 流，不写状态行、不等待超时。
		panic(http.ErrAbortHandler)
	}
}

func sessionToken(r *http.Request) ([sha256.Size]byte, bool) {
	var token [sha256.Size]byte
	cookie, err := r.Cookie(securityCookie)
	if err != nil || len(cookie.Value) != hex.EncodedLen(len(token)) {
		return token, false
	}
	if _, err := hex.Decode(token[:], []byte(cookie.Value)); err != nil {
		return token, false
	}
	return sha256.Sum256(token[:]), true
}

func longLivedRequest(path string) bool {
	return path == "/api/v1/live/events" || path == runner.ConnectPath ||
		strings.HasPrefix(path, "/api/v1/sessions/") && strings.HasSuffix(path, "/turn/events")
}

func (g *AccessGate) watchSession(ctx context.Context, cancel context.CancelFunc, tokenHash []byte, userID string) {
	// 宿主机设密和重置口令都在另一个进程完成，长连接需定期核对数据库。
	ticker := time.NewTicker(streamAuthInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state, currentUserID, _, err := g.store.AuthAccess(ctx, tokenHash, time.Now())
			if err != nil || (userID == "" && state.RequiresLogin()) || (userID != "" && currentUserID != userID) {
				cancel()
				return
			}
		}
	}
}

type securityView struct {
	config.SecuritySettings
	Enabled            bool   `json:"enabled"`
	PasswordConfigured bool   `json:"password_configured"`
	Mode               string `json:"mode"`
	UserID             string `json:"user_id"`
	Username           string `json:"username"`
}

func newSecurityView(settings config.SecuritySettings, state store.AuthState, userID, username string) securityView {
	mode := "single"
	if state.MultiUser {
		mode = "multi"
	}
	enabled := state.RequiresLogin()
	if !enabled {
		userID, username = store.RootUserID, store.RootUserID
	}
	return securityView{settings, enabled, state.RootPasswordConfigured, mode, userID, username}
}

func (g *AccessGate) serveSettings(w http.ResponseWriter, r *http.Request, view securityView, tokenHash []byte) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		writeJSON(w, http.StatusOK, view)
	case http.MethodPut:
		if view.UserID != store.RootUserID || !localRequest(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var settings config.SecuritySettings
		if !decodeJSON(w, r, &settings) {
			return
		}
		if err := settings.Validate(); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		state, userID, username, err := g.store.AuthAccess(r.Context(), tokenHash, time.Now())
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if state.RequiresLogin() && userID != store.RootUserID {
			denyAccess(w, g.settings.Unauthorized)
			return
		}
		if err := config.SaveJSON(g.path, settings); err != nil {
			writeStoreError(w, err)
			return
		}
		g.settings = settings
		writeJSON(w, http.StatusOK, newSecurityView(settings, state, userID, username))
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// WithAllowedHosts 将可选 Host 白名单应用到整个入口。
func WithAllowedHosts(next http.Handler) http.Handler {
	allowedHosts := strings.TrimSpace(os.Getenv("MICROCHAT_ALLOWED_HOSTS"))
	if allowedHosts == "" || strings.HasPrefix(allowedHosts, "${") && strings.HasSuffix(allowedHosts, "}") {
		return next
	}
	var hosts []string
	for candidate := range strings.SplitSeq(strings.ToLower(allowedHosts), ",") {
		if host := strings.TrimSpace(candidate); host != "" {
			hosts = append(hosts, host)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		host = strings.ToLower(strings.Trim(host, "[]"))
		if len(hosts) == 0 || net.ParseIP(host) != nil || host == "localhost" || strings.HasSuffix(host, ".localhost") {
			next.ServeHTTP(w, r)
			return
		}
		for _, allowed := range hosts {
			if host == allowed || strings.HasPrefix(allowed, ".") && (host == allowed[1:] || strings.HasSuffix(host, allowed)) {
				next.ServeHTTP(w, r)
				return
			}
		}
		w.WriteHeader(http.StatusForbidden)
	})
}
