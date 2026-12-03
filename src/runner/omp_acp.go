package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
)

type stdioRPC struct {
	ctx         context.Context
	send        *json.Encoder
	frames      *bufio.Scanner
	nextID      int
	probe       bool
	omitVersion bool
}

type ompInitialization struct {
	ProtocolVersion int `json:"protocolVersion"`
	AgentInfo       struct {
		Version string `json:"version"`
	} `json:"agentInfo"`
	AgentCapabilities struct {
		SessionCapabilities struct {
			List *struct{} `json:"list"`
		} `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
}

func runOMP(ctx context.Context, executable string, probe bool, interact func(*stdioRPC, string) error) error {
	dir, err := os.MkdirTemp("", "microchat-omp-")
	if err != nil {
		return fmt.Errorf("创建 OMP 临时工作目录: %w", err)
	}
	defer os.RemoveAll(dir)

	args := []string{"acp", "--no-tools", "--no-extensions", "--no-skills", "--no-rules",
		"--no-context-files", "--no-session", "--no-title", "--no-prewalk", "--offline"}
	if probe {
		// 主动探测额外使用临时存档目录；目录发现必须保留默认的会话查找位置。
		args = append(args, "--session-dir", dir)
	}
	return runStdioRPC(ctx, "OMP", executable, dir, args, probe, func(rpc *stdioRPC) error {
		return interact(rpc, dir)
	})
}

func runStdioRPC(ctx context.Context, agent, executable, dir string, args []string, probe bool, interact func(*stdioRPC) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = dir
	if probe {
		cmd.Stderr = os.Stderr
	}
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
		return fmt.Errorf("启动本机 %s: %w", agent, err)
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

	frames := bufio.NewScanner(stdout)
	frames.Buffer(nil, 1<<20)
	if err := interact(&stdioRPC{ctx: ctx, send: json.NewEncoder(stdin), frames: frames, probe: probe, omitVersion: agent == "Codex"}); err != nil {
		return err
	}
	if err := stdin.Close(); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, stdout); err != nil {
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("结束本机 %s: %w", agent, err)
	}
	return nil
}

func initializeOMP(a *stdioRPC) (ompInitialization, error) {
	var init ompInitialization
	if err := a.call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": struct{}{},
		"clientInfo":         map[string]string{"name": "microchat-runner", "version": "0.1.0"},
	}, &init, nil); err != nil {
		return init, err
	}
	if init.ProtocolVersion != 1 {
		return init, fmt.Errorf("OMP 返回不支持的 ACP 版本 %d", init.ProtocolVersion)
	}
	return init, nil
}

func (a *stdioRPC) call(method string, params, result any, notify func(string, json.RawMessage) error) error {
	a.nextID++
	version := "2.0"
	if a.omitVersion {
		version = ""
	}
	request := struct {
		Version string `json:"jsonrpc,omitempty"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{version, a.nextID, method, params}
	if err := a.send.Encode(request); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	for a.frames.Scan() {
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(a.frames.Bytes(), &frame); err != nil {
			if a.probe {
				return fmt.Errorf("%s: 无效的 ACP 帧: %w", method, err)
			}
			return fmt.Errorf("%s: 无效的 RPC 帧", method)
		}
		if frame.Method != "" {
			if frame.ID != nil {
				if a.probe {
					return fmt.Errorf("OMP 检查不提供主机能力: %s", frame.Method)
				}
				return fmt.Errorf("%s: 本机代理请求了未提供的主机能力", method)
			}
			if notify != nil {
				if err := notify(frame.Method, frame.Params); err != nil {
					return err
				}
			}
			continue
		}
		var responseID int
		if json.Unmarshal(frame.ID, &responseID) != nil || responseID != a.nextID {
			continue
		}
		if frame.Error != nil {
			if a.probe {
				return fmt.Errorf("%s: ACP 错误 %d: %s", method, frame.Error.Code, frame.Error.Message)
			}
			return fmt.Errorf("%s: RPC 错误 %d", method, frame.Error.Code)
		}
		if err := json.Unmarshal(frame.Result, result); err != nil {
			if a.probe {
				return fmt.Errorf("%s: 无效的 ACP 结果: %w", method, err)
			}
			return fmt.Errorf("%s: 无效的 RPC 结果", method)
		}
		return nil
	}
	if err := a.ctx.Err(); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	if err := a.frames.Err(); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	return fmt.Errorf("%s: %w", method, io.ErrUnexpectedEOF)
}
