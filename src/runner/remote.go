package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	remotePollInterval = time.Second
	remoteJobTimeout   = 10 * time.Minute
	remoteResultLimit  = 4 << 20
	remotePageBytes    = 512 << 10
	remotePageMessages = 48
)

type remoteRequest struct {
	ID          string `json:"id"`
	Action      string `json:"action,omitempty"`
	AgentID     string `json:"agent_id"`
	WorkspaceID string `json:"workspace_id"`
	SessionID   string `json:"session_id"`
	Prompt      string `json:"prompt,omitempty"`
	Model       string `json:"model,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	Title       string `json:"title,omitempty"`
	Before      string `json:"before,omitempty"`
	Directory   string `json:"directory,omitempty"`
	FilePath    string `json:"file_path,omitempty"`
}

type remoteView struct {
	Messages       []remoteMessage       `json:"messages,omitzero"`
	Models         []remoteModel         `json:"models,omitzero"`
	Model          string                `json:"model,omitempty"`
	Thinking       string                `json:"thinking,omitempty"`
	ThinkingLevels []remoteOption        `json:"thinking_levels,omitempty"`
	SessionID      string                `json:"session_id,omitempty"`
	Title          string                `json:"title,omitempty"`
	Before         string                `json:"before,omitempty"`
	Directory      *remoteDirectory      `json:"directory,omitempty"`
	Info           *remoteSessionInfo     `json:"info,omitempty"`
	Files          *remoteWorkspaceFiles `json:"files,omitempty"`
	File           *remoteWorkspaceFile   `json:"file,omitempty"`
	SyncPending    bool                  `json:"sync_pending,omitempty"`
	ReadOnly       bool                  `json:"read_only,omitempty"`
}

type remoteMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
	ID   string `json:"id,omitempty"`
}

type remoteModel struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	ThinkingLevels []remoteOption `json:"thinking_levels,omitempty"`
}

type remoteApproval struct {
	ID      string         `json:"id"`
	Title   string         `json:"title"`
	Detail  string         `json:"detail,omitempty"`
	Options []remoteOption `json:"options"`
}

type remoteOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type askRemote func(remoteApproval) (string, error)

type localCatalog struct {
	agents []catalogAgent
}

func (c *localCatalog) locate(req remoteRequest) (string, error) {
	dir, _, err := c.locateSession(req)
	return dir, err
}

func (c *localCatalog) locateSession(req remoteRequest) (string, catalogSession, error) {
	if c != nil {
		for _, agent := range c.agents {
			if agent.ID != req.AgentID || agent.Status != "ready" {
				continue
			}
			for _, workspace := range agent.Workspaces {
				if workspace.ID != req.WorkspaceID {
					continue
				}
				var session catalogSession
				if req.Action != "create" {
					index := slices.IndexFunc(workspace.Sessions, func(s catalogSession) bool { return s.ID == req.SessionID })
					if index < 0 {
						continue
					}
					session = workspace.Sessions[index]
				}
				if dir, err := resolveProject(workspace.dir); err == nil && dir == workspace.dir {
					return dir, session, nil
				}
				return "", catalogSession{}, errors.New("本机工作区目录已移动或不可用")
			}
		}
	}
	return "", catalogSession{}, errors.New("会话不在本机当前分享的工作区目录中")
}

func runRemote(ctx context.Context, client *http.Client, header http.Header, endpoint *url.URL, catalog *atomic.Pointer[localCatalog], workspaces *runnerWorkspaces, refresh chan<- catalogRefresh) {
	ticker := time.NewTicker(remotePollInterval)
	defer ticker.Stop()
	var problem string
	for ctx.Err() == nil {
		if catalog.Load() != nil {
			var req remoteRequest
			code, err := remoteGet(ctx, client, header, endpoint.JoinPath("next").String(), &req)
			if err == nil && code == http.StatusOK {
				err = handleRemote(ctx, client, header, endpoint, catalog.Load(), workspaces, refresh, req)
			}
			if ctx.Err() != nil {
				return
			}
			logCatalogFailure("远程会话", err, &problem)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func handleRemote(ctx context.Context, client *http.Client, header http.Header, endpoint *url.URL, catalog *localCatalog, workspaces *runnerWorkspaces, refresh chan<- catalogRefresh, req remoteRequest) error {
	if id, err := uuid.Parse(req.ID); err != nil || req.ID != id.String() {
		return errors.New("无效的远程请求标识")
	}
	job := endpoint.JoinPath(req.ID)
	jobCtx, cancel := context.WithTimeout(ctx, remoteJobTimeout)
	defer cancel()
	var ask askRemote
	var publish func(string)
	if req.Action == "" && req.Prompt != "" {
		ask = func(approval remoteApproval) (string, error) {
			return askForRemoteApproval(jobCtx, client, header, job.JoinPath("approval").String(), approval)
		}
		publish = newRemoteStream(jobCtx, client, header, job.JoinPath("stream").String())
	}
	view, err := executeRemoteJob(jobCtx, catalog, workspaces, req, ask, publish)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil && req.changesCatalog() {
		syncCtx := ctx
		if req.Action == "refresh_catalog" {
			syncCtx = jobCtx
		}
		view.SyncPending = !publishCatalogNow(syncCtx, refresh, workspaces, req, view)
	}
	var response struct {
		Result any    `json:"result,omitempty"`
		Error  string `json:"error,omitempty"`
	}
	if err != nil {
		response.Error = strings.TrimSpace(err.Error())
		if response.Error == "" {
			response.Error = "本机 Agent 未完成请求"
		}
		if len(response.Error) > 4096 {
			end := 4096
			for !utf8.RuneStart(response.Error[end]) {
				end--
			}
			response.Error = response.Error[:end]
		}
		if jobCtx.Err() != nil {
			response.Error = "工作机会话操作超时；若发送过消息，请重新打开会话确认结果"
		}
	} else if req.Action == "refresh_catalog" || req.Action == "delete" {
		response.Result = struct {
			SyncPending bool `json:"sync_pending,omitempty"`
		}{view.SyncPending}
	} else if req.Action == "session_info" || req.Action == "workspace_files" || req.Action == "workspace_file" {
		response.Result = &view
	} else {
		if view.Messages == nil {
			view.Messages = []remoteMessage{}
		}
		if view.Models == nil {
			view.Models = []remoteModel{}
		}
		response.Result = &view
	}
	payload, err := json.Marshal(response)
	if err != nil {
		return err
	}
	if len(payload) > remoteResultLimit {
		payload = []byte(`{"error":"原生会话返回的数据超过上限，请在工作机查看完整结果"}`)
	}
	return requestHTTP(ctx, client, header, http.MethodPut, job.JoinPath("result").String(), payload)
}

func (req remoteRequest) changesCatalog() bool {
	switch req.Action {
	case "create", "rename", "add_workspace", "remove_workspace", "refresh_catalog", "delete":
		return true
	default:
		return false
	}
}

func publishCatalogNow(ctx context.Context, refresh chan<- catalogRefresh, w *runnerWorkspaces, req remoteRequest, view remoteView) bool {
	if req.Action != "refresh_catalog" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
	}
	expected := catalogRefresh{action: req.Action, agent: req.AgentID, workspace: req.WorkspaceID, session: view.SessionID, title: view.Title, result: make(chan bool, 1)}
	if req.Action == "delete" {
		expected.session = req.SessionID
	}
	if req.Action == "add_workspace" {
		loc, err := w.decodeDirectory(req.Directory, false)
		if err != nil {
			return false
		}
		path := filepath.Join(w.roots[loc.Root].path, loc.Relative)
		expected.workspace = uuid.NewSHA1(w.namespace, []byte(path)).String()
	}
	select {
	case refresh <- expected:
	case <-ctx.Done():
		return false
	}
	select {
	case synced := <-expected.result:
		return synced
	case <-ctx.Done():
		return false
	}
}

func executeRemoteJob(ctx context.Context, catalog *localCatalog, workspaces *runnerWorkspaces, req remoteRequest, ask askRemote, publish func(string)) (remoteView, error) {
	if req.FilePath != "" && req.Action != "workspace_files" && req.Action != "workspace_file" {
		return remoteView{}, errors.New("Runner 操作不接受文件路径")
	}
	switch req.Action {
	case "session_info", "workspace_files", "workspace_file":
		return executeWorkspaceRead(ctx, catalog, req)
	case "refresh_catalog", "delete":
		if req.Prompt != "" || req.Model != "" || req.Thinking != "" || req.Title != "" || req.Before != "" || req.Directory != "" {
			return remoteView{}, errors.New("Runner 操作携带了多余的参数")
		}
		if req.Action == "refresh_catalog" {
			if req.AgentID != "" || req.WorkspaceID != "" || req.SessionID != "" {
				return remoteView{}, errors.New("刷新设备目录不接受会话定位参数")
			}
			return remoteView{}, nil
		}
		if !validLabel(req.SessionID, 128) || req.AgentID == "" || req.WorkspaceID == "" {
			return remoteView{}, errors.New("删除会话需要原生会话与工作区标识")
		}
		return runNativeConversation(ctx, catalog, req, nil, nil)
	case "browse":
		directory, err := workspaces.browse(ctx, req.Directory, req.Before)
		return remoteView{Directory: directory}, err
	case "add_workspace", "remove_workspace":
		return remoteView{}, workspaces.change(catalog, req)
	case "", "create", "rename", "history":
		return runNativeConversation(ctx, catalog, req, ask, publish)
	default:
		return remoteView{}, errors.New("不支持的 Runner 操作")
	}
}

func runNativeConversation(ctx context.Context, catalog *localCatalog, req remoteRequest, ask askRemote, publish func(string)) (remoteView, error) {
	dir, err := catalog.locate(req)
	if err != nil {
		return remoteView{}, err
	}
	return runNativeConversationInWorkspace(ctx, dir, req, ask, publish)
}

func runNativeConversationInWorkspace(ctx context.Context, dir string, req remoteRequest, ask askRemote, publish func(string)) (remoteView, error) {
	var run func(context.Context, string, string, remoteRequest, askRemote, func(string)) (remoteView, error)
	switch req.AgentID {
	case "omp":
		run = remoteOMP
	case "codex":
		run = remoteCodex
	default:
		return remoteView{}, errors.New("工作机不支持这个 Agent 的续聊协议")
	}
	binary, err := exec.LookPath(req.AgentID)
	if err != nil {
		return remoteView{}, errors.New("工作机上找不到 Agent")
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return remoteView{}, errors.New("无法确定工作机上的 Agent 路径")
	}
	return run(ctx, binary, dir, req, ask, publish)
}

func askForRemoteApproval(ctx context.Context, client *http.Client, header http.Header, endpoint string, approval remoteApproval) (string, error) {
	payload, err := json.Marshal(approval)
	if err != nil {
		return "", err
	}
	if err := requestHTTP(ctx, client, header, http.MethodPut, endpoint, payload); err != nil {
		return "", fmt.Errorf("提交本机审批请求: %w", err)
	}
	ticker := time.NewTicker(remotePollInterval)
	defer ticker.Stop()
	for {
		var decision struct {
			ID       string `json:"id"`
			OptionID string `json:"option_id"`
		}
		code, err := remoteGet(ctx, client, header, endpoint, &decision)
		if err != nil {
			return "", fmt.Errorf("读取本机审批回执: %w", err)
		}
		if code == http.StatusOK {
			if decision.ID != approval.ID || !slices.ContainsFunc(approval.Options, func(option remoteOption) bool { return option.ID == decision.OptionID }) {
				return "", errors.New("审批回执与本机请求不匹配")
			}
			return decision.OptionID, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}

func remoteGet(ctx context.Context, client *http.Client, header http.Header, endpoint string, into any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	req.Header = header.Clone()
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNoContent:
		return res.StatusCode, nil
	case http.StatusOK:
		data, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
		if err == nil && len(data) > 1<<20 {
			err = errors.New("远程请求超出大小限制")
		}
		if err == nil {
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.DisallowUnknownFields()
			err = dec.Decode(into)
		}
		return res.StatusCode, err
	default:
		return res.StatusCode, fmt.Errorf("服务器返回 HTTP %d", res.StatusCode)
	}
}
