package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

// 旧版 Codex 没有逐项 RPC。只读 thread/read 返回的原生 rollout JSONL，按
// app-server-protocol 的历史归约规则展示 event_msg 的用户消息与代理消息。
// response_item 是模型上下文，不能作为对话文本，否则会暴露内部提示并重复输出。
func (page *codexHistoryPage) rollout(ctx context.Context, thread codexThread, cursor *codexHistoryCursor, continued bool) (bool, error) {
	if cursor.Native != "" || cursor.Turn != "" || cursor.Item != "" || (continued && cursor.Offset <= 0) {
		return false, errCodexHistoryCursor
	}
	if !filepath.IsAbs(thread.Path) || filepath.Ext(thread.Path) != ".jsonl" {
		return false, errors.New("Codex 未返回本机历史文件")
	}
	f, err := os.Open(thread.Path)
	if err != nil {
		return false, errors.New("无法打开本机 Codex 历史文件")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false, errors.New("无法读取本机 Codex 历史文件")
	}
	first, err := bufio.NewReader(f).ReadBytes('\n')
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			CWD string `json:"cwd"`
		} `json:"payload"`
	}
	if err != nil || json.Unmarshal(first, &meta) != nil || meta.Type != "session_meta" || meta.Payload.ID != thread.ID || !codexCWDMatches(meta.Payload.CWD, thread.CWD) {
		return false, errors.New("Codex 历史文件不属于指定会话")
	}
	floor := int64(len(first))
	end := info.Size()
	if continued {
		if cursor.Offset <= floor || cursor.Offset > end {
			return false, errCodexHistoryCursor
		}
		end = cursor.Offset
	}
	reader := codexRolloutReader{file: f, floor: floor}
	if end > floor {
		if err := reader.load(end); err != nil {
			return false, err
		}
		if reader.chunk[end-reader.base-1] != '\n' {
			if continued {
				return false, errCodexHistoryCursor
			}
			// 正在追加的最后一条记录还没提交；下一次打开再读它。
			end, err = reader.lineStart(end)
			if err != nil {
				return false, err
			}
		}
	}

	var skipped uint64
	explicit := false
	for end > floor && !page.full() {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		start, err := reader.lineStart(end - 1)
		if err != nil {
			return false, err
		}
		line, err := reader.line(start, end-1)
		if err != nil {
			return false, err
		}
		var event struct {
			Type    string `json:"type"`
			Payload struct {
				Type     string `json:"type"`
				Text     string `json:"message"`
				NumTurns uint32 `json:"num_turns"`
			} `json:"payload"`
		}
		// Codex 也会跳过损坏的单条记录。已发出的继续位置不能被这样静默跳过。
		var message remoteMessage
		if json.Unmarshal(line, &event) == nil && event.Type == "event_msg" {
			switch event.Payload.Type {
			case "thread_rolled_back":
				skipped += uint64(event.Payload.NumTurns)
				explicit = false
			case "task_complete", "turn_complete", "turn_aborted":
				explicit = true
			case "task_started", "turn_started":
				if skipped > 0 {
					skipped--
				}
				explicit = false
			case "user_message":
				if skipped == 0 {
					message = remoteMessage{Role: "user", Text: event.Payload.Text}
				} else if !explicit {
					// 更早的 rollout 没有显式的轮次开始事件。
					skipped--
				}
			case "agent_message":
				if skipped == 0 {
					message = remoteMessage{Role: "assistant", Text: event.Payload.Text}
				}
			}
		}
		if cursor.End != 0 && message.Text == "" {
			return false, errCodexHistoryCursor
		}
		left, err := page.append(thread.ID, "", strconv.FormatInt(start, 10), message, cursor.End)
		if err != nil {
			return false, err
		}
		if left != 0 {
			cursor.Offset, cursor.End = end, left
			return true, nil
		}
		cursor.End = 0
		end = start
	}
	cursor.Offset = end
	return end > floor, nil
}

// 从尾部定位换行，不用 Scanner 的整行上限，也不把前面的日志读进内存。
// 常见小记录直接借用块；单个跨块记录才单独读取。
type codexRolloutReader struct {
	file  *os.File
	floor int64
	base  int64
	chunk []byte
	long  []byte
	block [64 << 10]byte
}

func (r *codexRolloutReader) load(end int64) error {
	if end > r.base && end <= r.base+int64(len(r.chunk)) {
		return nil
	}
	r.base = max(r.floor, end-int64(len(r.block)))
	r.chunk = r.block[:end-r.base]
	if _, err := r.file.ReadAt(r.chunk, r.base); err != nil {
		return errors.New("无法读取本机 Codex 历史记录")
	}
	return nil
}

func (r *codexRolloutReader) lineStart(end int64) (int64, error) {
	for end > r.floor {
		if err := r.load(end); err != nil {
			return 0, err
		}
		if i := bytes.LastIndexByte(r.chunk[:end-r.base], '\n'); i >= 0 {
			return r.base + int64(i) + 1, nil
		}
		end = r.base
	}
	return r.floor, nil
}

func (r *codexRolloutReader) line(start, end int64) ([]byte, error) {
	if start >= r.base && end <= r.base+int64(len(r.chunk)) {
		return r.chunk[start-r.base : end-r.base], nil
	}
	length := int(end - start)
	if length > cap(r.long) {
		r.long = make([]byte, length)
	}
	line := r.long[:length]
	if _, err := r.file.ReadAt(line, start); err != nil {
		return nil, errors.New("无法读取本机 Codex 历史记录")
	}
	return line, nil
}
