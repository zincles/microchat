package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
	"github.com/anthropics/anthropic-sdk-go/packages/ssestream"

	"microchat/internal/model"
)

// SDK 会在基址后追加 v1/messages 和 v1/models。
func anthropicSDKBase(base string) string {
	if base == "" {
		base = "https://api.anthropic.com"
	}
	u, err := url.Parse(base)
	if err != nil {
		return base // 交给 SDK 报告无效地址。
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	path = strings.TrimSuffix(path, "/v1")
	u.RawPath = strings.TrimRight(path, "/") + "/"
	u.Path, _ = url.PathUnescape(u.RawPath)
	return u.String()
}

func anthropicSDKOptions(client *http.Client, p Provider) []option.RequestOption {
	return []option.RequestOption{
		option.WithBaseURL(anthropicSDKBase(p.BaseURL)),
		option.WithAPIKey(p.APIKey),
		option.WithHTTPClient(client),
		option.WithMaxRetries(0),
		option.WithoutOpenTelemetry(),
	}
}

func invokeAnthropic(ctx context.Context, client *http.Client, p Provider, r Request, emit func(Delta), trace *model.CallLog) (Result, error) {
	params, err := anthropicParams(p, r)
	if err != nil {
		return Result{}, err
	}
	service := anthropic.NewMessageService(anthropicSDKOptions(client, p)...)
	if r.Stream {
		return collectAnthropic(service.NewStreaming(ctx, params), emit, trace)
	}
	reply, err := service.New(ctx, params)
	if err != nil {
		return Result{}, anthropicSDKError(err)
	}
	if trace != nil {
		trace.ResponseID = reply.ID
	}
	return anthropicResult(reply, json.RawMessage(reply.Usage.RawJSON()))
}

func anthropicParams(p Provider, r Request) (anthropic.MessageNewParams, error) {
	params := anthropic.MessageNewParams{Model: anthropic.Model(r.Model), MaxTokens: int64(r.MaxTokens)}
	if params.MaxTokens <= 0 {
		params.MaxTokens = 4096
	}
	// SDK 用序列化前的上限检查非流式请求，思考预算也使用同一个上限。
	if raw := r.Override["max_tokens"]; len(raw) != 0 {
		var limit *int64
		if json.Unmarshal(raw, &limit) == nil && limit != nil {
			params.MaxTokens = *limit
		}
	}
	level := r.ThinkingLevel
	if _, overridden := r.Override["thinking"]; overridden {
		level = ""
	}
	fixedSampling, err := anthropicThinking(&params, level)
	if err != nil {
		return params, err
	}
	if r.Temperature != nil && !fixedSampling && params.Thinking.OfEnabled == nil {
		params.Temperature = anthropic.Float(*r.Temperature)
	}

	endpointHash := nativeEndpointHash(p)
	for index, message := range r.Messages {
		var blocks []anthropic.ContentBlockParamUnion
		role := anthropic.MessageParamRoleUser
		switch message.Role {
		case "system":
			if message.Content != "" {
				params.System = append(params.System, anthropic.TextBlockParam{Text: message.Content})
			}
			continue
		case "user":
			if message.Content != "" {
				blocks = append(blocks, anthropic.NewTextBlock(message.Content))
			}
		case "assistant":
			role = anthropic.MessageParamRoleAssistant
			blocks = anthropicAssistant(p, r.Model, endpointHash, message)
		case "tool":
			result := anthropic.ToolResultBlockParam{ToolUseID: message.ToolCallID}
			if message.Content != "" {
				result.Content = []anthropic.ToolResultBlockParamContentUnion{{OfText: &anthropic.TextBlockParam{Text: message.Content}}}
			}
			blocks = append(blocks, anthropic.ContentBlockParamUnion{OfToolResult: &result})
		default:
			return params, fmt.Errorf("providers: Anthropic 不支持消息角色 %q", message.Role)
		}
		if len(blocks) == 0 {
			continue
		}
		// 同一助手轮的多个工具结果放在相邻用户轮开头。
		last := len(params.Messages) - 1
		if last < 0 || params.Messages[last].Role != role {
			params.Messages = append(params.Messages, anthropic.MessageParam{Role: role, Content: blocks})
			last++
		} else {
			params.Messages[last].Content = append(params.Messages[last].Content, blocks...)
		}
		if r.previewItem != nil {
			r.previewItem(index, last)
		}
	}

	for _, tool := range r.Tools {
		if !p.sendsTool(tool) {
			continue
		}
		f := tool.Function
		if f == nil {
			return params, fmt.Errorf("providers: Anthropic 缺少 %q 的工具定义", tool.Type)
		}
		if f.Name == "" {
			return params, errors.New("providers: function 工具缺少 name")
		}
		def := anthropic.ToolParam{Name: f.Name, InputSchema: anthropic.ToolInputSchemaParam{Type: "object"}}
		if raw := bytes.TrimSpace(f.Parameters); len(raw) != 0 {
			if raw[0] != '{' || !json.Valid(raw) {
				return params, fmt.Errorf("providers: 工具 %q 的 parameters 必须为对象", f.Name)
			}
			def.InputSchema = param.Override[anthropic.ToolInputSchemaParam](json.RawMessage(raw))
		}
		if f.Description != "" {
			def.Description = anthropic.String(f.Description)
		}
		if f.Strict != nil {
			def.Strict = anthropic.Bool(*f.Strict)
		}
		params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &def})
	}
	if len(params.Tools) != 0 {
		switch r.ToolChoice {
		case "":
		case "auto":
			params.ToolChoice.OfAuto = &anthropic.ToolChoiceAutoParam{}
		case "required":
			params.ToolChoice.OfAny = &anthropic.ToolChoiceAnyParam{}
		case "none":
			params.ToolChoice.OfNone = &anthropic.ToolChoiceNoneParam{}
		default:
			params.ToolChoice = anthropic.ToolChoiceParamOfTool(r.ToolChoice)
		}
	}
	return params, nil
}

