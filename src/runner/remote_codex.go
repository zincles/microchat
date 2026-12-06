package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type codexThread struct {
	ID           string `json:"id"`
	CWD          string `json:"cwd"`
	Path         string `json:"path"`
	Name         string `json:"name"`
	Originator   string `json:"originator"`
	Preview      string `json:"preview"`
	Model        string `json:"model"`
	Thinking     string `json:"reasoningEffort"`
	Provider     string `json:"modelProvider"`
	HistoryMode  string `json:"historyMode"`
	UpdatedAt    int64  `json:"updatedAt"`
	Ephemeral    bool   `json:"ephemeral"`
	CanSendInput *bool  `json:"canAcceptDirectInput"`
	Status       struct {
		Type string `json:"type"`
	} `json:"status"`
}

// 原生历史按单项读取；单项工具输出也可能超过通用 RPC 帧上限。
const codexRemoteFrameLimit = 256 << 20

func remoteCodex(ctx context.Context, binary, cwd string, req remoteRequest, ask askRemote, publish func(string)) (view remoteView, err error) {
	dir := cwd
	if req.Prompt == "" && req.Action != "create" {
		// 已移动的工作区仍能通过原生目录读取其历史；发消息必须使用现存目录。
		if _, statErr := os.Stat(cwd); errors.Is(statErr, os.ErrNotExist) {
			dir, err = os.MkdirTemp("", "microchat-codex-")
			if err != nil {
				return view, fmt.Errorf("创建 Codex 临时工作目录: %w", err)
			}
			defer os.RemoveAll(dir)
		}
	}
	err = runStdioRPC(ctx, "Codex", binary, dir, []string{"app-server", "--stdio"}, false, func(rpc *stdioRPC) error {
		rpc.frames.Buffer(nil, codexRemoteFrameLimit)
		view, err = readOrSendCodex(rpc, cwd, req, ask, publish)
		return err
	})
	return view, err
}

type codexLoadedThread struct {
	Thread   codexThread `json:"thread"`
	CWD      string      `json:"cwd"`
	Model    string      `json:"model"`
	Thinking string      `json:"reasoningEffort"`
	Provider string      `json:"modelProvider"`
}

const codexNewThreadTitle = "新会话"

func readOrSendCodex(rpc *stdioRPC, cwd string, req remoteRequest, ask askRemote, publish func(string)) (remoteView, error) {
	if err := initializeCodexClient(rpc, &codexCapabilities{ExperimentalAPI: true, RequiredHumanApproval: true}); err != nil {
		return remoteView{}, err
	}
	if req.Action == "create" {
		return createRemoteCodexThread(rpc, cwd)
	}
	thread, err := readCodexThread(rpc, req.SessionID, cwd)
	if err != nil {
		return remoteView{}, err
	}
	switch req.Action {
	case "history":
		messages, before, err := remoteCodexHistory(rpc, thread, req.Before)
		return remoteView{Messages: messages, Before: before}, err
	case "session_info":
		turns, err := codexUserTurns(rpc, thread)
		if err != nil {
			return remoteView{}, err
		}
		info := &remoteSessionInfo{Turns: turns}
		if thread.UpdatedAt > 0 {
			info.UpdatedAt = formatWorkspaceTime(time.Unix(thread.UpdatedAt, 0))
		}
		return remoteView{Info: info}, nil
	case "rename":
		if err := setCodexThreadName(rpc, thread.ID, req.Title); err != nil {
			return remoteView{}, err
		}
		thread, err := readCodexThread(rpc, thread.ID, cwd)
		if err != nil {
			return remoteView{}, err
		}
		if thread.Name != req.Title {
			return remoteView{}, errors.New("Codex 未确认会话的新名称")
		}
		return remoteView{SessionID: thread.ID, Title: thread.Name}, nil
	case "delete":
		return remoteView{}, deleteCodexThread(rpc, thread, cwd)
	case "":
	default:
		return remoteView{}, errors.New("未知的 Codex 会话操作")
	}

	modelList, err := listRemoteCodexModels(rpc, thread.Provider)
	if err != nil {
		return remoteView{}, err
	}
	if req.Model != "" || thread.Model != "" {
		if err := validateCodexSelection(modelList.items, thread.Model, req); err != nil {
			return remoteView{}, err
		}
	}
	model, thinking := thread.Model, thread.Thinking
	if model == "" {
		model = modelList.defaultModel
	}
	if req.Prompt != "" || req.Model != "" || req.Thinking != "" {
		resumed, err := resumeRemoteCodexThread(rpc, thread, cwd)
		if err != nil {
			return remoteView{}, err
		}
		model, thinking = resumed.Model, resumed.Thinking
		if resumed.Provider != thread.Provider {
			modelList, err = listRemoteCodexModels(rpc, resumed.Provider)
			if err != nil {
				return remoteView{}, err
			}
		}
		if err := validateCodexSelection(modelList.items, model, req); err != nil {
			return remoteView{}, err
		}
		deferred := false
		if req.Prompt != "" {
			if err := sendCodexTurn(rpc, req, ask, publish); err != nil {
				return remoteView{}, err
			}
		} else {
			err := rpc.call("thread/settings/update", struct {
				ThreadID string `json:"threadId"`
				Model    string `json:"model,omitempty"`
				Thinking string `json:"effort,omitempty"`
			}{thread.ID, req.Model, req.Thinking}, &struct{}{}, nil)
			deferred = codexMethodUnavailable(err, "thread/settings/update")
			if err != nil && !deferred {
				return remoteView{}, err
			}
		}
		thread, err = readCodexThread(rpc, thread.ID, cwd)
		if err != nil {
			return remoteView{}, wrapCodexHistoryError(req, err)
		}
		if thread.Model != "" {
			model = thread.Model
		} else if req.Prompt != "" && req.Model != "" {
			model = req.Model
		}
		thinking = thread.Thinking
		if thinking == "" && req.Prompt != "" {
			thinking = req.Thinking
		}
		if deferred {
			// 旧版只返回已核验的选择，待首次发送时交给 turn/start。
			if req.Model != "" {
				model = req.Model
			}
			if req.Thinking != "" {
				thinking = req.Thinking
			}
		}
	}
	view := remoteCodexMetadata(thread, modelList.items, model, thinking)
	view.Messages, view.Before, err = remoteCodexHistory(rpc, thread, "")
	return view, wrapCodexHistoryError(req, err)
}

