package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWorkspaceReadRejectsSpecialFilesAndReplacements(t *testing.T) {
	dir, catalog, req := workspaceReadFixture(t, "workspace_files")
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	view, err := executeRemoteJob(t.Context(), catalog, nil, req, nil, nil)
	if err != nil || view.Files == nil || len(view.Files.Entries) != 0 {
		t.Fatalf("FIFO appeared in listing: %+v, %v", view.Files, err)
	}
	req.Action, req.FilePath = "workspace_file", "fifo"
	if _, err := executeRemoteJob(t.Context(), catalog, nil, req, nil, nil); err == nil {
		t.Fatal("preview accepted a FIFO")
	}

	if err := os.WriteFile(filepath.Join(dir, "swap"), []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := openSharedWorkspaceRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	expected, err := root.Lstat("swap")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Rename("swap", "original"); err != nil {
		t.Fatal(err)
	}
	if err := root.Rename("fifo", "swap"); err != nil {
		t.Fatal(err)
	}
	if opened, err := openRegularWorkspaceFile(root, "swap", expected); err == nil {
		opened.Close()
		t.Fatal("preview opened a FIFO substituted after inspection")
	}
}
