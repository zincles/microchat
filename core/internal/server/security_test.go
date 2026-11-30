package server

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"microchat/internal/config"
)

func TestAccessGate(t *testing.T) {
	paths := config.Paths{ConfigDir: t.TempDir()}
	if err := config.SaveJSON(paths.Config(config.SecurityFile), map[string]string{
		"entrance": "/login", "unauthorized": "blackhole",
	}); err != nil {
		t.Fatal(err)
	}
	newGate := func() *httptest.Server {
		t.Helper()
		gate, err := NewAccessGate(paths)
		if err != nil {
			t.Fatal(err)
		}
		api := http.NewServeMux()
		api.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"status":"ok"}`))
		})
		web := http.NewServeMux()
		web.HandleFunc("GET /assets/app.js", func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte("app script"))
		})
		srv := httptest.NewServer(gate.Handler(withCORS(api), web))
		t.Cleanup(srv.Close)
		srv.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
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

	assertResponse(http.MethodGet, "/api/v1/health", "", nil, nil, 200, `"ok"`)
	assertResponse(http.MethodGet, securityAPI, "", nil, nil, 200, `"enabled":false`)
	assertResponse(http.MethodPost, "/login", "", nil, nil, 404, "404 page not found")
	assertResponse(http.MethodPut, securityAPI, `{"enabled":true,"entrance":"/login","unauthorized":"blackhole"}`, nil, nil, 200, `"enabled":true`)

	for _, path := range []string{"/", "/assets/app.js", "/api/v1/health", "/%6cogin"} {
		if _, _, err := request(srv, http.MethodGet, path, "", nil, nil); !errors.Is(err, io.EOF) {
			t.Fatalf("未授权请求 %s 应当直接断开，实际错误 %v", path, err)
		}
	}
	assertResponse(http.MethodGet, "/login", "", nil, nil, 200, "获取合法Cookie")
	login := assertResponse(http.MethodPost, "/login", "", nil, map[string]string{"Origin": srv.URL, "X-Forwarded-Proto": "https"}, 303, "")
	cookies := login.Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/" || login.Header.Get("Location") != "/" {
		t.Fatalf("登录回执缺少会话 Cookie 属性或根路径跳转")
	}
	cookie := cookies[0]
	assertResponse(http.MethodGet, "/assets/app.js", "", cookie, nil, 200, "app script")
	assertResponse(http.MethodGet, "/api/v1/health", "", cookie, nil, 200, `"ok"`)
	settings := `{"entrance":"/test-access","unauthorized":"403"}`
	assertResponse(http.MethodPut, securityAPI, settings, cookie, nil, 200, `"/test-access"`)
	assertResponse(http.MethodGet, "/login", "", nil, nil, 403, "")
	assertResponse(http.MethodPost, "/test-access", "", nil, map[string]string{"Origin": "https://elsewhere.invalid"}, 403, "")
	assertResponse(http.MethodPut, securityAPI, settings, cookie, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403, "")
	assertResponse(http.MethodOptions, "/api/v1/health", "", nil, nil, 403, "")
	forged := &http.Cookie{Name: cookie.Name, Value: cookie.Value + "0"}
	assertResponse(http.MethodGet, "/api/v1/health", "", forged, nil, 403, "")
	assertResponse(http.MethodPut, securityAPI, `{"entrance":"/api/v1/health","unauthorized":"404"}`, cookie, nil, 422, "invalid")
	assertResponse(http.MethodPut, securityAPI, `{"entrance":"/test-access","unauthorized":"404"}`, cookie, nil, 200, `"404"`)
	srv.Close()
	srv = newGate()
	assertResponse(http.MethodGet, "/test-access", "", nil, nil, 200, "获取合法Cookie")
	assertResponse(http.MethodGet, "/api/v1/health", "", nil, nil, 404, "")
	assertResponse(http.MethodGet, "/api/v1/health", "", cookie, nil, 200, `"ok"`)

	disabled := `{"enabled":false,"entrance":"/test-access","unauthorized":"404"}`
	assertResponse(http.MethodPut, securityAPI, disabled, cookie, nil, 200, `"enabled":false`)
	assertResponse(http.MethodGet, "/assets/app.js", "", nil, nil, 200, "app script")
	assertResponse(http.MethodPost, "/test-access", "", nil, nil, 404, "404 page not found")
	assertResponse(http.MethodOptions, "/api/v1/health", "", nil, nil, 204, "")
	assertResponse(http.MethodPut, securityAPI, disabled, nil, map[string]string{"Origin": "https://elsewhere.invalid"}, 403, "")
	assertResponse(http.MethodPut, securityAPI, `{"entrance":"/test-access","unauthorized":"404"}`, nil, nil, 200, `"enabled":false`)
	srv.Close()
	srv = newGate()
	assertResponse(http.MethodGet, "/api/v1/health", "", nil, nil, 200, `"ok"`)
	assertResponse(http.MethodGet, securityAPI, "", nil, nil, 200, `"enabled":false`)
	assertResponse(http.MethodPut, securityAPI, `{"enabled":true,"entrance":"/test-access","unauthorized":"404"}`, nil, nil, 200, `"enabled":true`)
	assertResponse(http.MethodGet, "/api/v1/health", "", nil, nil, 404, "")
	assertResponse(http.MethodGet, "/test-access", "", nil, nil, 200, "获取合法Cookie")
	assertResponse(http.MethodGet, "/api/v1/health", "", cookie, nil, 200, `"ok"`)
}
