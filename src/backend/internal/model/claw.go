package model

// Claw：常驻助手实例。它复用普通会话的聊天链路，但拥有自己的工作区、渠道令牌与定时唤醒。
type Claw struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	SessionID       string `json:"session_id"`
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	AgentID         string `json:"agent_id"`
	ScheduleEnabled bool   `json:"schedule_enabled"`
	ScheduleMinutes int    `json:"schedule_minutes"`
	WakePrompt      string `json:"wake_prompt"`
	PromptTemplate  string `json:"prompt_template"`
	NextWakeAt      int64  `json:"next_wake_at"`
	LastWakeAt      int64  `json:"last_wake_at"`
	WebhookToken    string `json:"webhook_token"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

// ClawRun：一次外部入口或定时唤醒留下的受理记录（状态只表示这次派发是否成功进入会话）。
type ClawRun struct {
	ID        string `json:"id"`
	ClawID    string `json:"claw_id"`
	Source    string `json:"source"`
	Prompt    string `json:"prompt"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

// ClawFile：Claw 工作区里的文件或目录元数据；Path 是相对工作区根目录的 `/` 路径。
type ClawFile struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	UpdatedAt int64  `json:"updated_at"`
}
