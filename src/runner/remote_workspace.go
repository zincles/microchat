package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	workspaceFilePageSize  = 48
	workspaceFilePathLimit = 4096
	workspaceFileNameLimit = 255
	workspacePreviewLimit  = 128 << 10
)

type remoteSessionInfo struct {
	Path      string `json:"path"`
	Turns     int    `json:"turns"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type remoteWorkspaceFiles struct {
	Path    string                 `json:"path"`
	Entries []remoteWorkspaceEntry `json:"entries"`
	Next    string                 `json:"next,omitempty"`
}

type remoteWorkspaceEntry struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Size      *int64 `json:"size,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type remoteWorkspaceFile struct {
	Path      string  `json:"path"`
	Kind      string  `json:"kind"`
	Text      *string `json:"text,omitempty"`
	Truncated bool    `json:"truncated,omitempty"`
}

var errWorkspaceEntry = errors.New("工作区路径不存在、不可读取或类型不受支持")

func executeWorkspaceRead(ctx context.Context, catalog *localCatalog, req remoteRequest) (remoteView, error) {
	if req.Prompt != "" || req.Model != "" || req.Thinking != "" || req.Title != "" || req.Directory != "" ||
		(req.Action != "workspace_files" && req.Before != "") {
		return remoteView{}, errors.New("Runner 操作携带了多余的参数")
	}
	if req.AgentID == "" || req.WorkspaceID == "" || !validLabel(req.SessionID, 128) {
		return remoteView{}, errors.New("此操作需要原生会话与工作区标识")
	}
	dir, session, err := catalog.locateSession(req)
	if err != nil {
		return remoteView{}, err
	}
	if req.Action == "session_info" {
		if len(dir) > workspaceFilePathLimit || !utf8.ValidString(dir) || strings.IndexFunc(dir, unicode.IsControl) >= 0 {
			return remoteView{}, errors.New("本机工作区路径无法显示")
		}
		view, err := runNativeConversationInWorkspace(ctx, dir, req, nil, nil)
		if err != nil {
			return remoteView{}, errors.New("无法读取本机会话信息")
		}
		view.Info.Path = dir
		native, _ := time.Parse(time.RFC3339Nano, view.Info.UpdatedAt)
		published, _ := time.Parse(time.RFC3339Nano, session.UpdatedAt)
		if native.Before(published) {
			native = published
		}
		view.Info.UpdatedAt = formatWorkspaceTime(native)
		return view, nil
	}

	localPath, ok := localWorkspaceFilePath(req.FilePath)
	if !ok || (req.Action == "workspace_file" && req.FilePath == "") ||
		(req.Before != "" && !validWorkspaceFileName(req.Before)) {
		return remoteView{}, errors.New("无效的工作区相对路径或分页位置")
	}
	root, err := openSharedWorkspaceRoot(dir)
	if err != nil {
		return remoteView{}, err
	}
	defer root.Close()
	if req.Action == "workspace_files" {
		files, err := listWorkspaceFiles(ctx, root, localPath, req.FilePath, req.Before)
		return remoteView{Files: files}, err
	}
	file, err := readWorkspaceFile(root, localPath, req.FilePath)
	return remoteView{File: file}, err
}