// 4.6 起逐步切换到自适应思考，更早的 Claude 用固定预算。
func anthropicThinking(params *anthropic.MessageNewParams, level string) (fixedSampling bool, err error) {
	key := normalizeThinkingModel(string(params.Model))
	family, version, _ := strings.Cut(strings.TrimPrefix(key, "claude-"), "-")
	isClaude := strings.HasPrefix(key, "claude-")
	isFive := isClaude && (version == "5" || strings.HasPrefix(version, "5-"))
	isFiveFive := isFive && (version == "5-5" || strings.HasPrefix(version, "5-5-"))
	fableOrMythos := isFive && (family == "fable" || family == "mythos")
	alwaysOn := fableOrMythos || isFiveFive && family == "opus" || key == "claude-mythos-preview"
	// 4.7 和更新世代不再接受自定义采样参数。
	isFourSix := key == "claude-sonnet-4-6" || key == "claude-opus-4-6"
	isNewOpusFour := key == "claude-opus-4-7" || key == "claude-opus-4-8"
	fixedSampling = isFive || isNewOpusFour || key == "claude-mythos-preview"
	if level == "" {
		return fixedSampling, nil
	}
	if level == "off" {
		switch {
		case alwaysOn:
			level = "low"
		case isFiveFive && family == "sonnet":
			params.Thinking.OfBetweenTools = &anthropic.ThinkingConfigBetweenToolsParam{}
			return fixedSampling, nil
		default:
			params.Thinking.OfDisabled = &anthropic.ThinkingConfigDisabledParam{}
			return fixedSampling, nil
		}
	}
	if !isClaude || isFourSix || fixedSampling {
		if level == "minimal" {
			level = "low"
		}
		if isFourSix && level == "xhigh" {
			level = "high"
		}
		params.Thinking.OfAdaptive = &anthropic.ThinkingConfigAdaptiveParam{Display: anthropic.ThinkingConfigAdaptiveDisplaySummarized}
		params.OutputConfig.Effort = anthropic.OutputConfigEffort(level)
		return fixedSampling, nil
	}

	if params.MaxTokens <= 1024 {
		return fixedSampling, errors.New("providers: Anthropic 固定思考预算要求 max_tokens 大于 1024")
	}
	budget := int64(1024)
	switch level {
	case "medium":
		budget = 2048
	case "high":
		budget = 4096
	case "xhigh":
		budget = 8192
	case "max":
		budget = 16384
	}
	params.Thinking = anthropic.ThinkingConfigParamOfEnabled(min(budget, max(1024, params.MaxTokens/2)))
	return fixedSampling, nil
}

