package model

type CallLogStatus string

const (
	CallLogDone     CallLogStatus = "done"
	CallLogFailed   CallLogStatus = "failed"
	CallLogCanceled CallLogStatus = "canceled"
)

// CallLog 记录一次已结束的模型调用，只保存诊断所需的元数据。
type CallLog struct {
	ID           int64         `json:"id"`
	SessionID    string        `json:"-"`
	Operation    string        `json:"operation"`
	Provider     string        `json:"provider"`
	Model        string        `json:"model"`
	Protocol     string        `json:"protocol"`
	StartedAt    int64         `json:"started_at"`
	DurationMS   int64         `json:"duration_ms"`
	Status       CallLogStatus `json:"status"`
	ErrorCode    string        `json:"error_code,omitempty"`
	HTTPStatus   int           `json:"http_status,omitempty"`
	LastEvent    string        `json:"last_event,omitempty"`
	ResponseID   string        `json:"response_id,omitempty"`
	FinishReason string        `json:"finish_reason,omitempty"`
}

// ListCallLogs 初始化 Entries，使空页编码为 []。
type CallLogPage struct {
	Entries    []CallLog `json:"entries"`
	NextBefore int64     `json:"next_before,omitempty"`
}
