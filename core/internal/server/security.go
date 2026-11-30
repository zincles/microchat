package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"microchat/internal/config"
)

const (
	securityAPI    = "/api/v1/config/security"
	securityCookie = "mc_access"
	cookieLifetime = 30 * 24 * time.Hour
)

type AccessGate struct {
	mu       sync.RWMutex
	settings config.SecuritySettings
	path     string
	key      []byte
}

func NewAccessGate(paths config.Paths) (*AccessGate, error) {
	cfg, err := config.LoadSecurity(paths)
	if err != nil {
		return nil, err
	}
	path := paths.Config(config.SecurityFile)
	if cfg.CookieKey == "" {
		cfg.CookieKey = rand.Text()
		if err := config.SaveJSON(path, cfg); err != nil {
			return nil, err
		}
	}
	if len(cfg.CookieKey) < 26 {
		return nil, fmt.Errorf("security.json 的 Cookie 签名密钥过短")
	}
	return &AccessGate{settings: cfg.SecuritySettings, path: path, key: []byte(cfg.CookieKey)}, nil
}

func (g *AccessGate) Handler(api, web http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.RLock()
		settings := g.settings
		g.mu.RUnlock()

		if settings.Enabled {
			if r.URL.EscapedPath() == settings.Entrance && (r.Method == http.MethodGet || r.Method == http.MethodPost || r.Method == http.MethodHead) {
				g.login(w, r, settings)
				return
			}
			if !g.authorized(r) || (!safeMethod(r.Method) && !localRequest(r)) {
				denyAccess(w, settings.Unauthorized)
				return
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")
		if r.URL.Path == securityAPI {
			g.serveSettings(w, r, settings.Enabled)
			return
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

func (g *AccessGate) sign(value string) []byte {
	mac := hmac.New(sha256.New, g.key)
	mac.Write([]byte(value))
	return mac.Sum(nil)
}

func (g *AccessGate) authorized(r *http.Request) bool {
	cookie, err := r.Cookie(securityCookie)
	if err != nil || len(cookie.Value) > 128 {
		return false
	}
	value, signature, ok := strings.Cut(cookie.Value, ".")
	if !ok || len(signature) != sha256.Size*2 {
		return false
	}
	expiry, _, _ := strings.Cut(value, "-")
	until, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil || until <= time.Now().Unix() {
		return false
	}
	decoded, err := hex.DecodeString(signature)
	return err == nil && hmac.Equal(g.sign(value), decoded)
}

func (g *AccessGate) login(w http.ResponseWriter, r *http.Request, settings config.SecuritySettings) {
	w.Header().Set("Cache-Control", "no-store")
	// 只传来源，既保留表单的 Origin 校验，也避免把入口路径带到下一页。
	w.Header().Set("Referrer-Policy", "origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if r.Method == http.MethodPost {
		if !localRequest(r) {
			denyAccess(w, settings.Unauthorized)
			return
		}
		expires := time.Now().Add(cookieLifetime)
		value := strconv.FormatInt(expires.Unix(), 10) + "-" + rand.Text()
		http.SetCookie(w, &http.Cookie{
			Name: securityCookie, Value: value + "." + hex.EncodeToString(g.sign(value)), Path: "/",
			Expires: expires, HttpOnly: true, SameSite: http.SameSiteLaxMode,
			Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodGet {
		fmt.Fprint(w, loginPage)
	}
}

func (g *AccessGate) serveSettings(w http.ResponseWriter, r *http.Request, wasEnabled bool) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		g.mu.RLock()
		settings := g.settings
		g.mu.RUnlock()
		writeJSON(w, http.StatusOK, settings)
	case http.MethodPut:
		if !wasEnabled && !localRequest(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var req struct {
			Enabled      *bool  `json:"enabled"`
			Entrance     string `json:"entrance"`
			Unauthorized string `json:"unauthorized"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !decodeJSON(w, r, &req) {
			return
		}
		settings := config.SecuritySettings{Entrance: req.Entrance, Unauthorized: req.Unauthorized}
		if err := settings.Validate(); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		// 写入前重新检查，防止关闭期间已进入的请求覆盖刚启用的入口。
		if g.settings.Enabled && !wasEnabled && !g.authorized(r) {
			denyAccess(w, g.settings.Unauthorized)
			return
		}
		settings.Enabled = g.settings.Enabled
		if req.Enabled != nil {
			settings.Enabled = *req.Enabled
		}
		if err := config.SaveJSON(g.path, config.SecurityConfig{SecuritySettings: settings, CookieKey: string(g.key)}); err != nil {
			writeStoreError(w, err)
			return
		}
		g.settings = settings
		writeJSON(w, http.StatusOK, settings)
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

const loginPage = `<!doctype html>
<html lang="zh-CN">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>安全入口</title>
<style>
  :root { color-scheme: light dark; font-family: system-ui, sans-serif; }
  body { margin: 0; min-height: 100dvh; display: grid; place-items: center; }
  main { margin: 1rem; padding: 1.5rem; border: 1px solid GrayText; border-radius: 1rem; max-width: 22rem; }
  h1 { margin: 0; font-size: 1.4rem; }
  p { line-height: 1.55; }
  button { min-height: 44px; padding: .5rem 1rem; border: 0; border-radius: 2rem; background: #005bbf; color: white; font: inherit; cursor: pointer; }
</style>
<main>
  <h1>安全入口</h1>
  <p>调试模式。点击按钮后，此浏览器可访问 MicroChat。</p>
  <form method="post"><button type="submit">获取合法Cookie</button></form>
</main>
</html>`
