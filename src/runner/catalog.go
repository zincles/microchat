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

	"github.com/google/uuid"
)

const (
	catalogInterval       = 30 * time.Second
	workspaceListTimeout  = 10 * time.Second
	workspaceLimit        = 10
	workspaceSessionLimit = 50
)

type catalogAgent struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	Status     string             `json:"status"`
	Workspaces []catalogWorkspace `json:"workspaces,omitzero"`
}

type catalogWorkspace struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Sessions []catalogSession `json:"sessions"`
}

type catalogSession struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type localProject struct {
	ID, Name, Dir string
}

type projectList []localProject

func (projects *projectList) add(dir string) error {
	resolved, err := resolveProject(dir)
	if err != nil {
		return err
	}
	for _, project := range *projects {
		if project.Dir == resolved {
			return nil
		}
	}
	if len(*projects) == workspaceLimit {
		return fmt.Errorf("每个代理最多共享 %d 个工作区", workspaceLimit)
	}
	name := filepath.Base(resolved)
	if filepath.Dir(resolved) == resolved || !validLabel(name, 255) {
		return errors.New("目录需要合法的工作区名称（不支持根目录）")
	}
	*projects = append(*projects, localProject{ID: uuid.NewString(), Name: name, Dir: resolved})
	return nil
}

func resolveProject(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("需要指定目录")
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
		return "", errors.New("工作区必须是目录")
	}
	return resolved, nil
}

func runCatalog(ctx context.Context, client *http.Client, header http.Header, endpoint string, ompProjects, codexProjects projectList, registered <-chan struct{}) {
	select {
	case <-ctx.Done():
		return
	case <-registered:
	}
	ticker := time.NewTicker(catalogInterval)
	defer ticker.Stop()
	var ompProblem, codexProblem, reportProblem string
	for ctx.Err() == nil {
		agents := make([]catalogAgent, 0, 2)
		omp, ompErr := discoverAgent(ctx, "omp", "OMP", ompProjects, readOMPWorkspace)
		if omp != nil {
			agents = append(agents, *omp)
		}
		codex, codexErr := discoverAgent(ctx, "codex", "Codex", codexProjects, readCodexWorkspace)
		if codex != nil {
			agents = append(agents, *codex)
		}
		if ctx.Err() != nil {
			return
		}
		logCatalogFailure("OMP 目录发现", ompErr, &ompProblem)
		logCatalogFailure("Codex 目录发现", codexErr, &codexProblem)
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

func discoverAgent(ctx context.Context, id, name string, projects projectList, readWorkspace func(context.Context, string, string) ([]catalogSession, error)) (*catalogAgent, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	executable, err := exec.LookPath(id)
	if errors.Is(err, exec.ErrNotFound) {
		return nil, nil
	}
	agent := &catalogAgent{ID: id, Name: name, Status: "unavailable"}
	if err != nil {
		return agent, fmt.Errorf("在 PATH 查找 %s: %w", name, err)
	}
	// PATH 可含相对目录；切换到临时工作目录前先固定可执行文件位置。
	executable, err = filepath.Abs(executable)
	if err != nil {
		return agent, fmt.Errorf("定位 %s 可执行文件: %w", name, err)
	}
	if len(projects) == 0 {
		agent.Status = "not_shared"
		return agent, nil
	}
	agent.Status = "ready"
	agent.Workspaces = make([]catalogWorkspace, len(projects))
	var failures []error
	for i, project := range projects {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		workspace := &agent.Workspaces[i]
		workspace.ID, workspace.Name = project.ID, project.Name
		if resolved, err := resolveProject(project.Dir); err != nil || resolved != project.Dir {
			failures = append(failures, fmt.Errorf("工作区 %q 的目录不再可用", project.Name))
			continue
		}
		workspaceCtx, cancel := context.WithTimeout(ctx, workspaceListTimeout)
		sessions, err := readWorkspace(workspaceCtx, executable, project.Dir)
		if workspaceCtx.Err() != nil {
			err = workspaceCtx.Err()
		}
		cancel()
		if err != nil {
			failures = append(failures, fmt.Errorf("工作区 %q: %w", project.Name, err))
			continue
		}
		workspace.Sessions = sessions
	}
	return agent, errors.Join(failures...)
}

func readOMPWorkspace(ctx context.Context, executable, project string) ([]catalogSession, error) {
	var sessions []catalogSession
	err := runOMP(ctx, executable, false, func(acp *stdioRPC, _ string) error {
		init, err := initializeOMP(acp)
		if err != nil {
			return err
		}
		if init.AgentCapabilities.SessionCapabilities.List == nil {
			return errors.New("OMP 未声明 ACP session/list 支持")
		}
		sessions, err = listOMPSessions(acp, project)
		return err
	})
	return sessions, err
}

func listOMPSessions(acp *stdioRPC, project string) ([]catalogSession, error) {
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
			if len(sessions) == workspaceSessionLimit {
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
