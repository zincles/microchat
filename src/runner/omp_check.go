package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

func checkOMP(ctx context.Context, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "microchat-omp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	// ACP 仍可能写会话文件，工作目录和存档目录都用临时目录。
	cmd := exec.CommandContext(ctx, "omp", "acp", "--no-tools", "--no-extensions", "--no-skills",
		"--no-rules", "--no-context-files", "--no-session", "--no-title", "--no-prewalk", "--offline", "--session-dir", dir)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动本机 OMP: %w", err)
	}
	stopIO := context.AfterFunc(ctx, func() {
		_ = stdin.Close()
		_ = stdout.Close()
	})
	defer stopIO()
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()

	send := json.NewEncoder(stdin)
	frames := bufio.NewScanner(stdout)
	frames.Buffer(nil, 1<<20)
	var sessionID string
	var answer strings.Builder
	call := func(id int, method string, params, result any) error {
		request := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
		if err := send.Encode(request); err != nil {
			return err
		}
		for frames.Scan() {
			var frame struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
				Params struct {
					SessionID string `json:"sessionId"`
					Update    struct {
						Kind    string `json:"sessionUpdate"`
						Content struct {
							Type string `json:"type"`
							Text string `json:"text"`
						} `json:"content"`
					} `json:"update"`
				} `json:"params"`
			}
			if err := json.Unmarshal(frames.Bytes(), &frame); err != nil {
				return fmt.Errorf("%s: 无效的 ACP 帧: %w", method, err)
			}
			if frame.Method != "" {
				if frame.ID != nil {
					return fmt.Errorf("OMP 检查不提供主机能力: %s", frame.Method)
				}
				if frame.Method == "session/update" && sessionID != "" && frame.Params.SessionID == sessionID {
					u := frame.Params.Update
					switch u.Kind {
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
				}
				continue
			}
			var responseID int
			if json.Unmarshal(frame.ID, &responseID) != nil || responseID != id {
				continue
			}
			if frame.Error != nil {
				return fmt.Errorf("%s: ACP 错误 %d: %s", method, frame.Error.Code, frame.Error.Message)
			}
			return json.Unmarshal(frame.Result, result)
		}
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w", method, ctx.Err())
		}
		if err := frames.Err(); err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
		return fmt.Errorf("%s: %w", method, io.ErrUnexpectedEOF)
	}

	var init struct {
		ProtocolVersion int `json:"protocolVersion"`
		AgentInfo       struct {
			Version string `json:"version"`
		} `json:"agentInfo"`
	}
	if err := call(1, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": struct{}{},
		"clientInfo":         map[string]string{"name": "microchat-runner", "version": "0.1.0"},
	}, &init); err != nil {
		return err
	}
	if init.ProtocolVersion != 1 {
		return fmt.Errorf("OMP 返回不支持的 ACP 版本 %d", init.ProtocolVersion)
	}
	var session struct {
		ID string `json:"sessionId"`
	}
	if err := call(2, "session/new", map[string]any{"cwd": dir, "mcpServers": []struct{}{}}, &session); err != nil {
		return err
	}
	if session.ID == "" {
		return fmt.Errorf("OMP 未返回会话 ID")
	}
	sessionID = session.ID
	var turn struct {
		StopReason string `json:"stopReason"`
	}
	if err := call(3, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []map[string]string{{"type": "text", "text": "What is 19 plus 23? Reply with only the number."}},
	}, &turn); err != nil {
		return err
	}
	if turn.StopReason != "end_turn" || strings.TrimSpace(answer.String()) == "" {
		return fmt.Errorf("OMP 未完成纯文本回复，停止原因: %q", turn.StopReason)
	}
	if err := stdin.Close(); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, stdout); err != nil {
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("结束本机 OMP: %w", err)
	}
	_, err = fmt.Fprintf(out, "OMP %s · ACP %d · %s\n回复: %s\n", init.AgentInfo.Version, init.ProtocolVersion, turn.StopReason, strings.TrimSpace(answer.String()))
	return err
}
