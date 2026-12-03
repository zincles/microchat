package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	directoryPageSize      = 48
	workspaceOverrideLimit = 512
	workspaceAddedLimit    = 32
	directoryRoots         = "roots"
)

type remoteDirectory struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	Parent  string                 `json:"parent,omitempty"`
	Entries []remoteDirectoryEntry `json:"entries"`
	Next    string                 `json:"next,omitempty"`
}

type remoteDirectoryEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type directoryLocation struct {
	Root     int
	Relative string
	After    string
}

type workspaceRoot struct {
	path string
	dir  *os.Root
}

type workspaceState struct {
	Server    string    `json:"server"`
	Namespace uuid.UUID `json:"namespace"`
	// true 添加现有目录，false 从原生发现和启动参数中隐藏。绝不存会话正文。
	Overrides map[string]map[string]bool `json:"overrides,omitempty"`
}

type runnerWorkspaces struct {
	enabled   bool
	file      string
	lock      *os.File
	namespace uuid.UUID
	roots     []workspaceRoot
	sealer    cipher.AEAD
	mu        sync.Mutex
	state     workspaceState
}

func openRunnerWorkspaces(server, file string, roots []string) (_ *runnerWorkspaces, err error) {
	w := &runnerWorkspaces{enabled: runtime.GOOS == "linux", namespace: uuid.New()}
	if !w.enabled {
		if file != "" || len(roots) != 0 {
			return nil, errors.New("目录浏览和工作区管理仅支持 Linux Runner")
		}
		return w, nil
	}
	defer func() {
		if err != nil {
			w.close()
		}
	}()
	if len(roots) == 0 {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("确定默认工作区浏览根：%w", err)
		}
		roots = []string{home}
	}
	if len(roots) > 10 {
		return nil, errors.New("最多配置 10 个目录浏览根")
	}
	for _, root := range roots {
		path, err := resolveProject(root)
		if err != nil {
			return nil, fmt.Errorf("无法打开目录浏览根：%w", err)
		}
		if slices.ContainsFunc(w.roots, func(root workspaceRoot) bool { return root.path == path }) {
			continue
		}
		dir, err := os.OpenRoot(path)
		if err != nil {
			return nil, fmt.Errorf("无法打开目录浏览根：%w", err)
		}
		w.roots = append(w.roots, workspaceRoot{path, dir})
	}
	var key [32]byte
	rand.Read(key[:])
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	if w.sealer, err = cipher.NewGCMWithRandomNonce(block); err != nil {
		return nil, err
	}

	digest := sha256.Sum256([]byte(server))
	identity := hex.EncodeToString(digest[:])
	if file == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return nil, fmt.Errorf("确定 Runner 工作区配置目录：%w", err)
		}
		file = filepath.Join(config, "microchat-runner", "workspaces-"+identity+".json")
	}
	w.file = file
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, err
	}
	if w.lock, err = lockWorkspaceFile(file + ".lock"); err != nil {
		return nil, err
	}
	w.state = workspaceState{Server: identity, Namespace: w.namespace}
	saved, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		if err := saveWorkspaceState(file, w.state); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if err := json.Unmarshal(saved, &w.state); err != nil || w.state.Server != identity || w.state.Namespace == uuid.Nil {
		return nil, errors.New("Runner 工作区配置无效，或属于另一台 MicroChat 服务器")
	}
	w.namespace = w.state.Namespace
	return w, nil
}

func (w *runnerWorkspaces) close() {
	for _, root := range w.roots {
		_ = root.dir.Close()
	}
	if w.lock != nil {
		_ = w.lock.Close()
	}
}

func saveWorkspaceState(file string, state workspaceState) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".workspaces-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(state)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}

func workspaceName(path string) string {
	if filepath.Dir(path) == path {
		return "文件系统根目录"
	}
	if name := filepath.Base(path); validLabel(name, 255) && utf8.ValidString(name) {
		return name
	}
	return "未命名目录"
}

func (w *runnerWorkspaces) encodeDirectory(loc directoryLocation, page bool) string {
	purpose := "directory"
	if page {
		purpose = "directory-page"
	}
	data := make([]byte, 1, 2+len(loc.Relative)+len(loc.After))
	data[0] = byte(loc.Root)
	data = append(data, loc.Relative...)
	data = append(data, 0)
	data = append(data, loc.After...)
	return base64.RawURLEncoding.EncodeToString(w.sealer.Seal(nil, nil, data, []byte(purpose)))
}

