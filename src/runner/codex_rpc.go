package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

func readCodexWorkspace(ctx context.Context, executable, project string) ([]catalogSession, error) {
	dir, err := os.MkdirTemp("", "microchat-codex-")
	if err != nil {
		return nil, fmt.Errorf("创建 Codex 临时工作目录: %w", err)
	}
	defer os.RemoveAll(dir)

	var sessions []catalogSession
	err = runStdioRPC(ctx, "Codex", executable, dir, []string{"app-server", "--stdio"}, false, func(rpc *stdioRPC) error {
		if err := initializeCodex(rpc); err != nil {
			return err
		}
		var err error
		sessions, err = listCodexThreads(rpc, project)
		return err
	})
	return sessions, err
}

func initializeCodex(rpc *stdioRPC) error {
	var init *struct{}
	if err := rpc.call("initialize", map[string]any{
		"clientInfo": map[string]string{"name": "microchat-runner", "version": "0.1.0"},
	}, &init, nil); err != nil {
		return err
	}
	if init == nil {
		return errors.New("Codex 未返回初始化结果")
	}
	if err := rpc.send.Encode(struct {
		Method string `json:"method"`
	}{"initialized"}); err != nil {
		return fmt.Errorf("initialized: %w", err)
	}
	return nil
}

func listCodexThreads(rpc *stdioRPC, project string) ([]catalogSession, error) {
	request := struct {
		CWD      string  `json:"cwd"`
		Limit    int     `json:"limit"`
		Archived bool    `json:"archived"`
		Cursor   *string `json:"cursor,omitempty"`
	}{CWD: project, Limit: workspaceSessionLimit}
	sessions := make([]catalogSession, 0)
	seenIDs := make(map[string]struct{})
	seenCursors := make(map[string]struct{})
	for {
		var page struct {
			Data []struct {
				ID        string `json:"id"`
				CWD       string `json:"cwd"`
				Name      string `json:"name"`
				UpdatedAt *int64 `json:"updatedAt"`
			} `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := rpc.call("thread/list", request, &page, nil); err != nil {
			return nil, err
		}
		if page.Data == nil {
			return nil, errors.New("Codex thread/list 未返回会话数组")
		}
		for _, thread := range page.Data {
			if thread.CWD != project || !validLabel(thread.ID, 128) {
				continue
			}
			if _, ok := seenIDs[thread.ID]; ok {
				continue
			}
			seenIDs[thread.ID] = struct{}{}
			session := catalogSession{ID: thread.ID}
			if validLabel(thread.Name, 512) {
				session.Title = thread.Name
			}
			// The wire timestamp must fit the RFC 3339 year range (0000–9999).
			if stamp := thread.UpdatedAt; stamp != nil && *stamp >= -62167219200 && *stamp <= 253402300799 {
				session.UpdatedAt = time.Unix(*stamp, 0).UTC().Format(time.RFC3339)
			}
			sessions = append(sessions, session)
			if len(sessions) == workspaceSessionLimit {
				return sessions, nil
			}
		}
		if page.NextCursor == nil {
			return sessions, nil
		}
		if _, ok := seenCursors[*page.NextCursor]; ok {
			return nil, errors.New("Codex thread/list 返回重复分页游标")
		}
		seenCursors[*page.NextCursor] = struct{}{}
		request.Cursor = page.NextCursor
	}
}
