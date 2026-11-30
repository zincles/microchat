package store

import (
	"context"
	"database/sql"

	"microchat/internal/model"
)

func (s *Store) SaveGeneratedImage(ctx context.Context, image model.GeneratedImage, contentType string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO generated_images
		(id, provider, model, prompt, family, size, quality, aspect_ratio, resolution, created_at, duration_ms, content_type, data)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, image.ID, image.Provider, image.Model, image.Prompt,
		image.Family, image.Size, image.Quality, image.AspectRatio, image.Resolution,
		image.CreatedAt, image.DurationMS, contentType, data)
	return err
}

// ListGeneratedImages 只读取历史元数据。游标是上一页最后一张图片的 ID。
func (s *Store) ListGeneratedImages(ctx context.Context, before string, limit int) ([]model.GeneratedImage, error) {
	query := `SELECT id, provider, model, prompt, family, size, quality, aspect_ratio, resolution, created_at, duration_ms FROM generated_images`
	args := []any{limit}
	if before != "" {
		query += " WHERE id < ?"
		args = []any{before, limit}
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY id DESC LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var images []model.GeneratedImage
	for rows.Next() {
		var image model.GeneratedImage
		if err := rows.Scan(&image.ID, &image.Provider, &image.Model, &image.Prompt,
			&image.Family, &image.Size, &image.Quality, &image.AspectRatio, &image.Resolution,
			&image.CreatedAt, &image.DurationMS); err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, rows.Err()
}

func (s *Store) GeneratedImageFile(ctx context.Context, id string) (string, []byte, error) {
	var contentType string
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT content_type, data FROM generated_images WHERE id = ?", id).Scan(&contentType, &data)
	if err == sql.ErrNoRows {
		return "", nil, ErrNotFound
	}
	return contentType, data, err
}

func (s *Store) DeleteGeneratedImage(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.db.ExecContext(ctx, "DELETE FROM generated_images WHERE id = ?", id)
	if err != nil {
		return err
	}
	deleted, err := result.RowsAffected()
	if err == nil && deleted == 0 {
		return ErrNotFound
	}
	return err
}
