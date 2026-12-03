CREATE TABLE session_call_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    operation TEXT NOT NULL,
    provider TEXT NOT NULL,
    model TEXT NOT NULL,
    protocol TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('done', 'failed', 'canceled')),
    error_code TEXT NOT NULL,
    http_status INTEGER NOT NULL,
    last_event TEXT NOT NULL,
    response_id TEXT NOT NULL,
    finish_reason TEXT NOT NULL
);

CREATE INDEX session_call_logs_by_session ON session_call_logs(session_id, id DESC);
