package store

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/google/uuid"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const RootUserID = "root"

type AuthState struct {
	RootPasswordConfigured bool
	MultiUser              bool
}

func (s AuthState) RequiresLogin() bool {
	return s.RootPasswordConfigured || s.MultiUser
}

var (
	ErrInvalidUsername      = errors.New("用户名须为 1 至 64 个 ASCII 字母、数字、点、下划线或连字符")
	ErrUsernameTaken        = errors.New("用户名已存在（不区分大小写）")
	ErrRootPasswordRequired = errors.New("请先用 set-owner-password 设置 root 口令")
)

var validUsername = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

func (s *Store) ensureRootUser() error {
	var hasRoot bool
	if err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM auth_users WHERE id = ?)", RootUserID).Scan(&hasRoot); err != nil {
		return err
	}
	if hasRoot {
		return nil
	}
	result, err := s.db.Exec(`INSERT INTO auth_users (id, username, password_hash)
		SELECT ?1, ?1, '' WHERE NOT EXISTS (SELECT 1 FROM auth_users)`, RootUserID)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 0 {
		return errors.New("登录账号表中存在其他账号，但缺少 root")
	}
	return nil
}

// AuthAccess reads the instance mode and the optional session principal in one snapshot.
func (s *Store) AuthAccess(ctx context.Context, tokenHash []byte, now time.Time) (state AuthState, userID, username string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT root.password_hash <> '',
		EXISTS (SELECT 1 FROM auth_users WHERE id <> ?1),
		COALESCE(account.id, ''), COALESCE(account.username, '')
		FROM auth_users AS root
		LEFT JOIN auth_sessions AS session ON session.token_hash = ?2 AND session.expires_at_ns > ?3
		LEFT JOIN auth_users AS account ON account.id = session.user_id
		WHERE root.id = ?1`, RootUserID, tokenHash, now.UnixNano()).Scan(
		&state.RootPasswordConfigured, &state.MultiUser, &userID, &username)
	return state, userID, username, err
}

// LoginCredentials returns the root hash for an unknown username so callers can
// verify a password at the usual cost before rejecting the empty user ID.
func (s *Store) LoginCredentials(ctx context.Context, username string) (id, passwordHash string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(account.id, ''), COALESCE(account.password_hash, root.password_hash)
		FROM auth_users AS root LEFT JOIN auth_users AS account ON account.username = ?2
		WHERE root.id = ?1`, RootUserID, username).Scan(&id, &passwordHash)
	return id, passwordHash, err
}

// SetOwnerPassword replaces the root account's password and revokes its sessions atomically.
func (s *Store) SetOwnerPassword(ctx context.Context, hash string) error {
	if hash == "" {
		return errors.New("口令哈希不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "UPDATE auth_users SET password_hash = ? WHERE id = ?", hash, RootUserID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM auth_sessions WHERE user_id = ?", RootUserID); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateUser adds a password-protected account after root has a password.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash string) (string, error) {
	if !validUsername.MatchString(username) {
		return "", ErrInvalidUsername
	}
	if passwordHash == "" {
		return "", errors.New("口令哈希不能为空")
	}
	uid, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	id := uid.String()

	s.mu.Lock()
	defer s.mu.Unlock()
	// The root-password condition and unique username constraint are checked by the same write.
	result, err := s.db.ExecContext(ctx, `INSERT INTO auth_users (id, username, password_hash)
		SELECT ?, ?, ? FROM auth_users WHERE id = ? AND password_hash <> ''`, id, username, passwordHash, RootUserID)
	if err != nil {
		var dbErr *sqlite.Error
		if errors.As(err, &dbErr) && dbErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
			return "", ErrUsernameTaken
		}
		return "", err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if inserted == 0 {
		return "", ErrRootPasswordRequired
	}
	return id, nil
}

// CreateUserSession issues a session only while the verified password and mode still match.
func (s *Store) CreateUserSession(ctx context.Context, userID, passwordHash string, multiUser bool, tokenHash [32]byte, now, expires time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	// The first statement takes SQLite's write lock even across Store instances.
	if _, err := tx.ExecContext(ctx, "DELETE FROM auth_sessions WHERE expires_at_ns <= ?", now.UnixNano()); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO auth_sessions (token_hash, user_id, expires_at_ns)
		SELECT ?1, id, ?2 FROM auth_users WHERE id = ?3 AND password_hash = ?4 AND password_hash <> ''
		AND EXISTS (SELECT 1 FROM auth_users WHERE id <> ?5) = ?6`,
		tokenHash[:], expires.UnixNano(), userID, passwordHash, RootUserID, multiUser)
	if err != nil {
		return false, err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return inserted == 1, nil
}

// RevokeUserSession removes the session matching tokenHash, if present.
func (s *Store) RevokeUserSession(ctx context.Context, tokenHash [32]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, "DELETE FROM auth_sessions WHERE token_hash = ?", tokenHash[:])
	return err
}