func codexMethodUnavailable(err error, method string) bool {
	return err != nil && err.Error() == method+": RPC 错误 -32601"
}

func wrapCodexHistoryError(req remoteRequest, err error) error {
	if err != nil && req.Prompt != "" {
		return fmt.Errorf("Codex 已完成此轮，但读取新历史失败: %w", err)
	}
	return err
}

func createRemoteCodexThread(rpc *stdioRPC, cwd string) (remoteView, error) {
	var started codexLoadedThread
	// 不修改现有的工作区信任、工具、沙箱、审批或 Provider 配置。
	if err := rpc.call("thread/start", struct {
		CWD         string `json:"cwd"`
		HistoryMode string `json:"historyMode"`
		Ephemeral   bool   `json:"ephemeral"`
	}{cwd, "paginated", false}, &started, nil); err != nil {
		return remoteView{}, err
	}
	thread := started.Thread
	if !validLabel(thread.ID, 128) || !thread.inWorkspace(thread.ID, cwd) || !codexCWDMatches(started.CWD, cwd) {
		return remoteView{}, errors.New("Codex 新会话不在指定工作区")
	}
	models, err := listRemoteCodexModels(rpc, started.Provider)
	if err != nil {
		return remoteView{}, err
	}
	// Codex 延迟落盘。设置原生名称会持久化空会话，不发占位消息。
	if err := setCodexThreadName(rpc, thread.ID, codexNewThreadTitle); err != nil {
		return remoteView{}, err
	}
	thread, err = readCodexThread(rpc, thread.ID, cwd)
	if err != nil {
		return remoteView{}, err
	}
	if thread.Name != codexNewThreadTitle || !filepath.IsAbs(thread.Path) {
		return remoteView{}, errors.New("Codex 未确认空会话已持久化")
	}
	if info, err := os.Stat(thread.Path); err != nil || !info.Mode().IsRegular() {
		return remoteView{}, errors.New("Codex 未在本机保存空会话")
	}
	view := remoteCodexMetadata(thread, models.items, started.Model, started.Thinking)
	view.Messages = []remoteMessage{}
	return view, nil
}

func setCodexThreadName(rpc *stdioRPC, id, title string) error {
	return rpc.call("thread/name/set", struct {
		ThreadID string `json:"threadId"`
		Name     string `json:"name"`
	}{id, title}, &struct{}{}, nil)
}

