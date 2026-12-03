package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"
)

const codexClientName = "microchat-runner"

// Codex thread/list 只列出已有用户输入的会话。新建时原生改名会写入空
// rollout 和名称索引；从索引取候选 ID，最后仍以 thread/read 核对路径、标题和工作区。
func listEmptyCodexThreads(rpc *stdioRPC, listing *workspaceListing, home string) error {
	if !filepath.IsAbs(home) {
		return nil
	}
	index, err := os.Open(filepath.Join(home, "session_index.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.New("无法打开 Codex 本机会话名称索引")
	}
	defer index.Close()

	candidates := make(map[string]struct{})
	lines := bufio.NewScanner(index)
	for lines.Scan() {
		var entry struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if err := rpc.ctx.Err(); err != nil {
			return err
		}
		if json.Unmarshal(lines.Bytes(), &entry) == nil && entry.Name == codexNewThreadTitle && uuid.Validate(entry.ID) == nil {
			candidates[entry.ID] = struct{}{}
		}
	}
	if lines.Err() != nil {
		return errors.New("无法读取 Codex 本机会话名称索引")
	}
	for _, workspace := range listing.workspaces {
		for _, session := range workspace.Sessions {
			delete(candidates, session.ID)
		}
	}

	for id := range candidates {
		var response struct {
			Thread codexThread `json:"thread"`
		}
		if err := rpc.call("thread/read", struct {
			ID string `json:"threadId"`
		}{id}, &response, nil); err != nil {
			// 留存的旧索引条目可能已被用户从磁盘移除。
			if err.Error() == "thread/read: RPC 错误 -32600" {
				continue
			}
			return err
		}
		thread := response.Thread
		if thread.ID != id || thread.Originator != codexClientName || thread.Ephemeral || thread.Preview != "" ||
			!validLabel(thread.Name, 512) || !filepath.IsAbs(thread.Path) || !filepath.IsAbs(thread.CWD) {
			continue
		}
		if listing.project != "" {
			if !codexCWDMatches(thread.CWD, listing.project) {
				continue
			}
			// 保持显式共享工作区只列未归档会话的原生语义。
			if filepath.Base(filepath.Dir(thread.Path)) == "archived_sessions" {
				continue
			}
		}
		var updated string
		if stamp := thread.UpdatedAt; stamp >= -62167219200 && stamp <= 253402300799 {
			updated = time.Unix(stamp, 0).UTC().Format(time.RFC3339)
		}
		dir := filepath.Clean(thread.CWD)
		if i, found := listing.byDir[dir]; found {
			workspace := &listing.workspaces[i]
			if len(workspace.Sessions) == workspaceSessionLimit {
				oldest := len(workspace.Sessions) - 1
				if workspace.Sessions[oldest].UpdatedAt > updated {
					continue
				}
				workspace.Sessions = workspace.Sessions[:oldest]
			}
		}
		if session := listing.add(dir, id); session != nil {
			session.Title, session.UpdatedAt = thread.Name, updated
			slices.SortStableFunc(listing.workspaces[listing.byDir[dir]].Sessions, compareCodexCatalogSession)
		}
	}
	return nil
}

func compareCodexCatalogSession(a, b catalogSession) int {
	if a.UpdatedAt > b.UpdatedAt {
		return -1
	}
	if a.UpdatedAt < b.UpdatedAt {
		return 1
	}
	if a.ID < b.ID {
		return -1
	}
	if a.ID > b.ID {
		return 1
	}
	return 0
}
