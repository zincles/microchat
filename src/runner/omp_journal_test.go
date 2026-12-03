package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOMPJournalPaging(t *testing.T) {
	ctx := t.Context()
	cwd := t.TempDir()
	path := filepath.Join(t.TempDir(), "conversation.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	write := func(v any) {
		t.Helper()
		if err := json.NewEncoder(f).Encode(v); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(kind, id string, parent any, data map[string]any) {
		data["type"], data["id"], data["parentId"] = kind, id, parent
		write(data)
	}
	msg := func(id string, parent any, role string, content any) {
		entry("message", id, parent, map[string]any{"message": map[string]any{"role": role, "content": content}})
	}
	write(map[string]any{"type": "title", "title": "存档标题"})
	write(map[string]any{"type": "session", "id": "session", "cwd": cwd, "version": 3})
	var want strings.Builder
	var parent any
	for i := range remotePageMessages + 2 {
		id := fmt.Sprintf("msg-%d", i)
		value := fmt.Sprintf("旧消息 %d\n", i)
		msg(id, parent, "user", value)
		want.WriteString(value)
		parent = id
	}
	msg("read", parent, "toolResult", "秘密工具返回")
	entry("compaction", "compact", "read", map[string]any{"firstKeptEntryId": "read", "summary": "秘密压缩摘要"})
	msg("abandoned", "compact", "user", "已弃用分支")
	huge := strings.Repeat("a界🙂", remotePageBytes/3+7)
	msg("huge", "compact", "user", huge)
	want.WriteString(huge)
	msg("answer", "huge", "assistant", []map[string]any{
		{"type": "text", "text": "答"},
		{"type": "thinking", "thinking": "秘密推理"},
		{"type": "image", "data": "秘密附件"},
		{"type": "toolCall", "arguments": "秘密参数"},
		{"type": "text", "text": "案"},
	})
	want.WriteString("答案")
	entry("model_usage", "late", "abandoned", map[string]any{"activeLeafId": "answer", "completion": "秘密延迟分支"})

	j, err := openOMPJournal(path, cwd, "session")
	if err != nil {
		t.Fatal(err)
	}
	defer j.file.Close()
	if j.title != "存档标题" {
		t.Fatalf("title = %q", j.title)
	}
	latest, cursor, err := j.page(ctx, "")
	if err != nil || cursor == "" || len(latest) != 1 || latest[0].Text != "答案" {
		t.Fatalf("latest = %v, cursor = %q, err = %v", latest, cursor, err)
	}
	if same, before, err := j.page(ctx, ""); err != nil || before != cursor || !slices.Equal(latest, same) {
		t.Fatalf("unstable latest page: before = %q, err = %v", before, err)
	}
	firstCursor := cursor
	all := latest
	for cursor != "" {
		other, err := openOMPJournal(path, cwd, "session")
		if err != nil {
			t.Fatal(err)
		}
		page, next, err := other.page(ctx, cursor)
		other.file.Close()
		if err != nil || next == cursor || len(page) == 0 || len(page) > remotePageMessages {
			t.Fatalf("invalid page: %d messages, err = %v", len(page), err)
		}
		bytes := 0
		for _, m := range page {
			bytes += len(m.Text)
		}
		if bytes > remotePageBytes {
			t.Fatalf("oversize page: %d", bytes)
		}
		all, cursor = slices.Insert(all, 0, page...), next
	}
	var got strings.Builder
	seen := map[string]bool{}
	for _, m := range all {
		if !utf8.ValidString(m.Text) || m.ID == "" || seen[m.ID] {
			t.Fatalf("invalid or repeated segment %q", m.ID)
		}
		seen[m.ID] = true
		got.WriteString(m.Text)
	}
	if got.String() != want.String() {
		t.Fatalf("history mismatch: %d bytes, want %d", got.Len(), want.Len())
	}
	changed := "A"
	if firstCursor[0] == 'A' {
		changed = "B"
	}
	if _, _, err := j.page(ctx, changed+firstCursor[1:]); err == nil {
		t.Fatal("forged cursor accepted")
	}
	if _, err := openOMPJournal(path, t.TempDir(), "session"); err == nil {
		t.Fatal("file opened for another workspace")
	}
	if _, err := openOMPJournal(path, cwd, "other"); err == nil {
		t.Fatal("file opened for another session")
	}
	msg("new", "answer", "user", "新一轮")
	after, err := openOMPJournal(path, cwd, "session")
	if err != nil {
		t.Fatal(err)
	}
	defer after.file.Close()
	if page, _, err := after.page(ctx, firstCursor); err != nil || len(page) != 1 || !strings.HasSuffix(huge, page[0].Text) || page[0].Text == "新一轮" {
		t.Fatalf("追加后的历史无法从原位置续读：%d 条，%v", len(page), err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(data, []byte(`"id":"huge"`), []byte(`"id":"edit"`), 1), 0600); err != nil {
		t.Fatal(err)
	}
	rewritten, err := openOMPJournal(path, cwd, "session")
	if err != nil {
		t.Fatal(err)
	}
	defer rewritten.file.Close()
	if _, _, err := rewritten.page(ctx, firstCursor); err == nil {
		t.Fatal("游标不应指向已被替换的历史记录")
	}
}

func TestOMPJournalLeafCompatibility(t *testing.T) {
	cwd := t.TempDir()
	for _, tc := range []struct {
		name, version, records, want string
	}{
		{"legacy-linear", ``, `{"type":"message","message":{"role":"user","content":"one"}}` + "\n" + `{"type":"message","message":{"role":"assistant","content":"two"}}`, "onetwo"},
		{"fallback", `,"version":3`, `{"type":"message","id":"one","parentId":null,"message":{"role":"user","content":"one"}}` + "\n" + `{"type":"model_usage","id":"tail","parentId":"one","activeLeafId":"missing"}`, "one"},
		{"null", `,"version":3`, `{"type":"message","id":"one","parentId":null,"message":{"role":"user","content":"one"}}` + "\n" + `{"type":"model_usage","id":"tail","parentId":"one","activeLeafId":null}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := filepath.Join(t.TempDir(), "session.jsonl")
			content := fmt.Sprintf("{\"type\":\"session\",\"id\":\"session\",\"cwd\":%q%s}\n", cwd, tc.version) + tc.records
			if err := os.WriteFile(f, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			j, err := openOMPJournal(f, cwd, "session")
			if err != nil {
				t.Fatal(err)
			}
			defer j.file.Close()
			page, next, err := j.page(t.Context(), "")
			var got strings.Builder
			for _, m := range page {
				got.WriteString(m.Text)
			}
			if err != nil || next != "" || got.String() != tc.want {
				t.Fatalf("got %q, before = %q, err = %v", got.String(), next, err)
			}
		})
	}
}
