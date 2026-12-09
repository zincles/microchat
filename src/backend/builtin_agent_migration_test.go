package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"microchat/internal/abilities"
	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/store"
)

func TestBuiltinAgentMigrationResumesAfterSQLiteFailureAndCommit(t *testing.T) {
	paths := config.Paths{DataDir: t.TempDir(), ConfigDir: t.TempDir()}
	dbPath := filepath.Join(paths.DataDir, "microchat.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	legacy := config.AgentsConfig{
		Segments: []config.Segment{{ID: "自定义段", Text: "原样保存"}},
		Agents: []config.Agent{
			{ID: "default", Name: "老默认", Description: "旧描述", FirstMessage: "旧开场白", SystemPrompt: "旧版默认提示词", Segments: []string{"自定义段"}},
			{ID: "roleplayer", Name: "老跑团", SystemPrompt: "旧 RP 提示词", PrependState: new(true),
				Abilities: map[string]config.AbilityToggle{"compact": {Enabled: new(false), Segments: []string{config.CompactRPTemplateSegmentID}}}},
			{ID: "default", Name: "同 ID 的另一个助手", SystemPrompt: "此定义也要保留"},
			{ID: "custom", Name: "其他助手"},
		},
	}
	file := paths.Config("agents.json")
	if err := config.SaveJSON(file, legacy); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.Defaults.Agent = "roleplayer"
	if err := config.SaveJSON(paths.Config("config.json"), cfg); err != nil {
		t.Fatal(err)
	}

	var sessions []model.Session
	for _, id := range []string{"default", "roleplayer", "custom"} {
		session, err := st.CreateSessionWithGreeting(model.Session{Provider: "dummy", Model: "dummy", AgentID: id, Title: id}, "聊天原文")
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, session)
	}
	assertSessions := func(ids ...string) {
		t.Helper()
		for i, id := range ids {
			expected := sessions[i]
			expected.AgentID = id
			got, err := st.GetSession(expected.ID)
			if err != nil || got == nil || !reflect.DeepEqual(*got, expected) {
				t.Fatalf("会话只应更新智能体引用：得到 %+v, %v，预期 %+v", got, err, expected)
			}
			messages, err := st.ListMessages(expected.ID)
			if err != nil || len(messages) != 1 || messages[0].Content != "聊天原文" {
				t.Fatalf("会话正文发生变化：%+v, %v", messages, err)
			}
		}
	}
	readStage := func() (config.AgentsConfig, map[string]string) {
		t.Helper()
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var stage struct {
			config.AgentsConfig
			Migration map[string]string `json:"builtin_agent_migration"`
		}
		if err := json.Unmarshal(raw, &stage); err != nil {
			t.Fatal(err)
		}
		return stage.AgentsConfig, stage.Migration
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER fail_builtin_migration BEFORE UPDATE OF agent_id ON sessions
		WHEN OLD.agent_id = 'roleplayer' BEGIN SELECT RAISE(ABORT, 'migration write failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := prepareAgentCatalog(paths, st); err == nil || !strings.Contains(err.Error(), "migration write failed") {
		t.Fatalf("应保留数据库失败：%v", err)
	}
	assertSessions("default", "roleplayer", "custom")
	staged, ids := readStage()
	if len(ids) != 2 || staged.DefaultAgent != ids["roleplayer"] || len(staged.Agents) != len(legacy.Agents) {
		t.Fatalf("迁移计划未完整持久化：%+v %+v", staged, ids)
	}
	if _, err := config.LoadAgents(paths); err == nil {
		t.Fatal("运行时不应读取待迁移完成的目录")
	}
	for i := range 3 {
		id, err := uuid.Parse(staged.Agents[i].ID)
		if err != nil || id.Version() != 7 {
			t.Fatalf("旧定义没有分配自定义 UUIDv7：%+v", staged.Agents[i])
		}
		legacy.Agents[i].ID = id.String()
	}
	if staged.Agents[0].ID != ids["default"] || staged.Agents[1].ID != ids["roleplayer"] || staged.Agents[2].ID == ids["default"] ||
		!reflect.DeepEqual(staged.Agents, legacy.Agents) || !reflect.DeepEqual(staged.Segments, legacy.Segments) {
		t.Fatal("旧定义内容或顺序改变，或旧引用未指向原先命中的第一条")
	}

	if _, err := db.Exec("DROP TRIGGER fail_builtin_migration"); err != nil {
		t.Fatal(err)
	}
	interrupted := errors.New("模拟提交 SQLite 后进程退出")
	err = config.MigrateBuiltinAgents(paths, abilities.Validate, func(retryIDs map[string]string) error {
		if !reflect.DeepEqual(retryIDs, ids) {
			t.Fatalf("重试重新生成了 ID：%v → %v", ids, retryIDs)
		}
		if err := st.MigrateBuiltinAgentReferences(retryIDs); err != nil {
			return err
		}
		return interrupted
	})
	if !errors.Is(err, interrupted) {
		t.Fatalf("未模拟提交窗口：%v", err)
	}
	assertSessions(ids["default"], ids["roleplayer"], "custom")
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareAgentCatalog(paths, st); err != nil {
		t.Fatal(err)
	}
	if err := config.MigrateDefaultAgent(paths); err != nil {
		t.Fatal(err)
	}
	final, pending := readStage()
	if len(pending) != 0 || !reflect.DeepEqual(final, staged) {
		t.Fatal("恢复迁移应只移除迁移记录")
	}
	assertSessions(ids["default"], ids["roleplayer"], "custom")
	current, err := config.LoadConfig(paths)
	if err != nil || current.Defaults.Agent != "" || config.EffectiveDefaultAgent(final, current) != ids["roleplayer"] {
		t.Fatalf("旧默认引用丢失：%+v, %v", current.Defaults, err)
	}
}

func TestBuiltinAgentMigrationRemapsImplicitDefault(t *testing.T) {
	paths := config.Paths{DataDir: t.TempDir(), ConfigDir: t.TempDir()}
	st, err := store.Open(filepath.Join(paths.DataDir, "microchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := config.SaveJSON(paths.Config("agents.json"), config.AgentsConfig{
		Agents: []config.Agent{{ID: "default", Name: "旧默认"}},
	}); err != nil {
		t.Fatal(err)
	}
	if code := runDebug(paths, config.DefaultConfig(), []string{"new"}); code != 0 {
		t.Fatalf("直操建会话未完成迁移：%d", code)
	}
	catalog, err := config.LoadAgents(paths)
	if err != nil || len(catalog.Agents) != 1 || catalog.DefaultAgent != catalog.Agents[0].ID || catalog.DefaultAgent == "default" {
		t.Fatalf("隐式默认应继续使用迁移后的定义：%+v, %v", catalog, err)
	}
	sessions, err := st.ListSessions()
	if err != nil || len(sessions) != 1 || sessions[0].AgentID != catalog.DefaultAgent {
		t.Fatalf("直操建会话应使用迁移后的隐式默认：%+v, %v", sessions, err)
	}
	fresh, err := st.CreateSession("dummy", "dummy", "", "升级后使用内置")
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareAgentCatalog(paths, st); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSession(fresh.ID)
	if err != nil || got == nil || got.AgentID != "default" {
		t.Fatalf("再次启动重绑了升级后创建的会话：%+v, %v", got, err)
	}
}
