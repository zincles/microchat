package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/genai"

	"microchat/internal/model"
)

var geminiAPIVersion = regexp.MustCompile(`^v[0-9]+(?:(?:alpha|beta)[0-9]*)?$`)

func geminiClient(ctx context.Context, client *http.Client, p Provider) (*genai.Client, error) {
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	version := "v1beta"
	if i := strings.LastIndexByte(base, '/'); i > strings.Index(base, "://")+2 && geminiAPIVersion.MatchString(base[i+1:]) {
		version, base = base[i+1:], base[:i]
	}
	key := p.APIKey
	if key == "" {
		// SDK 要求非空值，否则会读取环境变量。公共传输层会在发出请求前移除此占位值。
		key = "microchat-no-gemini-api-key"
	}
	return genai.NewClient(ctx, &genai.ClientConfig{
		Backend:    genai.BackendGeminiAPI,
		APIKey:     key,
		HTTPClient: client,
		HTTPOptions: genai.HTTPOptions{
			BaseURL:    base,
			APIVersion: version,
		},
	})
}

func listGeminiModels(ctx context.Context, client *http.Client, p Provider) ([]NativeModel, error) {
	sdk, err := geminiClient(ctx, client, p)
	if err != nil {
		return nil, err
	}
	var models []NativeModel
	for entry, err := range sdk.Models.All(ctx) {
		if err != nil {
			return nil, err
		}
		if entry == nil || entry.SupportedActions != nil && !slices.Contains(entry.SupportedActions, "generateContent") {
			continue
		}
		if id := strings.TrimPrefix(entry.Name, "models/"); id != "" {
			models = append(models, NativeModel{
				ID: id, Name: entry.DisplayName,
				ContextLength: int64(entry.InputTokenLimit), MaxOutput: int64(entry.OutputTokenLimit),
			})
		}
	}
	return models, nil
}

func invokeGemini(ctx context.Context, client *http.Client, p Provider, r Request, emit func(Delta), trace *model.CallLog) (Result, error) {
	contents, config, err := geminiParams(p, r)
	if err != nil {
		return Result{}, err
	}
	sdk, err := geminiClient(ctx, client, p)
	if err != nil {
		return Result{}, err
	}
	output := geminiOutput{result: newResult("", "")}
	if r.Stream {
		for chunk, err := range sdk.Models.GenerateContentStream(ctx, r.Model, contents, config) {
			if err != nil {
				var apiErr genai.APIError
				if errors.As(err, &apiErr) {
					return Result{}, &UpstreamError{Status: http.StatusOK, Body: snippet(apiErr.Error())}
				}
				return Result{}, err
			}
			if err := output.append(chunk, emit, trace); err != nil {
				return Result{}, err
			}
		}
		if len(output.result.ToolCalls) != 0 && output.result.Exchange.FinishReason == "" {
			return Result{}, io.ErrUnexpectedEOF
		}
	} else {
		reply, err := sdk.Models.GenerateContent(ctx, r.Model, contents, config)
		if err != nil {
			return Result{}, err
		}
		if err := output.append(reply, nil, trace); err != nil {
			return Result{}, err
		}
	}
	return output.finish()
}

