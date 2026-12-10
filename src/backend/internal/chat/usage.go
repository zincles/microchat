// 预算与占用：`GET /sessions/{session_id}/context` 的那几个数字（**全是估算**）。
//
// 口径（照旧版，一字不改）：
//
//	ctx_len        = 用户覆盖 > 上游发现 > 设置兜底（`registry.ContextLen` 一处解析）
//	max_output     = 上游发现，缺省 4096
//	budget_tokens  = ctx_len − 输出预留（**没有别的上限** —— 别吃到爆由触发阈值负责）
//	trigger_tokens = 用户设的，缺省 = 预算 × 0.8（自动压缩在 80% 触发）
//	used_tokens    = 最终请求里上下文字段（含工具声明和回放项）的字符估算
//	remaining      = 预算 − 占用，**超了就照实报负数**（夹到 0 会把"超了多少"藏起来）
//
// `last_prompt_tokens` 是唯一来自上游的地面真相（上一轮 `usage` 报的）—— 摆出来是为了让
// "估算漂没漂"一眼可见。
package chat

import (
	"encoding/json"
	"strings"

	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/registry"
	"microchat/internal/state"
	"microchat/internal/store"
)

// defaultMaxOutput：上游没报 `max_output` 时的输出预留。
const defaultMaxOutput = 4096

// ContextUsage：`GET /sessions/{session_id}/context` 的响应 —— **只有数字**
// （不必为了一个数去拉整份 `/outgoing`：长战役那是上百 KB）。
type ContextUsage struct {
	UsedTokens      int     `json:"used_tokens"`
	BudgetTokens    int     `json:"budget_tokens"`
	TriggerTokens   int     `json:"trigger_tokens"`
	RemainingTokens int     `json:"remaining_tokens"`
	CtxLen          int     `json:"ctx_len"`
	MaxOutput       int     `json:"max_output"`
	Ratio           float64 `json:"ratio"`
	// Estimated：恒 true —— 这是估算，不是上游计数。
	Estimated        bool `json:"estimated"`
	LastPromptTokens int  `json:"last_prompt_tokens"`
	OverBudget       bool `json:"over_budget"`
	// FlowNodes：FlowAgent 的节点级上下文。普通 Prompt Agent 不出现（omitempty）。
	// 顶层 used/budget 取其中**占用比例最高**的节点 —— 环只回答“哪个节点最紧”。
	FlowNodes []FlowContextNode `json:"flow_nodes,omitempty"`
}

type FlowContextNode struct {
	ID           string  `json:"id"`
	Label        string  `json:"label"`
	Provider     string  `json:"provider"`
	Model        string  `json:"model"`
	UsedTokens   int     `json:"used_tokens"`
	BudgetTokens int     `json:"budget_tokens"`
	CtxLen       int     `json:"ctx_len"`
	MaxOutput    int     `json:"max_output"`
	PromptTokens int     `json:"prompt_tokens"`
	Ratio        float64 `json:"ratio"`
	OverBudget   bool    `json:"over_budget"`
}

// ContextUsage：算这次出站的占用。
func (s *Service) ContextUsage(session model.Session) (ContextUsage, error) {
	files, err := s.files()
	if err != nil {
		return ContextUsage{}, err
	}
	return s.contextUsage(session, files)
}

func (s *Service) contextUsage(session model.Session, files *configSnapshot) (ContextUsage, error) {
	chatConfig := files.cfg.Chat
	if _, ok := files.flowAgentOf(session); ok {
		trace, hasTrace := s.FlowTrace(session.ID)
		if !hasTrace {
			return ContextUsage{Estimated: true}, nil
		}
		return s.flowContextUsage(session, trace, chatConfig)
	}
	outgoing, messages, err := s.outgoing(session, files)
	if err != nil {
		return ContextUsage{}, err
	}
	call, err := s.prepareChat(session, outgoing, messages, files, nil)
	if err != nil {
		return ContextUsage{}, err
	}
	input, err := call.contextInput()
	if err != nil {
		return ContextUsage{}, err
	}

	row, err := s.Store.GetModel(session.Provider, input.Model)
	if err != nil {
		return ContextUsage{}, err
	}
	ctxLen, maxOutput, budget, trigger := contextBudget(row, chatConfig)
	var tokenizer json.RawMessage
	if row != nil {
		tokenizer = row.Tokenizer
	}
	ratio := state.TokenizerRatio(tokenizer)
	used := input.estimate(ratio)
	return ContextUsage{
		UsedTokens:       used,
		BudgetTokens:     budget,
		TriggerTokens:    trigger,
		RemainingTokens:  budget - used,
		CtxLen:           ctxLen,
		MaxOutput:        maxOutput,
		Ratio:            ratio,
		Estimated:        true,
		LastPromptTokens: lastPromptTokens(messages),
		OverBudget:       used > budget,
	}, nil
}

// 只量模型的输入材料。SDK 序列化后的字段已包含同协议回放、宏和会话覆盖。
// JSON 的字符数是近似值，上一发实际的 prompt_tokens 单独显示。
type contextInput struct {
	Model                                           string
	Messages, Input, Instructions, Tools, Functions json.RawMessage
	System, SystemInstruction, Contents, ToolConfig json.RawMessage
	ToolChoice                                      json.RawMessage `json:"tool_choice"`
	FunctionCall                                    json.RawMessage `json:"function_call"`
	ResponseFormat                                  json.RawMessage `json:"response_format"`
	Text                                            struct{ Format json.RawMessage }
	GenerationConfig                                struct{ ResponseSchema, ResponseJsonSchema json.RawMessage }
	OutputConfig                                    struct{ Format json.RawMessage } `json:"output_config"`
}

