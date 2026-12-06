package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"microchat/internal/runner"
)

const (
	runnerHistoryTextMax     = 512 << 10
	runnerHistoryMessagesMax = 512
	runnerHistoryCursorMax   = 1024
	runnerDirectoryTokenMax  = 8192
	runnerDirectoryPageMax   = 48
	runnerDirectoryRootsMax  = 10
	runnerWorkspacePathMax   = 4096
	runnerWorkspaceNameMax   = 255
	runnerWorkspaceTextMax   = 128 << 10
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
	FilePath    string `json:"file_path,omitempty"`

	invalidWire bool
}

func (req *runnerConversationRequest) UnmarshalJSON(data []byte) error {
	type request runnerConversationRequest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode((*request)(req)); err != nil {
		return err
	}
	const address = "action agent_id workspace_id session_id"
	var required, optional string
	switch req.Action {
	case "session_info":
		required = address
	case "workspace_files":
		required, optional = address, "file_path before"
	case "workspace_file":
		required = address + " file_path"
	default:
		return nil
	}
	req.invalidWire = !validRunnerWorkspaceUnicode(data) || runnerWorkspaceObject(data, required, optional) == nil
	return nil
}

func (req runnerConversationRequest) valid() bool {
	if req.invalidWire {
		return false
	}
	for _, id := range [...]string{req.AgentID, req.WorkspaceID, req.SessionID} {
		if id != "" && !validRunnerControlLabel(id, 128) {
			return false
		}
	}
	workspace := req.AgentID != "" && req.WorkspaceID != ""
	session := workspace && req.SessionID != ""
	chatParams := req.Prompt != "" || req.Model != "" || req.Thinking != ""
	noParams := !chatParams && req.Title == "" && req.Before == "" && req.Directory == ""
	if req.FilePath != "" && req.Action != "workspace_files" && req.Action != "workspace_file" {
		return false
	}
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
	case "session_info":
		return session && noParams
	case "workspace_files":
		return session && !chatParams && req.Title == "" && req.Directory == "" &&
			(req.FilePath == "" || validRunnerWorkspacePath(req.FilePath)) &&
			(req.Before == "" || validRunnerWorkspaceName(req.Before))
	case "workspace_file":
		return session && noParams && validRunnerWorkspacePath(req.FilePath)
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
	if req.workspaceRead() && req.SessionID == "" {
		return false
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

func (req runnerConversationRequest) workspaceRead() bool {
	return req.Action == "session_info" || req.Action == "workspace_files" || req.Action == "workspace_file"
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
	Info           *runnerSessionInfo          `json:"info,omitempty"`
	Files          *runnerWorkspaceFiles      `json:"files,omitempty"`
	File           *runnerWorkspaceFile       `json:"file,omitempty"`
}

type runnerSessionInfo struct {
	Path      string `json:"path"`
	Turns     int64  `json:"turns"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type runnerWorkspaceFiles struct {
	Path    string                 `json:"path"`
	Entries []runnerWorkspaceEntry `json:"entries"`
	Next    string                 `json:"next,omitempty"`
}

type runnerWorkspaceEntry struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Size      *int64 `json:"size,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type runnerWorkspaceFile struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Text      *string `json:"text,omitempty"`
	Truncated *bool   `json:"truncated,omitempty"`
}

func (res *runnerConversationResult) UnmarshalJSON(data []byte) error {
	type result runnerConversationResult
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode((*result)(res)); err != nil {
		return err
	}
	// 工作区读取只接受预定响应字段，连空的附加字段也不能转发。
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for key := range fields {
		switch strings.ToLower(key) {
		case "info", "files", "file":
			if !validRunnerWorkspaceUnicode(data) || !validRunnerWorkspaceEnvelope(data, key) {
				return errors.New("无效的 Runner 工作区结果")
			}
			return nil
		}
	}
	return nil
}

func validRunnerWorkspaceEnvelope(data []byte, key string) bool {
	fields := runnerWorkspaceObject(data, key, "")
	if fields == nil {
		return false
	}
	switch key {
	case "info":
		return runnerWorkspaceObject(fields[key], "path turns", "updated_at") != nil
	case "file":
		return runnerWorkspaceObject(fields[key], "path kind", "text truncated") != nil
	case "files":
		page := runnerWorkspaceObject(fields[key], "path entries", "next")
		var entries []json.RawMessage
		if page == nil || json.Unmarshal(page["entries"], &entries) != nil || len(entries) > runnerDirectoryPageMax {
			return false
		}
		for _, entry := range entries {
			if runnerWorkspaceObject(entry, "name kind", "size updated_at") == nil {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// JSON 解码会替换无效的 UTF-8 和孤立的 UTF-16 代理码点，工作区路径和预览须保留原值。
func validRunnerWorkspaceUnicode(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for i := bytes.IndexByte(data, '\\'); i >= 0; i = bytes.IndexByte(data, '\\') {
		data = data[i+1:]
		if len(data) < 5 || data[0] != 'u' {
			data = data[1:]
			continue
		}
		unit, _ := strconv.ParseUint(string(data[1:5]), 16, 16)
		data = data[5:]
		if unit < 0xd800 || unit > 0xdfff {
			continue
		}
		if unit >= 0xdc00 || len(data) < 6 || data[0] != '\\' || data[1] != 'u' {
			return false
		}
		low, _ := strconv.ParseUint(string(data[2:6]), 16, 16)
		if low < 0xdc00 || low > 0xdfff {
			return false
		}
		data = data[6:]
	}
	return true
}

// 对工作区读取结果按原始字段名检查，拒绝重复字段、null 和大小写别名。
func runnerWorkspaceObject(data []byte, required, optional string) map[string]json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(data))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return nil
	}
	requiredKeys := strings.Fields(required)
	optionalKeys := strings.Fields(optional)
	fields := make(map[string]json.RawMessage, len(requiredKeys)+len(optionalKeys))
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] != nil || (!slices.Contains(requiredKeys, key) && !slices.Contains(optionalKeys, key)) {
			return nil
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil || bytes.Equal(value, []byte("null")) {
			return nil
		}
		fields[key] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil
	}
	for _, key := range requiredKeys {
		if fields[key] == nil {
			return nil
		}
	}
	return fields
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
	if req.workspaceRead() {
		return res.validWorkspaceRead(req)
	}
	if res.Info != nil || res.Files != nil || res.File != nil {
		return false
	}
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

func (res runnerConversationResult) validWorkspaceRead(req runnerConversationRequest) bool {
	if res.Messages != nil || res.Models != nil || res.ThinkingLevels != nil || res.Model != "" || res.Thinking != "" ||
		res.SessionID != "" || res.Title != "" || res.Before != "" || res.Directory != nil || res.SyncPending || res.ReadOnly {
		return false
	}
	switch req.Action {
	case "session_info":
		return res.Files == nil && res.File == nil && res.Info != nil && res.Info.Turns >= 0 &&
			validRunnerWorkspaceInfoPath(res.Info.Path) && validRunnerWorkspaceTimestamp(res.Info.UpdatedAt)
	case "workspace_files":
		return res.Info == nil && res.File == nil && res.Files != nil && res.Files.validFor(req)
	case "workspace_file":
		return res.Info == nil && res.Files == nil && res.File != nil && res.File.validFor(req)
	default:
		return false
	}
}

func (files runnerWorkspaceFiles) validFor(req runnerConversationRequest) bool {
	if files.Path != req.FilePath || files.Entries == nil || len(files.Entries) > runnerDirectoryPageMax {
		return false
	}
	previous := req.Before
	nameBudget := runnerWorkspacePathMax - len(files.Path) - 1
	for _, entry := range files.Entries {
		if len(entry.Name) > nameBudget || entry.Name <= previous || !validRunnerWorkspaceName(entry.Name) ||
			!validRunnerWorkspaceTimestamp(entry.UpdatedAt) || (entry.Kind != "directory" && entry.Kind != "file") ||
			(entry.Size != nil && (entry.Kind != "file" || *entry.Size < 0)) {
			return false
		}
		previous = entry.Name
	}
	return files.Next == "" || len(files.Entries) == runnerDirectoryPageMax && files.Next == previous
}

func (file runnerWorkspaceFile) validFor(req runnerConversationRequest) bool {
	if file.Path != req.FilePath {
		return false
	}
	switch file.Kind {
	case "binary":
		return file.Text == nil && file.Truncated == nil
	case "text":
		return file.Text != nil && len(*file.Text) <= runnerWorkspaceTextMax && utf8.ValidString(*file.Text) &&
			strings.IndexFunc(*file.Text, func(r rune) bool {
				return unicode.IsControl(r) && r != '\t' && r != '\r' && r != '\n'
			}) < 0
	default:
		return false
	}
}

func validRunnerWorkspaceTimestamp(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > len("2006-01-02T15:04:05.999999999+07:00") {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value)
	return err == nil
}

func validRunnerWorkspaceInfoPath(value string) bool {
	if !utf8.ValidString(value) || !validRunnerControlLabel(value, runnerWorkspacePathMax) {
		return false
	}
	// 目录来自远端 Runner，不能按服务器本机的路径规则解析。
	return strings.HasPrefix(value, "/") || strings.HasPrefix(value, `\\`) || len(value) >= 3 &&
		(value[0] >= 'A' && value[0] <= 'Z' || value[0] >= 'a' && value[0] <= 'z') &&
		value[1] == ':' && (value[2] == '/' || value[2] == '\\')
}

func validRunnerWorkspacePath(value string) bool {
	if len(value) > runnerWorkspacePathMax {
		return false
	}
	for name := range strings.SplitSeq(value, "/") {
		if !validRunnerWorkspaceName(name) {
			return false
		}
	}
	return true
}

func validRunnerWorkspaceName(value string) bool {
	return value != "" && value != "." && value != ".." && len(value) <= runnerWorkspaceNameMax &&
		utf8.ValidString(value) && !strings.ContainsAny(value, `/\`) && strings.IndexFunc(value, unicode.IsControl) < 0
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