func resumeRemoteCodexThread(rpc *stdioRPC, thread codexThread, cwd string) (codexLoadedThread, error) {
	var resumed codexLoadedThread
	if thread.Status.Type == "active" {
		return resumed, errors.New("Codex 会话已有进行中的一轮")
	}
	if err := rpc.call("thread/resume", struct {
		ThreadID     string `json:"threadId"`
		ExcludeTurns bool   `json:"excludeTurns"`
	}{thread.ID, true}, &resumed, nil); err != nil {
		return resumed, err
	}
	if !resumed.Thread.inWorkspace(thread.ID, cwd) || !codexCWDMatches(resumed.CWD, cwd) {
		return resumed, errors.New("Codex 恢复的会话不在指定工作区")
	}
	if resumed.Thread.Status.Type == "active" || (resumed.Thread.CanSendInput != nil && !*resumed.Thread.CanSendInput) {
		return resumed, errors.New("Codex 会话目前不接受网页输入")
	}
	return resumed, nil
}

func remoteCodexMetadata(thread codexThread, models []remoteModel, model, thinking string) remoteView {
	view := remoteView{SessionID: thread.ID, Models: models}
	if validLabel(thread.Name, 512) {
		view.Title = thread.Name
	}
	if validLabel(model, 512) {
		view.Model = model
	}
	if validLabel(thinking, 512) {
		view.Thinking = thinking
	}
	for _, item := range models {
		if item.ID == view.Model {
			view.ThinkingLevels = item.ThinkingLevels
			break
		}
	}
	return view
}

func codexCWDMatches(found, expected string) bool {
	return filepath.IsAbs(found) && filepath.IsAbs(expected) && filepath.Clean(found) == filepath.Clean(expected)
}

func (thread codexThread) inWorkspace(id, cwd string) bool {
	return thread.ID == id && id != "" && !thread.Ephemeral && codexCWDMatches(thread.CWD, cwd)
}

func readCodexThread(rpc *stdioRPC, id, cwd string) (codexThread, error) {
	var response struct {
		Thread codexThread `json:"thread"`
	}
	if err := rpc.call("thread/read", struct {
		ThreadID     string `json:"threadId"`
		IncludeTurns bool   `json:"includeTurns"`
	}{id, false}, &response, nil); err != nil {
		return codexThread{}, err
	}
	if !response.Thread.inWorkspace(id, cwd) {
		return codexThread{}, errors.New("Codex 会话不在指定工作区")
	}
	return response.Thread, nil
}

type codexModelListing struct {
	items        []remoteModel
	defaultModel string
}

