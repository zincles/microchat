package server

import (
	"strings"
	"unicode"

	"microchat/internal/runner"
)

const (
	runnerHistoryTextMax     = 512 << 10
	runnerHistoryMessagesMax = 512
	runnerHistoryCursorMax   = 1024
	runnerDirectoryTokenMax  = 8192
	runnerDirectoryPageMax   = 48
	runnerDirectoryRootsMax  = 10
)

type runnerConversationRequest struct {
	Action      string `json:"action,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	Prompt      string `json:"prompt,omitempty"`
	Model       string `json:"model,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	Title       string `json:"title,omitempty"`
	Before      string `json:"before,omitempty"`
	Directory   string `json:"directory,omitempty"`
}

func (req runnerConversationRequest) valid() bool {
	for _, id := range [...]string{req.AgentID, req.WorkspaceID, req.SessionID} {
		if id != "" && !validRunnerControlLabel(id, 128) {
			return false
		}
	}
	workspace := req.AgentID != "" && req.WorkspaceID != ""
	session := workspace && req.SessionID != ""
	chatParams := req.Prompt != "" || req.Model != "" || req.Thinking != ""
	noParams := !chatParams && req.Title == "" && req.Before == "" && req.Directory == ""
	switch req.Action {
	case "":
		return session && req.Title == "" && req.Before == "" && req.Directory == "" &&
			len(req.Prompt) <= runnerConversationPromptMax && (req.Prompt == "" || strings.TrimSpace(req.Prompt) != "") &&
			validOptionalRunnerControlLabel(req.Model, 512) && validOptionalRunnerControlLabel(req.Thinking, 128)
	case "history":
		return session && !chatParams && req.Title == "" && req.Directory == "" && validRunnerHistoryCursor(req.Before)
	case "rename":
		return session && !chatParams && req.Before == "" && req.Directory == "" && validRunnerControlLabel(req.Title, 512)
	case "delete":
		return session && noParams
	case "refresh_catalog":
		return req.AgentID == "" && req.WorkspaceID == "" && req.SessionID == "" && noParams
	case "create", "remove_workspace":
		return workspace && req.SessionID == "" && noParams
	case "browse":
		return req.AgentID == "" && req.WorkspaceID == "" && req.SessionID == "" && !chatParams && req.Title == "" &&
			(req.Directory == "" || validRunnerDirectoryToken(req.Directory)) &&
			(req.Before == "" || (!req.browsesRoots() && validRunnerDirectoryToken(req.Before)))
	case "add_workspace":
		return req.AgentID != "" && req.WorkspaceID == "" && req.SessionID == "" && !chatParams && req.Title == "" &&
			req.Before == "" && !req.browsesRoots() && validRunnerDirectoryToken(req.Directory)
	default:
		return false
	}
}

func (req runnerConversationRequest) sendsPrompt() bool {
	return req.Action == "" && req.Prompt != ""
}

func (req runnerConversationRequest) browsesRoots() bool {
	return req.Directory == "" || req.Directory == "roots"
}

func (req runnerConversationRequest) catalogAgent(agents []runner.Agent) *runner.Agent {
	if req.AgentID == "omp" || req.AgentID == "codex" {
		for i := range agents {
			if agents[i].ID == req.AgentID {
				return &agents[i]
			}
		}
	}
	return nil
}

func (req runnerConversationRequest) sharedBy(entry *runnerConnection) bool {
	switch req.Action {
	case "refresh_catalog":
		return true // 设备级操作，尚未上报目录时也可以刷新。
	case "browse":
		return entry.canManageWorkspaces()
	case "add_workspace":
		return entry.canManageWorkspaces() && req.canManageAgent(entry.agents)
	case "remove_workspace":
		if !entry.canManageWorkspaces() {
			return false
		}
	}
	agent := req.catalogAgent(entry.agents)
	if agent == nil || agent.Status != "ready" {
		return false
	}
	for _, workspace := range agent.Workspaces {
		if workspace.ID != req.WorkspaceID {
			continue
		}
		if req.SessionID == "" {
			return true
		}
		for _, session := range workspace.Sessions {
			if session.ID == req.SessionID {
				return true
			}
		}
		return false
	}
	return false
}

func (req runnerConversationRequest) canManageAgent(agents []runner.Agent) bool {
	agent := req.catalogAgent(agents)
	return agent != nil && (agent.Status == "ready" || agent.Status == "not_shared")
}

type runnerConversationResult struct {
	Messages       []runnerConversationMessage `json:"messages,omitzero"`
	Models         []runnerConversationModel   `json:"models,omitzero"`
	Model          string                      `json:"model,omitempty"`
	Thinking       string                      `json:"thinking,omitempty"`
	ThinkingLevels []runnerThinkingOption      `json:"thinking_levels,omitempty"`
	SessionID      string                      `json:"session_id,omitempty"`
	Title          string                      `json:"title,omitempty"`
	Before         string                      `json:"before,omitempty"`
	Directory      *runnerDirectory            `json:"directory,omitempty"`
	SyncPending    bool                        `json:"sync_pending,omitempty"`
	ReadOnly       bool                        `json:"read_only,omitempty"`
}

type runnerConversationMessage struct {
	ID   string `json:"id,omitempty"`
	Role string `json:"role"`
	Text string `json:"text"`
}

type runnerConversationModel struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	ThinkingLevels []runnerThinkingOption `json:"thinking_levels,omitempty"`
}

type runnerThinkingOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type runnerDirectory struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	Parent  string                 `json:"parent,omitempty"`
	Entries []runnerDirectoryEntry `json:"entries"`
	Next    string                 `json:"next,omitempty"`
}

type runnerDirectoryEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (res runnerConversationResult) validFor(req runnerConversationRequest) bool {
	metadata := res.Model != "" || res.Thinking != "" || len(res.Models) != 0 || len(res.ThinkingLevels) != 0
	identity := res.SessionID != "" || res.Title != ""
	page := len(res.Messages) != 0 || res.Before != ""
	if res.ReadOnly && (req.Action != "" || req.Prompt != "" || req.Model != "" || req.Thinking != "" || metadata) {
		return false
	}
	if res.Directory != nil && req.Action != "browse" {
		return false
	}
	if res.SyncPending {
		switch req.Action {
		case "create", "rename", "add_workspace", "remove_workspace", "refresh_catalog", "delete":
		default:
			return false
		}
	}
	switch req.Action {
	case "browse":
		return !page && !metadata && !identity && res.Directory != nil && res.Directory.validFor(req)
	case "refresh_catalog", "delete":
		return !page && !metadata && !identity && res.Messages == nil && res.Models == nil && res.ThinkingLevels == nil
	case "add_workspace", "remove_workspace":
		return !page && !metadata && !identity
	case "rename":
		return !page && !metadata && res.SessionID == req.SessionID && validRunnerControlLabel(res.Title, 512)
	case "create":
		return !page && validRunnerControlLabel(res.SessionID, 128) && validOptionalRunnerControlLabel(res.Title, 512) && res.validModelMetadata()
	case "history":
		return !metadata && !identity && res.validPage(req.Before, true)
	case "":
		return (res.SessionID == "" || res.SessionID == req.SessionID) && validOptionalRunnerControlLabel(res.Title, 512) &&
			res.validModelMetadata() && res.validPage("", res.Before != "" || res.SessionID != "")
	default:
		return false
	}
}

func (res *runnerConversationResult) normalize(action string) {
	switch action {
	case "", "history":
		if res.Messages == nil {
			res.Messages = []runnerConversationMessage{}
		}
	default:
		res.Messages = nil
	}
	switch action {
	case "", "create":
		if res.Models == nil {
			res.Models = []runnerConversationModel{}
		}
	default:
		res.Models = nil
	}
}

func (res runnerConversationResult) validPage(requestCursor string, requireIDs bool) bool {
	if len(res.Messages) > runnerHistoryMessagesMax ||
		(res.Before != "" && (len(res.Messages) == 0 || res.Before == requestCursor || !validRunnerHistoryCursor(res.Before))) {
		return false
	}
	textBytes := 0
	var ids map[string]struct{}
	for _, msg := range res.Messages {
		textBytes += len(msg.Text)
		if textBytes > runnerHistoryTextMax || (msg.Role != "user" && msg.Role != "assistant") ||
			((requireIDs || msg.ID != "") && !validRunnerControlLabel(msg.ID, 128)) {
			return false
		}
		if msg.ID != "" {
			if ids == nil {
				ids = make(map[string]struct{}, len(res.Messages))
			}
			if _, exists := ids[msg.ID]; exists {
				return false
			}
			ids[msg.ID] = struct{}{}
		}
	}
	return true
}

func (res runnerConversationResult) validModelMetadata() bool {
	if !validOptionalRunnerControlLabel(res.Model, 512) || !validOptionalRunnerControlLabel(res.Thinking, 128) ||
		!validRunnerThinkingOptions(res.ThinkingLevels) {
		return false
	}
	for _, model := range res.Models {
		if !validRunnerControlLabel(model.ID, 512) || !validRunnerControlLabel(model.Name, 512) || !validRunnerThinkingOptions(model.ThinkingLevels) {
			return false
		}
	}
	return true
}

func validRunnerThinkingOptions(options []runnerThinkingOption) bool {
	if len(options) > 32 {
		return false
	}
	for i, opt := range options {
		if !validRunnerControlLabel(opt.ID, 128) || !validRunnerControlLabel(opt.Label, 512) {
			return false
		}
		for _, prev := range options[:i] {
			if prev.ID == opt.ID {
				return false
			}
		}
	}
	return true
}

func (d runnerDirectory) validFor(req runnerConversationRequest) bool {
	if !validRunnerDirectoryToken(d.ID) || !validRunnerControlLabel(d.Name, 255) || strings.Contains(d.Name, "/") ||
		(d.Parent != "" && (d.Parent == d.ID || !validRunnerDirectoryToken(d.Parent))) ||
		(d.Next != "" && (d.Next == req.Before || len(d.Entries) == 0 || !validRunnerDirectoryToken(d.Next))) ||
		d.Entries == nil || len(d.Entries) > runnerDirectoryPageMax {
		return false
	}
	if req.browsesRoots() && (d.ID != "roots" || d.Parent != "" || d.Next != "" || len(d.Entries) > runnerDirectoryRootsMax) {
		return false
	}
	if !req.browsesRoots() && d.ID != req.Directory {
		return false
	}
	for i, entry := range d.Entries {
		if !validRunnerDirectoryToken(entry.ID) || entry.ID == d.ID || entry.ID == "roots" ||
			!validRunnerControlLabel(entry.Name, 255) || strings.Contains(entry.Name, "/") || entry.Name == "." || entry.Name == ".." {
			return false
		}
		for _, prev := range d.Entries[:i] {
			if prev.ID == entry.ID {
				return false
			}
		}
	}
	return true
}

func validRunnerDirectoryToken(s string) bool {
	if s == "" || len(s) > runnerDirectoryTokenMax {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func validRunnerHistoryCursor(s string) bool {
	return s == "" || len(s) <= runnerHistoryCursorMax && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

func validOptionalRunnerControlLabel(s string, limit int) bool {
	return s == "" || validRunnerControlLabel(s, limit)
}
