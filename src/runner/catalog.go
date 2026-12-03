package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	catalogInterval = 30 * time.Second
	ompListTimeout  = 10 * time.Second
	catalogLimit    = 1000
)

type catalogAgent struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Status   string           `json:"status"`
	Sessions []catalogSession `json:"sessions,omitzero"`
}

type catalogSession struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func resolveOMPProject(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("-omp-project 需要指定目录")
	}
	// 先按文件系统语义处理符号链接，不能先用 Abs 消掉链接后的 ..。
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(resolved) {
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return "", err
		}
		resolved, err = filepath.EvalSymlinks(resolved)
		if err != nil {
			return "", err
		}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("-omp-project 必须指定目录")
	}
	return resolved, nil
}

func runCatalog(ctx context.Context, client *http.Client, header http.Header, endpoint, project string, registered <-chan struct{}) {
	select {
	case <-ctx.Done():
		return
	case <-registered:
	}
	ticker := time.NewTicker(catalogInterval)
	defer ticker.Stop()
	var discoveryProblem, reportProblem string
	for ctx.Err() == nil {
		agents, err := discoverOMP(ctx, project)
		if ctx.Err() != nil {
			return
		}
		logCatalogFailure("OMP 目录发现", err, &discoveryProblem)
		payload, err := json.Marshal(struct {
			Agents []catalogAgent `json:"agents"`
		}{agents})
		if err == nil {
			err = requestHTTP(ctx, client, header, http.MethodPut, endpoint, payload)
		}
		if ctx.Err() != nil {
			return
		}
		logCatalogFailure("Runner 目录上报（不影响设备连接）", err, &reportProblem)
		select {
		case <-ctx.Done():
			return
		case <-registered:
		case <-ticker.C:
		}
	}
}

func signalRegistration(registered chan<- struct{}) {
	select {
	case registered <- struct{}{}:
	default:
	}
}

func logCatalogFailure(action string, err error, previous *string) {
	if err == nil {
		*previous = ""
		return
	}
	if message := err.Error(); message != *previous {
		log.Printf("%s失败: %s", action, message)
		*previous = message
	}
}

func discoverOMP(ctx context.Context, project string) ([]catalogAgent, error) {
	executable, err := exec.LookPath("omp")
	if errors.Is(err, exec.ErrNotFound) {
		return []catalogAgent{}, nil
	}
	agents := []catalogAgent{{ID: "omp", Name: "OMP", Status: "unavailable"}}
	if err != nil {
		return agents, fmt.Errorf("在 PATH 查找 OMP: %w", err)
	}
	// PATH 可含相对目录；切换到临时工作目录前先固定可执行文件位置。
	executable, err = filepath.Abs(executable)
	if err != nil {
		return agents, fmt.Errorf("定位 OMP 可执行文件: %w", err)
	}
	if project != "" {
		if resolved, err := resolveOMPProject(project); err != nil || resolved != project {
			return agents, errors.New("-omp-project 指定的目录不再可用")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, ompListTimeout)
	defer cancel()
	var sessions []catalogSession
	err = runOMP(ctx, executable, false, func(acp *ompACP, _ string) error {
		init, err := acp.initialize()
		if err != nil {
			return err
		}
		if init.AgentCapabilities.SessionCapabilities.List == nil {
			return errors.New("OMP 未声明 ACP session/list 支持")
		}
		if project != "" {
			sessions, err = listOMPSessions(acp, project)
		}
		return err
	})
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return agents, err
	}
	if project == "" {
		agents[0].Status = "not_shared"
	} else {
		agents[0].Status = "ready"
		agents[0].Sessions = sessions
	}
	return agents, nil
}

func listOMPSessions(acp *ompACP, project string) ([]catalogSession, error) {
	request := struct {
		CWD    string  `json:"cwd"`
		Cursor *string `json:"cursor,omitempty"`
	}{CWD: project}
	sessions := make([]catalogSession, 0)
	seenIDs := make(map[string]struct{})
	seenCursors := make(map[string]struct{})
	for {
		var page struct {
			Sessions []struct {
				CWD       string `json:"cwd"`
				ID        string `json:"sessionId"`
				Title     string `json:"title"`
				UpdatedAt string `json:"updatedAt"`
			} `json:"sessions"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := acp.call("session/list", request, &page, nil); err != nil {
			return nil, err
		}
		if page.Sessions == nil {
			return nil, errors.New("OMP session/list 未返回会话数组")
		}
		for _, session := range page.Sessions {
			// OMP 按精确路径检索。本地再次验证；既不接受子目录，也不接受以别名保存的路径。
			if session.CWD != project || !validLabel(session.ID, 128) {
				continue
			}
			if _, ok := seenIDs[session.ID]; ok {
				continue
			}
			seenIDs[session.ID] = struct{}{}
			s := catalogSession{ID: session.ID}
			if title := session.Title; validLabel(title, 512) {
				s.Title = title
			}
			if stamp := session.UpdatedAt; stamp != "" {
				if _, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
					s.UpdatedAt = stamp
				}
			}
			sessions = append(sessions, s)
			if len(sessions) == catalogLimit {
				return sessions, nil
			}
		}
		if page.NextCursor == nil {
			return sessions, nil
		}
		if _, ok := seenCursors[*page.NextCursor]; ok {
			return nil, errors.New("OMP session/list 返回重复分页游标")
		}
		seenCursors[*page.NextCursor] = struct{}{}
		request.Cursor = page.NextCursor
	}
}
