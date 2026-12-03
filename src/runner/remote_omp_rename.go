package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
)

func renameOMP(ctx context.Context, binary, dir, cwd, sessionID, title string) (remoteView, error) {
	if !validLabel(title, 512) {
		return remoteView{}, errors.New("OMP 会话标题无效")
	}
	journal, err := findOMPJournal(ctx, dir, cwd, sessionID)
	if err != nil {
		return remoteView{}, err
	}
	path := journal.file.Name()
	defer journal.file.Close()
	if err := checkOMPLease(ctx, binary, dir, sessionID); err != nil {
		return remoteView{}, err
	}

	// ACP 没有命名请求，使用 OMP 的固定 RPC 命令；标题仅作为 JSON 字段传入。
	// 元数据操作不需要工具、扩展、规则或项目上下文，不把终端站点权限带给 RPC。
	args := ompSessionRPCArgs(cwd, path)
	var nativeTitle string
	err = runStdioRPC(ctx, "OMP", binary, dir, args, false, func(rpc *stdioRPC) error {
		state := struct {
			ID   string `json:"sessionId"`
			File string `json:"sessionFile"`
			Name string `json:"sessionName"`
		}{}
		getState := func(id string) error {
			if err := callOMPCommand(rpc, ompRPCCommand{ID: id, Type: "get_state"}, &state); err != nil {
				return err
			}
			if state.ID != sessionID || filepath.Clean(state.File) != path {
				return errors.New("OMP 没有打开原会话存档")
			}
			return nil
		}
		if err := getState("before"); err != nil {
			return err
		}
		if err := callOMPCommand(rpc, ompRPCCommand{ID: "rename", Type: "set_session_name", Name: title}, nil); err != nil {
			return err
		}
		if err := getState("after"); err != nil {
			return err
		}
		if !validLabel(state.Name, 512) {
			return errors.New("OMP 未返回保存后的会话名称")
		}
		nativeTitle = state.Name
		return nil
	})
	if err != nil {
		return remoteView{}, err
	}
	after, err := openOMPJournal(path, cwd, sessionID)
	if err != nil {
		return remoteView{}, errors.New("无法确认标题保存在原 OMP 会话")
	}
	defer after.file.Close()
	if journal.unchanged() == nil {
		return remoteView{}, errors.New("无法确认标题保存在原 OMP 会话")
	}
	r := &ompReverseLines{j: after, pending: after.info.Size()}
	for {
		entry, _, _, err := r.entry(ctx)
		if err != nil {
			return remoteView{}, errors.New("无法确认标题保存在原 OMP 会话")
		}
		if entry.Type != "title_change" {
			continue
		}
		if entry.Title != nativeTitle || entry.Source != "user" || after.title == "" || !strings.HasPrefix(nativeTitle, after.title) {
			return remoteView{}, errors.New("无法确认标题保存在原 OMP 会话")
		}
		if err := after.unchanged(); err != nil {
			return remoteView{}, err
		}
		// OMP 的短标题槽是原生会话列表的展示值，和完整的命名记录可以不同长。
		return remoteView{SessionID: sessionID, Title: after.title}, nil
	}
}

func ompSessionRPCArgs(cwd, path string) []string {
	return []string{"--mode", "rpc", "--no-tools", "--no-extensions", "--no-skills", "--no-rules",
		"--no-context-files", "--no-title", "--no-prewalk", "--offline", "--cwd=" + cwd, "--resume=" + path}
}

type ompRPCCommand struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name,omitempty"`
	Message string `json:"message,omitempty"`
}

func callOMPCommand(rpc *stdioRPC, request ompRPCCommand, result any) error {
	if err := rpc.send.Encode(request); err != nil {
		return errors.New("无法向本机 OMP 发送会话操作")
	}
	for rpc.frames.Scan() {
		var frame struct {
			Type    string          `json:"type"`
			ID      string          `json:"id"`
			Command string          `json:"command"`
			Success bool            `json:"success"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(rpc.frames.Bytes(), &frame); err != nil {
			return errors.New("本机 OMP 返回无效的会话操作响应")
		}
		if frame.Type != "response" || frame.ID != request.ID {
			continue
		}
		if frame.Command != request.Type || !frame.Success || (result != nil && json.Unmarshal(frame.Data, result) != nil) {
			return errors.New("本机 OMP 拒绝会话操作")
		}
		return nil
	}
	if err := rpc.ctx.Err(); err != nil {
		return err
	}
	if err := rpc.frames.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
