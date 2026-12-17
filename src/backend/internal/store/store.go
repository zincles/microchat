// Package store：SQLite 的打开、迁移与读写。
//
// 与 Rust 版同一条纪律：**写入由一把锁串行化**（`mu`），而且**不许跨网络调用持锁** ——
// 取料在锁里、调上游在锁外、落库再进锁。
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	_ "modernc.org/sqlite" // 纯 Go 的 SQLite 驱动（不碰 cgo）
)

type Store struct {
	db       *sql.DB
	mu       sync.Mutex
	imageDir string
}

// Open 打开（必要时创建）数据库并跑完迁移。
//
// 三条连接级 pragma **挂在 DSN 上**（`_pragma=` 每建一条连接就应用一次）：
// 用 `db.Exec("PRAGMA …")` 只对**当时那一条连接**生效 —— 池子后来新开的连接就漏了
// （`foreign_keys` 漏掉 = 级联静默失效，最难查的那类）。
//
//   - `foreign_keys(1)`：messages 的两条级联全靠它（CASCADE / SET NULL）；
//   - `busy_timeout(5000)`：多进程同库写入时先等一会儿再报错；先设置它，
//     因为切换 `journal_mode` 也可能撞上正在写入的连接；
//   - `journal_mode(WAL)`：与 Rust 版一致（读写不互相挡）。
func Open(path string) (*Store, error) {
	// 迁移锁只覆盖打开阶段，让不同进程从同一份最终版本开始，
	// 包括没有版本号的兼容补齐以及图库恢复。正常读写仍由 SQLite 协调。
	lockPath := path + ".migrate.lock"
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开数据库迁移锁 %s: %w", lockPath, err)
	}
	defer lock.Close() // 保留锁文件，等待者持有的描述符继续指向同一个文件。
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EINTR) {
			return nil, fmt.Errorf("取得数据库迁移锁 %s: %w", lockPath, err)
		}
	}

	// `file:` 是 URI 形状 ⇒ 路径里的 `?` `#` 得先转义（正常路径没有，但别留个坑）
	escaped := strings.NewReplacer("?", "%3f", "#", "%23").Replace(path)
	dsn := "file:" + escaped +
		"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	st := &Store{db: db, imageDir: filepath.Join(filepath.Dir(path), "images")}
	if err := st.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := st.ensureRootUser(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("初始化登录账号: %w", err)
	}
	if err := st.recoverImageFiles(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("恢复图库文件: %w", err)
	}
	return st, nil
}

func (s *Store) Close() error { return s.db.Close() }

// migrate：照 `PRAGMA user_version` 逐条补，跑一条 +1（与 Rust 版同一个机制）。
func (s *Store) migrate() error {
	all, err := migrations()
	if err != nil {
		return err
	}
	version, err := s.UserVersion()
	if err != nil {
		return err
	}
	for i := version; i < len(all); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if i+1 == imageFileMigrationVersion {
			if err := s.exportGeneratedImages(tx); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("迁移图库文件: %w", err)
			}
		}
		if _, err := tx.Exec(all[i]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("迁移 [%d] 失败: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if err := s.dropRetired(); err != nil {
		return err
	}
	if err := s.ensureSessionThinking(); err != nil {
		return err
	}
	if err := s.ensureSessionNativeTools(); err != nil {
		return err
	}
	if err := s.ensureSessionRequestOverrides(); err != nil {
		return err
	}
	if err := s.ensureHistoryRevision(); err != nil {
		return err
	}
	if err := s.ensureMessageMetadata(); err != nil {
		return err
	}
	if err := s.ensureMessageTools(); err != nil {
		return err
	}
	if err := s.ensureMessageToolTextOffset(); err != nil {
		return err
	}
	if err := s.ensureSessionFavorite(); err != nil {
		return err
	}
	if err := s.ensureClaws(); err != nil {
		return err
	}
	return s.ensureTavernPresets()
}

