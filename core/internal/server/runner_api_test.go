package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"microchat/internal/runner"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
)

func TestRunnerConnectionLifecycle(t *testing.T) {
	box := newDummySandboxWith(t, true)
	server := httptest.NewServer(box.server.Handler())
	defer server.Close()
	events, unsubscribe := box.server.live.Subscribe()
	defer unsubscribe()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	connect := func(device runner.Device) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, server.URL+runner.ConnectPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		if err := wsjson.Write(ctx, conn, device); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := wsjson.Read(ctx, conn, &id); err != nil || id != device.ID {
			t.Fatalf("登记回执 %q，错误 %v", id, err)
		}
		return conn
	}
	assertSnapshot := func(want ...runner.Device) {
		t.Helper()
		select {
		case event := <-events:
			if event.Name != "runners_changed" {
				t.Fatalf("设备事件 = %q", event.Name)
			}
		case <-ctx.Done():
			t.Fatal("未收到设备变更事件")
		}
		response := authCall(box.server, http.MethodGet, "/api/v1/runners", "", testSysToken)
		var got []runner.Device
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || response.Code != http.StatusOK || got == nil || !slices.Equal(got, want) {
			t.Fatalf("在线设备 = %s，状态 %d，预期 %v，解析错误 %v", response.Body.String(), response.Code, want, err)
		}
	}

	device := runner.Device{ID: uuid.NewString(), Name: "工作机", OS: "linux", Arch: "amd64"}
	first := connect(device)
	assertSnapshot(device)

	device.Arch = "arm64"
	replacement := connect(device)
	if _, _, err := first.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("重连后旧连接未关闭，读取错误 %v", err)
	}
	assertSnapshot(device)

	// HTTP 下线只能释放心跳登记，不能移除正在运行的 WebSocket。
	response := authCall(box.server, http.MethodDelete, "/api/v1/runners/"+device.ID, "", "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("释放请求 = %d", response.Code)
	}
	response = authCall(box.server, http.MethodGet, "/api/v1/runners", "", "")
	if got := decodeBody[[]runner.Device](t, response); !slices.Equal(got, []runner.Device{device}) {
		t.Fatalf("释放 HTTP 登记误删了 WebSocket 设备：%v", got)
	}

	if err := replacement.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	assertSnapshot()
}

func TestRunnerHeartbeatLease(t *testing.T) {
	box := newDummySandboxWith(t, true)
	synctest.Test(t, func(t *testing.T) {
		events, unsubscribe := box.server.live.Subscribe()
		defer unsubscribe()
		device := runner.Device{ID: uuid.NewString(), Name: "工作机", OS: "linux", Arch: "amd64"}
		heartbeat := func() {
			t.Helper()
			body, err := json.Marshal(device)
			if err != nil {
				t.Fatal(err)
			}
			res := authCall(box.server, http.MethodPost, "/api/v1/runners/heartbeat", string(body), "")
			if res.Code != http.StatusNoContent {
				t.Fatalf("心跳 = %d %s", res.Code, res.Body.String())
			}
		}
		assertChange := func(want ...runner.Device) {
			t.Helper()
			synctest.Wait()
			select {
			case event := <-events:
				if event.Name != "runners_changed" {
					t.Fatalf("设备事件 = %q", event.Name)
				}
			default:
				t.Fatal("未收到设备变更事件")
			}
			res := authCall(box.server, http.MethodGet, "/api/v1/runners", "", "")
			if got := decodeBody[[]runner.Device](t, res); !slices.Equal(got, want) {
				t.Fatalf("在线设备 = %v，预期 %v", got, want)
			}
		}

		heartbeat()
		assertChange(device)
		time.Sleep(15 * time.Second)
		heartbeat()
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if len(events) != 0 {
			t.Fatal("同一设备续期产生了变更事件")
		}
		res := authCall(box.server, http.MethodGet, "/api/v1/runners", "", "")
		if got := decodeBody[[]runner.Device](t, res); !slices.Equal(got, []runner.Device{device}) {
			t.Fatalf("过了最初的到期时间后，续期设备消失：%v", got)
		}
		time.Sleep(15 * time.Second)
		assertChange()

		heartbeat()
		assertChange(device)
		res = authCall(box.server, http.MethodDelete, "/api/v1/runners/"+device.ID, "", "")
		if res.Code != http.StatusNoContent {
			t.Fatalf("释放请求 = %d", res.Code)
		}
		assertChange()
	})
}
