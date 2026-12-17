package store

import (
	"database/sql"
	"time"

	"microchat/internal/model"
)

const clawColumns = "id, name, description, session_id, provider, model, schedule_enabled, schedule_minutes, wake_prompt, prompt_template, next_wake_at, last_wake_at, webhook_token, created_at, updated_at"

func scanClaw(row scanner) (model.Claw, error) {
	var claw model.Claw
	var enabled int
	err := row.Scan(&claw.ID, &claw.Name, &claw.Description, &claw.SessionID, &claw.Provider, &claw.Model,
		&enabled, &claw.ScheduleMinutes, &claw.WakePrompt, &claw.PromptTemplate, &claw.NextWakeAt, &claw.LastWakeAt,
		&claw.WebhookToken, &claw.CreatedAt, &claw.UpdatedAt)
	claw.ScheduleEnabled = enabled != 0
	return claw, err
}

// ListClaws 按创建顺序列出全部 Claw。
func (s *Store) ListClaws() ([]model.Claw, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query("SELECT " + clawColumns + " FROM claws ORDER BY created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	claws := []model.Claw{}
	for rows.Next() {
		claw, err := scanClaw(rows)
		if err != nil {
			return nil, err
		}
		claws = append(claws, claw)
	}
	return claws, rows.Err()
}

// GetClaw 按 id 取 Claw；不存在返回 nil, nil。
func (s *Store) GetClaw(id string) (*model.Claw, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRow("SELECT "+clawColumns+" FROM claws WHERE id = ?1", id)
	claw, err := scanClaw(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &claw, nil
}

// CreateClaw 写入一条 Claw；调用方负责先创建它会话。
func (s *Store) CreateClaw(claw model.Claw) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	enabled := 0
	if claw.ScheduleEnabled {
		enabled = 1
	}
	_, err := s.db.Exec(`INSERT INTO claws (id, name, description, session_id, provider, model, agent_id,
		schedule_enabled, schedule_minutes, wake_prompt, prompt_template, next_wake_at, last_wake_at, webhook_token, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		claw.ID, claw.Name, claw.Description, claw.SessionID, claw.Provider, claw.Model,
		enabled, claw.ScheduleMinutes, claw.WakePrompt, claw.PromptTemplate, claw.NextWakeAt, claw.LastWakeAt,
		claw.WebhookToken, claw.CreatedAt, claw.UpdatedAt)
	return err
}

// TouchClawLastWake 只更新最近一次唤醒时间，避免与设置保存互相覆盖调度字段。
func (s *Store) TouchClawLastWake(id string, at int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec("UPDATE claws SET last_wake_at = ?, updated_at = ? WHERE id = ?", at, at, id)
	return err
}

// UpdateClawSettings 只更新配置；nextWakeAt 为 nil 时保留调度器当前的下次唤醒时间。
// 最近唤醒时间由 TouchClawLastWake / AdvanceClawWake 单独维护。
func (s *Store) UpdateClawSettings(id, name, description, provider, model string, enabled bool, minutes int, wakePrompt, promptTemplate string, nextWakeAt *int64, updatedAt int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	enabledValue := 0
	if enabled {
		enabledValue = 1
	}
	var next any
	if nextWakeAt != nil {
		next = *nextWakeAt
	}
	result, err := s.db.Exec(`UPDATE claws SET name = ?, description = ?, provider = ?, model = ?, schedule_enabled = ?, schedule_minutes = ?,
		wake_prompt = ?, prompt_template = ?, next_wake_at = COALESCE(?, next_wake_at), updated_at = ? WHERE id = ?`,
		name, description, provider, model, enabledValue, minutes, wakePrompt, promptTemplate, next, updatedAt, id)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return ErrNotFound
	}
	return nil
}

// AdvanceClawWake 仅在配置仍和调度器读到的一致时推进下次唤醒时间；返回 false 表示期间配置已被修改或已推进。
func (s *Store) AdvanceClawWake(id string, expectedNext, next, now int64, minutes int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.db.Exec(`UPDATE claws SET next_wake_at = ?, last_wake_at = ?, updated_at = ?
		WHERE id = ? AND schedule_enabled = 1 AND schedule_minutes = ? AND next_wake_at = ?`,
		next, now, now, id, minutes, expectedNext)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// DeleteClaw 在一个事务里删 Claw、它的运行记录和背后的隐藏会话；返回被删的会话 id。
func (s *Store) DeleteClaw(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	var sessionID string
	if err := tx.QueryRow("SELECT session_id FROM claws WHERE id = ?1", id).Scan(&sessionID); err != nil {
		if err == sql.ErrNoRows {
			return "", ErrNotFound
		}
		return "", err
	}
	if _, err := tx.Exec("DELETE FROM claw_runs WHERE claw_id = ?1", id); err != nil {
		return "", err
	}
	if _, err := tx.Exec("DELETE FROM claws WHERE id = ?1", id); err != nil {
		return "", err
	}
	if _, err := tx.Exec("DELETE FROM sessions WHERE id = ?1", sessionID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return sessionID, nil
}

// AddClawRun 记一条外部入口/定时派发记录。
func (s *Store) AddClawRun(run model.ClawRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if run.CreatedAt == 0 {
		run.CreatedAt = time.Now().UnixMilli()
	}
	_, err := s.db.Exec(`INSERT INTO claw_runs (id, claw_id, source, prompt, status, error, message_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.ClawID, run.Source, run.Prompt, run.Status, run.Error, run.MessageID, run.CreatedAt)
	return err
}

// ListClawRuns 返回某个 Claw 最近的派发记录（新的在前）。
func (s *Store) ListClawRuns(clawID string, limit int) ([]model.ClawRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, claw_id, source, prompt, status, error, message_id, created_at
		FROM claw_runs WHERE claw_id = ?1 ORDER BY created_at DESC, id DESC LIMIT ?2`, clawID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []model.ClawRun{}
	for rows.Next() {
		var run model.ClawRun
		if err := rows.Scan(&run.ID, &run.ClawID, &run.Source, &run.Prompt, &run.Status, &run.Error,
			&run.MessageID, &run.CreatedAt); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}
