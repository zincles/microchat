package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var errOMPLeaseHeld = errors.New("此 OMP 会话正被本机进程占用，请先在本机关闭会话")

func remoteOMP(ctx context.Context, binary, cwd string, req remoteRequest, ask askRemote, publish func(string)) (remoteView, error) {
	if resolved, err := resolveProject(cwd); err != nil || resolved != cwd {
		return remoteView{}, errors.New("OMP 工作区目录不再可用")
	}
	// 网页输入永远不是本机斜线命令或 Shell 快捷方式。
	prompt := strings.TrimLeftFunc(req.Prompt, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' })
	if strings.HasPrefix(prompt, "/") || strings.HasPrefix(prompt, "!") {
		return remoteView{}, errors.New("远程聊天不接受 OMP 命令")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		return remoteView{}, fmt.Errorf("定位 OMP 可执行文件: %w", err)
	}
	dir, err := os.MkdirTemp("", "microchat-omp-remote-")
	if err != nil {
		return remoteView{}, fmt.Errorf("创建 OMP 临时工作目录: %w", err)
	}
	defer os.RemoveAll(dir)

	switch req.Action {
	case "history":
		view, err := readOMPRemotePage(ctx, dir, cwd, req.SessionID, req.Before)
		view.Title = ""
		return view, err
	case "session_info":
		journal, err := findOMPJournal(ctx, dir, cwd, req.SessionID)
		if err != nil {
			return remoteView{}, err
		}
		defer journal.file.Close()
		turns, err := journal.userTurns(ctx)
		if err != nil {
			return remoteView{}, err
		}
		return remoteView{Info: &remoteSessionInfo{Turns: turns, UpdatedAt: formatWorkspaceTime(journal.info.ModTime())}}, nil
	case "rename":
		return renameOMP(ctx, binary, dir, cwd, req.SessionID, req.Title)
	case "delete":
		return remoteView{}, deleteOMP(ctx, binary, dir, cwd, req.SessionID)
	case "", "create":
	default:
		return remoteView{}, errors.New("不支持的 OMP 会话操作")
	}

	state := ompRemoteState{view: remoteView{SessionID: req.SessionID}}
	err = runStdioRPC(ctx, "OMP", binary, dir, []string{"acp"}, false, func(acp *stdioRPC) error {
		init, err := initializeOMP(acp)
		if err != nil {
			return err
		}
		if init.AgentCapabilities.SessionCapabilities.List == nil {
			return errors.New("OMP 未声明 ACP session/list 支持")
		}
		var config ompRemoteConfig
		params := map[string]any{"cwd": cwd, "mcpServers": []struct{}{}}
		if req.Action == "create" {
			if err := acp.call("session/new", params, &config, nil); err != nil {
				return err
			}
			if !validLabel(config.SessionID, 512) {
				return errors.New("OMP 未返回新会话 ID")
			}
			state.view.SessionID = config.SessionID
			state.setConfig(config.ConfigOptions)
			return nil
		}

		if _, err := findOMPTarget(acp, cwd, req.SessionID, nil); err != nil {
			return err
		}
		// resume 不回放历史，但仍可能修复未完成的轮次；读取配置前也要检查占用。
		if err := checkOMPLease(ctx, binary, dir, req.SessionID); err != nil {
			return err
		}
		acp.onRequest = func(method string, _ json.RawMessage, params json.RawMessage) (any, error) {
			if method != "session/request_permission" {
				return nil, errors.New("OMP 请求了未提供的客户端能力")
			}
			return askOMPPermission(req.SessionID, params, ask)
		}
		params["sessionId"] = req.SessionID
		if err := acp.call("session/resume", params, &config, state.notify); err != nil {
			return err
		}
		state.setConfig(config.ConfigOptions)
		if req.Model == "" && req.Thinking == "" && req.Prompt == "" {
			return nil
		}
		if err := checkOMPLease(ctx, binary, dir, req.SessionID); err != nil {
			return err
		}
		return updateOMP(acp, &state, dir, cwd, req, publish)
	})
	if errors.Is(err, errOMPLeaseHeld) && req.Action == "" && req.Prompt == "" && req.Model == "" && req.Thinking == "" {
		page, err := readOMPRemotePage(ctx, dir, cwd, req.SessionID, "")
		page.SessionID, page.ReadOnly = req.SessionID, true
		return page, err
	}
	if err != nil {
		return remoteView{}, err
	}
	page, err := readOMPRemotePage(ctx, dir, cwd, state.view.SessionID, "")
	if err != nil {
		return remoteView{}, err
	}
	state.view.Title, state.view.Messages, state.view.Before = page.Title, page.Messages, page.Before
	return state.view, nil
}

func readOMPRemotePage(ctx context.Context, dir, cwd, sessionID, before string) (remoteView, error) {
	journal, err := findOMPJournal(ctx, dir, cwd, sessionID)
	if err != nil {
		return remoteView{}, err
	}
	defer journal.file.Close()
	messages, next, err := journal.page(ctx, before)
	if err != nil {
		return remoteView{}, err
	}
	return remoteView{Title: journal.title, Messages: messages, Before: next}, nil
}

func updateOMP(acp *stdioRPC, state *ompRemoteState, dir, cwd string, req remoteRequest, publish func(string)) error {
	original, err := findOMPTarget(acp, cwd, req.SessionID, state.notify)
	if err != nil {
		return err
	}
	if original.Size <= 0 {
		return errors.New("OMP 未提供原会话的存档状态")
	}
	setConfig := func(id, value, label string, adopted func() bool) error {
		var config ompRemoteConfig
		if err := acp.call("session/set_config_option", map[string]string{
			"sessionId": req.SessionID, "configId": id, "value": value,
		}, &config, state.notify); err != nil {
			return err
		}
		state.setConfig(config.ConfigOptions)
		if !adopted() {
			return fmt.Errorf("OMP 未采用所选%s", label)
		}
		current, err := findOMPTarget(acp, cwd, req.SessionID, state.notify)
		if err != nil {
			return err
		}
		if current.Size <= 0 || current.Size == original.Size {
			return fmt.Errorf("无法确认%s变更保存到原 OMP 会话", label)
		}
		original = current
		return nil
	}
	if req.Model != "" {
		if !slices.ContainsFunc(state.view.Models, func(model remoteModel) bool { return model.ID == req.Model }) {
			return errors.New("所选模型不在当前 OMP 会话的可用模型中")
		}
		if state.view.Model != req.Model {
			if err := setConfig(state.modelConfig, req.Model, "模型", func() bool { return state.view.Model == req.Model }); err != nil {
				return err
			}
		}
	}
	if req.Thinking != "" {
		if !slices.ContainsFunc(state.view.ThinkingLevels, func(level remoteOption) bool { return level.ID == req.Thinking }) {
			return errors.New("所选思考档位不在当前 OMP 模型的可用档位中")
		}
		if state.view.Thinking != req.Thinking {
			if err := setConfig(state.thinkingConfig, req.Thinking, "思考档位", func() bool { return state.view.Thinking == req.Thinking }); err != nil {
				return err
			}
		}
	}
	if req.Prompt == "" {
		return nil
	}
	previousUser, err := ompLastUser(acp.ctx, dir, cwd, req.SessionID)
	if err != nil {
		return err
	}
	var turn struct {
		StopReason string `json:"stopReason"`
	}
	// ACP 消息分片只有会话身份；仅 prompt 调用期间允许转发。
	if err := acp.call("session/prompt", map[string]any{
		"sessionId": req.SessionID,
		"prompt":    []map[string]string{{"type": "text", "text": req.Prompt}},
	}, &turn, func(method string, params json.RawMessage) error {
		return state.notifyPrompt(method, params, publish)
	}); err != nil {
		return err
	}
	if turn.StopReason == "" || turn.StopReason == "cancelled" {
		return errors.New("OMP 提示未完成")
	}
	// OMP 遇到争写时可能保留 ACP 句柄，却把内容写进新存档；检查原会话。
	if _, err := findOMPTarget(acp, cwd, req.SessionID, state.notify); err != nil {
		return err
	}
	currentUser, err := ompLastUser(acp.ctx, dir, cwd, req.SessionID)
	if err != nil {
		return err
	}
	if currentUser == "" || currentUser == previousUser {
		return errors.New("无法确认消息保存到原 OMP 会话；请先在本机检查")
	}
	return nil
}

func checkOMPLease(ctx context.Context, binary, dir, sessionID string) error {
	cmd := exec.CommandContext(ctx, binary, "session", "lease", "--json", "--", sessionID)
	cmd.Dir = dir
	cmd.Env = agentEnv(cmd.Environ())
	out, err := cmd.Output()
	if err != nil {
		return errors.New("无法检查本机 OMP 会话占用状态")
	}
	var report struct{ Held, Unknown []string }
	if err := json.Unmarshal(out, &report); err != nil || report.Held == nil || report.Unknown == nil || len(report.Unknown) != 0 {
		return errors.New("无法确认本机 OMP 会话未被占用")
	}
	if len(report.Held) != 0 {
		return errOMPLeaseHeld
	}
	return nil
}

type ompTargetRevision struct {
	Size int64 `json:"size"`
}

var errOMPTargetMissing = errors.New("现有 OMP 会话不在此工作区")

func findOMPTarget(acp *stdioRPC, cwd, sessionID string, notify func(string, json.RawMessage) error) (ompTargetRevision, error) {
	params := map[string]string{"cwd": cwd}
	seen := make(map[string]struct{})
	for {
		var page struct {
			Sessions []struct {
				ID   string            `json:"sessionId"`
				CWD  string            `json:"cwd"`
				Meta ompTargetRevision `json:"_meta"`
			} `json:"sessions"`
			Next *string `json:"nextCursor"`
		}
		if err := acp.call("session/list", params, &page, notify); err != nil {
			return ompTargetRevision{}, err
		}
		if page.Sessions == nil {
			return ompTargetRevision{}, errors.New("OMP session/list 未返回会话数组")
		}
		for _, session := range page.Sessions {
			if session.ID == sessionID && session.CWD == cwd {
				return session.Meta, nil
			}
		}
		if page.Next == nil {
			return ompTargetRevision{}, errOMPTargetMissing
		}
		if _, ok := seen[*page.Next]; ok || *page.Next == "" {
			return ompTargetRevision{}, errors.New("OMP 返回无效的会话分页游标")
		}
		seen[*page.Next] = struct{}{}
		params["cursor"] = *page.Next
	}
}

type ompRemoteConfig struct {
	SessionID     string            `json:"sessionId"`
	ConfigOptions []ompConfigOption `json:"configOptions"`
}

type ompConfigOption struct {
	ID           string          `json:"id"`
	Category     string          `json:"category"`
	Type         string          `json:"type"`
	CurrentValue json.RawMessage `json:"currentValue"`
	Options      []struct {
		Value string `json:"value"`
		Name  string `json:"name"`
	} `json:"options"`
}

type ompRemoteState struct {
	view                        remoteView
	modelConfig, thinkingConfig string
}

func (s *ompRemoteState) setConfig(options []ompConfigOption) {
	s.view.Models, s.view.ThinkingLevels = nil, nil
	s.modelConfig, s.view.Model, s.thinkingConfig, s.view.Thinking = "", "", "", ""
	for _, option := range options {
		if option.Type != "select" || !validLabel(option.ID, 512) {
			continue
		}
		var current string
		_ = json.Unmarshal(option.CurrentValue, &current)
		switch option.Category {
		case "model":
			s.modelConfig = option.ID
			for _, choice := range option.Options {
				if validLabel(choice.Value, 512) && validLabel(choice.Name, 512) {
					s.view.Models = append(s.view.Models, remoteModel{ID: choice.Value, Name: choice.Name})
					if choice.Value == current {
						s.view.Model = current
					}
				}
			}
		case "thought_level":
			s.thinkingConfig = option.ID
			for _, choice := range option.Options {
				if validLabel(choice.Value, 512) && validLabel(choice.Name, 512) {
					s.view.ThinkingLevels = append(s.view.ThinkingLevels, remoteOption{ID: choice.Value, Label: choice.Name})
					if choice.Value == current {
						s.view.Thinking = current
					}
				}
			}
		}
	}
}

func (s *ompRemoteState) notify(method string, params json.RawMessage) error {
	return s.notifyPrompt(method, params, nil)
}

func (s *ompRemoteState) notifyPrompt(method string, params json.RawMessage, publish func(string)) error {
	if method != "session/update" {
		return nil
	}
	var n struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind string `json:"sessionUpdate"`
			ompRemoteConfig
		} `json:"update"`
	}
	if err := json.Unmarshal(params, &n); err != nil {
		return errors.New("OMP 返回无效的会话更新")
	}
	if n.SessionID != s.view.SessionID {
		return errors.New("OMP 返回了其他会话的更新")
	}
	if n.Update.Kind == "config_option_update" {
		s.setConfig(n.Update.ConfigOptions)
	} else if n.Update.Kind == "agent_message_chunk" && publish != nil {
		var chunk struct {
			Update struct {
				Content struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"update"`
		}
		if json.Unmarshal(params, &chunk) == nil && chunk.Update.Content.Type == "text" && chunk.Update.Content.Text != "" {
			publish(chunk.Update.Content.Text)
		}
	}
	return nil
}

func askOMPPermission(sessionID string, params json.RawMessage, ask askRemote) (any, error) {
	var req struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			Title string `json:"title"`
		} `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	if err := json.Unmarshal(params, &req); err != nil || req.SessionID != sessionID {
		return nil, errors.New("OMP 返回无效的工具授权请求")
	}
	cancel := map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
	if ask == nil || len(req.Options) == 0 || len(req.Options) > 12 {
		return cancel, nil
	}
	// The title is OMP's human-facing description. Do not forward raw arguments,
	// tool outputs, environment, files, or other structured tool data to the relay.
	approval := remoteApproval{ID: rand.Text(), Title: "OMP 请求工具授权", Detail: ompPermissionText(req.ToolCall.Title, 8192)}
	if approval.Detail == "" {
		return cancel, nil
	}
	for _, option := range req.Options {
		var label string
		switch option.Kind {
		case "allow_once":
			label = "允许一次"
		case "allow_always":
			label = "始终允许"
		case "reject_once":
			label = "拒绝一次"
		case "reject_always":
			label = "始终拒绝"
		default:
			return cancel, nil
		}
		if option.ID == "" {
			return cancel, nil
		}
		if native := ompPermissionText(option.Name, 220); native != "" {
			label += " · " + native
		}
		approval.Options = append(approval.Options, remoteOption{ID: rand.Text(), Label: label})
	}
	selected, err := ask(approval)
	if err != nil {
		return nil, err
	}
	for i, option := range approval.Options {
		if selected == option.ID {
			return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": req.Options[i].ID}}, nil
		}
	}
	return cancel, nil
}

func ompPermissionText(text string, limit int) string {
	var result strings.Builder
	for _, r := range text {
		if unicode.IsSpace(r) {
			r = ' '
		} else if !unicode.IsPrint(r) {
			continue
		}
		if result.Len()+utf8.RuneLen(r) > limit {
			break
		}
		result.WriteRune(r)
	}
	return strings.TrimSpace(result.String())
}