func validWorkspaceFileName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= workspaceFileNameLimit &&
		utf8.ValidString(name) && !strings.ContainsAny(name, `/\`) && strings.IndexFunc(name, unicode.IsControl) < 0
}

func localWorkspaceFilePath(path string) (string, bool) {
	if path == "" {
		return ".", true
	}
	if len(path) > workspaceFilePathLimit {
		return "", false
	}
	for part := range strings.SplitSeq(path, "/") {
		if !validWorkspaceFileName(part) {
			return "", false
		}
	}
	localized, err := filepath.Localize(path)
	return localized, err == nil
}

func formatWorkspaceTime(stamp time.Time) string {
	if stamp.IsZero() || stamp.Year() < 0 || stamp.Year() > 9999 {
		return ""
	}
	return stamp.UTC().Format(time.RFC3339Nano)
}

func openSharedWorkspaceRoot(dir string) (*os.Root, error) {
	anchor, err := openWorkspaceAnchor(dir)
	if err != nil {
		return nil, errWorkspaceEntry
	}
	defer anchor.Close()
	initial, err := anchor.Stat()
	if err != nil || !initial.IsDir() {
		return nil, errWorkspaceEntry
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errWorkspaceEntry
	}
	info, err := root.Stat(".")
	if err == nil && os.SameFile(initial, info) {
		if resolved, err := resolveProject(dir); err == nil && resolved == dir {
			return root, nil
		}
	}
	_ = root.Close()
	return nil, errWorkspaceEntry
}

func listWorkspaceFiles(ctx context.Context, root *os.Root, localPath, path, after string) (*remoteWorkspaceFiles, error) {
	expected, err := root.Lstat(localPath)
	if err != nil || !expected.IsDir() {
		return nil, errWorkspaceEntry
	}
	directory, err := root.OpenRoot(localPath)
	if err != nil {
		return nil, errWorkspaceEntry
	}
	defer directory.Close()
	f, err := directory.Open(".")
	if err != nil {
		return nil, errWorkspaceEntry
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !os.SameFile(expected, info) {
		return nil, errWorkspaceEntry
	}

	// 只保留当前页和下一项，名称按原始 UTF-8 字节序比较。
	items := make([]remoteWorkspaceEntry, 0, workspaceFilePageSize+1)
	prefixBytes := 0
	if path != "" {
		prefixBytes = len(path) + 1
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := f.ReadDir(256)
		if err != nil && err != io.EOF {
			return nil, errWorkspaceEntry
		}
		for _, entry := range entries {
			name := entry.Name()
			if name <= after || prefixBytes+len(name) > workspaceFilePathLimit || !validWorkspaceFileName(name) ||
				(!entry.Type().IsRegular() && !entry.IsDir()) {
				continue
			}
			idx, _ := slices.BinarySearchFunc(items, name, func(item remoteWorkspaceEntry, name string) int {
				return strings.Compare(item.Name, name)
			})
			if idx == cap(items) {
				continue
			}
			// 目录项可能已被替换，用同一个目录句柄核对类型和元数据。
			info, err := directory.Lstat(name)
			if err != nil {
				continue
			}
			item := remoteWorkspaceEntry{Name: name, UpdatedAt: formatWorkspaceTime(info.ModTime())}
			switch {
			case info.IsDir():
				item.Kind = "directory"
			case info.Mode().IsRegular():
				item.Kind = "file"
				size := info.Size()
				item.Size = &size
			default:
				continue
			}
			if len(items) == cap(items) {
				items = items[:len(items)-1]
			}
			items = slices.Insert(items, idx, item)
		}
		if err == io.EOF {
			break
		}
	}
	result := &remoteWorkspaceFiles{Path: path, Entries: items}
	if len(items) > workspaceFilePageSize {
		result.Entries = items[:workspaceFilePageSize]
		result.Next = result.Entries[len(result.Entries)-1].Name
	}
	return result, nil
}

func readWorkspaceFile(root *os.Root, localPath, path string) (*remoteWorkspaceFile, error) {
	expected, err := root.Lstat(localPath)
	if err != nil || !expected.Mode().IsRegular() {
		return nil, errWorkspaceEntry
	}
	f, err := openRegularWorkspaceFile(root, localPath, expected)
	if err != nil {
		return nil, errWorkspaceEntry
	}
	defer f.Close()

	// 多读至多三个字节，区分被预览边界截断的字符和非法 UTF-8。
	data, err := io.ReadAll(io.LimitReader(f, workspacePreviewLimit+utf8.UTFMax-1))
	if err != nil {
		return nil, errWorkspaceEntry
	}
	result := &remoteWorkspaceFile{Path: path, Kind: "binary"}
	end := 0
	for end < len(data) && end < workspacePreviewLimit {
		r, size := utf8.DecodeRune(data[end:])
		if (r == utf8.RuneError && size == 1) || (unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r') {
			return result, nil
		}
		if end+size > workspacePreviewLimit {
			break
		}
		end += size
	}
	text := string(data[:end])
	result.Kind, result.Text, result.Truncated = "text", &text, end < len(data)
	return result, nil
}

// 非 Linux 上也核对打开后的文件，避免把替换后的内容当作已读取的文件。
func openCheckedWorkspaceFile(root *os.Root, path string, expected os.FileInfo, flags int) (*os.File, error) {
	f, err := root.OpenFile(path, flags, 0)
	if err != nil {
		return nil, errWorkspaceEntry
	}
	if info, err := f.Stat(); err == nil && info.Mode().IsRegular() && os.SameFile(expected, info) {
		return f, nil
	}
	_ = f.Close()
	return nil, errWorkspaceEntry
}
