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
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	codexTranscriptBytes    = 2 << 20
	codexTranscriptMessages = 200
)

type codexThread struct {
	ID           string `json:"id"`
	CWD          string `json:"cwd"`
	Model        string `json:"model"`
	Provider     string `json:"modelProvider"`
	HistoryMode  string `json:"historyMode"`
	Ephemeral    bool   `json:"ephemeral"`
	CanSendInput *bool  `json:"canAcceptDirectInput"`
	Status       struct {
		Type string `json:"type"`
	} `json:"status"`
	Turns []struct {
		Items []codexHistoryItem `json:"items"`
	} `json:"turns"`
	turnsLoaded bool
}

type codexHistoryItem struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

func remoteCodex(ctx context.Context, binary, cwd string, req remoteRequest, ask askRemote) (view remoteView, err error) {
	dir := cwd
	if req.Prompt == "" {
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
		view, err = readOrSendCodex(rpc, cwd, req, ask)
		return err
	})
	return view, err
}

func readOrSendCodex(rpc *stdioRPC, cwd string, req remoteRequest, ask askRemote) (remoteView, error) {
	var view remoteView
	if err := initializeCodexClient(rpc, &codexCapabilities{ExperimentalAPI: true, RequiredHumanApproval: true}); err != nil {
		return view, err
	}
	thread, err := readCodexThread(rpc, req.SessionID, cwd, false)
	if err != nil {
		return view, err
	}
	provider := thread.Provider
	if req.Prompt == "" || req.Model != "" {
		view.Models, err = listRemoteCodexModels(rpc, provider, req.Model)
		if err != nil {
			return view, err
		}
	}
	view.Model = thread.Model
	if req.Prompt != "" {
		if thread.Status.Type == "active" {
			return view, errors.New("Codex 会话已有进行中的一轮，无法从网页发送")
		}
		var resumed struct {
			Thread   codexThread `json:"thread"`
			CWD      string      `json:"cwd"`
			Model    string      `json:"model"`
			Provider string      `json:"modelProvider"`
		}
		// 不覆盖模型提供方、工作区、沙箱、审批策略、工具或其他原生配置。
		if err := rpc.call("thread/resume", struct {
			ThreadID     string `json:"threadId"`
			ExcludeTurns bool   `json:"excludeTurns"`
		}{req.SessionID, true}, &resumed, nil); err != nil {
			return view, err
		}
		if !resumed.Thread.inWorkspace(req.SessionID, cwd) || !codexCWDMatches(resumed.CWD, cwd) {
			return view, errors.New("Codex 恢复的会话不在指定工作区")
		}
		if resumed.Thread.Status.Type == "active" || (resumed.Thread.CanSendInput != nil && !*resumed.Thread.CanSendInput) {
			return view, errors.New("Codex 会话当前不接受新的网页消息")
		}
		if view.Models == nil || resumed.Provider != provider {
			view.Models, err = listRemoteCodexModels(rpc, resumed.Provider, req.Model)
			if err != nil {
				return view, err
			}
		}
		if err := sendCodexTurn(rpc, req, ask); err != nil {
			return view, err
		}
		view.Model = resumed.Model
		// 读取的是本地新快照，并再次核对工作区，不把通知内容当成历史。
		thread, err = readCodexThread(rpc, req.SessionID, cwd, thread.HistoryMode != "paginated")
		if err != nil {
			return view, fmt.Errorf("Codex 已完成此轮，但读取新历史失败: %w", err)
		}
		if thread.Model != "" {
			view.Model = thread.Model
		}
	}
	if req.Model != "" {
		view.Model = req.Model
	}
	if !validLabel(view.Model, 512) {
		view.Model = ""
	}
	view.Messages, err = remoteCodexHistory(rpc, cwd, thread)
	if err != nil && req.Prompt != "" {
		err = fmt.Errorf("Codex 已完成此轮，但读取新历史失败: %w", err)
	}
	return view, err
}

func codexCWDMatches(found, expected string) bool {
	return filepath.IsAbs(found) && filepath.IsAbs(expected) && filepath.Clean(found) == filepath.Clean(expected)
}

func (thread codexThread) inWorkspace(id, cwd string) bool {
	return thread.ID == id && id != "" && !thread.Ephemeral && codexCWDMatches(thread.CWD, cwd)
}

func readCodexThread(rpc *stdioRPC, id, cwd string, includeTurns bool) (codexThread, error) {
	var response struct {
		Thread codexThread `json:"thread"`
	}
	err := rpc.call("thread/read", struct {
		ThreadID     string `json:"threadId"`
		IncludeTurns bool   `json:"includeTurns"`
	}{id, includeTurns}, &response, nil)
	if err != nil {
		return codexThread{}, err
	}
	if !response.Thread.inWorkspace(id, cwd) {
		return codexThread{}, errors.New("Codex 会话不在指定工作区")
	}
	if includeTurns && response.Thread.Turns == nil {
		return codexThread{}, errors.New("Codex thread/read 未返回历史数组")
	}
	response.Thread.turnsLoaded = includeTurns
	return response.Thread, nil
}

