package providers

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/openai/openai-go/v3"

	"microchat/internal/model"
)

var errResponseTerminal = errors.New("未收到 response.completed")

// WithCallLog 将这个客户端的调用归到指定的会话操作。
func (c *Client) WithCallLog(operation string, record func(model.CallLog)) *Client {
	c.logOperation, c.recordCall = operation, record
	return c
}

// FinishCallLog 也供 SystemOne 使用。上游报错正文、URL 和请求头可能含有会话内容或凭据。
func FinishCallLog(ctx context.Context, entry model.CallLog, started time.Time, exchange *model.Exchange, err error) model.CallLog {
	entry.StartedAt = started.UnixMilli()
	entry.DurationMS = time.Since(started).Milliseconds()
	entry.Status = model.CallLogDone
	if exchange != nil {
		entry.ResponseID = exchange.ResponseID
		entry.FinishReason = exchange.FinishReason
	}
	entry.LastEvent = logIdentifier(entry.LastEvent)
	entry.ResponseID = logIdentifier(entry.ResponseID)
	entry.FinishReason = logIdentifier(entry.FinishReason)
	if err == nil {
		return entry
	}
	entry.Status = model.CallLogFailed
	var sdkError *openai.Error
	var upstream *UpstreamError
	var network net.Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		entry.Status = model.CallLogCanceled
	case errors.Is(err, context.DeadlineExceeded), errors.Is(ctx.Err(), context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		entry.ErrorCode = "timeout"
	case errors.Is(err, errResponseTerminal):
		entry.ErrorCode = "missing_terminal"
	case errors.Is(err, ErrEmpty):
		entry.ErrorCode = "empty_response"
	case errors.As(err, &sdkError):
		entry.ErrorCode, entry.HTTPStatus = "upstream_http", sdkError.StatusCode
	case errors.As(err, &upstream):
		entry.ErrorCode, entry.HTTPStatus = "upstream_error", upstream.Status
		if upstream.Status < 200 || upstream.Status >= 300 {
			entry.ErrorCode = "upstream_http"
		}
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		entry.ErrorCode = "stream_disconnected"
	case network != nil:
		entry.ErrorCode = "network_error"
	default:
		entry.ErrorCode = "call_failed"
	}
	return entry
}

func logIdentifier(value string) string {
	if len(value) > 160 {
		return ""
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' || c == ':') {
			return ""
		}
	}
	return value
}
