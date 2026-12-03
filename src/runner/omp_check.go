package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

func checkOMP(ctx context.Context, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var init ompInitialization
	var stopReason string
	var answer strings.Builder
	err := runOMP(ctx, "omp", true, func(acp *stdioRPC, dir string) error {
		var err error
		init, err = initializeOMP(acp)
		if err != nil {
			return err
		}
		var session struct {
			ID string `json:"sessionId"`
		}
		if err := acp.call("session/new", map[string]any{"cwd": dir, "mcpServers": []struct{}{}}, &session, nil); err != nil {
			return err
		}
		if session.ID == "" {
			return fmt.Errorf("OMP 未返回会话 ID")
		}
		var turn struct {
			StopReason string `json:"stopReason"`
		}
		if err := acp.call("session/prompt", map[string]any{
			"sessionId": session.ID,
			"prompt":    []map[string]string{{"type": "text", "text": "What is 19 plus 23? Reply with only the number."}},
		}, &turn, func(method string, params json.RawMessage) error {
			if method != "session/update" {
				return nil
			}
			var event struct {
				SessionID string `json:"sessionId"`
				Update    struct {
					Kind    string `json:"sessionUpdate"`
					Content struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"update"`
			}
			if err := json.Unmarshal(params, &event); err != nil {
				return fmt.Errorf("无效的 ACP session/update: %w", err)
			}
			if event.SessionID != session.ID {
				return nil
			}
			switch u := event.Update; u.Kind {
			case "agent_message_chunk":
				if u.Content.Type == "text" {
					if len(u.Content.Text) > (64<<10)-answer.Len() {
						return fmt.Errorf("OMP 检查回复超过 64 KiB")
					}
					answer.WriteString(u.Content.Text)
				}
			case "tool_call", "tool_call_update":
				return fmt.Errorf("纯文本 OMP 检查收到工具事件")
			}
			return nil
		}); err != nil {
			return err
		}
		stopReason = turn.StopReason
		if stopReason != "end_turn" || strings.TrimSpace(answer.String()) == "" {
			return fmt.Errorf("OMP 未完成纯文本回复，停止原因: %q", stopReason)
		}
		return nil
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "OMP %s · ACP %d · %s\n回复: %s\n", init.AgentInfo.Version, init.ProtocolVersion, stopReason, strings.TrimSpace(answer.String()))
	return err
}
