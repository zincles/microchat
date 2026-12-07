package store

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"microchat/internal/model"
)

func TestSessionNativeToolsDisabledRoundTrip(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	session, err := st.CreateSession("xai", "grok-4.7", "", "t")
	if err != nil {
		t.Fatal(err)
	}
	if len(session.NativeToolsDisabled) != 0 {
		t.Fatalf("新会话默认应为空：%+v", session.NativeToolsDisabled)
	}
	if err := st.SetSessionNativeToolsDisabled(session.ID, []string{"x_search", "code_execution"}); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSession(session.ID)
	if err != nil || got == nil {
		t.Fatalf("GetSession: %v %+v", err, got)
	}
	if !reflect.DeepEqual(got.NativeToolsDisabled, []string{"x_search", "code_execution"}) {
		t.Fatalf("disabled = %+v", got.NativeToolsDisabled)
	}
	copied, err := st.CopySession(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(copied.NativeToolsDisabled, got.NativeToolsDisabled) {
		t.Fatalf("Copy 没带工具开关：%+v", copied.NativeToolsDisabled)
	}
}

func TestSessionFavoriteRoundTripAndOrdering(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first, err := st.CreateSession("p", "m", "", "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateSession("p", "m", "", "second")
	if err != nil {
		t.Fatal(err)
	}
	third, err := st.CreateSession("p", "m", "", "third")
	if err != nil {
		t.Fatal(err)
	}
	// 使普通会话时间较新，并让收藏会话时间较旧，验证收藏始终优先。
	if _, err := st.db.Exec("UPDATE sessions SET updated_at = CASE id WHEN ?1 THEN 1 WHEN ?2 THEN 3 WHEN ?3 THEN 2 END", first.ID, second.ID, third.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionFavorite(first.ID, true); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSession(first.ID)
	if err != nil || got == nil || !got.Favorite || got.UpdatedAt != 1 {
		t.Fatalf("收藏状态/更新时间 = %+v, %v", got, err)
	}
	list, err := st.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != first.ID || list[1].ID != second.ID || list[2].ID != third.ID {
		t.Fatalf("排序 = %+v", list)
	}
	if err := st.SetSessionFavorite(first.ID, false); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetSession(first.ID)
	if err != nil || got == nil || got.Favorite || got.UpdatedAt != 1 {
		t.Fatalf("取消收藏状态/更新时间 = %+v, %v", got, err)
	}
}

func TestRenameAgentReferencesRollsBackOnConfigWriteFailure(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first, err := st.CreateSession("p", "m", "", "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateSession("p", "m", "", "second")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionAgent(first.ID, "old"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionAgent(second.ID, "new"); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("配置写入失败")
	if err := st.RenameAgentReferences("old", "new", func() error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("应报告原始写入失败：%v", err)
	}
	for _, want := range []struct{ id, agent string }{{first.ID, "old"}, {second.ID, "new"}} {
		got, err := st.GetSession(want.id)
		if err != nil || got == nil || got.AgentID != want.agent {
			t.Fatalf("回滚不得改写原有引用：%v %+v", err, got)
		}
	}
	if err := st.RenameAgentReferences("old", "new", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSession(first.ID)
	if err != nil || got == nil || got.AgentID != "new" {
		t.Fatalf("成功写入后应迁移引用：%v %+v", err, got)
	}
}

func TestNewAndCopiedSessionsAreNotFavorite(t *testing.T) {
	st := openTemp(t)
	session, err := st.CreateSession("p", "m", "", "")
	if err != nil || session.Favorite {
		t.Fatalf("新会话默认未收藏：%+v, %v", session, err)
	}
	if err := st.SetSessionFavorite(session.ID, true); err != nil {
		t.Fatal(err)
	}
	copied, err := st.CopySession(session.ID)
	if err != nil || copied.Favorite {
		t.Fatalf("复制会话默认未收藏：%+v, %v", copied, err)
	}
}

func TestPatchSessionUsesCommittedModelAcrossConnections(t *testing.T) {
	st, other := openSessionStores(t)
	session, err := st.CreateSession("initial", "initial", "", "")
	if err != nil {
		t.Fatal(err)
	}
	ready, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	modelID, level := "next model", "high"
	go func() {
		_, err := st.PatchSession(session.ID, SessionPatch{Model: &modelID, ThinkingLevel: &level}, func(_, level string) (string, error) {
			close(ready)
			<-release
			return level, nil
		})
		first <- err
	}()
	select {
	case <-ready:
	case err := <-first:
		t.Fatalf("第一次 PATCH 未到达档位校验：%v", err)
	}
	provider, nextLevel := "next provider", "low"
	second := make(chan error, 1)
	go func() {
		_, err := other.PatchSession(session.ID, SessionPatch{Provider: &provider, ThinkingLevel: &nextLevel}, func(currentModel, level string) (string, error) {
			if currentModel != modelID {
				return "", errors.New("第二次 PATCH 看到了旧模型")
			}
			return level, nil
		})
		second <- err
	}()
	select {
	case err := <-second:
		close(release)
		<-first
		t.Fatalf("第一次 PATCH 提交前第二次就已返回：%v", err)
	case <-time.After(30 * time.Millisecond):
		close(release)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSession(session.ID)
	if err != nil || got == nil || got.Provider != provider || got.Model != modelID || got.ThinkingLevel != nextLevel {
		t.Fatalf("并发 PATCH 结果：%+v，%v", got, err)
	}
}

func TestCopySessionUsesCommittedArchiveAcrossConnections(t *testing.T) {
	st, other := openSessionStores(t)
	source, err := st.CreateSession("p", "m", "", "旧标题")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := other.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec("UPDATE sessions SET title = ? WHERE id = ?", "新标题", source.ID); err != nil {
		t.Fatal(err)
	}
	messageID, summaryID := "original-message", "original-summary"
	if err := insertSummary(tx, model.Summary{
		ID: summaryID, SessionID: source.ID, Type: model.TypeMessages, Text: "新摘要",
		BeginMessageID: &messageID, EndMessageID: &messageID, SourceIDs: []string{messageID},
	}); err != nil {
		t.Fatal(err)
	}
	if err := insertArchivedMessage(tx, &model.Message{
		ID: messageID, SessionID: source.ID, Role: model.RoleAssistant, Content: "新消息",
		SummaryID: &summaryID, Tools: []model.MessageTool{{ToolName: "工具记录"}},
	}); err != nil {
		t.Fatal(err)
	}
	type copyResult struct {
		session model.Session
		err     error
	}
	result := make(chan copyResult, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		session, err := st.CopySession(source.ID)
		result <- copyResult{session, err}
	}()
	<-started
	select {
	case copied := <-result:
		t.Fatalf("原会话写事务提交前 Copy 就已返回：%+v", copied)
	case <-time.After(30 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	copied := <-result
	if copied.err != nil || copied.session.Title != "新标题" {
		t.Fatalf("Copy 未读取最新提交的会话：%+v", copied)
	}
	messages, err := st.ListMessages(copied.session.ID)
	if err != nil || len(messages) != 1 || messages[0].ID == messageID || messages[0].Content != "新消息" ||
		len(messages[0].Tools) != 1 || messages[0].Tools[0].ToolName != "工具记录" {
		t.Fatalf("Copy 消息及工具：%+v，%v", messages, err)
	}
	summaries, err := st.ListSummaries(copied.session.ID)
	if err != nil || len(summaries) != 1 || summaries[0].ID == summaryID || summaries[0].Text != "新摘要" ||
		!reflect.DeepEqual(summaries[0].SourceIDs, []string{messages[0].ID}) ||
		messages[0].SummaryID == nil || *messages[0].SummaryID != summaries[0].ID {
		t.Fatalf("Copy 摘要与消息指针：%+v，%v", summaries, err)
	}
}

func openSessionStores(t *testing.T) (*Store, *Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "microchat.db")
	open := func() *Store {
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	return open(), open()
}
