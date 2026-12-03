package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

const imageFileMigrationVersion = 4

// 同一后缀标记待提交的写入或删除。重启时由 SQLite 中的索引决定文件归属。
const imagePendingSuffix = ".pending"

func (s *Store) ensureImageDirectory() error {
	if err := os.Mkdir(s.imageDir, 0700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		return nil
	}
	return syncImageDirectory(filepath.Dir(s.imageDir))
}

func syncImageDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func writeImageFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err = errors.Join(err, closeErr); err != nil {
		_ = os.Remove(path)
	}
	return err
}

// 先持久化文件再让迁移删掉 BLOB。若迁移中断，旧库仍可原样重放。
func (s *Store) exportGeneratedImages(tx *sql.Tx) error {
	if _, err := tx.Exec("UPDATE generated_images SET id = id WHERE 0"); err != nil {
		return err
	}
	var after string
	for {
		var id, contentType string
		var data []byte
		err := tx.QueryRow(`SELECT id, content_type, data FROM generated_images WHERE id > ? ORDER BY id LIMIT 1`, after).
			Scan(&id, &contentType, &data)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return err
		}
		if after == "" {
			if err := s.ensureImageDirectory(); err != nil {
				return err
			}
		}
		path, err := s.imagePath(id, contentType)
		if err != nil {
			return err
		}
		pending := path + imagePendingSuffix
		if err := os.Remove(pending); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := writeImageFile(pending, data); err != nil {
			return err
		}
		if err := os.Rename(pending, path); err != nil {
			return err
		}
		after = id
	}
	if after != "" {
		return syncImageDirectory(s.imageDir)
	}
	return nil
}

func (s *Store) recoverImageFiles() error {
	entries, err := os.ReadDir(s.imageDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var tx *sql.Tx
	for _, entry := range entries {
		name, pending := strings.CutSuffix(entry.Name(), imagePendingSuffix)
		if !pending || !entry.Type().IsRegular() {
			continue
		}
		ext := filepath.Ext(name)
		if ext != ".png" && ext != ".jpeg" && ext != ".webp" {
			continue
		}
		id := strings.TrimSuffix(name, ext)
		if parsed, err := uuid.Parse(id); err != nil || parsed.Version() != 7 || parsed.String() != id {
			continue
		}
		if tx == nil {
			tx, err = s.db.Begin()
			if err != nil {
				return err
			}
			defer tx.Rollback()
			// 同时打开库的直操进程须等生成或删除提交后再判断。
			if _, err := tx.Exec("UPDATE generated_images SET id = id WHERE 0"); err != nil {
				return err
			}
		}
		file := filepath.Join(s.imageDir, entry.Name())
		var contentType string
		err := tx.QueryRow("SELECT content_type FROM generated_images WHERE id = ?", id).Scan(&contentType)
		if errors.Is(err, sql.ErrNoRows) {
			err = os.Remove(file)
		} else if err == nil {
			path, pathErr := s.imagePath(id, contentType)
			if pathErr != nil {
				return pathErr
			}
			if path == filepath.Join(s.imageDir, name) {
				err = os.Rename(file, path)
			}
		} else {
			return err
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if tx != nil {
		return tx.Commit()
	}
	return nil
}