func anthropicAssistant(p Provider, modelID, endpointHash string, message ChatMessage) []anthropic.ContentBlockParamUnion {
	record := message.Exchange
	if record != nil && record.NodeID == "" && record.Provider == p.ID && record.Protocol == string(ProtocolAnthropic) &&
		record.Model == modelID && record.EndpointHash == endpointHash {
		if blocks, ok := replayAnthropic(record, message); ok {
			return blocks
		}
	}
	blocks := make([]anthropic.ContentBlockParamUnion, 0, 1+len(message.ToolCalls))
	if message.Content != "" {
		blocks = append(blocks, anthropic.NewTextBlock(message.Content))
	}
	for _, call := range message.ToolCalls {
		blocks = append(blocks, anthropic.NewToolUseBlock(call.ID, json.RawMessage(call.Arguments), call.Name))
	}
	return blocks
}

// 签名块按原顺序和原内容回填。历史正文或工具事实改动后改用本地投影。
func replayAnthropic(record *model.Exchange, message ChatMessage) ([]anthropic.ContentBlockParamUnion, bool) {
	remaining := message.Content
	calls := message.ToolCalls
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(record.Items))
	for _, item := range record.Items {
		var block anthropic.ContentBlockUnion
		if json.Unmarshal(item.Payload, &block) != nil {
			return nil, false
		}
		switch item.Type {
		case "message":
			var ok bool
			if remaining, ok = strings.CutPrefix(remaining, block.Text); !ok || block.Type != "text" || block.Text != item.Text {
				return nil, false
			}
		case "function_call":
			if len(calls) == 0 || block.Type != "tool_use" || block.ID != item.CallID || block.ID != calls[0].ID ||
				block.Name != calls[0].Name || !sameAnthropicInput(block.Input, calls[0].Arguments) {
				return nil, false
			}
			calls = calls[1:]
		case "reasoning":
			if !signedAnthropicBlock(&block) {
				continue
			}
		default:
			if block.Type != item.Type {
				return nil, false
			}
		}
		blocks = append(blocks, param.Override[anthropic.ContentBlockParamUnion](item.Payload))
	}
	return blocks, remaining == "" && len(calls) == 0
}

func sameAnthropicInput(input json.RawMessage, arguments string) bool {
	if string(input) == arguments {
		return true
	}
	var compactInput, compactArguments bytes.Buffer
	return json.Compact(&compactInput, input) == nil && json.Compact(&compactArguments, []byte(arguments)) == nil &&
		bytes.Equal(compactInput.Bytes(), compactArguments.Bytes())
}

func signedAnthropicBlock(block *anthropic.ContentBlockUnion) bool {
	return block.Type == "thinking" && block.Signature != "" || block.Type == "redacted_thinking" && block.Data != ""
}

