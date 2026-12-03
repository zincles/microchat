package store

import (
	"microchat/internal/logx"
	"microchat/internal/model"
)

// RecordCallLog 不影响调用结果。测试图的临时会话和已经删除的会话没有日志归属。
func (s *Store) RecordCallLog(entry model.CallLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO session_call_logs
		(session_id, operation, provider, model, protocol, started_at, duration_ms, status, error_code, http_status, last_event, response_id, finish_reason)
		SELECT id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM sessions WHERE id = ?`,
		entry.Operation, entry.Provider, entry.Model, entry.Protocol, entry.StartedAt, entry.DurationMS,
		entry.Status, entry.ErrorCode, entry.HTTPStatus, entry.LastEvent, entry.ResponseID, entry.FinishReason, entry.SessionID)
	if err != nil {
		logx.Warnf("保存会话调用日志失败：%v", err)
	}
}

func (s *Store) ListCallLogs(sessionID string, before int64, limit int) ([]model.CallLog, error) {
	query := `SELECT id, operation, provider, model, protocol, started_at, duration_ms, status,
		error_code, http_status, last_event, response_id, finish_reason FROM session_call_logs WHERE session_id = ?`
	args := []any{sessionID}
	if before > 0 {
		query += ` AND id < ?`
		args = append(args, before)
	}
	rows, err := s.db.Query(query+` ORDER BY id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]model.CallLog, 0, limit)
	for rows.Next() {
		var entry model.CallLog
		if err := rows.Scan(&entry.ID, &entry.Operation, &entry.Provider, &entry.Model, &entry.Protocol,
			&entry.StartedAt, &entry.DurationMS, &entry.Status, &entry.ErrorCode, &entry.HTTPStatus,
			&entry.LastEvent, &entry.ResponseID, &entry.FinishReason); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}
