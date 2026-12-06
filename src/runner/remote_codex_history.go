package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const codexSegmentBytes = 128 << 10

var errCodexHistoryCursor = errors.New("Codex 历史分页位置已失效，请重新打开会话")

// 原生游标和单条消息内的片段位置分开，不能把整页的末尾当作已返回的最后一条。
// 旧版 rollout 则使用记录尾部字节位置，继续读取时不重扫前面的历史。
type codexHistoryCursor struct {
	Thread string `json:"t"`
	Mode   string `json:"m"`
	Native string `json:"n,omitempty"`
	Turn   string `json:"u,omitempty"`
	Item   string `json:"i,omitempty"`
	Offset int64  `json:"o,omitempty"`
	End    int    `json:"e,omitempty"`
}

func remoteCodexHistory(rpc *stdioRPC, thread codexThread, before string) ([]remoteMessage, string, error) {
	mode := "legacy"
	if thread.HistoryMode == "paginated" {
		mode = "paginated"
	}
	cursor := codexHistoryCursor{Thread: thread.ID, Mode: mode}
	if before != "" {
		data, err := base64.RawURLEncoding.DecodeString(before)
		if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.Thread != thread.ID || cursor.Mode != mode || cursor.End < 0 {
			return nil, "", errCodexHistoryCursor
		}
	}
	page := codexHistoryPage{messages: []remoteMessage{}}
	var more bool
	var err error
	if mode == "paginated" {
		more, err = page.native(rpc, &cursor)
	} else {
		more, err = page.rollout(rpc.ctx, thread, &cursor, before != "")
	}
	if err != nil {
		return nil, "", err
	}
	before = ""
	if more {
		data, err := json.Marshal(cursor)
		if err != nil {
			return nil, "", err
		}
		before = base64.RawURLEncoding.EncodeToString(data)
	}
	slices.Reverse(page.messages)
	return page.messages, before, nil
}

func codexUserTurns(rpc *stdioRPC, thread codexThread) (int, error) {
	if thread.HistoryMode != "paginated" {
		return codexRolloutUserTurns(rpc.ctx, thread)
	}
	// 只解码原生项的类型；没有文本的用户输入也占一轮。
	type itemKind struct {
		Item struct {
			Type string `json:"type"`
		} `json:"item"`
	}
	turns := 0
	seen := make(map[string]struct{})
	cursor := ""
	for {
		result, err := listCodexHistoryItem[itemKind](rpc, thread.ID, cursor, seen)
		if err != nil {
			return 0, err
		}
		if len(result.Data) != 0 && result.Data[0].Item.Type == "userMessage" {
			turns++
		}
		cursor = result.NextCursor
		if cursor == "" {
			return turns, nil
		}
	}
}

type codexHistoryPage struct {
	messages []remoteMessage
	bytes    int
}

func (page *codexHistoryPage) full() bool {
	return page.bytes == remotePageBytes || len(page.messages) == remotePageMessages
}

// 分片以原生消息尾部为基准，不随页面剩余空间变化；从旧到新拼接时原文不丢字节。
// 返回非零位置表示该条消息（可能全部）尚未返回。
func (page *codexHistoryPage) append(thread, turn, item string, message remoteMessage, end int) (int, error) {
	if end == 0 {
		end = len(message.Text)
	} else if end > len(message.Text) || (end < len(message.Text) && !utf8.RuneStart(message.Text[end])) {
		return 0, errCodexHistoryCursor
	}
	for end > 0 {
		start := max(0, end-codexSegmentBytes)
		for !utf8.RuneStart(message.Text[start]) {
			start++
		}
		if page.full() || page.bytes+end-start > remotePageBytes {
			return end, nil
		}
		key := thread + "\x00" + turn + "\x00" + item + "\x00" + strconv.Itoa(start)
		digest := sha256.Sum256([]byte(key))
		page.messages = append(page.messages, remoteMessage{
			ID: base64.RawURLEncoding.EncodeToString(digest[:]), Role: message.Role,
			Text: strings.Clone(message.Text[start:end]),
		})
		page.bytes += end - start
		end = start
	}
	return 0, nil
}

type codexItemEntry struct {
	TurnID string           `json:"turnId"`
	Item   codexHistoryItem `json:"item"`
}