func geminiParams(p Provider, r Request) ([]*genai.Content, *genai.GenerateContentConfig, error) {
	if r.MaxTokens > math.MaxInt32 {
		return nil, nil, fmt.Errorf("providers: Gemini 输出 token 上限超过 %d", math.MaxInt32)
	}
	config := &genai.GenerateContentConfig{
		MaxOutputTokens:       int32(max(0, r.MaxTokens)),
		ThinkingConfig:        geminiThinking(r.Model, r.ThinkingLevel),
		AutomaticContinuation: new(false),
	}
	if r.Temperature != nil {
		config.Temperature = new(float32(*r.Temperature))
	}
	var declarations []*genai.FunctionDeclaration
	for _, tool := range r.Tools {
		if !p.sendsTool(tool) {
			continue
		}
		if tool.Function == nil {
			return nil, nil, fmt.Errorf("providers: Gemini 缺少 %q 的工具定义", tool.Type)
		}
		f := tool.Function
		decl := &genai.FunctionDeclaration{Name: f.Name, Description: f.Description}
		if schema := bytes.TrimSpace(f.Parameters); len(schema) != 0 {
			if schema[0] != '{' || !json.Valid(schema) {
				return nil, nil, fmt.Errorf("providers: Gemini 工具 %q 的参数声明必须为 JSON 对象", f.Name)
			}
			decl.ParametersJsonSchema = f.Parameters
		}
		declarations = append(declarations, decl)
	}
	if len(declarations) != 0 {
		config.Tools = []*genai.Tool{{FunctionDeclarations: declarations}}
		if r.ToolChoice != "" {
			choice := &genai.FunctionCallingConfig{}
			switch r.ToolChoice {
			case "auto":
				choice.Mode = genai.FunctionCallingConfigModeAuto
			case "required":
				choice.Mode = genai.FunctionCallingConfigModeAny
			case "none":
				choice.Mode = genai.FunctionCallingConfigModeNone
			default:
				choice.Mode = genai.FunctionCallingConfigModeAny
				choice.AllowedFunctionNames = []string{r.ToolChoice}
			}
			config.ToolConfig = &genai.ToolConfig{FunctionCallingConfig: choice}
		}
	}

	var contents []*genai.Content
	var system []*genai.Part
	var pending map[string]*genai.FunctionCall
	endpoint := nativeEndpointHash(p)
	lastUser := len(r.Messages) - 1
	for ; lastUser >= 0; lastUser-- {
		m := r.Messages[lastUser]
		if m.Role == "user" && m.Content != "" {
			break
		}
	}
	mergeTool := false
	for source, m := range r.Messages {
		var role string
		var parts []*genai.Part
		switch m.Role {
		case "system", "developer":
			if m.Content != "" {
				system = append(system, genai.NewPartFromText(m.Content))
			}
			continue
		case "user":
			role = genai.RoleUser
			if m.Content != "" {
				parts = []*genai.Part{genai.NewPartFromText(m.Content)}
			}
		case "assistant":
			role = genai.RoleModel
			var err error
			parts, err = geminiAssistant(p, r.Model, endpoint, source > lastUser, m)
			if err != nil {
				return nil, nil, err
			}
			callIndex := 0
			for _, part := range parts {
				if part.FunctionCall != nil {
					if pending == nil {
						pending = make(map[string]*genai.FunctionCall, len(m.ToolCalls))
					}
					pending[m.ToolCalls[callIndex].ID] = part.FunctionCall
					callIndex++
				}
			}
		case "tool":
			role = genai.RoleUser
			call := pending[m.ToolCallID]
			if call == nil {
				return nil, nil, fmt.Errorf("providers: 工具结果 %q 缺少对应的 Gemini 调用", m.ToolCallID)
			}
			delete(pending, m.ToolCallID)
			parts = []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
				ID: call.ID, Name: call.Name, Response: map[string]any{"output": m.Content},
			}}}
		default:
			return nil, nil, fmt.Errorf("providers: 未知消息角色 %q", m.Role)
		}
		if len(parts) == 0 {
			continue
		}
		index := len(contents)
		if m.Role == "tool" && mergeTool {
			index--
			contents[index].Parts = append(contents[index].Parts, parts...)
		} else {
			contents = append(contents, &genai.Content{Role: role, Parts: parts})
		}
		mergeTool = m.Role == "tool"
		if r.previewItem != nil {
			r.previewItem(source, index)
		}
	}
	if len(system) != 0 {
		config.SystemInstruction = &genai.Content{Parts: system}
	}
	return contents, config, nil
}

func geminiThinking(modelID, requested string) *genai.ThinkingConfig {
	key := normalizeThinkingModel(modelID)
	level := strings.ToLower(strings.TrimSpace(requested))
	config := &genai.ThinkingConfig{IncludeThoughts: level != "off"}
	switch {
	case strings.HasPrefix(key, "gemini-2-5-") && !strings.Contains(key, "flash-image"), strings.HasPrefix(key, "gemini-robotics-er-1-6"):
		pro := strings.HasPrefix(key, "gemini-2-5-pro")
		var budget int32
		switch level {
		case "off":
			if pro {
				budget = 128
			}
		case "minimal":
			budget = 512
		case "low":
			budget = 1024
		case "medium":
			budget = 8192
		case "high", "xhigh", "max":
			budget = 24576
			if pro {
				budget = 32768
			}
		default:
			return config
		}
		config.ThinkingBudget = &budget
	case geminiRequiresCallSignature(key), strings.HasPrefix(key, "gemini-robotics-er-2"):
		levels := ThinkingLevels(key)
		switch level {
		case "off", "minimal":
			level = "minimal"
			if !slices.Contains(levels, level) {
				level = "low"
			}
		case "low":
			if !slices.Contains(levels, level) {
				level = "minimal"
			}
		case "medium":
			if !slices.Contains(levels, level) {
				level = "high"
			}
		case "xhigh", "max":
			level = "high"
			if strings.HasPrefix(key, "gemini-4-neon") || strings.HasPrefix(key, "gemini-4-hydrogen") {
				level = "xhigh"
			}
		case "high":
		default:
			return config
		}
		config.ThinkingLevel = genai.ThinkingLevel(strings.ToUpper(level))
	default:
		return nil
	}
	return config
}

