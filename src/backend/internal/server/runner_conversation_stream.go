package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	runnerConversationStreamChunkMax = 32 << 10
	runnerConversationStreamDeltaMax = 64 << 10
	runnerConversationStreamMax      = 512 << 10
)

type runnerConversationStream struct {
	From int    `json:"from"`
	Next int    `json:"next"`
	Text string `json:"text"`
}

type runnerConversationStreamText string

func (text *runnerConversationStreamText) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	// encoding/json 会用 U+FFFD 替换无效的 UTF-8 和未配对的代理项，不能让它们改变字节游标。
	if !utf8.Valid(data) || (strings.ContainsRune(value, utf8.RuneError) && !validRunnerStreamSurrogates(data)) {
		return errors.New("无效的 Runner 会话预览 Unicode 文本")
	}
	*text = runnerConversationStreamText(value)
	return nil
}

// 只处理已通过 JSON 语法检查的字符串；跳过非 Unicode 转义和已配对的代理项。
func validRunnerStreamSurrogates(data []byte) bool {
	for {
		escape := bytes.IndexByte(data, '\\')
		if escape < 0 {
			return true
		}
		data = data[escape+1:]
		escaped := data[0]
		data = data[1:]
		if escaped != 'u' {
			continue
		}
		unit, _ := strconv.ParseUint(string(data[:4]), 16, 16)
		data = data[4:]
		if unit < 0xD800 || unit > 0xDFFF {
			continue
		}
		if unit >= 0xDC00 || len(data) < 6 || string(data[:2]) != `\u` {
			return false
		}
		low, _ := strconv.ParseUint(string(data[2:6]), 16, 16)
		if low < 0xDC00 || low > 0xDFFF {
			return false
		}
		data = data[6:]
	}
}

func runnerConversationStreamCursor(rawQuery string) (int, bool) {
	if rawQuery == "" {
		return 0, true
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return 0, false
	}
	values := query["from"]
	if len(values) == 0 {
		return 0, true
	}
	if len(values) != 1 {
		return 0, false
	}
	from, err := strconv.Atoi(values[0])
	return from, err == nil && from >= 0
}

func (job *runnerConversationJob) streamSince(from int) (*runnerConversationStream, bool) {
	if job.status.State != "pending" || !job.request.sendsPrompt() {
		return nil, true
	}
	// 只追加正文；快照可在解锁后直接编码，不必复制已读的字节。
	text := job.stream.String()
	if from > len(text) || (from < len(text) && !utf8.RuneStart(text[from])) {
		return nil, false
	}
	if from == len(text) {
		return nil, true
	}
	next := min(from+runnerConversationStreamDeltaMax, len(text))
	for next < len(text) && !utf8.RuneStart(text[next]) {
		next--
	}
	return &runnerConversationStream{From: from, Next: next, Text: text[from:next]}, true
}

func (s *Server) putRunnerConversationStream(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From *int                         `json:"from"`
		Text runnerConversationStreamText `json:"text"`
	}
	s.handleRunnerConversation(w, r, &req, 6*runnerConversationStreamChunkMax+4096, func(entry *runnerConnection) runnerConversationReply {
		job := s.runnerJobLocked(entry, r.PathValue("job_id"))
		if job == nil {
			return unknownRunnerJob()
		}
		if job != entry.active || !job.claimed || !job.request.sendsPrompt() {
			return conversationError(http.StatusConflict, "conflict", "当前任务不能提交会话预览")
		}
		if req.From == nil || *req.From < 0 || len(req.Text) == 0 || len(req.Text) > runnerConversationStreamChunkMax {
			return conversationError(http.StatusUnprocessableEntity, "invalid", "无效的 Runner 会话预览参数")
		}
		from, text := *req.From, string(req.Text)
		current := job.stream.String()
		end := len(current)
		if from != end {
			// 仅接受已经完整写入且内容相同的重试；拒绝跳过或重叠尚未写入的字节。
			if from < end && len(text) <= end-from && current[from:from+len(text)] == text {
				return runnerConversationReply{status: http.StatusNoContent}
			}
			return conversationError(http.StatusConflict, "conflict", "Runner 会话预览偏移不匹配")
		}
		if len(text) > runnerConversationStreamMax-end {
			return conversationError(http.StatusUnprocessableEntity, "invalid", "Runner 会话预览超过大小限制")
		}
		job.stream.WriteString(text)
		return runnerConversationReply{status: http.StatusNoContent}
	})
}
