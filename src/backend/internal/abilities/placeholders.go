package abilities

import "microchat/internal/macro"

// PlaceholderValues：一次能力调用的运行期变量。
type PlaceholderValues struct {
	SystemTime  string
	StateBefore string
	StateAfter  string
	Range       string
	Blocks      string
}

// RenderPrompt：替换当前能力白名单中的占位符，以及本次会话的只读展示宏。
//
// 白名单按能力固定：title 只有 system_time；compact 有 system_time、state_before、
// state_after、range、blocks。只做一次扫描，值里的 `{{...}}` 不再展开；未知宏原样保留。
// 这不是酒馆控制宏求值，不碰 setvar/getvar/trim。
func RenderPrompt(template string, id ID, macros map[string]string, values PlaceholderValues) string {
	if template == "" {
		return template
	}
	merged := make(map[string]string, len(macros)+5)
	for name, value := range macros {
		merged[name] = value
	}
	switch id {
	case Title:
		merged["system_time"] = values.SystemTime
	case Compact:
		merged["system_time"] = values.SystemTime
		merged["state_before"] = values.StateBefore
		merged["state_after"] = values.StateAfter
		merged["range"] = values.Range
		merged["blocks"] = values.Blocks
	}
	return macro.Render(template, merged)
}
