package server

import (
	"database/sql"
	"net/http"
	"testing"

	"microchat/internal/config"
	"microchat/internal/model"
)

func TestCreateSessionUUIDConflictPreservesArchive(t *testing.T) {
	box := newDummySandbox(t)
	configureGreeting(t, box)
	const id = "018f0000-8000-7000-8000-0000000000a1"
	const path = "/api/v1/sessions"
	first := call(box.server, "POST", path, `{"id":"`+id+`","title":"原会话","agent_id":"greeting",`+
		`"model":"deepseek-flash","thinking_level":"low","native_tools_disabled":["x_search"]}`)
	if first.Code != http.StatusCreated {
		t.Fatalf("创建会话：%d %s", first.Code, first.Body.String())
	}
	second := call(box.server, "POST", path, `{"id":"`+id+`","title":"冲突会话"}`)
	if second.Code != http.StatusConflict {
		t.Fatalf("UUID 冲突：%d %s", second.Code, second.Body.String())
	}
	got, err := box.store.GetSession(id)
	if err != nil || got == nil || got.Title != "原会话" || got.AgentID != "greeting" || got.ThinkingLevel != "low" ||
		len(got.NativeToolsDisabled) != 1 || got.NativeToolsDisabled[0] != "x_search" {
		t.Fatalf("冲突应保留原设置：%+v，%v", got, err)
	}
	messages, err := box.store.ListMessages(id)
	if err != nil || len(messages) != 1 || messages[0].Role != model.RoleAssistant || messages[0].Content != "开场白" {
		t.Fatalf("冲突应保留唯一的开场白：%+v，%v", messages, err)
	}
}

func TestSessionCreateAndImportsRollBackArchiveOnWriteFailure(t *testing.T) {
	box := newDummySandbox(t)
	configureGreeting(t, box)
	db := sessionTestDB(t, box)
	// 阻止后置清理，只有事务回滚才能留下原状。
	for _, stmt := range []string{
		`CREATE TRIGGER reject_session_cleanup BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, '禁止清理'); END`,
		`CREATE TRIGGER reject_archive_message BEFORE INSERT ON messages WHEN NEW.content = '开场白' BEGIN SELECT RAISE(ABORT, '拒绝消息'); END`,
		`CREATE TRIGGER reject_archive_summary BEFORE INSERT ON summaries WHEN NEW.text = '拒绝摘要' BEGIN SELECT RAISE(ABORT, '拒绝摘要'); END`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/sessions"
	for _, tc := range []struct{ name, suffix, body string }{
		{"创建", "", `{"agent_id":"greeting"}`},
		{"ST 导入", "/import-st", `{"mes":"消息","is_user":true}` + "\n" + `{"mes":"开场白"}`},
		{"JSON 导入", "/import-json", `{"version":3,"messages":[{"role":"user","content":"消息"}],
			"summaries":[{"key":"a","type":"message","begin_idx":1,"end_idx":1,"text":"拒绝摘要"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := call(box.server, "POST", path+tc.suffix, tc.body)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("写入失败状态：%d %s", rec.Code, rec.Body.String())
			}
			var sessions, messages, summaries int
			err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM sessions),
				(SELECT COUNT(*) FROM messages), (SELECT COUNT(*) FROM summaries)`).Scan(&sessions, &messages, &summaries)
			if err != nil || sessions != 1 || messages != 0 || summaries != 0 {
				t.Fatalf("失败后仍有残留：会话 %d，消息 %d，摘要 %d，%v", sessions, messages, summaries, err)
			}
		})
	}
}

func TestPatchSessionRollsBackWhenAFieldCannotBeWritten(t *testing.T) {
	box := newDummySandbox(t)
	db := sessionTestDB(t, box)
	if _, err := db.Exec(`CREATE TRIGGER reject_favorite BEFORE UPDATE OF favorite ON sessions
		WHEN NEW.favorite = 1 BEGIN SELECT RAISE(ABORT, '拒绝收藏'); END`); err != nil {
		t.Fatal(err)
	}
	rec := call(box.server, "PATCH", box.path, `{"title":"改名","provider":"新渠道","favorite":true}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("PATCH 写入失败：%d %s", rec.Code, rec.Body.String())
	}
	got, err := box.store.GetSession(box.sessionID)
	if err != nil || got == nil || got.Title != "" || got.Provider != "dummy" || got.Favorite {
		t.Fatalf("PATCH 失败后设置有变化：%+v，%v", got, err)
	}
}

func configureGreeting(t *testing.T, box *dummySandbox) {
	t.Helper()
	agents := mustAgents(t, `{"agents":[{"id":"greeting","name":"开场","system_prompt":"你是助手。","first_message":"开场白"}]}`)
	if err := config.SaveJSON(box.server.paths.ConfigDir+"/agents.json", agents); err != nil {
		t.Fatal(err)
	}
}

func sessionTestDB(t *testing.T, box *dummySandbox) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", box.server.paths.DataDir+"/microchat.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
