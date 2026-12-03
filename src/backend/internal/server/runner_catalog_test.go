package server

import (
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"microchat/internal/runner"

	"github.com/google/uuid"
)

func TestRunnerCatalogOwnedByOnlineRegistration(t *testing.T) {
	box := newDummySandboxWith(t, true)
	api := box.server.Handler()
	events, unsubscribe := box.server.live.Subscribe()
	defer unsubscribe()
	const listPath = "/api/v1/runners"
	key := rand.Text()
	device := runner.Device{ID: uuid.NewString(), Name: "测试设备", OS: "linux", Arch: "amd64"}
	body, err := json.Marshal(device)
	if err != nil {
		t.Fatal(err)
	}
	devicePath := listPath + "/" + device.ID
	catalogPath := devicePath + "/catalog"
	call := func(method, path, key, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(runner.CatalogKeyHeader, key)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: HTTP %d, 预期 %d: %s", method, path, w.Code, want, w.Body)
		}
		return w
	}
	changed := func() {
		t.Helper()
		select {
		case e := <-events:
			if e.Name != "runners_changed" {
				t.Fatalf("收到事件 %s", e.Name)
			}
		default:
			t.Fatal("未通知目录失效")
		}
	}
	const inventory = `{"agents":[{"id":"omp","name":"OMP","status":"ready","workspaces":[{"id":"p1","name":"开发区","sessions":[{"id":"session-1","title":"测试会话","updated_at":"2026-12-03T01:02:03Z"}]},{"id":"p2","name":"空工作区","sessions":[]},{"id":"p3","name":"暂不可读","sessions":null}]}]}`
	call("PUT", catalogPath, key, inventory, 404)
	call("POST", listPath+"/heartbeat", key, string(body), 204)
	t.Cleanup(func() { call("DELETE", devicePath, key, "", 204) })
	changed()
	call("PUT", catalogPath, rand.Text(), inventory, 403)
	call("POST", listPath+"/heartbeat", "", string(body), 403)
	call("DELETE", devicePath, "", "", 403)
	call("PUT", catalogPath, key, strings.Replace(inventory, `"title":`, `"cwd":"/private/project","title":`, 1), 400)
	call("PUT", catalogPath, key, inventory, 204)
	changed()
	out := call("GET", listPath, "", "", 200)
	got := decodeBody[[]runnerView](t, out)
	if len(got) != 1 || len(got[0].Agents) != 1 || len(got[0].Agents[0].Workspaces) != 3 || strings.Contains(out.Body.String(), key) {
		t.Fatalf("设备目录不完整或暴露密钥: %s", out.Body)
	}
	workspaces := got[0].Agents[0].Workspaces
	if len(workspaces[0].Sessions) != 1 || workspaces[0].Sessions[0].Title != "测试会话" || workspaces[1].Sessions == nil || len(workspaces[1].Sessions) != 0 || workspaces[2].Sessions != nil {
		t.Fatalf("设备目录不完整或暴露密钥: %s", out.Body)
	}
	call("POST", listPath+"/heartbeat", key, string(body), 204)
	call("PUT", catalogPath, key, inventory, 204)
	select {
	case e := <-events:
		t.Fatalf("目录未变仍收到事件 %s", e.Name)
	default:
	}
	// 读取恢复后，空工作区必须从「不可读」变成「没有会话」。
	call("PUT", catalogPath, key, strings.Replace(inventory, `"sessions":null`, `"sessions":[]`, 1), 204)
	changed()
	got = decodeBody[[]runnerView](t, call("GET", listPath, "", "", 200))
	if got[0].Agents[0].Workspaces[2].Sessions == nil {
		t.Fatal("仍然将已读取的空工作区标为不可读")
	}
	// Capability changes invalidate the browser's list even when the directory is unchanged.
	refreshed := strings.Replace(inventory, `"sessions":null`, `"sessions":[]`, 1)
	controllable := `{"remote_control":true,` + refreshed[1:]
	call("PUT", catalogPath, key, controllable, 204)
	changed()
	call("PUT", catalogPath, key, refreshed, 204)
	changed()
	call("DELETE", devicePath, key, "", 204)
	changed()
	if got := decodeBody[[]runnerView](t, call("GET", listPath, "", "", 200)); len(got) != 0 {
		t.Fatalf("设备下线后目录仍存在: %v", got)
	}
}
