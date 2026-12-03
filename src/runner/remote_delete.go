package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func deleteCodexThread(rpc *stdioRPC, thread codexThread, cwd string) error {
	if thread.Status.Type == "active" {
		return errors.New("Codex 会话已有进行中的一轮")
	}
	if !filepath.IsAbs(thread.Path) || filepath.Ext(thread.Path) != ".jsonl" {
		return errors.New("Codex 未返回原会话的本机存档")
	}
	if info, err := os.Lstat(thread.Path); err != nil || !info.Mode().IsRegular() {
		return errors.New("无法读取原 Codex 会话的本机存档")
	}
	var ack map[string]json.RawMessage
	if err := rpc.call("thread/delete", struct {
		ThreadID string `json:"threadId"`
	}{thread.ID}, &ack, nil); err != nil {
		if codexMethodUnavailable(err, "thread/delete") {
			return errors.New("此 Codex 版本不支持原生删除会话，请更新工作机上的 Codex")
		}
		return err
	}
	if ack == nil || len(ack) != 0 || !nativePathAbsent(thread.Path) {
		return errors.New("无法确认原 Codex 会话存档已删除")
	}
	// 归档也会移走 rollout，必须另外确认原生按 ID 无法读取。
	if _, err := readCodexThread(rpc, thread.ID, cwd); err == nil || err.Error() != "thread/read: RPC 错误 -32600" {
		return errors.New("无法确认 Codex 已移除原会话")
	}
	return nil
}

// 19.0.0 已包含 OMP #19074：删除不会落下空白的继任会话。
// 只接受已确认的稳定系列，不把固定命令发给未知版本。
var ompDeleteVersion = regexp.MustCompile(`^19\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func deleteOMP(ctx context.Context, binary, dir, cwd, id string) error {
	journal, err := findOMPJournal(ctx, dir, cwd, id)
	if err != nil {
		return err
	}
	defer journal.file.Close()
	path := journal.file.Name()
	find := func(requireVersion bool) error {
		return runOMP(ctx, binary, false, func(acp *stdioRPC, _ string) error {
			init, err := initializeOMP(acp)
			if err != nil {
				return err
			}
			if init.AgentCapabilities.SessionCapabilities.List == nil {
				return errors.New("OMP 未声明 ACP session/list 支持")
			}
			if requireVersion && !ompDeleteVersion.MatchString(init.AgentInfo.Version) {
				return errors.New("此 OMP 版本未验证支持原生删除会话")
			}
			_, err = findOMPTarget(acp, cwd, id, nil)
			return err
		})
	}
	if err := find(true); err != nil {
		return err
	}
	if err := checkOMPLease(ctx, binary, dir, id); err != nil {
		return err
	}

	// OMP 19.3 未声明 ACP session/delete，ACP 句柄还可能指向不同存档。
	// 用固定的原生存档路径打开 RPC，会话和存档身份核对后只发内建删除命令。
	err = runStdioRPC(ctx, "OMP", binary, dir, ompSessionRPCArgs(cwd, path), false, func(rpc *stdioRPC) error {
		var state struct {
			ID        string `json:"sessionId"`
			File      string `json:"sessionFile"`
			IsSettled bool   `json:"isSettled"`
		}
		if err := callOMPCommand(rpc, ompRPCCommand{ID: "before", Type: "get_state"}, &state); err != nil {
			return err
		}
		if state.ID != id || filepath.Clean(state.File) != path {
			return errors.New("OMP 没有打开原会话存档")
		}
		if !state.IsSettled {
			return errOMPLeaseHeld
		}
		// 打开 RPC 不会占用原生 lease；再次确认没有别的进程写入，也没有换档。
		if err := checkOMPLease(ctx, binary, dir, id); err != nil {
			return err
		}
		if err := journal.unchanged(); err != nil {
			return err
		}
		return callOMPCommand(rpc, ompRPCCommand{ID: "delete", Type: "prompt", Message: "/session delete"}, nil)
	})
	if err != nil {
		return err
	}
	if !nativePathAbsent(path) || !nativePathAbsent(strings.TrimSuffix(path, ".jsonl")) {
		return errors.New("无法确认原 OMP 会话存档及附件已删除")
	}
	// 确认不存在需成功读到列表末页；枚举报错不能当作空目录。
	if err := find(false); !errors.Is(err, errOMPTargetMissing) {
		return errors.New("无法确认 OMP 已移除原会话")
	}
	return nil
}

func nativePathAbsent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}