func listRemoteCodexModels(rpc *stdioRPC, provider string) (codexModelListing, error) {
	models := codexModelListing{items: []remoteModel{}}
	seen := make(map[string]struct{})
	var cursor *string
	for {
		var response struct {
			Data []struct {
				Model       string `json:"model"`
				DisplayName string `json:"displayName"`
				IsDefault   bool   `json:"isDefault"`
				Efforts     []struct {
					ID string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
			} `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := rpc.call("model/list", struct {
			Provider string  `json:"modelProvider,omitempty"`
			Cursor   *string `json:"cursor,omitempty"`
			Limit    int     `json:"limit"`
		}{provider, cursor, 100}, &response, nil); err != nil {
			return codexModelListing{}, err
		}
		if response.Data == nil {
			return codexModelListing{}, errors.New("Codex model/list 未返回模型数组")
		}
		for _, model := range response.Data {
			// turn/start 使用 model 字段中的实际标识，不使用展示 ID。
			if !validLabel(model.Model, 512) {
				continue
			}
			name := model.DisplayName
			if !validLabel(name, 512) {
				name = model.Model
			}
			option := remoteModel{ID: model.Model, Name: name}
			for _, effort := range model.Efforts {
				if validLabel(effort.ID, 512) && !slices.ContainsFunc(option.ThinkingLevels, func(o remoteOption) bool { return o.ID == effort.ID }) {
					option.ThinkingLevels = append(option.ThinkingLevels, remoteOption{ID: effort.ID, Label: effort.ID})
				}
			}
			models.items = append(models.items, option)
			if model.IsDefault && models.defaultModel == "" {
				models.defaultModel = option.ID
			}
		}
		if response.NextCursor == nil {
			break
		}
		cursor = response.NextCursor
		if _, repeat := seen[*cursor]; repeat {
			return codexModelListing{}, errors.New("Codex model/list 返回重复分页游标")
		}
		seen[*cursor] = struct{}{}
	}
	return models, nil
}

func validateCodexSelection(models []remoteModel, currentModel string, req remoteRequest) error {
	model := currentModel
	if req.Model != "" {
		model = req.Model
	}
	index := slices.IndexFunc(models, func(item remoteModel) bool { return item.ID == model })
	if req.Model != "" && index == -1 {
		return errors.New("所选模型不在本机 Codex 当前模型列表中")
	}
	if req.Thinking != "" && (index == -1 || !slices.ContainsFunc(models[index].ThinkingLevels, func(item remoteOption) bool { return item.ID == req.Thinking })) {
		return errors.New("所选推理强度不受当前 Codex 模型支持")
	}
	return nil
}

type codexTurnStatus struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func sendCodexTurn(rpc *stdioRPC, req remoteRequest, ask askRemote, publish func(string)) error {
	confirmed := false
	var turnID string
	var completed *codexTurnStatus
	preview := codexTurnPreview{publish: publish}
	notify := func(method string, params json.RawMessage) (bool, error) {
		if method == "item/agentMessage/delta" {
			if publish != nil {
				preview.receive(params, req.SessionID, turnID, confirmed, completed)
			}
			return false, nil
		}
		if method != "turn/started" && method != "turn/completed" {
			return false, nil
		}
		var event struct {
			ThreadID string          `json:"threadId"`
			Turn     codexTurnStatus `json:"turn"`
		}
		if err := json.Unmarshal(params, &event); err != nil {
			return false, err
		}
		if event.ThreadID != req.SessionID || event.Turn.ID == "" {
			return false, nil
		}
		if method == "turn/started" && turnID == "" {
			turnID = event.Turn.ID
		}
		if method == "turn/completed" && (turnID == "" || turnID == event.Turn.ID) {
			completed = &event.Turn
			return true, nil
		}
		return false, nil
	}
	rpc.onRequest = func(method string, _, params json.RawMessage) (any, error) {
		if !confirmed || (completed != nil && completed.ID == turnID) {
			return nil, fmt.Errorf("Codex 回调 %q 不属于正在进行的已确认轮次", method)
		}
		return handleCodexApproval(method, params, req.SessionID, turnID, ask)
	}
	defer func() { rpc.onRequest = nil }()
	type textInput struct {
		Type         string     `json:"type"`
		Text         string     `json:"text"`
		TextElements []struct{} `json:"text_elements"`
	}
	var response struct {
		Turn codexTurnStatus `json:"turn"`
	}
	if err := rpc.call("turn/start", struct {
		ThreadID string       `json:"threadId"`
		Input    [1]textInput `json:"input"`
		Model    string       `json:"model,omitempty"`
		Effort   string       `json:"effort,omitempty"`
	}{req.SessionID, [1]textInput{{"text", req.Prompt, []struct{}{}}}, req.Model, req.Thinking}, &response, func(method string, params json.RawMessage) error {
		_, err := notify(method, params)
		return err
	}); err != nil {
		return fmt.Errorf("Codex 发消息未确认，可能已执行，请先重新打开会话: %w", err)
	}
	if response.Turn.ID == "" || (turnID != "" && turnID != response.Turn.ID) {
		return errors.New("Codex 未确认所发送轮次的标识，请先重新打开会话")
	}
	turnID = response.Turn.ID
	confirmed = true
	preview.confirm(turnID)
	if completed == nil || completed.ID != turnID {
		if err := rpc.waitForNotification(notify); err != nil {
			return fmt.Errorf("Codex 已接收消息，但未能确认此轮完成，请先重新打开会话: %w", err)
		}
	}
	if completed.Status != "completed" {
		return errors.New("Codex 此轮未完成，可重新打开会话查看已保存的内容；详细错误请在工作机查看")
	}
	return nil
}

type codexDecision struct {
	Label string
	Value json.RawMessage
}

func handleCodexApproval(method string, raw json.RawMessage, threadID, turnID string, ask askRemote) (any, error) {
	var scope struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
	}
	if err := json.Unmarshal(raw, &scope); err != nil {
		return nil, err
	}
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/tool/requestUserInput":
		if scope.ThreadID != threadID || scope.TurnID != turnID || ask == nil {
			return nil, fmt.Errorf("Codex 回调 %q 不属于当前可审批的轮次", method)
		}
	default:
		return nil, fmt.Errorf("网页不支持 Codex 回调 %q；未自动同意或回答", method)
	}
	switch method {
	case "item/tool/requestUserInput":
		return answerCodexQuestions(raw, ask)
	case "item/fileChange/requestApproval":
		var request struct {
			Reason    string `json:"reason"`
			GrantRoot string `json:"grantRoot"`
		}
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, err
		}
		detail := "Codex 的补丁审批请求未附差异。"
		if request.Reason != "" {
			detail += "\n" + request.Reason
		}
		if request.GrantRoot != "" {
			detail += "\n请求允许写入：" + request.GrantRoot
		}
		return chooseCodexDecision(ask, "Codex：审批文件修改", detail, []json.RawMessage{
			json.RawMessage(`"accept"`), json.RawMessage(`"acceptForSession"`),
			json.RawMessage(`"decline"`), json.RawMessage(`"cancel"`),
		})
	default:
		return approveCodexCommand(raw, ask)
	}
}

func approveCodexCommand(raw json.RawMessage, ask askRemote) (any, error) {
	var request struct {
		Kind            string            `json:"kind"`
		Reason          string            `json:"reason"`
		Command         string            `json:"command"`
		CWD             string            `json:"cwd"`
		Network         json.RawMessage   `json:"networkApprovalContext"`
		Permissions     json.RawMessage   `json:"additionalPermissions"`
		ExecProposal    json.RawMessage   `json:"proposedExecpolicyAmendment"`
		NetworkProposal []json.RawMessage `json:"proposedNetworkPolicyAmendments"`
		Decisions       []json.RawMessage `json:"availableDecisions"`
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, err
	}
	title := "Codex：审批命令执行"
	switch request.Kind {
	case "", "command":
	case "humanCommand":
		title = "Codex：人工审批命令执行"
	case "writeStdin":
		title = "Codex：审批向终端发送输入"
	default:
		return nil, errors.New("网页不支持此类 Codex 命令审批")
	}
	var details []string
	if request.Reason != "" {
		details = append(details, request.Reason)
	}
	if request.Command != "" {
		details = append(details, request.Command)
	}
	if request.CWD != "" {
		details = append(details, "工作目录："+request.CWD)
	}
	hasNetwork := presentCodexJSON(request.Network)
	hasPermissions := presentCodexJSON(request.Permissions)
	if hasNetwork {
		title = "Codex：审批联网"
		details = append(details, string(request.Network))
	}
	if hasPermissions {
		details = append(details, "附加权限："+string(request.Permissions))
	}
	if request.Command == "" && !hasNetwork {
		return nil, errors.New("Codex 未提供可核对的命令或联网目标，未转发审批")
	}
	if request.Decisions == nil {
		// 老版协议可能省略 availableDecisions；按 Codex 的原生默认决策构造。
		request.Decisions = []json.RawMessage{json.RawMessage(`"accept"`)}
		switch {
		case request.Kind == "humanCommand":
			request.Decisions = append(request.Decisions, json.RawMessage(`"decline"`))
		case hasNetwork:
			request.Decisions = append(request.Decisions, json.RawMessage(`"acceptForSession"`))
			for _, amendment := range request.NetworkProposal {
				var action struct {
					Action string `json:"action"`
				}
				if err := json.Unmarshal(amendment, &action); err != nil {
					return nil, err
				}
				if action.Action == "allow" {
					request.Decisions = append(request.Decisions, json.RawMessage(`{"applyNetworkPolicyAmendment":{"network_policy_amendment":`+string(amendment)+`}}`))
					break
				}
			}
		case !hasPermissions && presentCodexJSON(request.ExecProposal):
			request.Decisions = append(request.Decisions, json.RawMessage(`{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":`+string(request.ExecProposal)+`}}`))
		}
		request.Decisions = append(request.Decisions, json.RawMessage(`"cancel"`))
	}
	if request.Kind == "humanCommand" && slices.ContainsFunc(request.Decisions, func(value json.RawMessage) bool {
		return string(value) != `"accept"` && string(value) != `"decline"` && string(value) != `"cancel"`
	}) {
		return nil, errors.New("Codex 的人工检查点返回了不受支持的审批选项")
	}
	return chooseCodexDecision(ask, title, strings.Join(details, "\n"), request.Decisions)
}

func presentCodexJSON(raw json.RawMessage) bool {
	return len(raw) != 0 && string(raw) != "null"
}

func chooseCodexDecision(ask askRemote, title, detail string, decisions []json.RawMessage) (any, error) {
	options := make([]codexDecision, 0, len(decisions))
	for _, value := range decisions {
		var label string
		switch string(value) {
		case `"accept"`:
			label = "本次允许"
		case `"acceptForSession"`:
			label = "此会话允许"
		case `"decline"`:
			label = "拒绝"
		case `"cancel"`:
			label = "取消"
		default:
			var amendment map[string]json.RawMessage
			if err := json.Unmarshal(value, &amendment); err != nil || len(amendment) != 1 {
				return nil, errors.New("Codex 返回了不受支持的审批选项")
			}
			if data, ok := amendment["acceptWithExecpolicyAmendment"]; ok {
				label = "允许并修改命令规则"
				detail += "\n" + label + "：" + string(data)
			} else if data, ok := amendment["applyNetworkPolicyAmendment"]; ok {
				var policy struct {
					Rule struct {
						Host   string `json:"host"`
						Action string `json:"action"`
					} `json:"network_policy_amendment"`
				}
				if err := json.Unmarshal(data, &policy); err != nil || !validLabel(policy.Rule.Host, 160) {
					return nil, errors.New("Codex 返回了无法展示的网络规则")
				}
				switch policy.Rule.Action {
				case "allow":
					label = "添加联网允许规则：" + policy.Rule.Host
				case "deny":
					label = "添加联网拒绝规则：" + policy.Rule.Host
				default:
					return nil, errors.New("Codex 返回了不受支持的网络规则")
				}
				detail += "\n" + label + "：" + string(data)
			} else {
				return nil, errors.New("Codex 返回了不受支持的审批选项")
			}
		}
		options = append(options, codexDecision{label, value})
	}
	i, err := promptCodexUser(ask, title, detail, options)
	if err != nil {
		return nil, err
	}
	return struct {
		Decision json.RawMessage `json:"decision"`
	}{options[i].Value}, nil
}

func answerCodexQuestions(raw json.RawMessage, ask askRemote) (any, error) {
	var request struct {
		Questions []struct {
			ID       string `json:"id"`
			Header   string `json:"header"`
			Question string `json:"question"`
			Secret   bool   `json:"isSecret"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, err
	}
	if len(request.Questions) == 0 {
		return nil, errors.New("Codex 未返回可供选择的问题")
	}
	type answer struct {
		Answers []string `json:"answers"`
	}
	answers := make(map[string]answer, len(request.Questions))
	for _, question := range request.Questions {
		if question.ID == "" || question.Secret || len(question.Options) == 0 {
			return nil, errors.New("网页不支持回答 Codex 的秘密输入或无选项问题")
		}
		if _, duplicate := answers[question.ID]; duplicate {
			return nil, errors.New("Codex 返回了重复的问题标识")
		}
		options := make([]codexDecision, 0, len(question.Options))
		detail := question.Question
		for _, option := range question.Options {
			options = append(options, codexDecision{Label: option.Label})
			if option.Description != "" {
				detail += "\n" + option.Label + "：" + option.Description
			}
		}
		title := question.Header
		if title == "" {
			title = "Codex 提问"
		}
		i, err := promptCodexUser(ask, title, detail, options)
		if err != nil {
			return nil, err
		}
		answers[question.ID] = answer{[]string{question.Options[i].Label}}
	}
	return struct {
		Answers map[string]answer `json:"answers"`
	}{answers}, nil
}

func promptCodexUser(ask askRemote, title, detail string, choices []codexDecision) (int, error) {
	if !validLabel(title, 512) || len(detail) > 8<<10 || len(choices) == 0 || len(choices) > 12 {
		return 0, errors.New("Codex 回调无法完整呈现在网页，未自动回答")
	}
	approval := remoteApproval{ID: uuid.NewString(), Title: title, Detail: detail, Options: make([]remoteOption, 0, len(choices))}
	for i, choice := range choices {
		if !validLabel(choice.Label, 256) || slices.ContainsFunc(approval.Options, func(option remoteOption) bool { return option.Label == choice.Label }) {
			return 0, errors.New("Codex 回调的选项无法明确呈现在网页，未自动回答")
		}
		approval.Options = append(approval.Options, remoteOption{ID: strconv.Itoa(i + 1), Label: choice.Label})
	}
	selected, err := ask(approval)
	if err != nil {
		return 0, err
	}
	i := slices.IndexFunc(approval.Options, func(option remoteOption) bool { return option.ID == selected })
	if i < 0 {
		return 0, errors.New("收到未由 Codex 提供的审批选项")
	}
	return i, nil
}
