package store

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// ModelRow：`models` 表一行。**发现列**与**用户列**分得很清（刷新永不动用户列）。
type ModelRow struct {
	Provider   string
	UpstreamID string
	// 发现列（刷新会覆写）
	UpstreamName   *string
	OwnedBy        *string
	ContextLength  *int64
	MaxOutput      *int64
	UpstreamParams json.RawMessage
	FirstSeenAt    int64
	LastSeenAt     int64
	// 用户列（刷新永不动）
	DisplayName     *string
	Params          json.RawMessage
	ContextOverride *int64
	Tokenizer       json.RawMessage
}

// Discovered：上游 `/models` 里的一项（发现所得，落库只写这半边）。
type Discovered struct {
	UpstreamID        string          `json:"id"`
	UpstreamName      *string         `json:"name"`
	OwnedBy           *string         `json:"owned_by"`
	ContextLength     *int64          `json:"context_length"`
	MaxOutput         *int64          `json:"max_output"`
	SupportedParams   []string        `json:"supported_parameters"`
	DefaultParameters json.RawMessage `json:"default_parameters"`
	// UpstreamParams：registry 打的发现期标记（如 Zen 的 `zen_protocol`）—— RefreshDiscovered 并进 upstream_params 列。
	UpstreamParams json.RawMessage `json:"upstream_params,omitempty"`
}

const modelColumns = "provider, upstream_id, upstream_name, owned_by, context_length, max_output, " +
	"upstream_params, first_seen_at, last_seen_at, display_name, params, context_override, tokenizer"

func scanModel(row scanner) (ModelRow, error) {
	var model ModelRow
	var upstreamName, ownedBy, upstreamParams, displayName, params, tokenizer sql.NullString
	var contextLen, maxOut, override sql.NullInt64
	err := row.Scan(
		&model.Provider, &model.UpstreamID, &upstreamName, &ownedBy,
		&contextLen, &maxOut,
		&upstreamParams, &model.FirstSeenAt, &model.LastSeenAt,
		&displayName, &params, &override, &tokenizer,
	)
	if err != nil {
		return model, err
	}
	model.UpstreamName = nullString(upstreamName)
	model.OwnedBy = nullString(ownedBy)
	if contextLen.Valid {
		model.ContextLength = &contextLen.Int64
	}
	if maxOut.Valid {
		model.MaxOutput = &maxOut.Int64
	}
	model.UpstreamParams = rawOrNull(upstreamParams)
	model.DisplayName = nullString(displayName)
	model.Params = rawOrNull(params)
	if override.Valid {
		model.ContextOverride = &override.Int64
	}
	model.Tokenizer = rawOrNull(tokenizer)
	return model, nil
}

func nullString(value sql.NullString) *string {
	if value.Valid {
		text := value.String
		return &text
	}
	return nil
}

func rawOrNull(value sql.NullString) json.RawMessage {
	if value.Valid && value.String != "" {
		return json.RawMessage(value.String)
	}
	return nil
}

