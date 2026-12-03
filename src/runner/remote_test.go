package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteTargetIsPinnedToPublishedWorkspace(t *testing.T) {
	var projects projectList
	if err := projects.add(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	project := projects[0]
	catalog := &localCatalog{agents: []catalogAgent{
		{ID: "omp", Status: "ready", Workspaces: []catalogWorkspace{
			{ID: project.ID, Name: project.Name, dir: project.Dir, Sessions: []catalogSession{{ID: "thread"}}},
		}},
	}}
	req := remoteRequest{AgentID: "omp", WorkspaceID: project.ID, SessionID: "thread"}
	if got, err := catalog.locate(req); err != nil || got != project.Dir {
		t.Fatalf("locate = %q, %v", got, err)
	}
	wire, err := json.Marshal(catalog.agents)
	if err != nil || strings.Contains(string(wire), project.Dir) {
		t.Fatalf("online catalog contains the local directory: %s (%v)", wire, err)
	}
	for _, other := range []remoteRequest{
		{AgentID: "codex", WorkspaceID: project.ID, SessionID: "thread"},
		{AgentID: "omp", WorkspaceID: project.ID, SessionID: "other-thread"},
		{AgentID: "omp", WorkspaceID: project.Dir, SessionID: "thread"},
	} {
		if _, err := catalog.locate(other); err == nil {
			t.Fatalf("accepted unshared target: %+v", other)
		}
	}
	original := project.Dir
	if err := os.Rename(original, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), original); err != nil {
		t.Skipf("不能创建符号链接: %v", err)
	}
	if _, err := catalog.locate(req); err == nil {
		t.Fatal("accepted a workspace after it was replaced with a symlink")
	}
}
