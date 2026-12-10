CREATE TABLE owner_credentials (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  password_hash TEXT NOT NULL CHECK (length(password_hash) > 0)
);

CREATE TABLE owner_sessions (
  token_hash    BLOB NOT NULL PRIMARY KEY CHECK (length(token_hash) = 32),
  expires_at_ns INTEGER NOT NULL
) WITHOUT ROWID;

CREATE INDEX owner_sessions_by_expiry ON owner_sessions(expires_at_ns);