// ensureClaws：老库补 Claw 表与运行记录（幂等）。
func (s *Store) ensureClaws() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS claws (
		id               TEXT PRIMARY KEY,
		name             TEXT NOT NULL,
		description      TEXT NOT NULL DEFAULT '',
		session_id       TEXT NOT NULL UNIQUE REFERENCES sessions(id) ON DELETE CASCADE,
		provider         TEXT NOT NULL,
		model            TEXT NOT NULL,
		agent_id         TEXT NOT NULL DEFAULT '',
		schedule_enabled INTEGER NOT NULL DEFAULT 0,
		schedule_minutes INTEGER NOT NULL DEFAULT 60,
		wake_prompt      TEXT NOT NULL DEFAULT '',
		prompt_template  TEXT NOT NULL DEFAULT '',
		next_wake_at     INTEGER NOT NULL DEFAULT 0,
		last_wake_at     INTEGER NOT NULL DEFAULT 0,
		webhook_token    TEXT NOT NULL UNIQUE,
		created_at       INTEGER NOT NULL,
		updated_at       INTEGER NOT NULL
	)`); err != nil {
		return err
	}
	var hasPromptTemplate int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info('claws') WHERE name = 'prompt_template'").Scan(&hasPromptTemplate); err != nil {
		return err
	}
	if hasPromptTemplate == 0 {
		if _, err := s.db.Exec("ALTER TABLE claws ADD COLUMN prompt_template TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS claw_runs (
		id         TEXT PRIMARY KEY,
		claw_id    TEXT NOT NULL REFERENCES claws(id) ON DELETE CASCADE,
		source     TEXT NOT NULL,
		prompt     TEXT NOT NULL DEFAULT '',
		status     TEXT NOT NULL,
		error      TEXT NOT NULL DEFAULT '',
		message_id TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	)`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE sessions SET agent_id = ''
		WHERE id IN (SELECT session_id FROM claws) AND agent_id <> ''`); err != nil {
		return err
	}
	_, err := s.db.Exec("CREATE INDEX IF NOT EXISTS claw_runs_by_claw ON claw_runs(claw_id, created_at)")
	return err
}

// ensureSessionNativeTools：老库补 `native_tools_disabled` 列（幂等；默认 []）。
func (s *Store) ensureSessionNativeTools() error {
	var hasColumn int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name = 'native_tools_disabled'").Scan(&hasColumn); err != nil {
		return err
	}
	if hasColumn > 0 {
		return nil
	}
	_, err := s.db.Exec("ALTER TABLE sessions ADD COLUMN native_tools_disabled TEXT NOT NULL DEFAULT '[]'")
	return err
}

// ensureTavernPresets：老库（user_version 已经是 1）不会重跑 001.sql ⇒ 补这张表。
// 幂等；只建表，不碰任何已有数据。新库 001 里也有同一张表。
func (s *Store) ensureTavernPresets() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS tavern_presets (
  id         TEXT PRIMARY KEY,
  filename   TEXT NOT NULL,
  size       INTEGER NOT NULL,
  data       BLOB NOT NULL,
  created_at INTEGER NOT NULL
)`)
	return err
}

// ensureSessionThinking：老库（user_version 已经是 1）不会重跑 001.sql ⇒ 补这一列。
// 幂等：先查 pragma_table_info；新库本来就有。只加列，不碰任何数据。
func (s *Store) ensureSessionThinking() error {
	var hasColumn int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name = 'thinking_level'").Scan(&hasColumn); err != nil {
		return err
	}
	if hasColumn > 0 {
		return nil
	}
	_, err := s.db.Exec("ALTER TABLE sessions ADD COLUMN thinking_level TEXT NOT NULL DEFAULT ''")
	return err
}

// ensureSessionFavorite：老库（user_version 已经是 1）不会重跑 001.sql ⇒ 补这一列。
// 幂等：只在缺列时添加，默认未收藏，不改变迁移版本策略。
func (s *Store) ensureSessionFavorite() error {
	var hasColumn int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name = 'favorite'").Scan(&hasColumn); err != nil {
		return err
	}
	if hasColumn > 0 {
		return nil
	}
	_, err := s.db.Exec("ALTER TABLE sessions ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0")
	return err
}