func collectAnthropic(stream *ssestream.Stream[anthropic.MessageStreamEventUnion], emit func(Delta), trace *model.CallLog) (Result, error) {
	defer stream.Close()
	var reply anthropic.Message
	var badToolInput string
	var stopped bool
	for stream.Next() {
		event := stream.Current()
		if trace != nil {
			trace.LastEvent = event.Type
			if event.Type == "message_start" {
				trace.ResponseID = event.Message.ID
			}
		}
		// SDK 刷新块时会把未完成的工具参数换成空对象，必须在刷新前检查。
		var ending []anthropic.ContentBlockUnion
		switch event.Type {
		case "content_block_stop":
			if event.Index >= 0 && event.Index < int64(len(reply.Content)) {
				ending = reply.Content[event.Index : event.Index+1]
			}
		case "message_stop":
			ending = reply.Content
		}
		for i := range ending {
			block := &ending[i]
			if block.Type == "tool_use" && !json.Valid(block.Input) {
				badToolInput = block.ID
			}
		}
		if err := reply.Accumulate(event); err != nil {
			return Result{}, err
		}
		if event.Type == "message_stop" {
			stopped = true
			break
		}
		if emit == nil {
			continue
		}
		var delta Delta
		switch event.Type {
		case "content_block_start":
			block := &reply.Content[event.Index]
			delta.Text, delta.Reasoning = block.Text, block.Thinking
		case "content_block_delta":
			delta.Text, delta.Reasoning = event.Delta.Text, event.Delta.Thinking
		}
		if delta.Text != "" || delta.Reasoning != "" {
			emit(delta)
		}
	}
	if err := stream.Err(); err != nil {
		if trace != nil {
			var sdkErr *anthropic.Error
			if errors.As(err, &sdkErr) && sdkErr.StatusCode == http.StatusOK {
				trace.LastEvent = "error"
			}
		}
		return Result{}, anthropicSDKError(err)
	}
	if !stopped {
		return Result{}, &UpstreamError{Status: http.StatusOK, Body: "Anthropic 流缺少 message_stop"}
	}
	if badToolInput != "" && reply.StopReason != anthropic.StopReasonMaxTokens {
		return Result{}, fmt.Errorf("providers: 不完整的 Anthropic 工具调用 %q", badToolInput)
	}
	// 使用 SDK 合并首帧和后续累计值后的原始用量。
	var wire struct {
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal([]byte(reply.RawJSON()), &wire); err != nil {
		return Result{}, err
	}
	return anthropicResult(&reply, wire.Usage)
}

func anthropicSDKError(err error) error {
	var sdkErr *anthropic.Error
	if errors.As(err, &sdkErr) {
		return &UpstreamError{Status: sdkErr.StatusCode, Body: snippet(sdkErr.RawJSON())}
	}
	return err
}

func anthropicResult(reply *anthropic.Message, usage json.RawMessage) (Result, error) {
	reason := string(reply.StopReason)
	truncated := reply.StopReason == anthropic.StopReasonMaxTokens
	if truncated {
		reason = "max_output_tokens"
	}
	if reply.StopReason == anthropic.StopReasonRefusal || reply.StopReason == anthropic.StopReasonPauseTurn ||
		reply.StopReason == anthropic.StopReasonModelContextWindowExceeded {
		return Result{}, &UpstreamError{Status: http.StatusOK, Body: snippet(strings.TrimSpace("Anthropic stop_reason: " + reason + " " + reply.StopDetails.Explanation))}
	}
	result := newResult(reply.ID, reason)
	result.Usage = anthropicUsage(&reply.Usage, usage)
	var text, thinking strings.Builder
	for i := range reply.Content {
		block := &reply.Content[i]
		item := model.OutputItem{Type: block.Type, ID: block.ID}
		switch block.Type {
		case "text":
			item.Type, item.Text = "message", block.Text
			text.WriteString(block.Text)
		case "tool_use":
			if truncated {
				continue
			}
			item.Type, item.CallID = "function_call", block.ID
			result.ToolCalls = append(result.ToolCalls, ToolCall{ID: block.ID, Name: block.Name, Arguments: string(block.Input)})
		case "thinking", "redacted_thinking":
			thinking.WriteString(block.Thinking)
			item.Type, item.Text = "reasoning", block.Thinking
		}
		item.Payload = json.RawMessage(block.RawJSON())
		result.Exchange.Items = append(result.Exchange.Items, item)
	}
	result.Text, result.Reasoning = text.String(), thinking.String()
	if truncated && result.OutputTruncated() {
		return result, &UpstreamError{Status: http.StatusOK, Body: "Anthropic stop_reason: max_tokens"}
	}
	return result.checked()
}

func anthropicUsage(u *anthropic.Usage, raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	input := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
	encoded, _ := json.Marshal(Usage{
		PromptTokens:     input,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      input + u.OutputTokens,
		CachedTokens:     u.CacheReadInputTokens,
		ReasoningTokens:  u.OutputTokensDetails.ThinkingTokens,
		Raw:              raw,
	})
	return encoded
}

func listAnthropicModels(ctx context.Context, client *http.Client, p Provider) ([]NativeModel, error) {
	service := anthropic.NewModelService(anthropicSDKOptions(client, p)...)
	pages := service.ListAutoPaging(ctx, anthropic.ModelListParams{})
	var models []NativeModel
	for pages.Next() {
		m := pages.Current()
		models = append(models, NativeModel{ID: m.ID, Name: m.DisplayName, ContextLength: m.MaxInputTokens, MaxOutput: m.MaxTokens})
	}
	if err := pages.Err(); err != nil {
		return nil, anthropicSDKError(err)
	}
	return models, nil
}
