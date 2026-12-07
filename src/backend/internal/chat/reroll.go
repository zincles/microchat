package chat

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/statelang"
	"microchat/internal/store"
	"microchat/internal/task"
)

// PrepareReroll 装配去掉尾条回复的历史，并在受理时固定配置和请求。
func (s *Service) PrepareReroll(session model.Session, messages []model.Message) (func(context.Context, uint64, *task.Guard) (model.Message, *task.Guard, error), error) {
	files, err := s.files()
	if err != nil {
		return nil, err
	}
	if _, ok := files.flowAgentOf(session); ok {
		return nil, store.InvalidError("FlowAgent 不使用重摇；请用「重新生成」（它会用当前历史重跑整张图）")
	}
	if len(messages) == 0 || messages[len(messages)-1].Role != model.RoleAssistant {
		return nil, store.InvalidError("这条会话的最后一条不是 assistant 回复，没有什么可重摇的")
	}
	targetID, runID := messages[len(messages)-1].ID, messages[len(messages)-1].RunID
	kept := messages[:len(messages)-1]
	outgoing, err := s.assembleMessages(session, kept, files)
	if err != nil {
		return nil, err
	}
	call, err := s.prepareChat(session, outgoing, kept, files, nil)
	if err != nil {
		return nil, err
	}
	if call.backend.Name == providers.BackendFallback {
		return nil, store.InvalidError("这条会话没有可用的模型，请先配置渠道或切换模型")
	}
	return func(ctx context.Context, token uint64, guard *task.Guard) (model.Message, *task.Guard, error) {
		started := time.Now()
		var steps []model.Message
		last, err := s.runChatRounds(ctx, session.ID, token, call, task.KindReroll, guard,
			func(_ int, message model.Message) error {
				steps = append(steps, message)
				return nil
			})
		if ctx.Err() != nil || (err != nil && last.message.Status != model.MessageStatusTruncated) {
			return model.Message{Status: last.message.Status}, last.guard, err
		}
		candidate := last.message
		if len(steps) > 0 {
			candidate = joinCandidateRounds(append(steps, last.message))
		}
		candidate.ID, candidate.RunID = targetID, runID
		candidate.DurationMS = new(time.Since(started).Milliseconds())
		return candidate, last.guard, err
	}, nil
}

// joinCandidateRounds 把工具轮与最终回复收在同一个候选里。各次调用的顺序和账目仍独立保存。
func joinCandidateRounds(steps []model.Message) model.Message {
	candidate := steps[0]
	candidate.Exchanges, candidate.Tools, candidate.ReasoningMS = nil, nil, nil
	var text, reasoning strings.Builder
	var thinkingMS int64
	for _, step := range steps {
		textBase := utf8.RuneCountInString(statelang.Scan(text.String()).Cleaned)
		bodyBase := text.Len()
		step.DirectExchange().LocateToolBodies(step.Content, step.Tools)
		for _, tool := range step.Tools {
			if tool.BodyOffset != nil && *tool.BodyOffset >= 0 && *tool.BodyOffset <= len(step.Content) {
				pos := utf8.RuneCountInString(statelang.Scan(step.Content[:*tool.BodyOffset]).Cleaned)
				tool.BodyOffset = new(bodyBase + *tool.BodyOffset)
				tool.TextOffset = new(textBase + pos)
			} else if tool.TextOffset != nil {
				tool.TextOffset = new(textBase + *tool.TextOffset)
			}
			candidate.Tools = append(candidate.Tools, tool)
		}
		text.WriteString(step.Content)
		reasoning.WriteString(step.Reasoning)
		if step.ReasoningMS != nil {
			thinkingMS += *step.ReasoningMS
			candidate.ReasoningMS = &thinkingMS
		}
		for _, exchange := range step.Exchanges {
			candidate.Exchanges = append(candidate.Exchanges, candidateExchange(exchange, step))
		}
	}
	candidate.Content, candidate.Reasoning = text.String(), reasoning.String()
	candidate.Status = steps[len(steps)-1].Status
	candidate.Usage = joinedUsage(candidate.Exchanges)
	return candidate
}

func candidateExchange(exchange *model.Exchange, step model.Message) *model.Exchange {
	if exchange.Protocol == string(providers.ProtocolChatCompletion) && step.Reasoning != "" {
		// Chat 的思考原本存在逐条消息上，合并后仍要能分轮回放。
		record := *exchange
		record.Items = slices.Concat(record.Items, []model.OutputItem{{Type: "reasoning", Text: step.Reasoning}})
		return &record
	}
	if exchange.Protocol != string(providers.ProtocolOpenAIResponse) {
		return exchange
	}
	// 缺 output_index 的函数调用没有原生位置。它的执行事实仍属于这一轮，保留通用配对。
	for _, tool := range step.Tools {
		if tool.Source != "client" {
			continue
		}
		if !slices.ContainsFunc(exchange.Items, func(item model.OutputItem) bool { return item.Type == "function_call" && item.CallID == tool.ItemID }) {
			record := *exchange
			record.Items = slices.Concat([]model.OutputItem{{Type: "function_call", CallID: tool.ItemID}}, record.Items)
			return &record
		}
		break
	}
	return exchange
}

func joinedUsage(exchanges []*model.Exchange) json.RawMessage {
	var sum providers.Usage
	var count int
	costKnown := true
	var cost float64
	for _, exchange := range exchanges {
		var usage providers.Usage
		if json.Unmarshal(exchange.Usage, &usage) != nil {
			costKnown = false
			continue
		}
		count++
		sum.PromptTokens += usage.PromptTokens
		sum.CompletionTokens += usage.CompletionTokens
		sum.TotalTokens += usage.TotalTokens
		sum.CachedTokens += usage.CachedTokens
		sum.ReasoningTokens += usage.ReasoningTokens
		if usage.CostUSD == nil {
			costKnown = false
		} else {
			cost += *usage.CostUSD
		}
	}
	if count == 0 {
		return nil
	}
	if costKnown {
		sum.CostUSD = &cost
	}
	encoded, _ := json.Marshal(sum)
	return encoded
}
