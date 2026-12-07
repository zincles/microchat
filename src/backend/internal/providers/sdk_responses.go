package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"microchat/internal/model"
)

func responseParams(p Provider, r Request) (responses.ResponseNewParams, error) {
	params := responses.ResponseNewParams{Model: r.Model}
	input := make(responses.ResponseInputParam, 0, len(r.Messages))
	endpointHash := responseEndpointHash(p)
	for index, m := range r.Messages {
		start := len(input)
		switch m.Role {
		case "assistant":
			input = append(input, responseAssistant(p, r.Model, endpointHash, m)...)
		case "tool":
			item := responses.ResponseInputItemParamOfFunctionCallOutput(m.Content)
			item.OfFunctionCallOutput.CallID = openai.String(m.ToolCallID)
			input = append(input, item)
		case "user":
			content := responses.ResponseInputMessageContentListParam{responses.ResponseInputContentParamOfInputText(m.Content)}
			input = append(input, responses.ResponseInputItemParamOfMessage(content, "user"))
		case "system", "developer":
			input = append(input, responses.ResponseInputItemParamOfMessage(m.Content, responses.EasyInputMessageRole(m.Role)))
		default:
			return params, fmt.Errorf("providers: 未知消息角色 %q", m.Role)
		}
		if r.previewItem != nil && len(input) > start {
			r.previewItem(index, start)
		}
	}
	params.Input.OfInputItemList = input
	if key := cacheKey(p, r); key != "" {
		params.PromptCacheKey = openai.String(key)
	}
	if r.CacheRetention == CacheLong && presets[p.Vendor].longCache {
		params.PromptCacheRetention = "24h"
	}
	if r.MaxTokens > 0 {
		params.MaxOutputTokens = openai.Int(int64(max(16, r.MaxTokens)))
	}
	if r.Temperature != nil {
		params.Temperature = openai.Float(*r.Temperature)
	}
	if level := strings.ToLower(strings.TrimSpace(r.ThinkingLevel)); level != "" {
		if effort, ok := thinkingEffortFor(p, r.Model, level); ok {
			params.Reasoning = shared.ReasoningParam{Effort: shared.ReasoningEffort(effort), Summary: "auto"}
		}
	}
	if p.Vendor != VendorCustom {
		params.Store = openai.Bool(false)
	}
	for _, t := range r.Tools {
		if !p.sendsTool(t) {
			continue
		}
		switch {
		case t.Function != nil:
			def, err := functionDefinition(t.Function)
			if err != nil {
				return params, err
			}
			// Responses 默认为严格模式；本地工具允许可选参数，按声明显式选择。
			strict := t.Function.Strict != nil && *t.Function.Strict
			if def.Parameters == nil {
				def.Parameters = shared.FunctionParameters{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
			}
			tool := responses.ToolParamOfFunction(def.Name, def.Parameters, strict)
			tool.OfFunction.Description = def.Description
			params.Tools = append(params.Tools, tool)
			if p.Vendor == VendorOpenAI && !slices.Contains(params.Include, responses.ResponseIncludableReasoningEncryptedContent) {
				params.Include = append(params.Include, responses.ResponseIncludableReasoningEncryptedContent)
			}
		case t.Type == "web_search":
			params.Tools = append(params.Tools, responses.ToolParamOfWebSearch("web_search"))
			if p.Vendor == VendorOpenAI {
				params.Include = append(params.Include, responses.ResponseIncludableWebSearchCallActionSources)
			}
		case p.Vendor != VendorOpenAI && t.Type != "function" && t.Type != "":
			// 例如 xAI 的 x_search 与 code_execution，仍由其上游执行。
			params.Tools = append(params.Tools, param.Override[responses.ToolUnionParam](t))
		default:
			return params, fmt.Errorf("providers: Responses 缺少 %q 的工具定义", t.Type)
		}
	}
	if len(params.Tools) != 0 && r.ToolChoice != "" {
		switch r.ToolChoice {
		case "auto", "required", "none":
			params.ToolChoice.OfToolChoiceMode = param.NewOpt(responses.ToolChoiceOptions(r.ToolChoice))
		default:
			params.ToolChoice.OfFunctionTool = &responses.ToolChoiceFunctionParam{Name: r.ToolChoice}
		}
	}
	params.SetExtraFields(extraFields(r))
	return params, nil
}

// 回放以装配后的正文及成对的本地调用为准。只有原渠道、模型与协议相同时才使用原生项。
// 正文经过剔标签或宏展开时，用当前正文替换原文本段，不能从协议附件把存档原文发回去。
func responseAssistant(p Provider, modelID, endpointHash string, m ChatMessage) responses.ResponseInputParam {
	var input responses.ResponseInputParam
	callItem := func(c ToolCall, itemID string) responses.ResponseInputItemUnionParam {
		item := responses.ResponseInputItemParamOfFunctionCall(c.Arguments, c.ID, c.Name)
		if itemID != "" {
			item.OfFunctionCall.ID = openai.String(itemID)
		}
		return item
	}
	record := m.Exchange
	if record == nil || record.Protocol != string(ProtocolOpenAIResponse) || record.Provider != p.ID || record.Model != modelID || record.EndpointHash != endpointHash {
		for _, call := range m.ToolCalls {
			input = append(input, callItem(call, ""))
		}
		if m.Content != "" {
			input = append(input, responses.ResponseInputItemParamOfMessage(m.Content, "assistant"))
		}
		return input
	}
	var original strings.Builder
	for _, part := range record.Items {
		if part.Type == "message" {
			original.WriteString(part.Text)
		}
	}
	sameText := original.String() == m.Content
	wroteText := false
	calls := make(map[string]ToolCall, len(m.ToolCalls))
	for _, call := range m.ToolCalls {
		calls[call.ID] = call
	}
	for _, part := range record.Items {
		switch part.Type {
		case "message":
			text := part.Text
			if !sameText {
				if wroteText {
					continue
				}
				text = m.Content
			}
			if text != "" {
				msg := responses.ResponseInputItemParamOfMessage(text, "assistant")
				msg.OfMessage.Phase = responses.EasyInputMessagePhase(part.Phase)
				input = append(input, msg)
				wroteText = true
			}
		case "function_call":
			if c, ok := calls[part.CallID]; ok {
				input = append(input, callItem(c, part.ID))
				delete(calls, part.CallID)
			}
		case "reasoning", "web_search_call", "file_search_call", "x_search_call", "code_interpreter_call", "custom_tool_call":
			var item responses.ResponseOutputItemUnion
			if len(part.Payload) == 0 || json.Unmarshal(part.Payload, &item) != nil || item.Type != part.Type {
				continue
			}
			if item.Type == "reasoning" && item.EncryptedContent == "" {
				continue
			}
			if item.Type == "custom_tool_call" && xaiSearchKind(p.Vendor, item.CallID, item.Name) == "" {
				continue
			}
			input = append(input, param.Override[responses.ResponseInputItemUnionParam](part.Payload))
		}
	}
	if !wroteText && m.Content != "" {
		input = append(input, responses.ResponseInputItemParamOfMessage(m.Content, "assistant"))
	}
	for _, c := range m.ToolCalls {
		if _, ok := calls[c.ID]; ok {
			input = append(input, callItem(c, ""))
		}
	}
	return input
}

func responseResult(vendor Vendor, reply *responses.Response) (Result, error) {
	reason := string(reply.Status)
	if reason == "" {
		reason = "completed"
	}
	truncated := reason == "incomplete" && reply.Error.Message == "" && reply.IncompleteDetails.Reason == "max_output_tokens"
	var terminalErr error
	if reply.Error.Message != "" || reason != "completed" {
		terminalErr = &UpstreamError{Status: http.StatusOK, Body: snippet(fmt.Sprintf("response.%s %s %s %s", reason, reply.Error.Code, reply.Error.Message, reply.IncompleteDetails.Reason))}
		if !truncated {
			return Result{}, terminalErr
		}
		reason = "max_output_tokens"
	}
	result := newResult(reply.ID, reason)
	result.Usage = NormalizeUsage([]byte(reply.Usage.RawJSON()))
	for _, item := range reply.Output {
		part := model.OutputItem{Type: item.Type, ID: item.ID}
		switch item.Type {
		case "message":
			for _, c := range item.Content {
				switch c.Type {
				case "refusal":
					if !truncated {
						return Result{}, &UpstreamError{Status: http.StatusOK, Body: snippet("response.refusal: " + c.Refusal)}
					}
				case "output_text":
					part.Text += c.Text
				}
			}
			part.Phase = string(item.Phase)
			result.Text += part.Text
		case "function_call":
			// 截断时不执行本地调用，即使终帧带有完整参数。
			if truncated {
				continue
			}
			if item.Status != "" && item.Status != "completed" {
				return Result{}, fmt.Errorf("providers: 调用 %q 仍处于 %s", item.CallID, item.Status)
			}
			part.CallID = item.CallID
			result.ToolCalls = append(result.ToolCalls, ToolCall{ID: item.CallID, Name: item.Name, Arguments: item.Arguments.OfString})
		case "computer_call", "local_shell_call", "apply_patch_call", "mcp_approval_request":
			if truncated {
				continue
			}
			return Result{}, fmt.Errorf("providers: 上游请求的 %q 需要专用执行器", item.Type)
		case "reasoning":
			for _, summary := range item.Summary {
				if result.Reasoning != "" {
					result.Reasoning += "\n\n"
				}
				result.Reasoning += summary.Text
			}
			// 思考摘要可以展示，未完成的原生思考项不能续传。
			if truncated && item.Status != "" && item.Status != "completed" {
				continue
			}
			part.Payload = json.RawMessage(item.RawJSON())
		default:
			event := hostedItem(vendor, item, !truncated)
			if truncated && (event == nil || event.State != "completed") {
				continue
			}
			if item.Type == "custom_tool_call" {
				if event == nil {
					return Result{}, fmt.Errorf("providers: 上游请求的 %q 需要专用执行器", item.Type)
				}
				part.CallID = item.CallID
			}
			part.Payload = json.RawMessage(item.RawJSON())
			if event != nil {
				result.ServerTools = append(result.ServerTools, *event)
			}
		}
		result.Exchange.Items = append(result.Exchange.Items, part)
	}
	if truncated {
		return result, terminalErr
	}
	return result.checked()
}

func appendResponseText(text *strings.Builder, item responses.ResponseOutputItemUnion) {
	if item.Type != "message" {
		return
	}
	for _, content := range item.Content {
		if content.Type == "output_text" {
			text.WriteString(content.Text)
		}
	}
}

func isHostedType(kind string) bool {
	switch kind {
	case "web_search_call", "x_search_call", "file_search_call", "code_interpreter_call", "code_execution_call", "image_generation_call", "mcp_call":
		return true
	}
	return false
}

// xAI 用保留的 call_id 前缀区分两种已由上游处理的搜索。
// 兼容网关还需匹配工具名，避免只凭前缀误认客户端自定义工具。
// https://docs.x.ai/developers/tools/tool-usage-details#using-responses-api
func xaiSearchKind(vendor Vendor, callID, name string) string {
	if vendor == VendorOpenAI {
		return ""
	}
	switch {
	case strings.HasPrefix(callID, "xs_"):
		if vendor == VendorXAI {
			return "x_search"
		}
		switch name {
		case "x_user_search", "x_keyword_search", "x_semantic_search", "x_thread_fetch":
			return "x_search"
		}
	case strings.HasPrefix(callID, "as_"):
		if vendor == VendorXAI || name == "pdf_search" || name == "pdf_browse" || name == "attachment_search" {
			return "attachment_search"
		}
	}
	return ""
}

func hostedItem(vendor Vendor, item responses.ResponseOutputItemUnion, done bool) *ToolEvent {
	kind := ""
	if isHostedType(item.Type) {
		kind = strings.TrimSuffix(item.Type, "_call")
	} else if item.Type == "custom_tool_call" {
		kind = xaiSearchKind(vendor, item.CallID, item.Name)
	}
	if kind == "" {
		return nil
	}
	e := &ToolEvent{ItemID: item.ID, Kind: kind, State: item.Status, Query: item.Action.Query, Queries: item.Action.Queries}
	if item.Type == "custom_tool_call" {
		if e.State == "" {
			e.State = "in_progress"
			if done {
				e.State = "completed"
			}
		}
		if e.Query == "" && item.Input != "" {
			var input struct {
				Query string `json:"query"`
			}
			if json.Unmarshal([]byte(item.Input), &input) == nil {
				e.Query = input.Query
			}
		}
	}
	if e.Query != "" {
		e.Queries = append([]string{e.Query}, e.Queries...)
	}
	for _, source := range item.Action.Sources {
		if strings.HasPrefix(source.URL, "https://") || strings.HasPrefix(source.URL, "http://") {
			var title string
			_ = json.Unmarshal([]byte(source.JSON.ExtraFields["title"].Raw()), &title)
			e.Sources = append(e.Sources, ToolSource{Type: string(source.Type), URL: source.URL, Title: title})
		}
	}
	return e
}

type responseSlot struct {
	item      responses.ResponseOutputItemUnion
	arguments strings.Builder
	text      map[int64]*responseTextPart
	textID    string
	done      bool
}

type responseTextPart struct {
	deltas []string
	final  string
	done   bool
}

func getResponseSlot(slots map[int64]*responseSlot, index int64) *responseSlot {
	slot := slots[index]
	if slot == nil {
		slot = &responseSlot{}
		slots[index] = slot
	}
	return slot
}

// completeText 只用有序的、可归属到消息项的文本补齐缺失的 item.done。
func (s *responseSlot) completeText() {
	item := &s.item
	if len(s.text) == 0 || (item.Type != "" && item.Type != "message") || (s.done && len(item.Content) != 0) {
		return
	}
	item.Type = "message"
	if item.ID == "" {
		item.ID = s.textID
	}
	item.Content = make([]responses.ResponseOutputMessageContentUnion, 0, len(s.text))
	for _, index := range slices.Sorted(maps.Keys(s.text)) {
		part := s.text[index]
		var text string
		if part.done {
			text = part.final
		} else {
			text = strings.Join(part.deltas, "")
		}
		item.Content = append(item.Content, responses.ResponseOutputMessageContentUnion{Type: "output_text", Text: text})
	}
}

// HTTP SSE 的标准终态包含 response.output。部分网关只在 output_item.done 给最终项，
// 还有些只给 arguments.done。按 output_index 归并，到 completed 才准交给执行器。
func collectResponse(vendor Vendor, stream *ssestream.Stream[responses.ResponseStreamEventUnion], emit func(Delta), trace *model.CallLog) (Result, error) {
	defer stream.Close()
	slots := map[int64]*responseSlot{}
	var text []string
	var reasoning strings.Builder
	var unorderedText bool
	var responseID, lastEventType string
	for stream.Next() {
		e := stream.Current()
		lastEventType = e.Type
		if e.Response.ID != "" {
			responseID = e.Response.ID
		}
		if trace != nil {
			trace.LastEvent, trace.ResponseID = lastEventType, responseID
		}
		index := e.OutputIndex
		if !e.JSON.OutputIndex.Valid() || index < 0 {
			index = -1
		}
		switch e.Type {
		case "response.output_text.delta", "response.output_text.done":
			if e.Type == "response.output_text.delta" && e.Delta != "" {
				text = append(text, e.Delta)
				if emit != nil {
					emit(Delta{Text: e.Delta})
				}
			}
			if index < 0 {
				unorderedText = true
				continue
			}
			slot := getResponseSlot(slots, index)
			if e.ItemID != "" {
				if slot.textID != "" && slot.textID != e.ItemID {
					unorderedText = true
				}
				slot.textID = e.ItemID
			}
			if slot.text == nil {
				slot.text = make(map[int64]*responseTextPart)
			}
			part := slot.text[e.ContentIndex]
			if part == nil {
				part = &responseTextPart{}
				slot.text[e.ContentIndex] = part
			}
			if e.Type == "response.output_text.done" && e.JSON.Text.Valid() {
				part.final, part.done = e.Text, true
			} else if e.Delta != "" {
				part.deltas = append(part.deltas, e.Delta)
			}
		case "response.reasoning_text.delta", "response.reasoning_summary_text.delta", "response.reasoning_summary_part.done":
			delta := e.Delta
			if e.Type == "response.reasoning_summary_part.done" && reasoning.Len() != 0 {
				delta = "\n\n"
			}
			reasoning.WriteString(delta)
			if emit != nil && delta != "" {
				emit(Delta{Reasoning: delta})
			}
		case "response.output_item.added", "response.output_item.done":
			slot := getResponseSlot(slots, index)
			slot.item = e.Item
			slot.done = e.Type == "response.output_item.done"
			slot.arguments.Reset()
			slot.arguments.WriteString(e.Item.Arguments.OfString)
			if emit != nil {
				if tool := hostedItem(vendor, e.Item, slot.done); tool != nil {
					emit(Delta{Tool: tool})
				}
			}
		case "response.function_call_arguments.delta", "response.function_call_arguments.done":
			slot := slots[index]
			if slot == nil || slot.item.Type != "function_call" || e.ItemID != "" && slot.item.ID != e.ItemID {
				return Result{}, fmt.Errorf("providers: 工具参数没有对应的 output item %q", e.ItemID)
			}
			if e.Type == "response.function_call_arguments.done" {
				if e.JSON.Arguments.Valid() {
					slot.arguments.Reset()
					slot.arguments.WriteString(e.Arguments)
				}
				slot.item.Arguments.OfString = slot.arguments.String()
				slot.item.Status = "completed"
				slot.done = true
			} else {
				slot.arguments.WriteString(e.Delta)
			}
		case "response.failed", "response.error", "error", "response.refusal", "response.refusal.delta", "response.refusal.done":
			return Result{}, responseStreamError(&e)
		case "response.completed", "response.incomplete":
			reply := e.Response
			truncated := e.Type == "response.incomplete"
			if truncated {
				if reply.IncompleteDetails.Reason != "max_output_tokens" || reply.Error.Message != "" {
					return Result{}, responseStreamError(&e)
				}
				reply.Status = "incomplete"
			} else if !e.JSON.Response.Valid() {
				return Result{}, errors.New("providers: response.completed 缺少 response 对象")
			}
			if reply.ID == "" {
				reply.ID = responseID
			}
			var unorderedItem, unorderedBody bool
			useSlots := !reply.JSON.Output.Valid() || truncated && len(reply.Output) == 0
			if useSlots {
				hasText := false
				// 复用同一 output_index 作为文本和工具的网关没有可证明的输出顺序。
				for _, slot := range slots {
					if len(slot.text) != 0 && (slot.item.Type != "" && slot.item.Type != "message" ||
						slot.textID != "" && slot.item.ID != "" && slot.textID != slot.item.ID) {
						unorderedText = true
					}
				}
				for _, i := range slices.Sorted(maps.Keys(slots)) {
					slot := slots[i]
					if !truncated && slot.item.Type == "function_call" && !slot.done {
						return Result{}, fmt.Errorf("providers: 工具参数尚未完成 %q", slot.item.CallID)
					}
					if !unorderedText {
						slot.completeText()
					}
					item := slot.item
					if truncated && slot.done && item.Status == "" && (isHostedType(item.Type) || item.Type == "custom_tool_call") {
						item.Status = "completed"
					}
					if slot.done || item.Type == "message" && len(item.Content) != 0 || isHostedType(item.Type) {
						reply.Output = append(reply.Output, item)
						unorderedItem = unorderedItem || i < 0 && strings.HasSuffix(item.Type, "_call")
						hasText = hasText || item.Type == "message" && slices.ContainsFunc(item.Content, func(c responses.ResponseOutputMessageContentUnion) bool {
							return c.Type == "output_text" && c.Text != ""
						})
					}
				}
				// 兼容只流文本、终帧只带用量的网关；无序正文不充作工具位置的证据。
				if unorderedText && !hasText && len(text) != 0 {
					unorderedBody = len(reply.Output) != 0
					reply.Output = append(reply.Output, responses.ResponseOutputItemUnion{Type: "message",
						Content: []responses.ResponseOutputMessageContentUnion{{Type: "output_text", Text: strings.Join(text, "")}}})
				}
			}
			result, err := responseResult(vendor, &reply)
			if err != nil && !truncated {
				return Result{}, err
			}
			if unorderedItem && len(result.Exchange.Items) != 0 {
				// 保存调用事实，但缺失 output_index 的工具不能作为有序记录续传或定位。
				first, unindexed := result.Exchange.Items[0], slots[-1].item
				if first.Type == unindexed.Type && first.ID == unindexed.ID {
					result.Exchange.Items = result.Exchange.Items[1:]
				}
			}
			if unorderedBody {
				result.Exchange.Items = result.Exchange.Items[:len(result.Exchange.Items)-1]
			}
			if truncated {
				streamed := strings.Join(text, "")
				if result.Text == "" && !unorderedText && !useSlots {
					var body strings.Builder
					for _, index := range slices.Sorted(maps.Keys(slots)) {
						slot := slots[index]
						slot.completeText()
						appendResponseText(&body, slot.item)
					}
					result.Text = body.String()
				}
				if result.Text == "" || strings.HasPrefix(streamed, result.Text) {
					result.Text = streamed
				}
				if suffix, ok := strings.CutPrefix(result.Text, streamed); emit != nil && ok && suffix != "" {
					emit(Delta{Text: suffix})
				}
			}
			if result.Reasoning == "" {
				result.Reasoning = reasoning.String()
			}
			if !truncated && emit != nil && len(text) == 0 && result.Text != "" {
				emit(Delta{Text: result.Text})
			}
			return result, err
		default:
			if !strings.HasPrefix(e.Type, "response.") {
				continue
			}
			name, state, found := strings.Cut(strings.TrimPrefix(e.Type, "response."), ".")
			if found && strings.HasSuffix(name, "_call") && e.ItemID != "" {
				if emit != nil {
					emit(Delta{Tool: &ToolEvent{ItemID: e.ItemID, Kind: strings.TrimSuffix(name, "_call"), State: state}})
				}
				if index >= 0 && isHostedType(name) {
					slot := getResponseSlot(slots, index)
					if slot.item.Type == "" {
						slot.item = responses.ResponseOutputItemUnion{Type: name, ID: e.ItemID}
					}
					if !slot.done && slot.item.Type == name && slot.item.ID == e.ItemID {
						slot.item.Status = state
					}
				}
			}
		}
	}
	if err := stream.Err(); err != nil {
		return Result{}, err
	}
	if len(text) == 0 && len(slots) == 0 {
		return Result{}, ErrEmpty
	}
	return Result{}, fmt.Errorf("providers: Responses 流在事件 %q 后结束，%w（response_id=%q）", lastEventType, errResponseTerminal, responseID)
}

func responseStreamError(e *responses.ResponseStreamEventUnion) error {
	return &UpstreamError{Status: http.StatusOK, Body: snippet(e.Type + " " + e.Response.Error.Message + " " + e.Response.IncompleteDetails.Reason + " " + e.Message + " " + e.Delta + " " + e.Refusal)}
}
