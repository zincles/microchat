package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"microchat/internal/config"
	"microchat/internal/ownerauth"
	"microchat/internal/runner"
	"microchat/internal/store"

	"github.com/coder/websocket"
)

func TestAccessGate(t *testing.T) {
	st, paths := newTestStore(t)
	const password = "测试所有者用的长口令-1234"
	if err := config.SaveJSON(paths.Config(config.SecurityFile), map[string]any{
		"enabled": false, "entrance": "/login", "unauthorized": "blackhole",
	}); err != nil {
		t.Fatal(err)
	}
	newGate := func() *httptest.Server {
		t.Helper()
		gate, err := NewAccessGate(paths, st)
		if err != nil {
			t.Fatal(err)
		}
		api := http.NewServeMux()
		api.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"status":"ok"}`))
		})
		api.HandleFunc("GET /api/v1/live/events", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		})
		api.HandleFunc("GET "+runner.ConnectPath, func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			<-r.Context().Done()
		})
		web := http.NewServeMux()
		web.HandleFunc("GET /assets/app.js", func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte("app script"))
		})
		srv := httptest.NewServer(gate.Handler(withCORS(api), web))
		t.Cleanup(srv.Close)
		srv.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		srv.Client().Timeout = 5 * time.Second
		return srv
	}
	request := func(srv *httptest.Server, method, path, body string, cookie *http.Cookie, headers map[string]string) (*http.Response, string, error) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		return resp, string(data), err
	}
	srv := newGate()
	assertResponse := func(method, path, body string, cookie *http.Cookie, headers map[string]string, status int, content string) *http.Response {
		t.Helper()
		resp, text, err := request(srv, method, path, body, cookie, headers)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status || (content == "" && text != "") || (content != "" && !strings.Contains(text, content)) {
			t.Fatalf("%s %s = %d %q, want %d with %q", method, path, resp.StatusCode, text, status, content)
		}
		return resp
	}
	assertSecurity := func(cookie *http.Cookie, enabled bool, mode, userID, username string) {
		t.Helper()
		resp, body, err := request(srv, http.MethodGet, securityAPI, "", cookie, nil)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Enabled            bool   `json:"enabled"`
			PasswordConfigured bool   `json:"password_configured"`
			Mode               string `json:"mode"`
			UserID             string `json:"user_id"`
			Username           string `json:"username"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &view) != nil ||
			view.Enabled != enabled || view.PasswordConfigured != enabled || view.Mode != mode ||
			view.UserID != userID || view.Username != username {
			t.Fatalf("安全设置返回 %d %s，期望启用=%t、模式=%s、账号=%s/%s", resp.StatusCode, body, enabled, mode, userID, username)
		}
	}
	assertLoginPage := func(path, mode string, usernameField bool) {
		t.Helper()
		resp, body, err := request(srv, http.MethodGet, path, "", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, mode) ||
			!strings.Contains(body, `name="password"`) || strings.Contains(body, `name="username"`) != usernameField {
			t.Fatalf("登录页 %s 返回 %d %s", path, resp.StatusCode, body)
		}
	}
	openEvents := func(cookie *http.Cookie) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/live/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("SSE 开启 = %d", resp.StatusCode)
		}
		return resp
	}
	assertEventsClosed := func(resp *http.Response) {
		t.Helper()
		if _, err := io.ReadAll(resp.Body); err != nil {
			t.Fatalf("SSE 应在撤销后正常关闭：%v", err)
		}
	}
	writePassword := func(password string) {
		t.Helper()
		hash, err := ownerauth.HashPassword(password)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetOwnerPassword(context.Background(), hash); err != nil {
			t.Fatal(err)
		}
	}
	loginPassword := func(path, username, password string) *http.Response {
		t.Helper()
		form := url.Values{"password": {password}}
		if username != "" {
			form.Set("username", username)
		}
		return assertResponse(http.MethodPost, path, form.Encode(), nil, map[string]string{
			"Origin": srv.URL, "X-Forwarded-Proto": "https", "Content-Type": "application/x-www-form-urlencoded",
		}, 303, "")
	}

	assertResponse(http.MethodGet, "/api/v1/health", "", nil, nil, 200, `"ok"`)
	assertSecurity(nil, false, "single", "root", "root")
	assertResponse(http.MethodPost, "/login", "", nil, nil, 404, "404 page not found")
	assertResponse(http.MethodOptions, "/api/v1/health", "", nil, nil, 204, "")
	assertResponse(http.MethodPut, securityAPI, `{"entrance":"/login","unauthorized":"blackhole"}`, nil, map[string]string{"Origin": "https://elsewhere.invalid"}, 403, "")
	oldEvents := openEvents(nil)
	wsCtx, cancelWS := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelWS()
	oldSocket, _, err := websocket.Dial(wsCtx, srv.URL+runner.ConnectPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer oldSocket.CloseNow()
	writePassword(password)
	assertEventsClosed(oldEvents)
	if _, _, err := oldSocket.Read(wsCtx); err == nil || wsCtx.Err() != nil {
		t.Fatalf("首次设密后 WebSocket 应关闭，读取错误=%v，上下文错误=%v", err, wsCtx.Err())
	}

	for _, path := range []string{"/", "/assets/app.js", "/api/v1/health", "/%6cogin"} {
		if _, _, err := request(srv, http.MethodGet, path, "", nil, nil); !errors.Is(err, io.EOF) {
			t.Fatalf("未授权请求 %s 应当直接断开，实际错误 %v", path, err)
		}
	}
	assertLoginPage("/login", "单用户模式 · root", false)
	assertResponse(http.MethodHead, "/login", "", nil, nil, 200, "")
	assertResponse(http.MethodPost, "/login", "", nil, nil, 400, "请输入有效的口令")
	formHeaders := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	wrong := assertResponse(http.MethodPost, "/login", "password=incorrect-password", nil, formHeaders, 401, "登录凭据错误")
	if len(wrong.Cookies()) != 0 {
		t.Fatal("错误口令不能收到 Cookie")
	}
	login := loginPassword("/login", "", password)
	cookies := login.Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/" || login.Header.Get("Location") != "/" {
		t.Fatalf("登录回执缺少会话 Cookie 属性或根路径跳转")
	}
	cookie := cookies[0]
	assertResponse(http.MethodGet, "/assets/app.js", "", cookie, nil, 200, "app script")
	assertResponse(http.MethodGet, "/api/v1/health", "", cookie, nil, 200, `"ok"`)
	assertSecurity(cookie, true, "single", "root", "root")
	loginBody, releaseLoginBody := io.Pipe()
	defer releaseLoginBody.Close()
	staleLogin := httptest.NewRequest(http.MethodPost, srv.URL+"/login", loginBody)
	staleLogin.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	staleResponse := httptest.NewRecorder()
	loginDone := make(chan struct{})
	go func() {
		defer close(loginDone)
		defer loginBody.Close()
		srv.Config.Handler.ServeHTTP(staleResponse, staleLogin)
	}()
	if _, err := io.WriteString(releaseLoginBody, url.Values{"password": {password}}.Encode()); err != nil {
		t.Fatal(err)
	}
	settings := `{"entrance":"/test-access","unauthorized":"403"}`
	assertResponse(http.MethodPut, securityAPI, settings, cookie, nil, 200, `"/test-access"`)
	releaseLoginBody.Close()
	<-loginDone
	if staleResponse.Code != http.StatusForbidden || len(staleResponse.Result().Cookies()) != 0 {
		t.Fatalf("切换入口时提交到旧入口返回 %d", staleResponse.Code)
	}
	assertResponse(http.MethodGet, "/login", "", nil, nil, 403, "")
	assertResponse(http.MethodPost, "/test-access", "", nil, map[string]string{"Origin": "https://elsewhere.invalid"}, 403, "")
	assertResponse(http.MethodPut, securityAPI, settings, cookie, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403, "")
	assertResponse(http.MethodOptions, "/api/v1/health", "", nil, nil, 403, "")
	forged := &http.Cookie{Name: cookie.Name, Value: cookie.Value + "0"}
	assertResponse(http.MethodGet, "/api/v1/health", "", forged, nil, 403, "")
	assertResponse(http.MethodPut, securityAPI, `{"entrance":"/api/v1/health","unauthorized":"404"}`, cookie, nil, 422, "invalid")
	assertResponse(http.MethodPut, securityAPI, `{"entrance":"/test-access","unauthorized":"404"}`, cookie, nil, 200, `"404"`)
	srv.Close()
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(filepath.Join(paths.DataDir, "microchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv = newGate()
	assertLoginPage("/test-access", "单用户模式 · root", false)
	assertResponse(http.MethodGet, "/api/v1/health", "", nil, nil, 404, "")
	assertResponse(http.MethodGet, "/api/v1/health", "", cookie, nil, 200, `"ok"`)
	second := loginPassword("/test-access", "ignored-in-single-mode", password).Cookies()[0]
	assertResponse(http.MethodPost, logoutAPI, "", cookie, map[string]string{"Origin": "https://elsewhere.invalid"}, 404, "")
	logout := assertResponse(http.MethodPost, logoutAPI, "", cookie, nil, 204, "")
	if cleared := logout.Cookies(); len(cleared) != 1 || cleared[0].MaxAge != -1 {
		t.Fatal("退出应清除浏览器 Cookie")
	}
	assertResponse(http.MethodGet, "/api/v1/health", "", cookie, nil, 404, "")
	assertResponse(http.MethodGet, "/api/v1/health", "", second, nil, 200, `"ok"`)
	third := loginPassword("/test-access", "", password).Cookies()[0]
	events := openEvents(second)
	const replacement = "重设后的站点所有者口令-5678"
	writePassword(replacement)
	assertEventsClosed(events)
	for _, old := range []*http.Cookie{second, third} {
		assertResponse(http.MethodGet, "/api/v1/health", "", old, nil, 404, "")
	}
	cookie = loginPassword("/test-access", "", replacement).Cookies()[0]

	disabled := `{"enabled":false,"entrance":"/test-access","unauthorized":"404"}`
	assertResponse(http.MethodPut, securityAPI, disabled, cookie, nil, 200, `"enabled":true`)
	assertResponse(http.MethodGet, "/assets/app.js", "", nil, nil, 404, "")
	assertSecurity(cookie, true, "single", "root", "root")

	const memberPassword = "普通用户的登录口令-1234"
	memberHash, err := ownerauth.HashPassword(memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	memberID, err := st.CreateUser(context.Background(), "member", memberHash)
	if err != nil {
		t.Fatal(err)
	}
	assertLoginPage("/test-access", "多用户模式", true)
	assertResponse(http.MethodPost, "/test-access", url.Values{"password": {replacement}}.Encode(), nil, formHeaders, 400, "请输入用户名")
	var wrongBody string
	for _, username := range []string{"member", "unknown"} {
		form := url.Values{"username": {username}, "password": {replacement}}
		resp, body, err := request(srv, http.MethodPost, "/test-access", form.Encode(), nil, formHeaders)
		if err != nil || resp.StatusCode != http.StatusUnauthorized || len(resp.Cookies()) != 0 ||
			!strings.Contains(body, "登录凭据错误") || wrongBody != "" && wrongBody != body {
			t.Fatalf("错误凭据的登录响应不一致：%v %q", err, body)
		}
		wrongBody = body
	}
	cookie = loginPassword("/test-access", "root", replacement).Cookies()[0]
	memberCookie := loginPassword("/test-access", "member", memberPassword).Cookies()[0]
	assertSecurity(cookie, true, "multi", "root", "root")
	assertSecurity(memberCookie, true, "multi", memberID, "member")
	assertResponse(http.MethodPut, securityAPI, settings, memberCookie, nil, 403, "")
	assertResponse(http.MethodPut, securityAPI, disabled, cookie, nil, 200, `"mode":"multi"`)
	writePassword(password)
	assertResponse(http.MethodGet, "/api/v1/health", "", cookie, nil, 404, "")
	assertResponse(http.MethodGet, "/api/v1/health", "", memberCookie, nil, 200, `"ok"`)
	for range ownerLoginFailures {
		assertResponse(http.MethodPost, "/test-access", "username=root&password=incorrect-password", nil, formHeaders, 401, "登录凭据错误")
	}
	blocked := assertResponse(http.MethodPost, "/test-access", "username=root&password=incorrect-password", nil, formHeaders, 429, "尝试次数过多")
	if blocked.Header.Get("Retry-After") == "" || len(blocked.Cookies()) != 0 {
		t.Fatal("限流应告知重试时间，且不能发出 Cookie")
	}
}

func TestAccessGateLegacyEnabledConfigWithoutPasswordStaysOpen(t *testing.T) {
	st, paths := newTestStore(t)
	if err := config.SaveJSON(paths.Config(config.SecurityFile), map[string]any{
		"enabled": true, "entrance": "/old-entrance", "unauthorized": "403", "cookie_key": "old-debug-key",
	}); err != nil {
		t.Fatal(err)
	}
	gate, err := NewAccessGate(paths, st)
	if err != nil {
		t.Fatal(err)
	}
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := gate.Handler(api, nil)
	legacy := &http.Cookie{Name: securityCookie, Value: "1999999999-debug." + strings.Repeat("a", 64)}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/api/v1/health", 200},
		{http.MethodGet, "/old-entrance", 404},
		{http.MethodPost, "/old-entrance", 404},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.AddCookie(legacy)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		if recorder.Code != tc.status || len(recorder.Result().Cookies()) != 0 {
			t.Fatalf("旧配置 %s %s 返回 %d", tc.method, tc.path, recorder.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPut, securityAPI, strings.NewReader(`{"enabled":true,"entrance":"/old-entrance","unauthorized":"403"}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"enabled":false`) {
		t.Fatalf("旧配置的启用字段应忽略，实际返回 %d %s", recorder.Code, recorder.Body.String())
	}
	persisted, err := os.ReadFile(paths.Config(config.SecurityFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(persisted), `"enabled"`) {
		t.Fatalf("持久化文件仍含启用字段：%s", persisted)
	}
}