func listRemoteCodexModels(rpc *stdioRPC, provider, requested string) ([]remoteModel, error) {
	models := []remoteModel{}
	seen := make(map[string]struct{})
	var cursor *string
	for {
		var response struct {
			Data []struct {
				Model       string `json:"model"`
				DisplayName string `json:"displayName"`
			} `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := rpc.call("model/list", struct {
			Provider string  `json:"modelProvider,omitempty"`
			Cursor   *string `json:"cursor,omitempty"`
			Limit    int     `json:"limit"`
		}{provider, cursor, 100}, &response, nil); err != nil {
			return nil, err
		}
		if response.Data == nil {
			return nil, errors.New("Codex model/list 未返回模型数组")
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
			models = append(models, remoteModel{ID: model.Model, Name: name})
		}
		if response.NextCursor == nil {
			break
		}
		cursor = response.NextCursor
		if _, repeat := seen[*cursor]; repeat {
			return nil, errors.New("Codex model/list 返回重复分页游标")
		}
		seen[*cursor] = struct{}{}
	}
	if requested != "" && !slices.ContainsFunc(models, func(model remoteModel) bool { return model.ID == requested }) {
		return nil, errors.New("所选模型不在本机 Codex 当前模型列表中")
	}
	return models, nil
}

func remoteCodexHistory(rpc *stdioRPC, cwd string, thread codexThread) ([]remoteMessage, error) {
	messages := []remoteMessage{}
	remaining := codexTranscriptBytes
	add := func(item codexHistoryItem) bool {
		message := item.message()
		if message.Text != "" {
			if len(message.Text) > remaining {
				if len(messages) != 0 {
					return true
				}
				start := len(message.Text) - remaining
				for !utf8.RuneStart(message.Text[start]) {
					start++
				}
				message.Text = strings.Clone(message.Text[start:])
			}
			remaining -= len(message.Text)
			messages = append(messages, message)
		}
		return remaining == 0 || len(messages) == codexTranscriptMessages
	}
	if thread.HistoryMode == "paginated" {
		seen := make(map[string]struct{})
		var cursor *string
		for {
			var page struct {
				Data []struct {
					Item codexHistoryItem `json:"item"`
				} `json:"data"`
				NextCursor *string `json:"nextCursor"`
			}
			if err := rpc.call("thread/items/list", struct {
				ThreadID      string  `json:"threadId"`
				Cursor        *string `json:"cursor,omitempty"`
				SortDirection string  `json:"sortDirection"`
				Limit         int     `json:"limit"`
			}{thread.ID, cursor, "desc", 50}, &page, nil); err != nil {
				return nil, err
			}
			if page.Data == nil {
				return nil, errors.New("Codex thread/items/list 未返回历史数组")
			}
			finished := false
			for _, entry := range page.Data {
				if add(entry.Item) {
					finished = true
					break
				}
			}
			if finished || page.NextCursor == nil {
				break
			}
			cursor = page.NextCursor
			if _, repeat := seen[*cursor]; repeat {
				return nil, errors.New("Codex thread/items/list 返回重复分页游标")
			}
			seen[*cursor] = struct{}{}
		}
	} else {
		if !thread.turnsLoaded {
			var err error
			thread, err = readCodexThread(rpc, thread.ID, cwd, true)
			if err != nil {
				return nil, err
			}
		}
	history:
		for i := len(thread.Turns) - 1; i >= 0; i-- {
			items := thread.Turns[i].Items
			for j := len(items) - 1; j >= 0; j-- {
				if add(items[j]) {
					break history
				}
			}
		}
	}
	slices.Reverse(messages)
	return messages, nil
}

func (item codexHistoryItem) message() remoteMessage {
	switch item.Type {
	case "agentMessage":
		return remoteMessage{Role: "assistant", Text: item.Text}
	case "userMessage":
		var text strings.Builder
		for _, part := range item.Content {
			if part.Type == "text" && part.Text != "" {
				if text.Len() != 0 {
					text.WriteByte('\n')
				}
				text.WriteString(part.Text)
			}
		}
		return remoteMessage{Role: "user", Text: text.String()}
	default:
		return remoteMessage{}
	}
}

type codexTurnStatus struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func sendCodexTurn(rpc *stdioRPC, req remoteRequest, ask askRemote) error {
	confirmed := false
	var turnID string
	var completed *codexTurnStatus
	notify := func(method string, params json.RawMessage) (bool, error) {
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
	}{req.SessionID, [1]textInput{{"text", req.Prompt, []struct{}{}}}, req.Model}, &response, func(method string, params json.RawMessage) error {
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
