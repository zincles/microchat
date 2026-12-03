package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"microchat/internal/logx"
	"microchat/internal/model"
)

func (s *Store) SaveGeneratedImage(ctx context.Context, image model.GeneratedImage, contentType string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path, err := s.imagePath(image.ID, contentType)
	if err != nil {
		return err
	}
	if image.GroupID == "" {
		image.GroupID = image.ID
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO generated_images
		(id, group_id, provider, model, prompt, family, size, quality, aspect_ratio, resolution, created_at, duration_ms, content_type)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, image.ID, image.GroupID, image.Provider, image.Model, image.Prompt,
		image.Family, image.Size, image.Quality, image.AspectRatio, image.Resolution,
		image.CreatedAt, image.DurationMS, contentType)
	if err != nil {
		return err
	}
	if err := s.ensureImageDirectory(); err != nil {
		return err
	}
	pending := path + imagePendingSuffix
	if err := writeImageFile(pending, data); err != nil {
		return err
	}
	if err := syncImageDirectory(s.imageDir); err != nil {
		_ = os.Remove(pending)
		return err
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(pending)
		return err
	}
	if err := os.Rename(pending, path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logx.Warnf("发布图库文件 %s：%v", image.ID, err)
	}
	return nil
}

// ListGeneratedImages 只读取历史元数据。游标是上一页最后一张图片的 ID。
func (s *Store) ListGeneratedImages(ctx context.Context, before, groupID string, limit int) ([]model.GeneratedImage, error) {
	query := `SELECT id, group_id, provider, model, prompt, family, size, quality, aspect_ratio, resolution, created_at, duration_ms FROM generated_images WHERE 1=1`
	var args []any
	if groupID != "" {
		query += " AND group_id = ?"
		args = append(args, groupID)
	}
	if before != "" {
		query += " AND id < ?"
		args = append(args, before)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var images []model.GeneratedImage
	for rows.Next() {
		var image model.GeneratedImage
		if err := rows.Scan(&image.ID, &image.GroupID, &image.Provider, &image.Model, &image.Prompt,
			&image.Family, &image.Size, &image.Quality, &image.AspectRatio, &image.Resolution,
			&image.CreatedAt, &image.DurationMS); err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, rows.Err()
}

func (s *Store) GeneratedImageGroup(ctx context.Context, id string) (string, error) {
	var groupID string
	err := s.db.QueryRowContext(ctx, "SELECT group_id FROM generated_images WHERE id = ?", id).Scan(&groupID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return groupID, err
}

func (s *Store) GeneratedImageFile(ctx context.Context, id string) (string, *os.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var contentType string
	if err := s.db.QueryRowContext(ctx, "SELECT content_type FROM generated_images WHERE id = ?", id).Scan(&contentType); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		return "", nil, err
	}
	path, err := s.imagePath(id, contentType)
	if err != nil {
		return "", nil, err
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		file, err = os.Open(path + imagePendingSuffix)
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, ErrNotFound
		}
	}
	return contentType, file, err
}

func (s *Store) DeleteGeneratedImage(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var contentType string
	if err := tx.QueryRowContext(ctx, "DELETE FROM generated_images WHERE id = ? RETURNING content_type", id).Scan(&contentType); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	path, err := s.imagePath(id, contentType)
	if err != nil {
		return err
	}
	pending := path + imagePendingSuffix
	if err := os.Rename(path, pending); err == nil {
		if err := syncImageDirectory(s.imageDir); err != nil {
			_ = os.Rename(pending, path)
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := tx.Commit(); err != nil {
		_ = os.Rename(pending, path)
		return err
	}
	if err := os.Remove(pending); err != nil && !errors.Is(err, os.ErrNotExist) {
		logx.Warnf("清理已删除的图库文件 %s：%v", id, err)
	}
	return nil
}

func (s *Store) imagePath(id, contentType string) (string, error) {
	if parsed, err := uuid.Parse(id); err != nil || parsed.Version() != 7 || parsed.String() != id {
		return "", fmt.Errorf("图片 ID 无效：%q", id)
	}
	var ext string
	switch contentType {
	case "image/png":
		ext = ".png"
	case "image/jpeg":
		ext = ".jpeg"
	case "image/webp":
		ext = ".webp"
	default:
		return "", fmt.Errorf("图片格式无效：%q", contentType)
	}
	return filepath.Join(s.imageDir, id+ext), nil
}
