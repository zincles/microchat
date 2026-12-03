package main

import (
	"path/filepath"
	"slices"

	"github.com/google/uuid"
)

// workspaceListing 把原生会话目录投影为不含本机路径的目录快照。
type workspaceListing struct {
	project    string
	namespace  uuid.UUID
	byDir      map[string]int
	workspaces []catalogWorkspace
}

func (l *workspaceListing) add(dir, id string) *catalogSession {
	if (l.project != "" && dir != l.project) || !filepath.IsAbs(dir) || !validLabel(id, 128) {
		return nil
	}
	// 仅使用 Agent 报告的 cwd，不访问磁盘；移走的目录仍有历史。
	dir = filepath.Clean(dir)
	if l.byDir == nil {
		l.byDir = make(map[string]int)
	}
	i, exists := l.byDir[dir]
	if !exists {
		name := filepath.Base(dir)
		if filepath.Dir(dir) == dir {
			name = "根目录"
		} else if !validLabel(name, 255) {
			name = "未命名工作区"
		}
		i = len(l.workspaces)
		l.byDir[dir] = i
		l.workspaces = append(l.workspaces, catalogWorkspace{
			ID: uuid.NewSHA1(l.namespace, []byte(dir)).String(), Name: name,
			dir: dir,
		})
	}
	w := &l.workspaces[i]
	if len(w.Sessions) == workspaceSessionLimit || slices.ContainsFunc(w.Sessions, func(s catalogSession) bool { return s.ID == id }) {
		return nil
	}
	w.Sessions = append(w.Sessions, catalogSession{ID: id})
	return &w.Sessions[len(w.Sessions)-1]
}

func (l *workspaceListing) full() bool {
	return l.project != "" && len(l.workspaces) != 0 && len(l.workspaces[0].Sessions) == workspaceSessionLimit
}

func (l *workspaceListing) sessions() []catalogSession {
	if len(l.workspaces) == 0 {
		return []catalogSession{}
	}
	return l.workspaces[0].Sessions
}
