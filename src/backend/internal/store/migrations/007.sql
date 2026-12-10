CREATE TABLE auth_users (
  id            TEXT NOT NULL PRIMARY KEY,
  username      TEXT NOT NULL COLLATE NOCASE UNIQUE,
  password_hash TEXT NOT NULL,
  CHECK (id <> 'root' OR username COLLATE BINARY = 'root'),
  CHECK (id = 'root' OR password_hash <> '')
) WITHOUT ROWID;

INSERT INTO auth_users (id, username, password_hash)
VALUES ('root', 'root', COALESCE((SELECT password_hash FROM owner_credentials WHERE id = 1), ''));

CREATE TABLE auth_sessions (
  token_hash    BLOB NOT NULL PRIMARY KEY CHECK (length(token_hash) = 32),
  user_id       TEXT NOT NULL REFERENCES auth_users(id) ON DELETE CASCADE,
  expires_at_ns INTEGER NOT NULL
) WITHOUT ROWID;

INSERT INTO auth_sessions (token_hash, user_id, expires_at_ns)
SELECT token_hash, 'root', expires_at_ns FROM owner_sessions;

CREATE INDEX auth_sessions_by_expiry ON auth_sessions(expires_at_ns);
CREATE INDEX auth_sessions_by_user ON auth_sessions(user_id);

DROP TABLE owner_sessions;
DROP TABLE owner_credentials;
