package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

func workspaceReadFixture(t *testing.T, action string) (string, *localCatalog, remoteRequest) {
	t.Helper()
	dir, err := resolveProject(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	req := remoteRequest{ID: uuid.NewString(), Action: action, AgentID: "omp", WorkspaceID: "project", SessionID: "session"}
	catalog := &localCatalog{agents: []catalogAgent{{ID: req.AgentID, Status: "ready", Workspaces: []catalogWorkspace{
		{ID: req.WorkspaceID, dir: dir, Sessions: []catalogSession{{ID: req.SessionID, UpdatedAt: "2026-12-03T15:00:00Z"}}},
	}}}}
	return dir, catalog, req
}

func TestWorkspaceReadListsPagedFilesAndDirectories(t *testing.T) {
	dir, catalog, req := workspaceReadFixture(t, "workspace_files")
	for i := workspaceFilePageSize + 2; i >= 1; i-- {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d", i)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "目录"), 0o700); err != nil {
		t.Fatal(err)
	}
	view, err := executeRemoteJob(t.Context(), catalog, nil, req, nil, nil)
	if err != nil || view.Files == nil || view.Files.Path != "" || len(view.Files.Entries) != workspaceFilePageSize || view.Files.Next != "048" {
		t.Fatalf("first page = %#v, error = %v", view.Files, err)
	}
	for i, entry := range view.Files.Entries {
		if entry.Name != fmt.Sprintf("%03d", i+1) || entry.Kind != "file" || entry.Size == nil || *entry.Size != 1 || entry.UpdatedAt == "" {
			t.Fatalf("entry %d = %+v", i, entry)
		}
	}
	req.Before = view.Files.Next
	if err := os.Remove(filepath.Join(dir, req.Before)); err != nil {
		t.Fatal(err)
	}
	view, err = executeRemoteJob(t.Context(), catalog, nil, req, nil, nil)
	if err != nil || view.Files == nil || len(view.Files.Entries) != 3 || view.Files.Entries[0].Name != "049" || view.Files.Entries[1].Name != "050" ||
		view.Files.Entries[2].Name != "目录" || view.Files.Entries[2].Kind != "directory" || view.Files.Entries[2].Size != nil || view.Files.Next != "" {
		t.Fatalf("next page = %#v, error = %v", view.Files, err)
	}
	req.FilePath, req.Before = "目录", ""
	view, err = executeRemoteJob(t.Context(), catalog, nil, req, nil, nil)
	if err != nil || view.Files == nil || view.Files.Path != "目录" || view.Files.Entries == nil || len(view.Files.Entries) != 0 {
		t.Fatalf("empty directory = %#v, error = %v", view.Files, err)
	}
}

func TestWorkspaceReadRejectsUnsharedTargetsAndUnsafePaths(t *testing.T) {
	dir, catalog, req := workspaceReadFixture(t, "workspace_file")
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "outside"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(other, "outside"), filepath.Join(dir, "file-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{"invalid\xff", "control\x7f", `back\slash`} {
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, path := range []string{"", ".", "..", "../outside", filepath.Join(other, "outside"), "file-link", "link/outside", "folder",
		"folder//x", "folder/./x", "folder/../x", "folder/", `folder\x`, "control\x7f", "invalid\xff", strings.Repeat("x", 256)} {
		req.FilePath = path
		if _, err := executeRemoteJob(t.Context(), catalog, nil, req, nil, nil); err == nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), other) {
			t.Fatalf("preview %q returned %v", path, err)
		}
	}
	req.Action, req.FilePath = "workspace_files", "link"
	if _, err := executeRemoteJob(t.Context(), catalog, nil, req, nil, nil); err == nil || strings.Contains(err.Error(), other) {
		t.Fatalf("list symlink returned %v", err)
	}
	req.FilePath = ""
	view, err := executeRemoteJob(t.Context(), catalog, nil, req, nil, nil)
	if err != nil || view.Files == nil || len(view.Files.Entries) != 1 || view.Files.Entries[0].Name != "folder" {
		t.Fatalf("unsafe entries appeared: %#v, %v", view.Files, err)
	}
	for _, change := range []func(*remoteRequest){
		func(r *remoteRequest) { r.SessionID = "another-session" },
		func(r *remoteRequest) { r.WorkspaceID = "another-workspace" },
		func(r *remoteRequest) { r.AgentID = "codex" },
		func(r *remoteRequest) { r.Directory = "legacy-directory-token" },
		func(r *remoteRequest) { r.Before = "foo/bar" },
		func(r *remoteRequest) { r.Action, r.Before = "session_info", "folder" },
		func(r *remoteRequest) { r.Action, r.FilePath = "session_info", "folder" },
		func(r *remoteRequest) { r.Action, r.FilePath, r.Before = "workspace_file", "folder", "folder" },
	} {
		invalid := req
		change(&invalid)
		if _, err := executeRemoteJob(t.Context(), catalog, nil, invalid, nil, nil); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
}

func TestWorkspaceReadPreviewIsBoundedUTF8(t *testing.T) {
	dir, catalog, req := workspaceReadFixture(t, "workspace_file")
	prefix := strings.Repeat("a", workspacePreviewLimit-1)
	for _, tc := range []struct {
		name, data, kind, text string
		truncated              bool
	}{
		{name: "empty", kind: "text"},
		{name: "text", data: "\uFEFF你好\t🙂\r\n�", kind: "text", text: "\uFEFF你好\t🙂\r\n�"},
		{name: "fits", data: prefix + "!", kind: "text", text: prefix + "!"},
		{name: "truncated", data: prefix + "🙂extra", kind: "text", text: prefix, truncated: true},
		{name: "nul", data: "hello\x00", kind: "binary"},
		{name: "control", data: "hello\u0085", kind: "binary"},
		{name: "invalid", data: "hello\xff", kind: "binary"},
		{name: "partial", data: prefix + "\xf0\x9f", kind: "binary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req.FilePath = tc.name
			if err := os.WriteFile(filepath.Join(dir, req.FilePath), []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			view, err := executeRemoteJob(t.Context(), catalog, nil, req, nil, nil)
			if err != nil || view.File == nil || view.File.Path != tc.name || view.File.Kind != tc.kind || view.File.Truncated != tc.truncated {
				t.Fatalf("file = %+v, error = %v", view.File, err)
			}
			if tc.kind == "text" && (view.File.Text == nil || *view.File.Text != tc.text || !utf8.ValidString(*view.File.Text)) {
				t.Fatal("invalid preview text")
			}
			if tc.kind == "binary" && view.File.Text != nil {
				t.Fatal("binary preview included text")
			}
		})
	}
}

func TestWorkspaceReadWireAndOMPSessionInfo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a Unix executable path")
	}
	dir, catalog, req := workspaceReadFixture(t, "session_info")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "omp"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("OMP_PROFILE", "default")
	t.Setenv("PI_PROFILE", "")
	agent := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	bucket := filepath.Join(agent, "sessions", "bucket")
	if err := os.MkdirAll(bucket, 0o700); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(bucket, "session.jsonl")
	var body strings.Builder
	fmt.Fprintf(&body, "{\"type\":\"session\",\"id\":\"session\",\"cwd\":%q,\"version\":3}\n", dir)
	for i := range remotePageMessages + 2 {
		var parent any
		if i != 0 {
			parent = fmt.Sprintf("user%d", i-1)
		}
		if err := json.NewEncoder(&body).Encode(map[string]any{
			"type": "message", "id": fmt.Sprintf("user%d", i), "parentId": parent,
			"message": map[string]any{"role": "user", "content": []any{map[string]string{"type": "image"}}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	fmt.Fprintf(&body, "{\"type\":\"message\",\"id\":\"long\",\"parentId\":\"user%d\",\"message\":{\"role\":\"user\",\"content\":%q}}\n", remotePageMessages+1, strings.Repeat("文", remotePageBytes/2))
	body.WriteString(`{"type":"message","id":"other-branch","parentId":"user0","message":{"role":"user","content":"other"}}` + "\n")
	body.WriteString(`{"type":"model_usage","id":"leaf","parentId":"other-branch","activeLeafId":"long"}` + "\n")
	if err := os.WriteFile(journal, []byte(body.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	results := make(chan map[string]json.RawMessage, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		results <- body
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	check := func(field string, into any) {
		t.Helper()
		if err := handleRemote(t.Context(), server.Client(), nil, endpoint, catalog, nil, nil, req); err != nil {
			t.Fatal(err)
		}
		envelope := <-results
		var result map[string]json.RawMessage
		if len(envelope) != 1 || json.Unmarshal(envelope["result"], &result) != nil || len(result) != 1 || json.Unmarshal(result[field], into) != nil {
			t.Fatalf("unexpected %s envelope: %v", field, envelope)
		}
	}
	for _, stamps := range []struct{ native, latest string }{
		{"2026-12-03T14:00:00Z", "2026-12-03T15:00:00Z"},
		{"2026-12-03T16:00:00Z", "2026-12-03T16:00:00Z"},
	} {
		stamp, err := time.Parse(time.RFC3339, stamps.native)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(journal, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		var info remoteSessionInfo
		check("info", &info)
		if info.Path != dir || info.Turns != remotePageMessages+3 || info.UpdatedAt != stamps.latest {
			t.Fatalf("info = %+v, latest = %s", info, stamps.latest)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "empty"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "binary"), []byte{0}, 0o600); err != nil {
		t.Fatal(err)
	}
	req.Action = "workspace_files"
	var files remoteWorkspaceFiles
	check("files", &files)
	if files.Path != "" || len(files.Entries) != 2 || files.Entries[0].Name != "binary" || files.Entries[1].Name != "empty" {
		t.Fatalf("files = %+v", files)
	}
	req.Action, req.FilePath = "workspace_file", "empty"
	var file map[string]json.RawMessage
	check("file", &file)
	if len(file) != 3 || string(file["text"]) != `""` || string(file["kind"]) != `"text"` {
		t.Fatalf("empty text result = %v", file)
	}
	req.FilePath, file = "binary", nil
	check("file", &file)
	if len(file) != 2 || string(file["kind"]) != `"binary"` {
		t.Fatalf("binary result = %v", file)
	}
}