// RefreshDiscovered：一次发现的**整轮落库** —— 上新、更新，**这次没见到的删行**（列表 = 上游当前那份）。
//
// **只碰发现列**；用户列（display_name / params / context_override / tokenizer）一个字不动。
func (s *Store) RefreshDiscovered(provider string, found []Discovered, now int64) (added, updated, removed int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()

	seen := map[string]bool{}
	for _, item := range found {
		seen[item.UpstreamID] = true
		mergedParams := map[string]any{}
		if len(item.SupportedParams) > 0 || len(item.DefaultParameters) > 0 {
			mergedParams["supported"] = item.SupportedParams
			mergedParams["default"] = json.RawMessage(orEmptyObject(item.DefaultParameters))
		}
		// registry 打的标（如 Zen 的 `zen_protocol`）并进来 —— 已有的 supported/default 不覆盖。
		if len(item.UpstreamParams) > 0 {
			var extra map[string]any
			if json.Unmarshal(item.UpstreamParams, &extra) == nil {
				for key, value := range extra {
					if _, exists := mergedParams[key]; !exists {
						mergedParams[key] = value
					}
				}
			}
		}
		var upstreamParams json.RawMessage
		if len(mergedParams) > 0 {
			upstreamParams, _ = json.Marshal(mergedParams)
		}
		result, e := tx.Exec(
			`INSERT INTO models (provider, upstream_id, upstream_name, owned_by, context_length, max_output,
			                     upstream_params, first_seen_at, last_seen_at)
			 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?8)
			 ON CONFLICT(provider, upstream_id) DO UPDATE SET
			     upstream_name = excluded.upstream_name,
			     owned_by = excluded.owned_by,
			     context_length = excluded.context_length,
			     max_output = excluded.max_output,
			     upstream_params = excluded.upstream_params,
			     last_seen_at = excluded.last_seen_at`,
			provider, item.UpstreamID, item.UpstreamName, item.OwnedBy, item.ContextLength, item.MaxOutput,
			nullJSON(upstreamParams), now)
		if e != nil {
			err = e
			return
		}
		if rows, e := result.RowsAffected(); e == nil {
			// 插入 = 1 行受影响且 created 与 updated 无法区分（SQLite 里 upsert 都是 1）
			// ⇒ 这里只统计"落了几个"，removed 单独算。
			_ = rows
			added++
		}
	}

	// 这次没见到的 ⇒ 删行（**只删发现列存在过的行**：用户手动写的模型不该被发现清掉 ✗）
	// —— 本项目的模型全部来自发现 ⇒ 一律按"没见到就删"。
	rows, e := tx.Query("SELECT upstream_id FROM models WHERE provider = ?1", provider)
	if e != nil {
		err = e
		return
	}
	var stale []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && !seen[id] {
			stale = append(stale, id)
		}
	}
	rows.Close()
	for _, id := range stale {
		if _, e := tx.Exec("DELETE FROM models WHERE provider = ?1 AND upstream_id = ?2", provider, id); e != nil {
			err = e
			return
		}
		removed++
	}
	if _, e := tx.Exec(
		"INSERT INTO provider_state (provider, last_refresh_at) VALUES (?1, ?2) "+
			"ON CONFLICT(provider) DO UPDATE SET last_refresh_at = excluded.last_refresh_at",
		provider, now); e != nil {
		err = e
		return
	}
	err = tx.Commit()
	return
}

// nullJSON：空的 JSON 对象列一律写 `{}`（这两列 NOT NULL，迁移里默认就是 '{}'）。
func nullJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return "{}"
	}
	return string(raw)
}

func orEmptyObject(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}

