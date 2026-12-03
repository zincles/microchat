package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestResolveProject(t *testing.T) {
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
	if got, err := resolveProject(link); err != nil || got != want {
		t.Fatalf("resolveProject(alias) = %q, %v; want %q", got, err, want)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveProject(file); err == nil {
		t.Fatal("resolveProject accepted a regular file")
	}
}

func TestProjectListCanonicalizesAndCapsWorkspaces(t *testing.T) {
	root := t.TempDir()
	var projects projectList
	for i := 0; i <= workspaceLimit; i++ {
		dir := filepath.Join(root, fmt.Sprintf("project%d", i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := projects.add(dir); (err != nil) != (i == workspaceLimit) {
			t.Fatalf("add project %d: %v", i, err)
		}
	}
	first := projects[0]
	if first.Name != "project0" || first.ID == "" || first.ID == first.Dir || first.ID == projects[1].ID {
		t.Fatalf("unexpected workspace metadata: %+v", first)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(first.Dir, alias); err != nil {
		t.Skipf("不能创建符号链接: %v", err)
	}
	if err := projects.add(alias); err != nil || len(projects) != workspaceLimit || projects[0] != first {
		t.Fatalf("alias changed workspace list: %v, %+v", err, projects)
	}
}

func TestDiscoverAgentKeepsEmptyAndUnreadableWorkspaces(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(executable))
	var projects projectList
	for range 2 {
		if err := projects.add(t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	agent, err := discoverAgent(t.Context(), filepath.Base(executable), "Test", projects, false, uuid.Nil,
		func(_ context.Context, binary string, listing *workspaceListing) error {
			if !filepath.IsAbs(binary) || !filepath.IsAbs(listing.project) {
				t.Fatalf("expected absolute paths, got %q and %q", binary, listing.project)
			}
			if listing.project == projects[0].Dir {
				return errors.New("workspace unreadable")
			}
			return nil
		})
	if err == nil || agent == nil || agent.Status != "ready" || len(agent.Workspaces) != 2 {
		t.Fatalf("unexpected discovery: %+v, %v", agent, err)
	}
	for i, workspace := range agent.Workspaces {
		if workspace.ID != projects[i].ID || workspace.Name != projects[i].Name {
			t.Fatalf("unexpected workspace metadata: %+v", workspace)
		}
		wire, err := json.Marshal(workspace)
		want := `"sessions":[]`
		if i == 0 {
			want = `"sessions":null`
		}
		if err != nil || !bytes.Contains(wire, []byte(want)) || bytes.Contains(wire, []byte(projects[i].Dir)) {
			t.Fatalf("unexpected workspace wire payload: %s, %v", wire, err)
		}
	}
}

func TestListOMPSessionsFiltersAndFollowsCursor(t *testing.T) {
	const first = `{"id":1,"result":{"sessions":[` +
		`{"cwd":"/project","sessionId":"first","title":"Current ","updatedAt":"2026-12-03T15:00:00Z","_meta":{"secret":"private"}},` +
		`{"cwd":"/project/child","sessionId":"outside","title":"Private outside title"},` +
		`{"cwd":"/alias","sessionId":"alias"},{"sessionId":"no-cwd"}],"nextCursor":" a+/="}}`
	const second = `{"id":2,"result":{"sessions":[` +
		`{"cwd":"/project","sessionId":"first"},` +
		`{"cwd":"/project","sessionId":"second","title":"\t","updatedAt":"not a date"},` +
		`{"cwd":"/project","sessionId":" bad-id"}]}}`
	reader := strings.NewReader(first + "\n" + second)
	var outbound bytes.Buffer
	acp := &stdioRPC{ctx: t.Context(), send: json.NewEncoder(&outbound), frames: bufio.NewScanner(reader)}
	listing := workspaceListing{project: "/project"}
	err := listOMPSessions(acp, &listing)
	if err != nil {
		t.Fatal(err)
	}
	got := listing.sessions()
	want := []catalogSession{{ID: "first", Title: "Current", UpdatedAt: "2026-12-03T15:00:00Z"}, {ID: "second"}}
	if !slices.Equal(got, want) {
		t.Fatalf("sessions = %+v; want %+v", got, want)
	}
	dec := json.NewDecoder(&outbound)
	cursor := " a+/="
	for i, expected := range []*string{nil, &cursor} {
		var req struct {
			ID      int    `json:"id"`
			Version string `json:"jsonrpc"`
			Method  string `json:"method"`
			Params  struct {
				CWD    string  `json:"cwd"`
				Cursor *string `json:"cursor"`
			} `json:"params"`
		}
		if err := dec.Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.ID != i+1 || req.Version != "2.0" || req.Method != "session/list" || req.Params.CWD != "/project" ||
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
	acp := &stdioRPC{ctx: t.Context(), send: json.NewEncoder(io.Discard), frames: bufio.NewScanner(strings.NewReader(frames))}
	if err := listOMPSessions(acp, &workspaceListing{project: "/project"}); err == nil || !strings.Contains(err.Error(), "重复分页游标") {
		t.Fatalf("expected cursor loop error, got %v", err)
	}
}
