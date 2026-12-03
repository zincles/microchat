package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"microchat/internal/model"
)

func TestSessionCallLogPaginationAndIsolation(t *testing.T) {
	box := newDummySandboxWith(t, true)
	other, err := box.store.CreateSession("dummy", "dummy", "", "其他对话")
	if err != nil {
		t.Fatal(err)
	}
	box.store.RecordCallLog(model.CallLog{SessionID: other.ID, Status: "done", Model: "other"})
	for i := 1; i <= 52; i++ {
		box.store.RecordCallLog(model.CallLog{SessionID: box.sessionID, Status: "done", Model: "test", StartedAt: int64(i)})
	}
	path := "/api/v1/sessions/" + box.sessionID + "/logs"
	read := func(path string) ([]model.CallLog, int64) {
		t.Helper()
		r := authCall(box.server, "GET", path, "", testSysToken)
		if r.Code != http.StatusOK {
			t.Fatalf("读取日志：%d %s", r.Code, r.Body.String())
		}
		var page struct {
			Entries []model.CallLog `json:"entries"`
			Next    int64           `json:"next_before"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page.Entries, page.Next
	}
	entries, before := read(path)
	if len(entries) != 50 || entries[0].StartedAt != 52 || before != entries[49].ID {
		t.Fatalf("首屏分页错误：%d 条，游标 %d", len(entries), before)
	}
	older, next := read(path + "?before=" + strconv.FormatInt(before, 10))
	if len(older) != 2 || older[0].StartedAt != 2 || older[1].StartedAt != 1 || next != 0 {
		t.Fatalf("旧日志顺序或会话归属错误：%+v，游标 %d", older, next)
	}
	if err := box.store.DeleteSession(box.sessionID); err != nil {
		t.Fatal(err)
	}
	if got := authCall(box.server, "GET", path, "", testSysToken); got.Code != http.StatusNotFound {
		t.Fatalf("已删除会话返回 %d", got.Code)
	}
	if got, err := box.store.ListCallLogs(box.sessionID, 0, 50); err != nil || len(got) != 0 {
		t.Fatalf("会话删除后仍有日志：%+v %v", got, err)
	}
}
