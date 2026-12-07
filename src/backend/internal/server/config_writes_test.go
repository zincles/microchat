package server

import (
	"bytes"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"testing"

	"microchat/internal/config"
)

func TestAgentRenamePreservesReferencesOnFailure(t *testing.T) {
	box := newDummySandbox(t)
	created := call(box.server, "POST", "/api/v1/agents", `{"name":"原助手","system_prompt":"原提示词"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("建智能体：%d %s", created.Code, created.Body.String())
	}
	old := decodeBody[config.Agent](t, created)
	path := "/api/v1/agents/" + old.ID
	if rec := call(box.server, "PATCH", path, `{"make_default":true}`); rec.Code != http.StatusOK {
		t.Fatalf("设默认：%d %s", rec.Code, rec.Body.String())
	}
	if err := box.store.SetSessionAgent(box.sessionID, old.ID); err != nil {
		t.Fatal(err)
	}
	file := box.server.paths.Config("agents.json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	assertUnchanged := func() {
		t.Helper()
		after, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("失败后配置发生变化：%v %s", err, after)
		}
		session, err := box.store.GetSession(box.sessionID)
		if err != nil || session == nil || session.AgentID != old.ID {
			t.Fatalf("失败后会话引用发生变化：%v %+v", err, session)
		}
	}
	for _, body := range []string{
		`{"new_id":"renamed","name":" "}`,
		`{"new_id":"renamed","segments":["missing"]}`,
		`{"new_id":"renamed","kind":"flow"}`,
		`{"new_id":"renamed","abilities":{"unknown":{}}}`,
	} {
		if rec := call(box.server, "PATCH", path, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("非法改名：%d %s", rec.Code, rec.Body.String())
		}
		assertUnchanged()
	}
	// 注入数据库写入错误，确认改名没有先发布新配置。
	db, err := sql.Open("sqlite", box.server.paths.DataDir+"/microchat.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER reject_agent_rename BEFORE UPDATE OF agent_id ON sessions BEGIN SELECT RAISE(ABORT, '拒绝改名'); END`); err != nil {
		t.Fatal(err)
	}
	if rec := call(box.server, "PATCH", path, `{"new_id":"renamed"}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("写库失败：%d %s", rec.Code, rec.Body.String())
	}
	assertUnchanged()
	if _, err := db.Exec(`DROP TRIGGER reject_agent_rename`); err != nil {
		t.Fatal(err)
	}
	// 延迟外键约束让 UPDATE 成功、COMMIT 失败，从而覆盖配置恢复路径。
	if _, err := db.Exec(`CREATE TABLE rename_parent (id INTEGER PRIMARY KEY);
CREATE TABLE rename_child (id INTEGER REFERENCES rename_parent(id) DEFERRABLE INITIALLY DEFERRED);
CREATE TRIGGER reject_agent_commit AFTER UPDATE OF agent_id ON sessions BEGIN INSERT INTO rename_child VALUES (1); END;`); err != nil {
		t.Fatal(err)
	}
	if rec := call(box.server, "PATCH", path, `{"new_id":"renamed"}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("提交失败：%d %s", rec.Code, rec.Body.String())
	}
	assertUnchanged()
	if _, err := db.Exec(`DROP TRIGGER reject_agent_commit`); err != nil {
		t.Fatal(err)
	}
	if rec := call(box.server, "PATCH", path, `{"new_id":"renamed"}`); rec.Code != http.StatusOK {
		t.Fatalf("改名成功：%d %s", rec.Code, rec.Body.String())
	}
	agents, err := config.LoadAgents(box.server.paths)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := agents.Get(old.ID); found || agents.DefaultAgent != "renamed" {
		t.Fatalf("目录改名后引用未迁移：%+v", agents)
	}
	if renamed, found := agents.Get("renamed"); !found || renamed.SystemPrompt != old.SystemPrompt {
		t.Fatalf("改名丢失正文：%+v", renamed)
	}
	session, err := box.store.GetSession(box.sessionID)
	if err != nil || session == nil || session.AgentID != "renamed" {
		t.Fatalf("改名后会话引用未迁移：%v %+v", err, session)
	}
}

