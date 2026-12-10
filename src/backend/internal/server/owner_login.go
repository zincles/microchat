package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"net/http"
	"strings"
	"time"

	"microchat/internal/config"
	"microchat/internal/ownerauth"
	"microchat/internal/store"
)

const (
	ownerLoginFailures = 5
	ownerLoginCooldown = 10 * time.Second
)

func (g *AccessGate) login(w http.ResponseWriter, r *http.Request, settings config.SecuritySettings, multiUser bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if r.Method == http.MethodPost && !localRequest(r) {
		denyAccess(w, settings.Unauthorized)
		return
	}

	if r.Method != http.MethodPost {
		writeLoginPage(w, r, http.StatusOK, "", multiUser)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		writeLoginPage(w, r, http.StatusBadRequest, "登录表单无效。", multiUser)
		return
	}
	username := store.RootUserID
	if multiUser {
		username = strings.TrimSpace(r.PostForm.Get("username"))
		if username == "" {
			writeLoginPage(w, r, http.StatusBadRequest, "请输入用户名。", multiUser)
			return
		}
	}
	password := r.PostForm.Get("password")
	if password == "" || len(password) > ownerauth.MaxPasswordBytes {
		writeLoginPage(w, r, http.StatusBadRequest, "请输入有效的口令。", multiUser)
		return
	}
	// 串行校验并限制连续失败，避免并发口令计算拖慢实例。
	if !g.loginMu.TryLock() {
		w.Header().Set("Retry-After", "1")
		writeLoginPage(w, r, http.StatusTooManyRequests, "正在验证口令，请稍后再试。", multiUser)
		return
	}
	defer g.loginMu.Unlock()
	if time.Now().Before(g.loginBlockedUntil) {
		w.Header().Set("Retry-After", "10")
		writeLoginPage(w, r, http.StatusTooManyRequests, "尝试次数过多，请稍后再试。", multiUser)
		return
	}
	userID, hash, err := g.store.LoginCredentials(r.Context(), username)
	if err != nil {
		writeLoginPage(w, r, http.StatusInternalServerError, "暂时无法读取登录配置，请稍后再试。", multiUser)
		return
	}
	if !ownerauth.VerifyPassword(password, hash) || userID == "" {
		g.loginFailures++
		if g.loginFailures == ownerLoginFailures {
			g.loginFailures = 0
			g.loginBlockedUntil = time.Now().Add(ownerLoginCooldown)
		}
		writeLoginPage(w, r, http.StatusUnauthorized, "登录凭据错误。", multiUser)
		return
	}
	g.loginFailures = 0

	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.settings.Entrance != settings.Entrance {
		denyAccess(w, g.settings.Unauthorized)
		return
	}
	var token [sha256.Size]byte
	rand.Read(token[:])
	now := time.Now()
	expires := now.Truncate(time.Second).Add(cookieLifetime)
	created, err := g.store.CreateUserSession(r.Context(), userID, hash, multiUser, sha256.Sum256(token[:]), now, expires)
	if err != nil {
		writeLoginPage(w, r, http.StatusInternalServerError, "暂时无法建立登录会话，请稍后再试。", multiUser)
		return
	}
	if !created {
		writeLoginPage(w, r, http.StatusConflict, "登录配置已变更，请重新登录。", multiUser)
		return
	}
	cookie := sessionCookie(r)
	cookie.Value = hex.EncodeToString(token[:])
	cookie.Expires = expires
	http.SetCookie(w, cookie)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (g *AccessGate) logout(w http.ResponseWriter, r *http.Request, token [sha256.Size]byte) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := g.store.RevokeUserSession(r.Context(), token); err != nil {
		writeStoreError(w, err)
		return
	}
	cookie := sessionCookie(r)
	cookie.Expires = time.Unix(0, 0)
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

func sessionCookie(r *http.Request) *http.Cookie {
	return &http.Cookie{
		Name: securityCookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	}
}

func writeLoginPage(w http.ResponseWriter, r *http.Request, status int, message string, multiUser bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = ownerLoginPage.Execute(w, struct {
			Message   string
			MultiUser bool
		}{message, multiUser})
	}
}

var ownerLoginPage = template.Must(template.New("owner-login").Parse(`<!doctype html>
<html lang="zh-CN">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>登录 · MicroChat</title>
<style>
  :root { color-scheme: light dark; font-family: system-ui, sans-serif; }
  body { margin: 0; min-height: 100dvh; display: grid; place-items: center; }
  main { box-sizing: border-box; width: min(calc(100% - 2rem), 24rem); padding: 1.5rem; border: 1px solid GrayText; border-radius: 1rem; }
  h1 { margin: 0; font-size: 1.4rem; }
  p { line-height: 1.55; overflow-wrap: anywhere; }
  form { display: grid; gap: .8rem; margin-top: 1.25rem; }
  label { display: grid; gap: .35rem; }
  input, button { box-sizing: border-box; min-height: 44px; padding: .5rem .85rem; font: inherit; }
  input { width: 100%; border: 1px solid GrayText; border-radius: .5rem; }
  button { border: 0; border-radius: 2rem; background: #005bbf; color: white; cursor: pointer; }
</style>
<main>
  <h1>登录 MicroChat</h1>
  <p>{{if .MultiUser}}多用户模式{{else}}单用户模式 · root{{end}}</p>
  {{if .Message}}<p role="alert">{{.Message}}</p>{{end}}
  <form method="post">
    {{if .MultiUser}}<label>用户名<input name="username" autocomplete="username" required></label>{{end}}
    <label>口令<input type="password" name="password" autocomplete="current-password" required></label>
    <button type="submit">登录</button>
  </form>
</main>
</html>`))