func (call preparedChat) contextInput() (contextInput, error) {
	var input contextInput
	if call.backend.Name == providers.BackendFallback {
		// 离线会话也显示本地历史的估算。dummy 用同一 SDK 构造，整个预演不联网。
		call.wire = providers.Provider{Vendor: providers.VendorDummy}
	}
	req, err := providers.Build(call.wire, call.request)
	if err != nil {
		return input, err
	}
	defer req.Body.Close()
	err = json.NewDecoder(req.Body).Decode(&input)
	if input.Model == "" && call.wire.EffectiveProtocol() == providers.ProtocolGemini {
		// Gemini 通过 URL 选择模型，覆盖值已在构造请求时校验。
		input.Model = call.request.Model
		if raw, ok := call.request.Override["model"]; ok && err == nil {
			err = json.Unmarshal(raw, &input.Model)
		}
	}
	return input, err
}

func (input contextInput) estimate(ratio float64) int {
	total := 0
	for _, field := range []json.RawMessage{input.Messages, input.Input, input.Instructions, input.Tools, input.ToolChoice,
		input.Functions, input.FunctionCall, input.ResponseFormat, input.Text.Format, input.System, input.SystemInstruction,
		input.Contents, input.ToolConfig, input.GenerationConfig.ResponseSchema, input.GenerationConfig.ResponseJsonSchema, input.OutputConfig.Format} {
		total += state.EstimateTokens(string(field), ratio)
	}
	return total
}

// flowContextUsage：FlowAgent 的上下文账。每个 LLM 节点按**自己的模型**算预算，
// 顶层取占用比例最高的那个（环不能把不同模型的分母混成一个）。
func (s *Service) flowContextUsage(session model.Session, trace FlowRunTrace, chatConfig config.ChatConfig) (ContextUsage, error) {
	out := ContextUsage{Estimated: true}
	for _, step := range trace.Steps {
		if step.Type != "llm" {
			continue
		}
		used := 0
		if len(step.Usage) > 0 {
			var usage providers.Usage
			if json.Unmarshal(step.Usage, &usage) == nil {
				used = int(usage.PromptTokens)
			}
		}
		provider, modelID := step.Provider, step.Model
		if strings.TrimSpace(provider) == "" {
			provider = session.Provider
		}
		if strings.TrimSpace(modelID) == "" {
			modelID = session.Model
		}
		row, err := s.Store.GetModel(provider, modelID)
		if err != nil {
			return ContextUsage{}, err
		}
		ctxLen, maxOutput, budget, trigger := contextBudget(row, chatConfig)
		ratio := 0.0
		if budget > 0 {
			ratio = float64(used) / float64(budget)
		}
		node := FlowContextNode{
			ID: step.ID, Label: step.Label, Provider: provider, Model: modelID,
			UsedTokens: used, BudgetTokens: budget, CtxLen: ctxLen, MaxOutput: maxOutput,
			PromptTokens: used, Ratio: ratio, OverBudget: used > budget,
		}
		out.FlowNodes = append(out.FlowNodes, node)
		if len(out.FlowNodes) == 1 || node.Ratio > out.Ratio {
			out.UsedTokens, out.BudgetTokens, out.CtxLen, out.MaxOutput = node.UsedTokens, node.BudgetTokens, node.CtxLen, node.MaxOutput
			out.Ratio, out.OverBudget, out.LastPromptTokens = node.Ratio, node.OverBudget, node.PromptTokens
			out.TriggerTokens = trigger
			out.RemainingTokens = budget - used
			out.Estimated = used == 0
		}
	}
	return out, nil
}

// contextBudget 是普通 Agent 与 Flow 节点共同的输入预算计算。
func contextBudget(row *store.ModelRow, chatConfig config.ChatConfig) (int, int, int, int) {
	var override, discovered, reportedMax *int64
	if row != nil {
		override, discovered, reportedMax = row.ContextOverride, row.ContextLength, row.MaxOutput
	}
	ctxLen := registry.ContextLen(override, discovered, chatConfig.ModelContextTokens)
	maxOutput := defaultMaxOutput
	if reportedMax != nil && *reportedMax >= 0 {
		maxOutput = int(*reportedMax)
	}
	budget := ctxLen - maxOutput
	if budget < 0 {
		budget = 0
	}
	trigger := budget * 8 / 10
	if chatConfig.CompactTriggerTokens != nil {
		trigger = *chatConfig.CompactTriggerTokens
	}
	return ctxLen, maxOutput, budget, trigger
}

// lastPromptTokens：最近一条带用量的消息里那个 `prompt_tokens`。
//
// 认不出来（老消息没有 usage，或那份 usage 不认识）⇒ 0：没数据就报没有。
func lastPromptTokens(messages []model.Message) int {
	for index := len(messages) - 1; index >= 0; index-- {
		message := &messages[index]
		raw := message.Usage
		if len(message.Exchanges) > 1 {
			last := message.Exchanges[len(message.Exchanges)-1]
			if last != nil && last.NodeID == "" {
				// 合并候选的用量是各轮合计，最近一次上下文占用取最后一发。
				raw = last.Usage
			}
		}
		if len(raw) == 0 {
			continue
		}
		var usage struct {
			PromptTokens int `json:"prompt_tokens"`
		}
		if json.Unmarshal(raw, &usage) == nil {
			return usage.PromptTokens
		}
	}
	return 0
}
