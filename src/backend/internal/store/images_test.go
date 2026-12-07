package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"microchat/internal/model"
)

func TestGeneratedImageFileMigration(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "microchat.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range all[:3] {
		if _, err := db.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("PRAGMA user_version = 3"); err != nil {
		t.Fatal(err)
	}
	// 旧版本库已含会话，但尚无后补的收藏列。
	if _, err := db.Exec(`ALTER TABLE sessions DROP COLUMN favorite;
		INSERT INTO sessions (id, title, provider, model, created_at, updated_at)
		VALUES ('old-session', '旧会话', 'channel', 'gpt-image', 123, 456);`); err != nil {
		t.Fatal(err)
	}
	id := uuid.Must(uuid.NewV7()).String()
	original := []byte("原始图片字节")
	if _, err := db.Exec(`INSERT INTO generated_images VALUES (?, 'channel', 'gpt-image-2.6-flare', '灯塔',
		'gpt-image', '1024x1024', 'low', '', '', 123, 456, 'image/png', ?)`, id, original); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// 模拟旧库迁移写文件失败，BLOB 必须仍可重试。
	imageDir := filepath.Join(dir, "images")
	if err := os.WriteFile(imageDir, []byte("占位文件"), 0600); err != nil {
		t.Fatal(err)
	}
	if st, err := Open(dbPath); err == nil {
		st.Close()
		t.Fatal("图库路径无法写入时迁移应失败")
	}
	check, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var stillStored []byte
	err = check.QueryRow("SELECT data FROM generated_images WHERE id = ?", id).Scan(&stillStored)
	check.Close()
	if err != nil || !bytes.Equal(stillStored, original) {
		t.Fatalf("迁移失败后原图丢失：%q, %v", stillStored, err)
	}
	if err := os.Remove(imageDir); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(imageDir, 0700); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(imageDir, uuid.Must(uuid.NewV7()).String()+".png"+imagePendingSuffix)
	if err := os.WriteFile(orphan, original, 0600); err != nil {
		t.Fatal(err)
	}

	// 两个 Store 同时打开旧库，重复读版本、补列或恢复文件都不能互相冲撞。
	type openResult struct {
		store *Store
		err   error
	}
	start := make(chan struct{})
	opened := make(chan openResult, 2)
	for range 2 {
		go func() {
			<-start
			st, err := Open(dbPath)
			opened <- openResult{store: st, err: err}
		}()
	}
	close(start)
	var stores []*Store
	for range 2 {
		result := <-opened
		if result.err != nil {
			t.Errorf("并发打开旧库失败：%v", result.err)
			continue
		}
		t.Cleanup(func() { _ = result.store.Close() })
		stores = append(stores, result.store)
	}
	for _, st := range stores {
		version, err := st.UserVersion()
		if err != nil || version != len(all) {
			t.Fatalf("迁移后版本 = %d，预期 %d：%v", version, len(all), err)
		}
		session, err := st.GetSession("old-session")
		if err != nil || session == nil || session.Title != "旧会话" || session.Favorite {
			t.Fatalf("旧会话数据变化：%+v，%v", session, err)
		}
		var blobColumns int
		if err := st.db.QueryRow("SELECT count(*) FROM pragma_table_info('generated_images') WHERE name = 'data'").Scan(&blobColumns); err != nil || blobColumns != 0 {
			t.Fatalf("迁移后仍存在旧 BLOB 列：%d, %v", blobColumns, err)
		}
		items, err := st.ListGeneratedImages(t.Context(), "", id, 1)
		if err != nil || len(items) != 1 || items[0].ID != id || items[0].GroupID != id || items[0].Prompt != "灯塔" || items[0].DurationMS != 456 {
			t.Fatalf("图库元数据变化：%+v, %v", items, err)
		}
	}
	path := filepath.Join(imageDir, id+".png")
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, original) {
		t.Fatalf("磁盘原图变化：%q, %v", data, err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("无索引的图库暂存文件未清除：%v", err)
	}
}

func TestGeneratedImageFileRecoveryAndDelete(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "microchat.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	id := uuid.Must(uuid.NewV7()).String()
	image := model.GeneratedImage{ID: id, ImageOptions: model.ImageOptions{Family: model.ImageFamilyGrok}}
	original := []byte("保留图片字节")
	if err := st.SaveGeneratedImage(ctx, image, "image/webp", original); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(st.imageDir, id+".webp")
	pending := path + imagePendingSuffix
	if err := os.Rename(path, pending); err != nil {
		t.Fatal(err)
	}
	// 一张仍在数据库里的图要恢复。另一张没有索引的暂存文件应清除。
	orphan := filepath.Join(st.imageDir, uuid.Must(uuid.NewV7()).String()+".png"+imagePendingSuffix)
	if err := os.WriteFile(orphan, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	mime, file, err := reopened.GeneratedImageFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil || mime != "image/webp" || !bytes.Equal(data, original) || file.Name() != path {
		t.Fatalf("归档图未恢复：%s %q %v", mime, data, err)
	}
	if err := reopened.DeleteGeneratedImage(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, pending, orphan} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("清理后仍存在：%s %v", name, err)
		}
	}
	if _, _, err := reopened.GeneratedImageFile(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后仍可下载：%v", err)
	}
}
