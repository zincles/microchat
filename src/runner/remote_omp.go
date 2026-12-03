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

const ompHistoryBytes = 2 << 20

func remoteOMP(ctx context.Context, binary, cwd string, req remoteRequest, ask askRemote) (remoteView, error) {
	var history ompRemoteHistory
	if resolved, err := resolveProject(cwd); err != nil || resolved != cwd {
		return remoteView{}, errors.New("OMP 工作区目录不再可用")
	}
	// OMP interprets slash commands (including session operations) and shell shortcuts locally.
	if prompt := strings.TrimSpace(req.Prompt); strings.HasPrefix(prompt, "/") || strings.HasPrefix(prompt, "!") {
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

	history.view = remoteView{Messages: []remoteMessage{}, Models: []remoteModel{}}
	err = runStdioRPC(ctx, "OMP", binary, dir, []string{"acp"}, false, func(acp *stdioRPC) error {
		init, err := initializeOMP(acp)
		if err != nil {
			return err
		}
		if init.AgentCapabilities.SessionCapabilities.List == nil {
			return errors.New("OMP 未声明 ACP session/list 支持")
		}
		_, err = findOMPTarget(acp, cwd, req.SessionID, nil)
		if err != nil {
			return err
		}
		// OMP may repair an interrupted turn during load, even for a history request.
		if err := checkOMPLease(ctx, binary, dir, req.SessionID); err != nil {
			return err
		}
		notify := func(method string, params json.RawMessage) error {
			return history.notify(req.SessionID, method, params)
		}
		acp.onRequest = func(method string, _ json.RawMessage, params json.RawMessage) (any, error) {
			if method != "session/request_permission" {
				return nil, errors.New("OMP 请求了未提供的客户端能力")
			}
			return askOMPPermission(req.SessionID, params, ask)
		}
		var config ompRemoteConfig
		if err := acp.call("session/load", map[string]any{
			"sessionId": req.SessionID, "cwd": cwd, "mcpServers": []struct{}{},
		}, &config, notify); err != nil {
			return err
		}
		history.setConfig(config.ConfigOptions)
		if req.Model == "" && req.Prompt == "" {
			return nil
		}
		original, err := findOMPTarget(acp, cwd, req.SessionID, notify)
		if err != nil {
			return err
		}
		if original.Size <= 0 {
			return errors.New("OMP 未提供原会话的存档状态")
		}
		if err := checkOMPLease(ctx, binary, dir, req.SessionID); err != nil {
			return err
		}
		if req.Model != "" {
			if !slices.ContainsFunc(history.view.Models, func(model remoteModel) bool { return model.ID == req.Model }) {
				return errors.New("所选模型不在当前 OMP 会话的可用模型中")
			}
			if history.view.Model != req.Model {
				if err := acp.call("session/set_config_option", map[string]string{
					"sessionId": req.SessionID, "configId": history.modelConfig, "value": req.Model,
				}, &config, notify); err != nil {
					return err
				}
				history.setConfig(config.ConfigOptions)
				if history.view.Model != req.Model {
					return errors.New("OMP 未采用所选模型")
				}
				current, err := findOMPTarget(acp, cwd, req.SessionID, notify)
				if err != nil {
					return err
				}
				if current.Size <= 0 || current.Size == original.Size {
					return errors.New("无法确认模型变更保存到原 OMP 会话")
				}
				original = current
			}
		}
		if req.Prompt == "" {
			return nil
		}
		history.add("user", "", req.Prompt)
		history.flush()
		var turn struct {
			StopReason string `json:"stopReason"`
		}
		if err := acp.call("session/prompt", map[string]any{
			"sessionId": req.SessionID,
			"prompt":    []map[string]string{{"type": "text", "text": req.Prompt}},
		}, &turn, notify); err != nil {
			return err
		}
		if turn.StopReason == "" || turn.StopReason == "cancelled" {
			return errors.New("OMP 提示未完成")
		}
		// OMP can keep the original ACP handle after relocating a contended journal.
		// Check the record for the actual original saved ID rather than trusting that handle.
		current, err := findOMPTarget(acp, cwd, req.SessionID, notify)
		if err != nil {
			return err
		}
		if current.MessageCount <= original.MessageCount {
			return errors.New("无法确认消息保存到原 OMP 会话；请先在本机检查")
		}
		return nil
	})
	if err != nil {
		return remoteView{}, err
	}
	history.flush()
	return history.view, nil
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
		return errors.New("此 OMP 会话正被本机进程占用，请先在本机关闭会话")
	}
	return nil
}

