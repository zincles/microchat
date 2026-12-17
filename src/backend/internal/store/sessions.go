package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"microchat/internal/model"
)

// ErrNotFound：找不到（HTTP 层的 404）。
var ErrNotFound = errors.New("not_found")

// ErrSessionConflict 表示调用方指定的会话 UUID 已被使用。
var ErrSessionConflict = errors.New("session_conflict")

// InvalidError：请求不合规矩（HTTP 层的 400）。
type InvalidError string

func (e InvalidError) Error() string { return string(e) }

func nowMS() int64 { return time.Now().UnixMilli() }

// sessionColumns：会话自己的列（**没有 current_leaf**：线性会话不需要"停在哪儿"）。
const sessionColumns = "id, title, system_prompt, provider, model, agent_id, thinking_level, native_tools_disabled, request_overrides, created_at, updated_at, favorite"

// 一个最小的扫描接口：sql.Row 与 sql.Rows 都满足它。
type scanner interface{ Scan(dest ...any) error }

func scanSession(row scanner) (model.Session, error) {
	var session model.Session
	var disabledJSON, overridesJSON string
 err := row.Scan(
  &session.ID, &session.Title, &session.SystemPrompt,
  &session.Provider, &session.Model, &session.AgentID, &session.ThinkingLevel,
  &disabledJSON, &overridesJSON, &session.CreatedAt, &session.UpdatedAt, &session.Favorite,
 )
	if err != nil {
		return session, err
	}
	if disabledJSON == "" {
		session.NativeToolsDisabled = []string{}
	} else if err := json.Unmarshal([]byte(disabledJSON), &session.NativeToolsDisabled); err != nil {
		return session, err
	}
	if session.NativeToolsDisabled == nil {
		session.NativeToolsDisabled = []string{}
	}
	if overridesJSON != "" {
		_ = json.Unmarshal([]byte(overridesJSON), &session.RequestOverrides)
	}
	if session.RequestOverrides == nil {
		session.RequestOverrides = map[string]json.RawMessage{}
	}
	return session, nil
}

func (s *Store) GetSession(id string) (*model.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sessionFrom(s.db, id)
}

func sessionFrom(q rowQuerier, id string) (*model.Session, error) {
	row := q.QueryRow("SELECT "+sessionColumns+" FROM sessions WHERE id = ?1", id)
	session, err := scanSession(row)
	if err == sql.ErrNoRows {
		return nil, nil // 找不到不是错误（Rust 版回 None）
	}
	if err != nil {
		return nil, err
	}
	return &session, nil
}