type codexHistoryItem struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Text    string `json:"text"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

func (item codexHistoryItem) message() remoteMessage {
	switch item.Type {
	case "agentMessage":
		return remoteMessage{Role: "assistant", Text: item.Text}
	case "userMessage":
		var first string
		var text strings.Builder
		for _, part := range item.Content {
			if part.Type != "text" || part.Text == "" {
				continue
			}
			if first == "" {
				first = part.Text
				continue
			}
			if text.Len() == 0 {
				text.WriteString(first)
			}
			text.WriteByte('\n')
			text.WriteString(part.Text)
		}
		if text.Len() != 0 {
			first = text.String()
		}
		return remoteMessage{Role: "user", Text: first}
	default:
		return remoteMessage{}
	}
}

func (page *codexHistoryPage) native(rpc *stdioRPC, cursor *codexHistoryCursor) (bool, error) {
	if cursor.Offset != 0 || (cursor.End != 0) != (cursor.Turn != "" && cursor.Item != "") {
		return false, errCodexHistoryCursor
	}
	if cursor.End != 0 {
		// 最新一条消息在下次读取时可能已不是第一条；必须按原生 ID 精确续读。
		var result struct {
			Data []codexItemEntry `json:"data"`
		}
		if err := rpc.call("thread/items/read", struct {
			ThreadID string    `json:"threadId"`
			TurnID   string    `json:"turnId"`
			ItemIDs  [1]string `json:"itemIds"`
		}{cursor.Thread, cursor.Turn, [1]string{cursor.Item}}, &result, nil); err != nil {
			return false, err
		}
		if len(result.Data) != 1 || result.Data[0].TurnID != cursor.Turn || result.Data[0].Item.ID != cursor.Item {
			return false, errCodexHistoryCursor
		}
		end, err := page.append(cursor.Thread, cursor.Turn, cursor.Item, result.Data[0].Item.message(), cursor.End)
		if end != 0 || err != nil {
			cursor.End = end
			return end != 0, err
		}
		cursor.Turn, cursor.Item, cursor.End = "", "", 0
		if cursor.Native == "" || page.full() {
			return cursor.Native != "", nil
		}
	}
	seen := make(map[string]struct{})
	for !page.full() {
		result, err := listCodexHistoryItem[codexItemEntry](rpc, cursor.Thread, cursor.Native, seen)
		if err != nil {
			return false, err
		}
		cursor.Native = result.NextCursor
		if len(result.Data) != 0 {
			entry := result.Data[0]
			if message := entry.Item.message(); message.Text != "" {
				if entry.TurnID == "" || entry.Item.ID == "" {
					return false, errors.New("Codex 未返回原生消息标识")
				}
				end, err := page.append(cursor.Thread, entry.TurnID, entry.Item.ID, message, 0)
				if end != 0 || err != nil {
					cursor.Turn, cursor.Item, cursor.End = entry.TurnID, entry.Item.ID, end
					return end != 0, err
				}
			}
		}
		if cursor.Native == "" {
			return false, nil
		}
	}
	return true, nil
}

type codexItemPage[T any] struct {
	Data       []T    `json:"data"`
	NextCursor string `json:"nextCursor"`
}

func listCodexHistoryItem[T any](rpc *stdioRPC, thread, cursor string, seen map[string]struct{}) (codexItemPage[T], error) {
	var result codexItemPage[T]
	// 逐项读取，既不会跳过原生页的余项，也不会一次传回多个大工具输出。
	if err := rpc.call("thread/items/list", struct {
		ThreadID      string `json:"threadId"`
		Cursor        string `json:"cursor,omitempty"`
		SortDirection string `json:"sortDirection"`
		Limit         int    `json:"limit"`
	}{thread, cursor, "desc", 1}, &result, nil); err != nil {
		return result, err
	}
	if result.Data == nil || len(result.Data) > 1 {
		return result, errors.New("Codex 返回了无效历史页")
	}
	if result.NextCursor != "" {
		if _, repeat := seen[result.NextCursor]; repeat || result.NextCursor == cursor {
			return result, errors.New("Codex 返回重复历史游标")
		}
		seen[result.NextCursor] = struct{}{}
	}
	return result, nil
}
