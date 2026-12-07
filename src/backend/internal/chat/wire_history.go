package chat

import (
	"encoding/json"
	"strings"

	"microchat/internal/macro"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/state"
	"microchat/internal/statelang"
)

type wireHistory struct {
	messages        map[string]*model.Message
	replayReasoning bool
	values          map[string]string
	provider, model string
	protocol        providers.Protocol
}

func historyForWire(messages []model.Message, replay bool, values map[string]string, wire providers.Provider, name string, overrides map[string]json.RawMessage) wireHistory {
	if raw, ok := overrides["model"]; ok {
		_ = json.Unmarshal(raw, &name) // 无效覆盖由 SDK 报错。
	}
	history := wireHistory{replayReasoning: replay, values: values, provider: wire.ID, model: name, protocol: wire.EffectiveProtocol()}
	for i := range messages {
		m := &messages[i]
		if len(m.Exchanges) <= 1 && (!replay || m.Reasoning == "") {
			continue
		}
		if history.messages == nil {
			history.messages = make(map[string]*model.Message)
		}
		history.messages[m.ID] = m
	}
	return history
}

func wireMessages(outgoing []state.Outgoing, history wireHistory, sources map[int]providers.MessageAnnotation) []providers.ChatMessage {
	messages := make([]providers.ChatMessage, 0, len(outgoing))
	for _, item := range outgoing {
		var reasoning string
		if item.Role == state.RoleAssistant && item.MessageID != nil {
			if m := history.messages[*item.MessageID]; m != nil {
				if rounds := history.candidateRounds(item, *m); rounds != nil {
					messages = append(messages, rounds...)
					continue
				}
				if history.replayReasoning {
					reasoning = m.Reasoning
				}
			}
		}
		if len(item.Tools) == 0 && reasoning == "" {
			// 单独的历史推理遵守 replay_reasoning；本地工具结果需带原生续传项。
			item.Exchange = item.Exchange.ForStorage(false)
		}
		if sources != nil && (item.Type == "prompt" || item.Type == "injection") {
			sources[len(messages)] = providers.MessageAnnotation{
				Type: item.Type, PromptID: item.PromptID, Depth: item.Depth, Order: item.Order,
			}
		}
		messages = appendWireMessage(messages, item, reasoning)
	}
	return messages
}

func appendWireMessage(messages []providers.ChatMessage, item state.Outgoing, reasoning string) []providers.ChatMessage {
	message := providers.ChatMessage{Role: string(item.Role), Content: item.Content, Reasoning: reasoning, Exchange: item.Exchange}
	index := len(messages)
	messages = append(messages, message)
	if item.Role != state.RoleAssistant {
		return messages
	}
	for _, tool := range item.Tools {
		if tool.Source != "client" || tool.ItemID == "" {
			continue
		}
		arguments := tool.Arguments
		if strings.TrimSpace(arguments) == "" {
			arguments = "{}"
		}
		message.ToolCalls = append(message.ToolCalls, providers.ToolCall{ID: tool.ItemID, Name: tool.ToolName, Arguments: arguments})
		messages = append(messages, providers.ChatMessage{Role: "tool", ToolCallID: tool.ItemID, Name: tool.ToolName, Content: tool.Result})
	}
	messages[index] = message
	return messages
}

// 候选合并时各轮仍保留独立的 Exchange。回放必须在同一轮回填工具结果，
// 下一个 Exchange 可以复用相同的 call_id。
func (h wireHistory) candidateRounds(item state.Outgoing, m model.Message) []providers.ChatMessage {
	if len(m.Exchanges) <= 1 {
		return nil
	}
	var total strings.Builder
	type wireRound struct {
		state.Outgoing
		reasoning string
	}
	parts := make([]wireRound, 0, len(m.Exchanges))
	used := 0
	for _, exchange := range m.Exchanges {
		if exchange == nil || exchange.NodeID != "" {
			return nil // Flow 输出的调用材料没有直接生成该消息正文。
		}
		var text strings.Builder
		var reasoning string
		start := used
		for _, part := range exchange.Items {
			switch part.Type {
			case "message":
				text.WriteString(part.Text)
			case "reasoning":
				if h.replayReasoning && exchange.Provider == h.provider && exchange.Model == h.model &&
					exchange.Protocol == string(h.protocol) && h.protocol == providers.ProtocolChatCompletion {
					reasoning = part.Text
				}
			case "function_call":
				if used < len(item.Tools) && part.CallID == item.Tools[used].ItemID {
					used++
				}
			}
		}
		raw := text.String()
		cleaned := statelang.Scan(raw).Cleaned
		// 保留轮间原有的空白用于核对拆分，单次回填仍走普通的正文清理。
		total.WriteString(cleaned)
		total.WriteString(raw[len(strings.TrimRight(raw, " \t\r\n")):])
		if start == used && !h.replayReasoning {
			exchange = exchange.ForStorage(false)
		}
		parts = append(parts, wireRound{state.Outgoing{
			Role: item.Role, Content: macro.Render(cleaned, h.values), Exchange: exchange, Tools: item.Tools[start:used],
		}, reasoning})
	}
	if used != len(item.Tools) {
		return nil
	}
	if macro.Render(strings.TrimRight(total.String(), " \t\r\n"), h.values) != item.Content {
		// 已编辑的正文、跨轮状态块等无法安全分配给旧输出项。保留现正文和有序的工具事实。
		for i := range parts {
			parts[i].Content = ""
		}
		parts[len(parts)-1].Content = item.Content
	}
	messages := make([]providers.ChatMessage, 0, len(parts)+len(item.Tools))
	for _, part := range parts {
		messages = appendWireMessage(messages, part.Outgoing, part.reasoning)
	}
	return messages
}
