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
	history, err := openCodexRolloutHistory(thread, cursor.Offset, continued)
	if err != nil {
		return false, err
	}
	defer history.reader.file.Close()
	for !page.full() && history.end > history.reader.floor {
		end := history.end
		message, err := history.next(ctx, true)
		if err != nil {
			return false, err
		}
		if cursor.End != 0 && message.Text == "" {
			return false, errCodexHistoryCursor
		}
		left, err := page.append(thread.ID, "", strconv.FormatInt(history.end, 10), message, cursor.End)
		if err != nil {
			return false, err
		}
		if left != 0 {
			cursor.Offset, cursor.End = end, left
			return true, nil
		}
		cursor.End = 0
	}
	cursor.Offset = history.end
	return history.end > history.reader.floor, nil
}

func codexRolloutUserTurns(ctx context.Context, thread codexThread) (int, error) {
	history, err := openCodexRolloutHistory(thread, 0, false)
	if err != nil {
		return 0, err
	}
	defer history.reader.file.Close()
	turns := 0
	for history.end > history.reader.floor {
		message, err := history.next(ctx, false)
		if err != nil {
			return 0, err
		}
		if message.Role == "user" {
			turns++
		}
	}
	return turns, nil
}

type codexRolloutHistory struct {
	reader   codexRolloutReader
	end      int64
	skipped  uint64
	explicit bool
}

func openCodexRolloutHistory(thread codexThread, offset int64, continued bool) (_ *codexRolloutHistory, resultErr error) {
	if !filepath.IsAbs(thread.Path) || filepath.Ext(thread.Path) != ".jsonl" {
		return nil, errors.New("Codex 未返回本机历史文件")
	}
	f, err := os.Open(thread.Path)
	if err != nil {
		return nil, errors.New("无法打开本机 Codex 历史文件")
	}
	defer func() {
		if resultErr != nil {
			_ = f.Close()
		}
	}()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("无法读取本机 Codex 历史文件")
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
		return nil, errors.New("Codex 历史文件不属于指定会话")
	}
	floor := int64(len(first))
	end := info.Size()
	if continued {
		if offset <= floor || offset > end {
			return nil, errCodexHistoryCursor
		}
		end = offset
	}
	history := &codexRolloutHistory{reader: codexRolloutReader{file: f, floor: floor}, end: end}
	if end > floor {
		if err := history.reader.load(end); err != nil {
			return nil, err
		}
		if history.reader.chunk[end-history.reader.base-1] != '\n' {
			if continued {
				return nil, errCodexHistoryCursor
			}
			// 正在追加的最后一条记录还没提交；下一次打开再读它。
			history.end, err = history.reader.lineStart(end)
			if err != nil {
				return nil, err
			}
		}
	}
	return history, nil
}

type codexRolloutEvent struct {
	Type     string `json:"type"`
	NumTurns uint32 `json:"num_turns"`
}

func (history *codexRolloutHistory) next(ctx context.Context, withText bool) (remoteMessage, error) {
	if err := ctx.Err(); err != nil {
		return remoteMessage{}, err
	}
	end := history.end
	start, err := history.reader.lineStart(end - 1)
	if err != nil {
		return remoteMessage{}, err
	}
	line, err := history.reader.line(start, end-1)
	if err != nil {
		return remoteMessage{}, err
	}
	history.end = start
	var recordType, text string
	var event codexRolloutEvent
	if withText {
		var record struct {
			Type    string `json:"type"`
			Payload struct {
				codexRolloutEvent
				Text string `json:"message"`
			} `json:"payload"`
		}
		err = json.Unmarshal(line, &record)
		recordType, text, event = record.Type, record.Payload.Text, record.Payload.codexRolloutEvent
	} else {
		var record struct {
			Type    string            `json:"type"`
			Payload codexRolloutEvent `json:"payload"`
		}
		err = json.Unmarshal(line, &record)
		recordType, event = record.Type, record.Payload
	}
	// Codex 也会跳过损坏的单条记录。已发出的继续位置由调用方另行验证。
	if err != nil || recordType != "event_msg" {
		return remoteMessage{}, nil
	}
	switch event.Type {
	case "thread_rolled_back":
		history.skipped += uint64(event.NumTurns)
		history.explicit = false
	case "task_complete", "turn_complete", "turn_aborted":
		history.explicit = true
	case "task_started", "turn_started":
		if history.skipped > 0 {
			history.skipped--
		}
		history.explicit = false
	case "user_message":
		if history.skipped == 0 {
			return remoteMessage{Role: "user", Text: text}, nil
		}
		if !history.explicit {
			// 更早的 rollout 没有显式的轮次开始事件。
			history.skipped--
		}
	case "agent_message":
		if history.skipped == 0 {
			return remoteMessage{Role: "assistant", Text: text}, nil
		}
	}
	return remoteMessage{}, nil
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
