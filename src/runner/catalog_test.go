package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestResolveOMPProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "alias")
	if err := os.Symlink(project, link); err != nil {
		t.Skipf("不能创建符号链接: %v", err)
	}
	want, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := resolveOMPProject(link); err != nil || got != want {
		t.Fatalf("resolveOMPProject(alias) = %q, %v; want %q", got, err, want)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveOMPProject(file); err == nil {
		t.Fatal("resolveOMPProject accepted a regular file")
	}
}

func TestListOMPSessionsFiltersAndFollowsCursor(t *testing.T) {
	const first = `{"id":1,"result":{"sessions":[` +
		`{"cwd":"/project","sessionId":"first","title":"Current","updatedAt":"2026-12-03T15:00:00Z","_meta":{"secret":"private"}},` +
		`{"cwd":"/project/child","sessionId":"outside","title":"Private outside title"},` +
		`{"cwd":"/alias","sessionId":"alias"},{"sessionId":"no-cwd"}],"nextCursor":" a+/="}}`
	const second = `{"id":2,"result":{"sessions":[` +
		`{"cwd":"/project","sessionId":"first"},` +
		`{"cwd":"/project","sessionId":"second","title":"\t","updatedAt":"not a date"},` +
		`{"cwd":"/project","sessionId":" bad-id"}]}}`
	reader := strings.NewReader(first + "\n" + second)
	var outbound bytes.Buffer
	acp := &ompACP{ctx: t.Context(), send: json.NewEncoder(&outbound), frames: bufio.NewScanner(reader)}
	got, err := listOMPSessions(acp, "/project")
	if err != nil {
		t.Fatal(err)
	}
	want := []catalogSession{{ID: "first", Title: "Current", UpdatedAt: "2026-12-03T15:00:00Z"}, {ID: "second"}}
	if !slices.Equal(got, want) {
		t.Fatalf("sessions = %+v; want %+v", got, want)
	}
	dec := json.NewDecoder(&outbound)
	cursor := " a+/="
	for i, expected := range []*string{nil, &cursor} {
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
			Params struct {
				CWD    string  `json:"cwd"`
				Cursor *string `json:"cursor"`
			} `json:"params"`
		}
		if err := dec.Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.ID != i+1 || req.Method != "session/list" || req.Params.CWD != "/project" ||
			(req.Params.Cursor == nil) != (expected == nil) || (expected != nil && *req.Params.Cursor != *expected) {
			t.Fatalf("unexpected list request %d: %+v", i+1, req)
		}
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		t.Fatalf("expected no further requests, got %v", err)
	}
}

func TestListOMPSessionsStopsAtRepeatedCursor(t *testing.T) {
	const frames = `{"id":1,"result":{"sessions":[],"nextCursor":""}}
{"id":2,"result":{"sessions":[],"nextCursor":""}}`
	acp := &ompACP{ctx: t.Context(), send: json.NewEncoder(io.Discard), frames: bufio.NewScanner(strings.NewReader(frames))}
	if _, err := listOMPSessions(acp, "/project"); err == nil || !strings.Contains(err.Error(), "重复分页游标") {
		t.Fatalf("expected cursor loop error, got %v", err)
	}
}
