package server

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"microchat/internal/config"
	"microchat/internal/store"
)

func newTestStore(t *testing.T) (*store.Store, config.Paths) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "microchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, config.Paths{ConfigDir: dir, DataDir: dir}
}

func call(server *Server, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("content-type", "application/json")
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

// decodeBody：把响应体解成 T（解不动就当场炸，并把原文打出来）。
func decodeBody[T any](t *testing.T, recorder *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatalf("解响应失败：%v（%s）", err, recorder.Body.String())
	}
	return out
}