func geminiRequiresCallSignature(key string) bool {
	return strings.HasPrefix(key, "gemini-3-") || strings.HasPrefix(key, "gemini-4-")
}

func geminiAssistant(p Provider, modelID, endpoint string, currentTurn bool, m ChatMessage) ([]*genai.Part, error) {
	var parts []*genai.Part
	// 本地参数和正文仍是准据，只从同一渠道、端点以及模型的原生记录取回签名。
	record := m.Exchange
	native := record != nil && record.Provider == p.ID && record.Protocol == string(ProtocolGemini) &&
		strings.TrimPrefix(record.Model, "models/") == strings.TrimPrefix(modelID, "models/") && record.EndpointHash == endpoint
	appendCall := func(call ToolCall, wireID string, signature []byte) error {
		var args map[string]any
		if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil || args == nil {
			return fmt.Errorf("providers: Gemini 工具 %q 的参数必须为 JSON 对象", call.Name)
		}
		parts = append(parts, &genai.Part{
			FunctionCall:     &genai.FunctionCall{ID: wireID, Name: call.Name, Args: args},
			ThoughtSignature: signature,
		})
		return nil
	}
	callIndex := 0
	remaining := m.Content
	if native {
		sameText := true
		for _, item := range record.Items {
			if item.Type == "message" {
				remaining, sameText = strings.CutPrefix(remaining, item.Text)
				if !sameText {
					break
				}
			}
		}
		sameText = sameText && remaining == ""
		if !sameText {
			remaining = m.Content
		}
		for _, item := range record.Items {
			var signature []byte
			if len(item.Payload) != 0 && json.Unmarshal(item.Payload, &signature) != nil {
				signature = nil
			}
			switch item.Type {
			case "message":
				if sameText {
					parts = append(parts, &genai.Part{Text: item.Text, ThoughtSignature: signature})
				} else if remaining != "" {
					parts = append(parts, genai.NewPartFromText(m.Content))
					remaining = ""
				}
			case "reasoning":
				parts = append(parts, &genai.Part{Text: item.Text, Thought: true, ThoughtSignature: signature})
			case "function_call":
				if callIndex < len(m.ToolCalls) && item.CallID == m.ToolCalls[callIndex].ID {
					if err := appendCall(m.ToolCalls[callIndex], item.ID, signature); err != nil {
						return nil, err
					}
					callIndex++
				}
			}
		}
	}
	if remaining != "" {
		parts = append(parts, genai.NewPartFromText(m.Content))
	}
	for ; callIndex < len(m.ToolCalls); callIndex++ {
		call := m.ToolCalls[callIndex]
		var signature []byte
		if !native && currentTurn && callIndex == 0 && geminiRequiresCallSignature(normalizeThinkingModel(modelID)) {
			// Gemini 3/4 要求当前轮的每一步都有签名；该值是官方的跨模型历史回放标记。
			signature = []byte("skip_thought_signature_validator")
		}
		if err := appendCall(call, call.ID, signature); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

type geminiOutput struct {
	result    Result
	text      strings.Builder
	reasoning strings.Builder
	usage     *genai.GenerateContentResponseUsageMetadata
	finishErr error
}

func (o *geminiOutput) append(reply *genai.GenerateContentResponse, emit func(Delta), trace *model.CallLog) error {
	if reply.ResponseID != "" {
		o.result.Exchange.ResponseID = reply.ResponseID
	}
	if trace != nil {
		trace.LastEvent = "generateContent"
		trace.ResponseID = o.result.Exchange.ResponseID
	}
	if reply.UsageMetadata != nil {
		o.usage = reply.UsageMetadata
	}
	if feedback := reply.PromptFeedback; feedback != nil && feedback.BlockReason != "" && feedback.BlockReason != genai.BlockedReasonUnspecified {
		return &UpstreamError{Status: http.StatusOK, Body: snippet(string(feedback.BlockReason) + " " + feedback.BlockReasonMessage)}
	}
	for _, candidate := range reply.Candidates {
		if candidate == nil || candidate.Index != 0 {
			continue
		}
		o.setFinish(candidate)
		if candidate.Content != nil {
			for _, part := range candidate.Content.Parts {
				if part != nil {
					if err := o.appendPart(part, emit); err != nil {
						return err
					}
				}
			}
		}
		break
	}
	return nil
}

func (o *geminiOutput) appendPart(part *genai.Part, emit func(Delta)) error {
	item := model.OutputItem{Type: "message", Text: part.Text}
	if len(part.ThoughtSignature) != 0 {
		item.Payload, _ = json.Marshal(part.ThoughtSignature)
	}
	switch {
	case part.FunctionCall != nil:
		call := part.FunctionCall
		if len(call.PartialArgs) != 0 || call.WillContinue != nil && *call.WillContinue {
			return fmt.Errorf("providers: Gemini 工具 %q 的调用参数未完成", call.Name)
		}
		args := "{}"
		if len(call.Args) != 0 {
			encoded, err := json.Marshal(call.Args)
			if err != nil {
				return err
			}
			args = string(encoded)
		}
		id := call.ID
		if id == "" {
			id = "gemini_" + uuid.NewString()
		}
		item.Type, item.ID, item.CallID = "function_call", call.ID, id
		o.result.ToolCalls = append(o.result.ToolCalls, ToolCall{ID: id, Name: call.Name, Arguments: args})
	case part.Thought:
		item.Type = "reasoning"
		o.reasoning.WriteString(part.Text)
		if emit != nil && part.Text != "" {
			emit(Delta{Reasoning: part.Text})
		}
	case part.Text != "" || len(part.ThoughtSignature) != 0:
		o.text.WriteString(part.Text)
		if emit != nil && part.Text != "" {
			emit(Delta{Text: part.Text})
		}
	default:
		return nil
	}
	o.result.Exchange.Items = append(o.result.Exchange.Items, item)
	return nil
}

func (o *geminiOutput) setFinish(candidate *genai.Candidate) {
	switch candidate.FinishReason {
	case "", genai.FinishReasonUnspecified:
		return
	case genai.FinishReasonStop:
		if o.finishErr == nil {
			o.result.Exchange.FinishReason = "stop"
		}
		return
	case genai.FinishReasonMaxTokens:
		o.result.Exchange.FinishReason = "max_output_tokens"
	default:
		o.result.Exchange.FinishReason = string(candidate.FinishReason)
	}
	o.finishErr = &UpstreamError{Status: http.StatusOK, Body: snippet(string(candidate.FinishReason) + " " + candidate.FinishMessage)}
}

func (o *geminiOutput) finish() (Result, error) {
	r := o.result
	r.Text, r.Reasoning = o.text.String(), o.reasoning.String()
	if u := o.usage; u != nil {
		// Google 将思考计为输出，并在有托管工具时将工具结果另计为输入。
		prompt := int64(u.PromptTokenCount) + int64(u.ToolUsePromptTokenCount)
		completion := int64(u.CandidatesTokenCount) + int64(u.ThoughtsTokenCount)
		total := int64(u.TotalTokenCount)
		if total == 0 {
			total = prompt + completion
		}
		raw, _ := json.Marshal(u)
		r.Usage, _ = json.Marshal(Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: total,
			CachedTokens: int64(u.CachedContentTokenCount), ReasoningTokens: int64(u.ThoughtsTokenCount), Raw: raw})
	}
	if o.finishErr != nil {
		if r.OutputTruncated() {
			r.ToolCalls = nil
			r.Exchange.Items = slices.DeleteFunc(r.Exchange.Items, func(item model.OutputItem) bool { return item.Type == "function_call" })
			return r, o.finishErr
		}
		if r.Exchange.FinishReason == "max_output_tokens" {
			return Result{}, ErrEmpty
		}
		return Result{}, o.finishErr
	}
	return r.checked()
}
