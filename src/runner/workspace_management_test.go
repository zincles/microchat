package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestRemoteDirectoryDefaultsToHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅 Linux 支持目录浏览")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.Mkdir(filepath.Join(home, "projects"), 0o700); err != nil {
		t.Fatal(err)
	}
	w, err := openRunnerWorkspaces("http://server.test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.close)
	roots, err := w.browse(t.Context(), "", "")
	if err != nil || len(roots.Entries) != 1 {
		t.Fatalf("读取默认浏览根：%+v, %v", roots, err)
	}
	page, err := w.browse(t.Context(), roots.Entries[0].ID, "")
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Name != "projects" {
		t.Fatalf("无启动选项时未列出主目录：%+v, %v", page, err)
	}
}

func TestRemoteDirectoryPagesAndConfinement(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅 Linux 支持目录浏览")
	}
	root, outside := t.TempDir(), t.TempDir()
	for i := directoryPageSize + 1; i >= 0; i-- {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("project-%02d", i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, ".private"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "regular-file"), []byte("not browsable"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	w, err := openRunnerWorkspaces("http://server.test", filepath.Join(t.TempDir(), "state.json"), []string{root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.close)
	roots, err := w.browse(t.Context(), "", "")
	if err != nil || roots.ID != directoryRoots || len(roots.Entries) != 1 {
		t.Fatalf("目录列表 = %+v, %v", roots, err)
	}
	id := roots.Entries[0].ID
	first, err := w.browse(t.Context(), id, "")
	if err != nil || first.ID != id || len(first.Entries) != directoryPageSize || first.Next == "" || first.Parent != directoryRoots {
		t.Fatalf("第一页 = %+v, %v", first, err)
	}
	second, err := w.browse(t.Context(), id, first.Next)
	if err != nil || len(second.Entries) != 2 || second.Next != "" {
		t.Fatalf("第二页 = %+v, %v", second, err)
	}
	for i, item := range append(first.Entries, second.Entries...) {
		if item.Name != fmt.Sprintf("project-%02d", i) {
			t.Fatalf("顺序错误：第 %d 项 = %q", i, item.Name)
		}
	}
	for _, invalid := range []string{outside, first.Next, "A" + id} {
		if _, err := w.browse(t.Context(), invalid, ""); err == nil {
			t.Fatalf("接受未经批准的目录 %q", invalid)
		}
	}
	if _, err := w.browse(t.Context(), first.Entries[0].ID, first.Next); err == nil {
		t.Fatal("把游标用于另一个目录")
	}
	original := filepath.Join(root, first.Entries[0].Name)
	if err := os.Rename(original, filepath.Join(root, "renamed")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, original); err != nil {
		t.Fatal(err)
	}
	if _, err := w.browse(t.Context(), first.Entries[0].ID, ""); err == nil {
		t.Fatal("选择接受了移出浏览根的符号链接")
	}
	if err := w.change(&localCatalog{agents: []catalogAgent{{ID: "omp", Status: "not_shared"}}}, remoteRequest{Action: "add_workspace", AgentID: "omp", Directory: first.Entries[0].ID}); err == nil {
		t.Fatal("添加工作区接受了指向浏览根之外的旧句柄")
	}
}

func TestRemoteWorkspacesPersistWithoutDeletingLocalData(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅 Linux 支持目录管理")
	}
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(project, "notes.txt")
	if err := os.WriteFile(file, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "omp"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "state.json")
	open := func() *runnerWorkspaces {
		w, err := openRunnerWorkspaces("https://server.test", config, []string{root})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := open()
	defer func() { w.close() }()
	if duplicate, err := openRunnerWorkspaces("https://server.test", config, []string{root}); err == nil {
		duplicate.close()
		t.Fatal("第二个进程也获准写同一配置")
	}
	roots, err := w.browse(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	page, err := w.browse(t.Context(), roots.Entries[0].ID, "")
	if err != nil {
		t.Fatal(err)
	}
	catalog := &localCatalog{agents: []catalogAgent{{ID: "omp", Status: "not_shared"}}}
	add := remoteRequest{AgentID: "omp", Action: "add_workspace", Directory: page.Entries[0].ID}
	if err := w.change(catalog, add); err != nil {
		t.Fatal(err)
	}
	discover := func(pins projectList, all bool, nativeSession bool) *catalogAgent {
		a, err := discoverManagedAgent(t.Context(), "omp", "OMP", pins, all, w, func(_ context.Context, _ string, listing *workspaceListing) error {
			if nativeSession {
				listing.add(project, "native-session")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	first := discover(nil, false, false)
	if first.Status != "ready" || len(first.Workspaces) != 1 || first.Workspaces[0].Sessions == nil {
		t.Fatalf("显式加入的空目录不见了：%+v", first)
	}
	id := first.Workspaces[0].ID
	w.close()
	w = open()
	withNative := discover(nil, false, true)
	if len(withNative.Workspaces) != 1 || withNative.Workspaces[0].ID != id || !slices.Equal(withNative.Workspaces[0].Sessions, []catalogSession{{ID: "native-session"}}) {
		t.Fatalf("重启后目录或原生会话身份变化：%+v", withNative.Workspaces)
	}
	if err := w.change(&localCatalog{agents: []catalogAgent{*withNative}}, remoteRequest{AgentID: "omp", Action: "remove_workspace", WorkspaceID: id}); err != nil {
		t.Fatal(err)
	}
	w.close()
	w = open()
	var pins projectList
	if err := pins.add(project); err != nil {
		t.Fatal(err)
	}
	if got := discover(pins, true, true); len(got.Workspaces) != 0 {
		t.Fatalf("移除的目录被原生会话重新发现：%+v", got)
	}
	if got := discover(pins, false, true); got.Status != "not_shared" {
		t.Fatalf("移除的目录被启动参数重新加入：%+v", got)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "kept" {
		t.Fatalf("移除关联损坏了本地文件：%s, %v", got, err)
	}
}
