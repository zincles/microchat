package model

const (
	ImageFamilyGPT  = "gpt-image"
	ImageFamilyGrok = "grok-image"
)

type ImageOptions struct {
	Family      string `json:"family"`
	Size        string `json:"size,omitempty"`
	Quality     string `json:"quality"`
	AspectRatio string `json:"aspect_ratio,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
}

// GeneratedImage 保存一次成功生图的请求参数与耗时。图片字节单独读取。
type GeneratedImage struct {
	ID       string `json:"id"`
	GroupID  string `json:"group_id"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Prompt   string `json:"prompt"`
	ImageOptions
	CreatedAt  int64 `json:"created_at"`
	DurationMS int64 `json:"duration_ms,omitempty"`
}
