package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

func readCodexWorkspace(ctx context.Context, executable string, listing *workspaceListing) error {
	dir, err := os.MkdirTemp("", "microchat-codex-")
	if err != nil {
		return fmt.Errorf("创建 Codex 临时工作目录: %w", err)
	}
	defer os.RemoveAll(dir)

	return runStdioRPC(ctx, "Codex", executable, dir, []string{"app-server", "--stdio"}, false, func(rpc *stdioRPC) error {
		init, err := initializeCodexApp(rpc, nil)
		if err != nil {
			return err
		}
		if err := listCodexThreads(rpc, listing, false); err != nil {
			return err
		}
		if listing.project == "" {
			if err := listCodexThreads(rpc, listing, true); err != nil {
				return err
			}
		}
		return listEmptyCodexThreads(rpc, listing, init.Home)
	})
}

func initializeCodex(rpc *stdioRPC) error {
	return initializeCodexClient(rpc, nil)
}

type codexCapabilities struct {
	ExperimentalAPI       bool `json:"experimentalApi,omitempty"`
	RequiredHumanApproval bool `json:"requiredHumanApproval,omitempty"`
}

func initializeCodexClient(rpc *stdioRPC, capabilities *codexCapabilities) error {
	_, err := initializeCodexApp(rpc, capabilities)
	return err
}

type codexInitialization struct {
	Home string `json:"codexHome"`
}

func initializeCodexApp(rpc *stdioRPC, capabilities *codexCapabilities) (*codexInitialization, error) {
	var init *codexInitialization
	request := struct {
		ClientInfo   map[string]string  `json:"clientInfo"`
		Capabilities *codexCapabilities `json:"capabilities,omitempty"`
	}{map[string]string{"name": codexClientName, "version": "0.1.0"}, capabilities}
	if err := rpc.call("initialize", request, &init, nil); err != nil {
		return nil, err
	}
	if init == nil {
		return nil, errors.New("Codex 未返回初始化结果")
	}
	if err := rpc.send.Encode(struct {
		Method string `json:"method"`
	}{"initialized"}); err != nil {
		return nil, fmt.Errorf("initialized: %w", err)
	}
	return init, nil
}

func listCodexThreads(rpc *stdioRPC, listing *workspaceListing, archived bool) error {
	request := struct {
		CWD      string  `json:"cwd,omitempty"`
		Limit    int     `json:"limit"`
		Archived bool    `json:"archived"`
		Cursor   *string `json:"cursor,omitempty"`
	}{CWD: listing.project, Limit: workspaceSessionLimit, Archived: archived}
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
			return err
		}
		if page.Data == nil {
			return errors.New("Codex thread/list 未返回会话数组")
		}
		for _, thread := range page.Data {
			session := listing.add(thread.CWD, thread.ID)
			if session == nil {
				continue
			}
			if validLabel(thread.Name, 512) {
				session.Title = thread.Name
			}
			// The wire timestamp must fit the RFC 3339 year range (0000–9999).
			if stamp := thread.UpdatedAt; stamp != nil && *stamp >= -62167219200 && *stamp <= 253402300799 {
				session.UpdatedAt = time.Unix(*stamp, 0).UTC().Format(time.RFC3339)
			}
			if listing.full() {
				return nil
			}
		}
		if page.NextCursor == nil {
			return nil
		}
		if _, ok := seenCursors[*page.NextCursor]; ok {
			return errors.New("Codex thread/list 返回重复分页游标")
		}
		seenCursors[*page.NextCursor] = struct{}{}
		request.Cursor = page.NextCursor
	}
}