// ensureHistoryRevision installs transactional invalidation for archived history.
func (s *Store) ensureHistoryRevision() error {
	var hasColumn int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name = 'history_revision'").Scan(&hasColumn); err != nil {
		return err
	}
	if hasColumn == 0 {
		if _, err := s.db.Exec("ALTER TABLE sessions ADD COLUMN history_revision TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE sessions SET history_revision = lower(hex(randomblob(16))) WHERE history_revision = ''"); err != nil {
		return err
	}
	for _, stmt := range []string{
		`CREATE TRIGGER IF NOT EXISTS sessions_revision_insert AFTER INSERT ON sessions WHEN NEW.history_revision = '' BEGIN UPDATE sessions SET history_revision = lower(hex(randomblob(16))) WHERE id = NEW.id; END`,
		`CREATE TRIGGER IF NOT EXISTS messages_revision_insert AFTER INSERT ON messages BEGIN UPDATE sessions SET history_revision = lower(hex(randomblob(16))) WHERE id = NEW.session_id; END`,
		`CREATE TRIGGER IF NOT EXISTS messages_revision_update AFTER UPDATE ON messages BEGIN UPDATE sessions SET history_revision = lower(hex(randomblob(16))) WHERE id = NEW.session_id; END`,
		`CREATE TRIGGER IF NOT EXISTS messages_revision_delete AFTER DELETE ON messages BEGIN UPDATE sessions SET history_revision = lower(hex(randomblob(16))) WHERE id = OLD.session_id; END`,
		`CREATE TRIGGER IF NOT EXISTS summaries_revision_insert AFTER INSERT ON summaries BEGIN UPDATE sessions SET history_revision = lower(hex(randomblob(16))) WHERE id = NEW.session_id; END`,
		`CREATE TRIGGER IF NOT EXISTS summaries_revision_update AFTER UPDATE ON summaries BEGIN UPDATE sessions SET history_revision = lower(hex(randomblob(16))) WHERE id = NEW.session_id; END`,
		`CREATE TRIGGER IF NOT EXISTS summaries_revision_delete AFTER DELETE ON summaries BEGIN UPDATE sessions SET history_revision = lower(hex(randomblob(16))) WHERE id = OLD.session_id; END`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HistoryRevision returns the persisted archive token, excluding process-local status ticks.
func (s *Store) HistoryRevision(sessionID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return readHistoryRevision(s.db, sessionID)
}

func readHistoryRevision(q rowQuerier, sessionID string) (string, error) {
	var revision string
	err := q.QueryRow("SELECT history_revision FROM sessions WHERE id = ?1", sessionID).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return revision, err
}

// dropRetired：把**已经不用的老结构**顺手清掉（幂等，每次打开都跑一遍）。
//
// 2026-11-01 砍掉账号功能：`users` 表与 `sessions.owner_id` 不再有任何读写。
// ⚠ 新库本来就没有它们（`001.sql` 已经删了那一段），老库则**还留着** —— 而迁移靠
// `PRAGMA user_version` 拦着，改 `001.sql` 对老库**不生效**（它不会被重跑）。
// 所以这里补一把：只删"那一列/那张表在不在都行"的东西，**绝不碰会话、消息、摘要的数据**。
//
// ⚠ 两步都要判存在：`DROP COLUMN` 在 SQLite 3.35+ 才有，`DROP TABLE IF EXISTS` 则一直都有；
//
//	万一某天它已经在别处删过了，这里再跑一次也不能报错（每次打开都跑）。
func (s *Store) dropRetired() error {
	if _, err := s.db.Exec("DROP TABLE IF EXISTS users"); err != nil {
		return err
	}
	var hasColumn int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name = 'owner_id'").Scan(&hasColumn); err != nil {
		return err
	}
	if hasColumn == 0 {
		return nil // 新库：本来就没有
	}
	_, err := s.db.Exec("ALTER TABLE sessions DROP COLUMN owner_id")
	return err
}

// UserVersion：库当前的迁移版本。
func (s *Store) UserVersion() (int, error) {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

// ensureMessageTools：老库补 message_tools 表（幂等；新库 001 里也有）。
func (s *Store) ensureMessageTools() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS message_tools (
  id         TEXT PRIMARY KEY,
  message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  seq        INTEGER NOT NULL,
  source     TEXT NOT NULL DEFAULT 'server',
  tool_name  TEXT NOT NULL,
  item_id    TEXT,
  queries    TEXT NOT NULL DEFAULT '[]',
  sources    TEXT NOT NULL DEFAULT '[]',
  arguments  TEXT NOT NULL DEFAULT '',
  result     TEXT NOT NULL DEFAULT '',
  status     TEXT NOT NULL DEFAULT 'done',
  text_offset INTEGER,
  created_at INTEGER NOT NULL
)`)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("CREATE INDEX IF NOT EXISTS message_tools_by_message ON message_tools(message_id, seq)")
	return err
}

// ensureMessageToolTextOffset：老库补 message_tools.text_offset（幂等）。
// NULL = 旧记录（前端退回工具卡在正文上方）；0 是合法的“工具发生在正文开头”。
func (s *Store) ensureMessageToolTextOffset() error {
	var hasColumn int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info('message_tools') WHERE name = 'text_offset'").Scan(&hasColumn); err != nil {
		return err
	}
	if hasColumn > 0 {
		return nil
	}
	_, err := s.db.Exec("ALTER TABLE message_tools ADD COLUMN text_offset INTEGER")
	return err
}

func (s *Store) ensureSessionRequestOverrides() error {
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name = 'request_overrides'").Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		_, err := s.db.Exec("ALTER TABLE sessions ADD COLUMN request_overrides TEXT NOT NULL DEFAULT '{}'")
		return err
	}
	return nil
}