// ListSessions：**全部会话**（收藏优先，其余按 updated_at 倒序，同刻按 id 倒序）。
//
// 2026-11-01：账号砍了 ⇒ 没有"这个人"了，归属过滤整个去掉（那个参数也一起删）。
func (s *Store) ListSessions() ([]model.Session, error) {
 s.mu.Lock()
 defer s.mu.Unlock()
 rows, err := s.db.Query("SELECT " + sessionColumns +
  " FROM sessions WHERE id NOT IN (SELECT session_id FROM claws) ORDER BY favorite DESC, updated_at DESC, id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []model.Session{}
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

// CreateSession 建一条没有历史的新会话，由服务端生成 UUID。
func (s *Store) CreateSession(provider, modelID, systemPrompt, title string) (model.Session, error) {
	return s.CreateSessionWithArchive(model.Session{
		Provider: provider, Model: modelID, SystemPrompt: systemPrompt, Title: title,
	}, nil, nil)
}

// CreateSessionWithGreeting 建会话，并在有开场白时把它保存为首条消息。
func (s *Store) CreateSessionWithGreeting(session model.Session, greeting string) (model.Session, error) {
	var messages []ImportMessage
	if greeting != "" {
		messages = []ImportMessage{{Content: greeting}}
	}
	return s.CreateSessionWithArchive(session, messages, nil)
}

// CreateSessionWithArchive 在同一事务写入会话、开场白或导入消息及摘要。
// 调用方可提供草稿 UUID，空 UUID 则由服务端生成。
func (s *Store) CreateSessionWithArchive(session model.Session, messages []ImportMessage, summaries []ImportSummary) (model.Session, error) {
	if session.ID == "" {
		id, err := newID()
		if err != nil {
			return model.Session{}, err
		}
		session.ID = id
	}
	ids, err := mintOrderedIDs(len(messages))
	if err != nil {
		return model.Session{}, err
	}
	if session.AgentID == "" {
		session.AgentID = model.DefaultAgentID()
	}
	if session.NativeToolsDisabled == nil {
		session.NativeToolsDisabled = []string{}
	}
	if session.RequestOverrides == nil {
		session.RequestOverrides = map[string]json.RawMessage{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return model.Session{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := nowMS()
	session.CreatedAt, session.UpdatedAt = now, now
	if err := insertSession(tx, session); err != nil {
		return model.Session{}, err
	}
	if err := insertImportedMessages(tx, session.ID, ids, messages, now); err != nil {
		return model.Session{}, err
	}
	if err := restoreSummaries(tx, session.ID, ids, summaries); err != nil {
		return model.Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.Session{}, err
	}
	return session, nil
}

func insertSession(tx *sql.Tx, session model.Session) error {
	overrides, err := json.Marshal(session.RequestOverrides)
	if err != nil {
		return err
	}
	result, err := tx.Exec(`INSERT INTO sessions (`+sessionColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		session.ID, session.Title, session.SystemPrompt, session.Provider, session.Model,
		session.AgentID, session.ThinkingLevel, mustJSON(session.NativeToolsDisabled), string(overrides),
		session.CreatedAt, session.UpdatedAt, session.Favorite)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrSessionConflict
	}
	return nil
}

// beginSessionWrite 在任何快照读取前拿 SQLite 写锁。零行更新不触发逐行触发器，
// 但会进入写事务，让其它连接（含直操进程）的写入与这次读改写串行。
// 调用方持有 s.mu，并负责提交或回滚返回的事务。
func (s *Store) beginSessionWrite() (*sql.Tx, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec("UPDATE sessions SET id = id WHERE 0"); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// SessionPatch 只携带请求中出现的设置。空值仍可清除原有覆盖。
type SessionPatch struct {
	Title, Provider, Model, AgentID, SystemPrompt *string
	ThinkingLevel                                *string
	NativeToolsDisabled                          *[]string
	RequestOverrides                             *map[string]json.RawMessage
	Favorite                                     *bool
}

// PatchSession 在同一写事务里读取最新设置、用目标模型校验思考档位和提交修改。
// normalizeThinking 只做校验及规范化，不能再次调用 Store。
func (s *Store) PatchSession(id string, patch SessionPatch, normalizeThinking func(modelID, level string) (string, error)) (model.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginSessionWrite()
	if err != nil {
		return model.Session{}, err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := sessionFrom(tx, id)
	if err != nil {
		return model.Session{}, err
	}
	if current == nil {
		return model.Session{}, ErrNotFound
	}
	if patch == (SessionPatch{}) {
		return *current, nil
	}
	if patch.ThinkingLevel != nil {
		modelID := current.Model
		if patch.Model != nil {
			modelID = *patch.Model
		}
		level, err := normalizeThinking(modelID, *patch.ThinkingLevel)
		if err != nil {
			return model.Session{}, err
		}
		patch.ThinkingLevel = &level
	}
	var disabled, overrides any
	if patch.NativeToolsDisabled != nil {
		disabled = mustJSON(*patch.NativeToolsDisabled)
	}
	if patch.RequestOverrides != nil {
		encoded, err := json.Marshal(*patch.RequestOverrides)
		if err != nil {
			return model.Session{}, err
		}
		overrides = string(encoded)
	}
	fields := []struct {
		column string
		set    bool
		value  any
	}{
		{"title", patch.Title != nil, patch.Title},
		{"provider", patch.Provider != nil, patch.Provider},
		{"model", patch.Model != nil, patch.Model},
		{"agent_id", patch.AgentID != nil, patch.AgentID},
		{"system_prompt", patch.SystemPrompt != nil, patch.SystemPrompt},
		{"thinking_level", patch.ThinkingLevel != nil, patch.ThinkingLevel},
		{"native_tools_disabled", disabled != nil, disabled},
		{"request_overrides", overrides != nil, overrides},
		{"favorite", patch.Favorite != nil, patch.Favorite},
	}
	columns := make([]string, 0, len(fields))
	args := make([]any, 0, len(fields)+1)
	for _, field := range fields {
		if field.set {
			columns = append(columns, field.column+" = ?")
			args = append(args, field.value)
		}
	}
	args = append(args, id)
	updated, err := scanSession(tx.QueryRow("UPDATE sessions SET "+strings.Join(columns, ", ")+
		" WHERE id = ? RETURNING "+sessionColumns, args...))
	if err != nil {
		return model.Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.Session{}, err
	}
	return updated, nil
}

// 下面几个 UPDATE 都**不碰 updated_at** —— 与 Rust 版的 SQL 逐字一致
// （所以改标题不会让会话跳到列表最上面）。
func (s *Store) UpdateTitle(id, title string) error {
	return s.execTouch("UPDATE sessions SET title = ?1 WHERE id = ?2", title, id)
}

// SetTitleIfEmpty：**只有当标题还空着**时才写（一次 UPDATE，条件在 SQL 里）。返回是否真写了。
//
// 为什么条件在 SQL 里、而不是"先读再写"：自动起名在后台发生，期间用户完全可能刚手动改过名 ——
// 先读后写会把人的选择覆盖掉（口径：**用户改过名 ⇒ 标题非空 ⇒ 永不再自动覆盖**）。
// 一次 UPDATE 也就**没有跨语句的竞争**可言。
func (s *Store) SetTitleIfEmpty(id, title string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.db.Exec(
		"UPDATE sessions SET title = ?1 WHERE id = ?2 AND TRIM(title) = ''", title, id)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

func (s *Store) SetSessionModel(id, provider, model string) error {
	return s.execTouch("UPDATE sessions SET provider = ?1, model = ?2 WHERE id = ?3", provider, model, id)
}

func (s *Store) SetSessionAgent(id, agentID string) error {
	return s.execTouch("UPDATE sessions SET agent_id = ?1 WHERE id = ?2", agentID, id)
}

// SetSessionThinking：写会话级思考档位（空串 = 清掉覆盖 ⇒ 跟随模型默认）。
func (s *Store) SetSessionThinking(id, level string) error {
	return s.execTouch("UPDATE sessions SET thinking_level = ?1 WHERE id = ?2", level, id)
}

// SetSessionNativeToolsDisabled：写本条会话手动关闭的 native tool id（JSON 数组）。
func (s *Store) SetSessionNativeToolsDisabled(id string, disabled []string) error {
	if disabled == nil {
		disabled = []string{}
	}
	return s.execTouch("UPDATE sessions SET native_tools_disabled = ?1 WHERE id = ?2", mustJSON(disabled), id)
}
// SetSessionFavorite：更新收藏状态，不改变会话的更新时间。
func (s *Store) SetSessionFavorite(id string, favorite bool) error {
 return s.execTouch("UPDATE sessions SET favorite = ?1 WHERE id = ?2", favorite, id)
}

func mustJSON(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

// RenameAgentReferences 迁移会话中的软引用。persist 在同一写事务内发布配置，
// 返回错误则回滚 SQLite；回调不可再次调用 Store。提交失败由调用方恢复文件。
func (s *Store) RenameAgentReferences(oldID, newID string, persist func() error) error {
	return s.rewriteAgentReferences(map[string]string{oldID: newID}, persist)
}

// MigrateBuiltinAgentReferences remaps legacy agent IDs in a single transaction.
func (s *Store) MigrateBuiltinAgentReferences(ids map[string]string) error {
	return s.rewriteAgentReferences(ids, nil)
}

func (s *Store) rewriteAgentReferences(ids map[string]string, persist func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for oldID, newID := range ids {
		if _, err := tx.Exec("UPDATE sessions SET agent_id = ?1 WHERE agent_id = ?2", newID, oldID); err != nil {
			return err
		}
	}
	if persist != nil {
		if err := persist(); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) execTouch(query string, args ...any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return execTouchLocked(s.db, query, args...)
}

// execTouchLocked：**调用方持锁**（也用于事务里的 `*sql.Tx`）。0 行受影响 ⇒ NotFound。
func execTouchLocked(db execer, query string, args ...any) error {
	result, err := db.Exec(query, args...)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// execer：`*sql.DB` 与 `*sql.Tx` 都满足（同一个函数能跑在事务里）。
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// DeleteSession：连消息一起没（外键 CASCADE）。
func (s *Store) DeleteSession(id string) error {
	return s.execTouch("DELETE FROM sessions WHERE id = ?1", id)
}

// CopySession：**Copy 一条会话** —— 线性会话里"分岔"就是它（不叫 fork）。
//
// 新 session（新 id；标题 / 渠道 / 模型 / agent / 提示词都带着）+ 消息与摘要一并复制。
// 摘要有三处必须重映射，否则复制出来的会话会指向**原**会话的 id：
//   - 摘要自己的新 id ⇒ 消息上的 `summary_id` 与摘要的 `parent_summary_id`；
//   - 两端区间 `begin_message_id` / `end_message_id`（它们指的是**消息** id）；
//   - `source_ids`（审计 + 整批重做）—— 按 `type` 指消息或摘要（DB 列名是历史：`source_kind`）。
//
// **世界状态不复制**：它本来就现演，底子与正文都复制了就等于复制了它。
func (s *Store) CopySession(sessionID string) (model.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.beginSessionWrite()
	if err != nil {
		return model.Session{}, err
	}
	defer func() { _ = tx.Rollback() }()
	source, err := sessionFrom(tx, sessionID)
	if err != nil {
		return model.Session{}, err
	}
	if source == nil {
		return model.Session{}, ErrNotFound
	}
	messages, err := s.allMessagesFrom(tx, sessionID)
	if err != nil {
		return model.Session{}, err
	}
	summaries, err := s.listSummariesFrom(tx, sessionID)
	if err != nil {
		return model.Session{}, err
	}
	newSessionID, err := newID()
	if err != nil {
		return model.Session{}, err
	}
	messageIDs, err := mintOrderedIDs(len(messages))
	if err != nil {
		return model.Session{}, err
	}
	summaryIDs, err := mintOrderedIDs(len(summaries))
	if err != nil {
		return model.Session{}, err
	}
	messageIDOf := make(map[string]string, len(messages))
	for index := range messages {
		messageIDOf[messages[index].ID] = messageIDs[index]
	}
	summaryIDOf := make(map[string]string, len(summaries))
	for index := range summaries {
		summaryIDOf[summaries[index].ID] = summaryIDs[index]
	}

	now := nowMS()
	copied := model.Session{
		ID: newSessionID, Title: source.Title, SystemPrompt: source.SystemPrompt,
		Provider: source.Provider, Model: source.Model, AgentID: source.AgentID,
		ThinkingLevel:       source.ThinkingLevel,
		NativeToolsDisabled: source.NativeToolsDisabled,
		RequestOverrides:    source.RequestOverrides,
		CreatedAt:           now, UpdatedAt: now,
	}
	if err := insertSession(tx, copied); err != nil {
		return model.Session{}, err
	}
	// 摘要先插（消息的 `summary_id` 外键指着它）；父指针由 `insertSummary` 先留 NULL、插完回填。
	for index := range summaries {
		summary := summaries[index]
		if err := insertSummary(tx, model.Summary{
			ID: summaryIDs[index], SessionID: copied.ID,
			Type:           summary.Type,
			BeginMessageID: optionalID(summary.BeginMessageID, messageIDOf),
			EndMessageID:   optionalID(summary.EndMessageID, messageIDOf),
			Text:           summary.Text,
			Blocks:         summary.Blocks,
			Tokens:         summary.Tokens,
			SourceIDs:      remapSourceIDs(summary, messageIDOf, summaryIDOf),
			Provider:       summary.Provider,
			Model:          summary.Model,
			PromptVersion:  summary.PromptVersion,
			Usage:          summary.Usage,
			Dirty:          summary.Dirty,
			CreatedAt:      summary.CreatedAt,
		}); err != nil {
			return model.Session{}, err
		}
	}
	for index := range summaries {
		parent := summaries[index].ParentSummaryID
		if parent == nil {
			continue
		}
		mapped, ok := summaryIDOf[*parent]
		if !ok {
			continue // 悬空父指针：复制出来当顶层（原样保留一个指不着东西的 id 没有意义）
		}
		if _, err := tx.Exec("UPDATE summaries SET parent_summary_id = ?1 WHERE id = ?2",
			mapped, summaryIDs[index]); err != nil {
			return model.Session{}, err
		}
	}
	for index := range messages {
		message := messages[index]
		message.ID = messageIDs[index]
		message.SessionID = copied.ID
		if message.SummaryID != nil {
			mapped, ok := summaryIDOf[*message.SummaryID]
			message.SummaryID = nil
			if ok {
				message.SummaryID = &mapped
			}
		}
		if mapped := messageIDOf[message.RunID]; mapped != "" {
			message.RunID = mapped
		}
		for j := range message.Tools {
			message.Tools[j].ID = ""
		}
		if err := insertArchivedMessage(tx, &message); err != nil {
			return model.Session{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return model.Session{}, err
	}
	return copied, nil
}

// newID：铸一个 UUIDv7（会话 / 消息 / 摘要都用它）。
func newID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// MintOrderedIDs：铸 n 个 id，**排序后按顺序发**。
//
// UUIDv7 只在**毫秒**上有序（同一毫秒里剩下那 74 位是随机的）⇒ 一口气连铸几十个会乱序；
// 而线性会话的顺序**就是** id 定的 ⇒ 乱序 = 静默错。铸完排一次序就稳（复制几十条，代价可忽略）。
//
// 生成那一轮也用它：受理时要一口气铸两个（用户消息 + 这条回复），**用户那句必须在前面**。
func MintOrderedIDs(count int) ([]string, error) { return mintOrderedIDs(count) }

func mintOrderedIDs(count int) ([]string, error) {
	ids := make([]string, count)
	for index := range ids {
		id, err := newID()
		if err != nil {
			return nil, err
		}
		ids[index] = id
	}
	sort.Strings(ids)
	return ids, nil
}

// optionalID：把可选 id 换成新 id；指不着东西的原样留着（改不改都一样指不着）。
func optionalID(id *string, table map[string]string) *string {
	if id == nil {
		return nil
	}
	mapped, ok := table[*id]
	if !ok {
		return id
	}
	return &mapped
}

// remapSourceIDs：`source_ids` 按 `type` 指向消息或摘要 ⇒ 一并换成新 id（DB 列名是历史：`source_kind`）。
//
// 不换也能跑，但复制出来的摘要会一直指着**原会话**的 id（"当时吃的是什么"要追得回来）。
func remapSourceIDs(summary model.Summary, messageIDOf, summaryIDOf map[string]string) []string {
	table := summaryIDOf
	if summary.Type == model.TypeMessages {
		table = messageIDOf
	}
	remapped := make([]string, 0, len(summary.SourceIDs))
	for _, id := range summary.SourceIDs {
		if mapped, ok := table[id]; ok {
			remapped = append(remapped, mapped)
			continue
		}
		remapped = append(remapped, id)
	}
	return remapped
}

// usageArg / dirtyArg：可选列进 SQL 的两种形状（空 JSON 要落 NULL，不是空串）。
func usageArg(usage json.RawMessage) any {
	if len(usage) == 0 {
		return nil
	}
	return string(usage)
}

func dirtyArg(dirty bool) int64 {
	if dirty {
		return 1
	}
	return 0
}

// ── SillyTavern JSONL 导入 ───────────────────────────────────────────────────
//
// 一行一条（第一行是 chat_metadata，没有 `mes` ⇒ 天然跳过）。映射只认四样，
// 其余全丢：`is_user` ⇒ role；`mes` ⇒ content；`extra.reasoning` ⇒ reasoning
// （assistant 才收）；`send_date`（RFC3339）⇒ created_at（毫秒；坏时间/没给 ⇒ 使用导入时间）。
// 顺序不靠时间：id 批铸排序 ⇒ 文件顺序 = 会话顺序。
// 跳过：空行不计数 / 解不出 JSON / 无 mes 或空白 / `is_system`（role 只有 user/assistant）。

// STMessage：一行 ST 消息的原文形状（只读这几格）。
type STMessage struct {
	IsUser   bool   `json:"is_user"`
	IsSystem bool   `json:"is_system"`
	SendDate string `json:"send_date"`
	Mes      string `json:"mes"`
	Extra    struct {
		Reasoning string `json:"reasoning"`
	} `json:"extra"`
}

// ImportMessage：一条要落的导入消息（**ST 导入与 JSON 导入共用**；id 在落库时批铸排序，这里不带）。
type ImportMessage struct {
	Exchanges []*model.Exchange
	IsUser    bool
	Content   string
	Reasoning string
	CreatedAt int64
	Kind      string
	Status    string
	RunID     string
	Tools     []model.MessageTool
}

// ParseSTLines：逐行解 ST，返回（要落的，跳过的行数）。
func ParseSTLines(raw []byte) ([]ImportMessage, int) {
	parsed := []ImportMessage{}
	skipped := 0
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var item STMessage
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			skipped++
			continue
		}
		if strings.TrimSpace(item.Mes) == "" {
			skipped++
			continue
		}
		if item.IsSystem {
			skipped++
			continue
		}
		reasoning := ""
		if !item.IsUser {
			reasoning = item.Extra.Reasoning
		}
		parsed = append(parsed, ImportMessage{
			IsUser: item.IsUser, Content: item.Mes,
			Reasoning: reasoning, CreatedAt: stMillis(item.SendDate),
		})
	}
	return parsed, skipped
}

// stMillis：ST 的 `send_date`（RFC3339）⇒ 毫秒；坏时间/没给 ⇒ 0。
func stMillis(sendDate string) int64 {
	if strings.TrimSpace(sendDate) == "" {
		return 0
	}
	if moment, err := time.Parse(time.RFC3339, sendDate); err == nil {
		return moment.UnixMilli()
	}
	return 0
}

// TitleFromImport 用第一条非空用户消息为导入的对话起标题。
func TitleFromImport(messages []ImportMessage, maxChars int) string {
	for _, message := range messages {
		if message.IsUser && strings.TrimSpace(message.Content) != "" {
			return model.TitleFrom(message.Content, maxChars)
		}
	}
	return ""
}

func insertImportedMessages(tx *sql.Tx, sessionID string, ids []string, parsed []ImportMessage, now int64) error {
	for index, item := range parsed {
		role := model.RoleAssistant
		if item.IsUser {
			role = model.RoleUser
		}
		createdAt := item.CreatedAt
		if createdAt == 0 {
			createdAt = now
		}
		message := model.Message{
			ID: ids[index], SessionID: sessionID, Role: role,
			Kind: model.MessageKind(item.Kind), Status: model.MessageStatus(item.Status),
			RunID: item.RunID, Content: item.Content, Reasoning: item.Reasoning,
			CreatedAt: createdAt, UpdatedAt: createdAt, Tools: slices.Clone(item.Tools), Exchanges: item.Exchanges,
		}
		if err := insertArchivedMessage(tx, &message); err != nil {
			return err
		}
	}
	return nil
}