func TestBrokenAgentCatalogIsNeverOverwritten(t *testing.T) {
	box := newDummySandbox(t)
	file := box.server.paths.Config("agents.json")
	for _, raw := range []string{"", "null", `{"agents":[`, `{"agents":[{"id":"a","segments":["missing"]}]}`, `{"agents":[{"id":"a","abilities":{"unknown":{}}}]}`} {
		if err := os.WriteFile(file, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, req := range []struct{ method, path, body string }{
			{"GET", "/api/v1/agents", ""},
			{"POST", "/api/v1/agents", `{"name":"新助手"}`},
			{"PATCH", "/api/v1/agents/default", `{"name":"改名"}`},
			{"POST", "/api/v1/segments", `{"id":"new","text":"x"}`},
			{"POST", "/api/v1/segments/" + url.PathEscape("StateLang 语法") + "/copy", `{"id":"new"}`},
			{"POST", "/api/v1/sessions", `{"title":"新会话"}`},
		} {
			if rec := call(box.server, req.method, req.path, req.body); rec.Code != http.StatusInternalServerError {
				t.Fatalf("坏配置 %q：%s %s = %d %s", raw, req.method, req.path, rec.Code, rec.Body.String())
			}
		}
		got, err := os.ReadFile(file)
		if err != nil || string(got) != raw {
			t.Fatalf("坏配置被覆盖：%v %q", err, got)
		}
	}
}

func TestBrokenGlobalConfigIsNeverOverwritten(t *testing.T) {
	box := newDummySandbox(t)
	file := box.server.paths.Config("config.json")
	for _, raw := range []string{"", "null", `{"chat":`} {
		if err := os.WriteFile(file, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, req := range []struct{ path, body string }{
			{"/api/v1/config/chat", `{"compact_blocks":3}`},
			{"/api/v1/config/defaults", `{"model":"m"}`},
			{"/api/v1/config/model-rules", `{"model_define_rules":[]}`},
		} {
			if rec := call(box.server, "PUT", req.path, req.body); rec.Code != http.StatusInternalServerError {
				t.Fatalf("坏配置 %q：%s = %d %s", raw, req.path, rec.Code, rec.Body.String())
			}
		}
		got, err := os.ReadFile(file)
		if err != nil || string(got) != raw {
			t.Fatalf("坏配置被覆盖：%v %q", err, got)
		}
	}
}

func TestConcurrentAgentCatalogAndGlobalConfigWrites(t *testing.T) {
	box := newDummySandbox(t)
	type request struct {
		method, path, body string
		status             int
	}
	const count = 8
	requests := []request{
		{"PUT", "/api/v1/config/chat", `{"compact_blocks":9,"history_window":12}`, 200},
		{"PUT", "/api/v1/config/defaults", `{"provider":"chosen","model":"chosen-model"}`, 200},
		{"PUT", "/api/v1/config/model-rules", `{"model_define_rules":[{"id":"fixture","match_contains":"fixture","brand":"Fixture"}]}`, 200},
		{"GET", "/api/v1/models", "", 200},
		{"GET", "/api/v1/agents", "", 200},
	}
	for i := range count {
		requests = append(requests,
			request{"POST", "/api/v1/agents", fmt.Sprintf(`{"name":"助手-%d"}`, i), 201},
			request{"POST", "/api/v1/segments", fmt.Sprintf(`{"id":"片段-%d","text":"正文"}`, i), 201},
		)
	}
	start := make(chan struct{})
	responses := make([]*httptest.ResponseRecorder, len(requests))
	var wg sync.WaitGroup
	for i, req := range requests {
		wg.Go(func() {
			<-start
			responses[i] = call(box.server, req.method, req.path, req.body)
		})
	}
	close(start)
	wg.Wait()
	for i, rec := range responses {
		if rec.Code != requests[i].status {
			t.Fatalf("%s %s = %d %s", requests[i].method, requests[i].path, rec.Code, rec.Body.String())
		}
	}
	agents, err := config.LoadAgents(box.server.paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(agents.Agents) != count || len(agents.Segments) != count {
		t.Fatalf("并发保存丢数据：智能体 %d，片段 %d", len(agents.Agents), len(agents.Segments))
	}
	cfg, err := config.LoadConfig(box.server.paths)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Chat.CompactBlocks != 9 || cfg.Chat.HistoryWindow != 12 || cfg.Defaults.Provider != "chosen" || cfg.Defaults.Model != "chosen-model" || len(cfg.ModelDefineRules) != 1 || cfg.ModelDefineRules[0].ID != "fixture" {
		t.Fatalf("并发修改了不同配置分区却丢数据：%+v", cfg)
	}
}