func (w *runnerWorkspaces) decodeDirectory(token string, page bool) (directoryLocation, error) {
	var loc directoryLocation
	purpose := "directory"
	if page {
		purpose = "directory-page"
	}
	if len(token) > 8192 {
		return loc, errors.New("目录位置无效，请重新打开目录")
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err == nil {
		data, err = w.sealer.Open(nil, nil, data, []byte(purpose))
	}
	if err != nil || len(data) < 3 {
		return loc, errors.New("目录位置已失效，请重新打开目录")
	}
	loc.Root = int(data[0])
	var sep bool
	loc.Relative, loc.After, sep = strings.Cut(string(data[1:]), "\x00")
	if !sep || loc.Root >= len(w.roots) || !filepath.IsLocal(loc.Relative) ||
		filepath.Clean(loc.Relative) != loc.Relative || (page != (loc.After != "")) {
		return directoryLocation{}, errors.New("目录位置已失效，请重新打开目录")
	}
	return loc, nil
}

// os.Root 把读取限制在启动时打开的目录内。实路径与 inode 再核一遍，避免把替换后的路径登记成工作区。
func (w *runnerWorkspaces) openDirectory(loc directoryLocation) (*os.File, string, error) {
	root := w.roots[loc.Root]
	path := filepath.Join(root.path, loc.Relative)
	opened, err := root.dir.OpenRoot(loc.Relative)
	if err != nil {
		return nil, "", errors.New("目录不存在或 Runner 无权访问")
	}
	defer opened.Close()
	f, err := opened.Open(".")
	if err != nil {
		return nil, "", errors.New("无法读取此目录")
	}
	info, statErr := f.Stat()
	resolved, pathErr := resolveProject(path)
	if statErr == nil && info.IsDir() && pathErr == nil && resolved == path {
		if original, err := os.Stat(path); err == nil && os.SameFile(original, info) {
			return f, path, nil
		}
	}
	_ = f.Close()
	return nil, "", errors.New("目录已移动、不是普通目录或不在批准的范围内")
}

func (w *runnerWorkspaces) browse(ctx context.Context, directory, before string) (*remoteDirectory, error) {
	if !w.enabled {
		return nil, errors.New("目录浏览仅支持 Linux Runner")
	}
	if directory == "" || directory == directoryRoots {
		if before != "" {
			return nil, errors.New("目录根列表没有分页")
		}
		result := &remoteDirectory{ID: directoryRoots, Name: "允许访问的目录", Entries: make([]remoteDirectoryEntry, 0, len(w.roots))}
		for i, root := range w.roots {
			result.Entries = append(result.Entries, remoteDirectoryEntry{w.encodeDirectory(directoryLocation{Root: i, Relative: "."}, false), workspaceName(root.path)})
		}
		return result, nil
	}
	loc, err := w.decodeDirectory(directory, false)
	if err != nil {
		return nil, err
	}
	after := ""
	if before != "" {
		cursor, err := w.decodeDirectory(before, true)
		if err != nil || cursor.Root != loc.Root || cursor.Relative != loc.Relative {
			return nil, errors.New("目录分页位置已失效，请重新打开目录")
		}
		after = cursor.After
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	f, path, err := w.openDirectory(loc)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	result := &remoteDirectory{ID: directory, Name: workspaceName(path), Parent: directoryRoots}
	if loc.Relative != "." {
		result.Parent = w.encodeDirectory(directoryLocation{Root: loc.Root, Relative: filepath.Dir(loc.Relative)}, false)
	}

	// 只保留当前页的最小名称。分页按文件名定位，目录中插入其它项不会改变已经浏览过的位置。
	names := make([]string, 0, directoryPageSize+1)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := f.ReadDir(256)
		if err != nil && err != io.EOF {
			return nil, errors.New("无法列出此目录")
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() || name <= after || strings.HasPrefix(name, ".") || !validLabel(name, 255) || !utf8.ValidString(name) {
				continue
			}
			i, _ := slices.BinarySearch(names, name)
			if i == cap(names) {
				continue
			}
			if len(names) == cap(names) {
				names = names[:len(names)-1]
			}
			names = slices.Insert(names, i, name)
		}
		if err == io.EOF {
			break
		}
	}
	if len(names) > directoryPageSize {
		names = names[:directoryPageSize]
		result.Next = w.encodeDirectory(directoryLocation{Root: loc.Root, Relative: loc.Relative, After: names[len(names)-1]}, true)
	}
	result.Entries = make([]remoteDirectoryEntry, 0, len(names))
	for _, name := range names {
		child := directoryLocation{Root: loc.Root, Relative: filepath.Join(loc.Relative, name)}
		result.Entries = append(result.Entries, remoteDirectoryEntry{w.encodeDirectory(child, false), name})
	}
	return result, nil
}

func (w *runnerWorkspaces) change(catalog *localCatalog, req remoteRequest) error {
	if !w.enabled {
		return errors.New("工作区管理仅支持 Linux Runner")
	}
	if catalog == nil || (req.AgentID != "omp" && req.AgentID != "codex") {
		return errors.New("工作区或本机 Agent 已不可用")
	}
	var path string
	add := req.Action == "add_workspace"
	for _, agent := range catalog.agents {
		if req.AgentID != agent.ID {
			continue
		}
		if add && (agent.Status == "ready" || agent.Status == "not_shared") {
			loc, err := w.decodeDirectory(req.Directory, false)
			if err != nil {
				return err
			}
			f, dir, err := w.openDirectory(loc)
			if err != nil {
				return err
			}
			_ = f.Close()
			if filepath.Dir(dir) == dir {
				return errors.New("不能将文件系统根目录添加为工作区")
			}
			path = dir
		} else if !add && agent.Status == "ready" {
			for _, project := range agent.Workspaces {
				if project.ID == req.WorkspaceID {
					path = project.dir
					break
				}
			}
		}
		break
	}
	if path == "" {
		return errors.New("工作区或本机 Agent 已不可用")
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	previous := w.state.Overrides[req.AgentID]
	if old, ok := previous[path]; ok && old == add {
		return nil
	}
	if _, ok := previous[path]; !ok && len(previous) >= workspaceOverrideLimit {
		return errors.New("工作区关联记录已满，请在工作机检查配置")
	}
	if add {
		count := 0
		for _, added := range previous {
			if added {
				count++
			}
		}
		if count >= workspaceAddedLimit {
			return errors.New("此 Agent 添加的工作区已达到上限")
		}
	}
	state := w.state
	state.Overrides = make(map[string]map[string]bool, len(w.state.Overrides)+1)
	for agent, records := range w.state.Overrides {
		state.Overrides[agent] = records
	}
	state.Overrides[req.AgentID] = make(map[string]bool, len(previous)+1)
	for dir, value := range previous {
		state.Overrides[req.AgentID][dir] = value
	}
	state.Overrides[req.AgentID][path] = add
	if err := saveWorkspaceState(w.file, state); err != nil {
		return errors.New("无法保存工作机上的工作区配置")
	}
	w.state = state
	return nil
}

func (w *runnerWorkspaces) withinRoots(path string) bool {
	return slices.ContainsFunc(w.roots, func(root workspaceRoot) bool {
		rel, err := filepath.Rel(root.path, path)
		return err == nil && filepath.IsLocal(rel)
	})
}

func discoverManagedAgent(ctx context.Context, id, name string, pinned projectList, shareAll bool, w *runnerWorkspaces, read func(context.Context, string, *workspaceListing) error) (*catalogAgent, error) {
	w.mu.Lock()
	override := w.state.Overrides[id]
	w.mu.Unlock()
	// 快照只读：写方替换整张表，不在原表上改值。
	included := func(path string) bool { value, set := override[path]; return !set || value }
	projects := make(projectList, 0, len(pinned))
	for _, project := range pinned {
		if included(project.Dir) {
			project.ID = uuid.NewSHA1(w.namespace, []byte(project.Dir)).String()
			projects = append(projects, project)
		}
	}
	added := make(projectList, 0)
	for path, value := range override {
		if value && w.withinRoots(path) && !slices.ContainsFunc(projects, func(project localProject) bool { return project.Dir == path }) {
			added = append(added, localProject{ID: uuid.NewSHA1(w.namespace, []byte(path)).String(), Name: workspaceName(path), Dir: path})
		}
	}
	slices.SortFunc(added, func(a, b localProject) int { return strings.Compare(a.Dir, b.Dir) })
	if !shareAll {
		projects = append(projects, added...)
	}
	agent, err := discoverAgent(ctx, id, name, projects, shareAll, w.namespace, read)
	if !shareAll || agent == nil || agent.Status != "ready" {
		return agent, err
	}
	agent.Workspaces = slices.DeleteFunc(agent.Workspaces, func(workspace catalogWorkspace) bool { return !included(workspace.dir) })
	for _, project := range added {
		if !slices.ContainsFunc(agent.Workspaces, func(workspace catalogWorkspace) bool { return workspace.dir == project.Dir }) {
			agent.Workspaces = append(agent.Workspaces, catalogWorkspace{ID: project.ID, Name: project.Name, dir: project.Dir, Sessions: []catalogSession{}})
		}
	}
	return agent, err
}