type ompTargetRevision struct {
	MessageCount int64 `json:"messageCount"`
	Size         int64 `json:"size"`
}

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
		for _, session := range page.Sessions {
			if session.ID == sessionID && session.CWD == cwd {
				return session.Meta, nil
			}
		}
		if page.Next == nil {
			return ompTargetRevision{}, errors.New("现有 OMP 会话不在此工作区")
		}
		if _, ok := seen[*page.Next]; ok || *page.Next == "" {
			return ompTargetRevision{}, errors.New("OMP 返回无效的会话分页游标")
		}
		seen[*page.Next] = struct{}{}
		params["cursor"] = *page.Next
	}
}

type ompRemoteConfig struct {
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

type ompRemoteHistory struct {
	view        remoteView
	modelConfig string
	role, id    string
	text        strings.Builder
	bytes       int
}

func (h *ompRemoteHistory) setConfig(options []ompConfigOption) {
	h.view.Models = h.view.Models[:0]
	h.modelConfig, h.view.Model = "", ""
	for _, option := range options {
		if option.Category != "model" || option.Type != "select" || option.ID == "" {
			continue
		}
		h.modelConfig = option.ID
		var current string
		_ = json.Unmarshal(option.CurrentValue, &current)
		for _, choice := range option.Options {
			if validLabel(choice.Value, 512) && validLabel(choice.Name, 512) {
				h.view.Models = append(h.view.Models, remoteModel{ID: choice.Value, Name: choice.Name})
				if choice.Value == current {
					h.view.Model = current
				}
			}
		}
		return
	}
}

func (h *ompRemoteHistory) notify(sessionID, method string, params json.RawMessage) error {
	if method != "session/update" {
		return nil
	}
	var n struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string          `json:"sessionUpdate"`
			ID      string          `json:"messageId"`
			Content json.RawMessage `json:"content"`
			ompRemoteConfig
		} `json:"update"`
	}
	if err := json.Unmarshal(params, &n); err != nil {
		return errors.New("OMP 返回无效的会话更新")
	}
	if n.SessionID != sessionID {
		return errors.New("OMP 返回了其他会话的更新")
	}
	switch n.Update.Kind {
	case "config_option_update":
		h.setConfig(n.Update.ConfigOptions)
	case "user_message_chunk", "agent_message_chunk":
		var content struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(n.Update.Content, &content); err != nil {
			return errors.New("OMP 返回无效的消息内容")
		}
		if content.Type == "text" {
			role := "assistant"
			if n.Update.Kind == "user_message_chunk" {
				role = "user"
			}
			h.add(role, n.Update.ID, content.Text)
		}
	}
	return nil
}

func (h *ompRemoteHistory) add(role, id, text string) {
	if role != h.role || id != h.id {
		h.flush()
		h.role, h.id = role, id
	}
	if limit := ompHistoryBytes - h.text.Len(); len(text) > limit {
		for limit > 0 && !utf8.RuneStart(text[limit]) {
			limit--
		}
		text = text[:limit]
	}
	h.text.WriteString(text)
}

func (h *ompRemoteHistory) flush() {
	if h.text.Len() == 0 {
		return
	}
	text := h.text.String()
	h.bytes += len(text)
	n := 0
	for ; n < len(h.view.Messages) && (h.bytes > ompHistoryBytes || len(h.view.Messages)-n >= 4096); n++ {
		h.bytes -= len(h.view.Messages[n].Text)
	}
	clear(h.view.Messages[:n])
	h.view.Messages = append(h.view.Messages[n:], remoteMessage{Role: h.role, Text: text})
	h.text.Reset()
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
