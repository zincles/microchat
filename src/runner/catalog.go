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
	"slices"
	"strings"
	"sync/atomic"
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
	dir      string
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

type catalogRefresh struct {
	action, agent, workspace, session, title string
	result                                   chan bool
}

// 发布成功是指服务端收到了包含本次变化的目录，不只是工作机已完成写入。
func (r catalogRefresh) reflected(agents []catalogAgent) bool {
	if r.action == "refresh_catalog" {
		return true
	}
	for _, agent := range agents {
		if agent.ID != r.agent || (agent.Status != "ready" && agent.Status != "not_shared") {
			continue
		}
		for _, workspace := range agent.Workspaces {
			if workspace.ID != r.workspace {
				continue
			}
			switch r.action {
			case "add_workspace":
				return true
			case "create", "rename":
				return slices.ContainsFunc(workspace.Sessions, func(session catalogSession) bool {
					return session.ID == r.session && session.Title == r.title
				})
			case "delete":
				// nil 表示枚举失败；空数组才表示原生工作区没有会话。
				return workspace.Sessions != nil && !slices.ContainsFunc(workspace.Sessions, func(session catalogSession) bool {
					return session.ID == r.session
				})
			default:
				return false
			}
		}
		return r.action == "remove_workspace" || r.action == "delete"
	}
	return false
}

func runCatalog(ctx context.Context, client *http.Client, header http.Header, endpoint string, ompProjects, codexProjects projectList, registered <-chan struct{}, local *atomic.Pointer[localCatalog], workspaces *runnerWorkspaces, refresh <-chan catalogRefresh) {
	select {
	case <-ctx.Done():
		return
	case <-registered:
	}
	ticker := time.NewTicker(catalogInterval)
	shareAll := len(ompProjects)+len(codexProjects) == 0
	defer ticker.Stop()
	var ompProblem, codexProblem, reportProblem string
	var refreshed catalogRefresh
	for ctx.Err() == nil {
		agents := make([]catalogAgent, 0, 2)
		omp, ompErr := discoverManagedAgent(ctx, "omp", "OMP", ompProjects, shareAll, workspaces, readOMPWorkspace)
		if omp != nil {
			agents = append(agents, *omp)
		}
		codex, codexErr := discoverManagedAgent(ctx, "codex", "Codex", codexProjects, shareAll, workspaces, readCodexWorkspace)
		if codex != nil {
			agents = append(agents, *codex)
		}
		if ctx.Err() != nil {
			return
		}
		logCatalogFailure("OMP 目录发现", ompErr, &ompProblem)
		logCatalogFailure("Codex 目录发现", codexErr, &codexProblem)
		local.Store(&localCatalog{agents: agents})
		payload, err := json.Marshal(struct {
			Agents              []catalogAgent `json:"agents"`
			WorkspaceManagement bool           `json:"workspace_management,omitempty"`
		}{agents, workspaces.enabled})
		if err == nil {
			err = requestHTTP(ctx, client, header, http.MethodPut, endpoint, payload)
		}
		if ctx.Err() != nil {
			return
		}
		logCatalogFailure("Runner 目录上报（不影响设备连接）", err, &reportProblem)
		if refreshed.result != nil {
			synced := err == nil && refreshed.reflected(agents)
			if refreshed.action == "refresh_catalog" {
				synced = synced && ompErr == nil && codexErr == nil
			}
			refreshed.result <- synced
		}
		refreshed = catalogRefresh{}
		select {
		case <-ctx.Done():
			return
		case <-registered:
		case refreshed = <-refresh:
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

func discoverAgent(ctx context.Context, id, name string, projects projectList, shareAll bool, namespace uuid.UUID, readWorkspace func(context.Context, string, *workspaceListing) error) (*catalogAgent, error) {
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
	if shareAll {
		listing := workspaceListing{namespace: namespace, workspaces: []catalogWorkspace{}}
		listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := readWorkspace(listCtx, executable, &listing); err != nil {
			return agent, err
		}
		agent.Status, agent.Workspaces = "ready", listing.workspaces
		return agent, nil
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
		workspace.ID, workspace.Name, workspace.dir = project.ID, project.Name, project.Dir
		if resolved, err := resolveProject(project.Dir); err != nil || resolved != project.Dir {
			failures = append(failures, fmt.Errorf("工作区 %q 的目录不再可用", project.Name))
			continue
		}
		workspaceCtx, cancel := context.WithTimeout(ctx, workspaceListTimeout)
		listing := workspaceListing{project: project.Dir, namespace: namespace}
		err := readWorkspace(workspaceCtx, executable, &listing)
		if workspaceCtx.Err() != nil {
			err = workspaceCtx.Err()
		}
		cancel()
		if err != nil {
			failures = append(failures, fmt.Errorf("工作区 %q: %w", project.Name, err))
			continue
		}
		workspace.Sessions = listing.sessions()
	}
	return agent, errors.Join(failures...)
}

func readOMPWorkspace(ctx context.Context, executable string, listing *workspaceListing) error {
	return runOMP(ctx, executable, false, func(acp *stdioRPC, _ string) error {
		init, err := initializeOMP(acp)
		if err != nil {
			return err
		}
		if init.AgentCapabilities.SessionCapabilities.List == nil {
			return errors.New("OMP 未声明 ACP session/list 支持")
		}
		return listOMPSessions(acp, listing)
	})
}

func listOMPSessions(acp *stdioRPC, listing *workspaceListing) error {
	request := struct {
		CWD    string  `json:"cwd,omitempty"`
		Cursor *string `json:"cursor,omitempty"`
	}{CWD: listing.project}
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
			return err
		}
		if page.Sessions == nil {
			return errors.New("OMP session/list 未返回会话数组")
		}
		for _, session := range page.Sessions {
			s := listing.add(session.CWD, session.ID)
			if s == nil {
				continue
			}
			if title := strings.TrimSpace(session.Title); validLabel(title, 512) {
				s.Title = title
			}
			if stamp := session.UpdatedAt; stamp != "" {
				if _, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
					s.UpdatedAt = stamp
				}
			}
			if listing.full() {
				return nil
			}
		}
		if page.NextCursor == nil {
			return nil
		}
		if _, ok := seenCursors[*page.NextCursor]; ok {
			return errors.New("OMP session/list 返回重复分页游标")
		}
		seenCursors[*page.NextCursor] = struct{}{}
		request.Cursor = page.NextCursor
	}
}