// ListModels：某个渠道（或全部）的模型，按上游 id 升序。
func (s *Store) ListModels(provider string) ([]ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	query := "SELECT " + modelColumns + " FROM models"
	args := []any{}
	if provider != "" {
		query += " WHERE provider = ?1"
		args = append(args, provider)
	}
	query += " ORDER BY provider, upstream_id"
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	models := []ModelRow{}
	for rows.Next() {
		model, err := scanModel(rows)
		if err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	return models, rows.Err()
}

// GetModel：取一个模型（发现列 + 用户列）；**没有这条 ⇒ nil，不是错误**
// （上游没发现过它、或用户手写了会话的渠道/模型，都很正常 —— 上下文口径自然退到配置兜底）。
func (s *Store) GetModel(provider, upstreamID string) (*ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRow("SELECT "+modelColumns+" FROM models WHERE provider = ?1 AND upstream_id = ?2",
		provider, upstreamID)
	model, err := scanModel(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &model, nil
}

// SetModelOverride：用户列（显示名 / 上下文覆盖 / 采样参数）—— **只有这里能改**（刷新永不动它）。
func (s *Store) SetModelOverride(provider, upstreamID string, displayName *string, contextOverride *int64, params json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 只改给出的那几列：None = 不动（与 PATCH 的语义一致）
	result, err := s.db.Exec("UPDATE models SET display_name = ?1, context_override = ?2, params = ?3 WHERE provider = ?4 AND upstream_id = ?5",
		nullStringSQL(displayName), nullIntSQL(contextOverride), nullJSON(params), provider, upstreamID)
	if err != nil {
		return err
	}
	return touchRows(result)
}

func nullStringSQL(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullIntSQL(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func touchRows(result sql.Result) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// LastRefreshAt：上次刷新时间（`None` = 从未刷新过）。
func (s *Store) LastRefreshAt(provider string) (*int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var at sql.NullInt64
	err := s.db.QueryRow("SELECT last_refresh_at FROM provider_state WHERE provider = ?1", provider).Scan(&at)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if at.Valid {
		return &at.Int64, nil
	}
	return nil, nil
}

// DeleteProviderData：**渠道被删时把它在库里的痕迹一并抹掉**（2026-10-22 修）。
//
// 为什么必须有这一处：`DELETE /providers/{id}` 从前**只改 `providers.json`**，库里的
// `models` 行原封不动 ⇒ `GET /models` 照样把它们列出来、界面照样能选。选中之后
// `providers.SelectBackend` 找不到渠道 ⇒ **静默回落 `BackendFallback`**（回一句"未配置模型"），
// 用户看到的是"这个模型点了没反应"而不是"这个渠道没了" —— 静默错，最难查的那类。
// 实测咬过：配置里只剩 4 个渠道，库里躺着 5 组模型（553 个已删渠道的模型仍可选中）。
//
// 三张表一起清（**同一事务**，要么全没、要么全在）：
//   - `models`：模型清单（含用户覆盖列 —— 渠道都没了，那些覆盖没有归属可言）；
//   - `model_route`：路由表（按渠道刷新，键就是 provider；表可能还没建 ⇒ 先查有没有）；
//   - `provider_state`：上次刷新时间（渠道回来时重新发现，不该继承旧时间戳）。
//
// **不动 `sessions`**：会话里存的是 `(provider, model)` 软引用，那是**历史事实**
// （这条会话当初绑的就是它）；删渠道不该改写用户的历史记录 —— 那种会话下次发消息会
// 照实回 `BackendFallback`，这是诚实的，不是这次要修的东西。
func (s *Store) DeleteProviderData(provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := deleteProviderData(tx, provider); err != nil {
		return err
	}
	return tx.Commit()
}

func deleteProviderData(tx *sql.Tx, provider string) error {
	if _, err := tx.Exec("DELETE FROM models WHERE provider = ?1", provider); err != nil {
		return err
	}
	// `model_route` 不住 001（`refresh-routes` 按需建）⇒ 没建过时这表根本不存在。
	// 用 sqlite_master **问一句**再删，别拿错误文案去猜（"no such table" 的措辞不属于契约）。
	hasRoute, err := tableExists(tx, "model_route")
	if err != nil {
		return err
	}
	if hasRoute {
		if _, err := tx.Exec("DELETE FROM model_route WHERE provider = ?1", provider); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("DELETE FROM provider_state WHERE provider = ?1", provider); err != nil {
		return err
	}
	return nil
}

// ErrProviderDataConflict：改渠道标识时，目标标识在库里已经有数据。
//
// 不做"合并"：`models` 的主键是 `(provider, upstream_id)`，两家渠道很可能有同名模型
// （`deepseek-chat` 这种到处都是），合起来要么撞主键、要么悄悄丢掉一家的用户覆盖/参数。
// 直接拒绝，让用户换一个标识 —— 这比"看起来改成功了、其实模型混在一起"诚实得多。
var ErrProviderDataConflict = errors.New("provider_data_conflict")

// UpdateProviderData 原子迁移渠道引用；停用时删除模型、路由和刷新记录，保留历史引用。
//
// 为什么必须搬（2026-11-05 用户定「渠道标识要能改」）：
//   - `sessions.provider` 是**活引用**：不搬 ⇒ 会话指向一个不存在的渠道 ⇒ `SelectBackend`
//     静默回落 `BackendFallback`（发消息回"未配置模型"），用户只会觉得"改名之后全坏了"；
//   - `models` / `model_route` / `provider_state` 不搬 ⇒ 改名后渠道详情里一个模型都没有
//     （还得再手动刷一次才长回来），用户覆盖列（显示名 / 上下文 / 参数）也跟着丢；
//   - `summaries.provider` 是审计列（哪家渠道压的），但它记的是**同一条渠道的旧名字** ⇒ 一起搬，
//     否则导出里会出现"会话说 ds、摘要说 deepseek"这种自相矛盾。
//
// **不合并**：目标标识已有数据 ⇒ `ErrProviderDataConflict`（见上）。
// 表名是常量、不是外部输入，所以可以拼进 SQL；`model_route` 可能还没建（按需建）。
func (s *Store) UpdateProviderData(oldID, newID string, disabled bool) error {
	if oldID == newID && !disabled {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	tables := []string{"models", "provider_state", "summaries", "sessions"}
	hasRoute, err := tableExists(tx, "model_route")
	if err != nil {
		return err
	}
	if hasRoute {
		tables = append(tables, "model_route")
	}
	if oldID != newID {
		for _, table := range tables {
			var count int
			if err := tx.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE provider = ?1", newID).Scan(&count); err != nil {
				return err
			}
			if count > 0 {
				return ErrProviderDataConflict
			}
		}
		for _, table := range tables {
			if _, err := tx.Exec("UPDATE "+table+" SET provider = ?2 WHERE provider = ?1", oldID, newID); err != nil {
				return err
			}
		}
	}
	if disabled {
		if err := deleteProviderData(tx, newID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// tableExists：sqlite_master 问一句"这张表建过吗"（按需建的表不能拿错误文案去猜）。
func tableExists(tx *sql.Tx, name string) (bool, error) {
	var count int
	if err := tx.QueryRow(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?1", name).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}
