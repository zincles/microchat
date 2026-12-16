package abilities

import "testing"

func TestRenderPromptWhitelistAndSinglePass(t *testing.T) {
	macros := map[string]string{"user_name": "你", "model": "m"}
	values := PlaceholderValues{
		SystemTime: "2026-12-16T18:00:00+08:00", StateBefore: "前状态", StateAfter: "后状态",
		Range: "第 1–4 条", Blocks: "2",
	}
	template := "{{system_time}}|{{state_before}}|{{state_after}}|{{range}}|{{blocks}}|{{user_name}}|{{model}}|{{unknown}}"

	compact := RenderPrompt(template, Compact, macros, values)
	wantCompact := "2026-12-16T18:00:00+08:00|前状态|后状态|第 1–4 条|2|你|m|{{unknown}}"
	if compact != wantCompact {
		t.Fatalf("compact 占位符 = %q，想要 %q", compact, wantCompact)
	}

	// 值里出现宏也不再展开：单次替换。
	nested := RenderPrompt("{{state_before}}", Compact, macros,
		PlaceholderValues{StateBefore: "{{user_name}}{{system_time}}"})
	if nested != "{{user_name}}{{system_time}}" {
		t.Fatalf("占位符不应递归展开：%q", nested)
	}

	// title 只拿 system_time；compact 专属占位符原样保留。
	title := RenderPrompt(template, Title, macros, values)
	wantTitle := "2026-12-16T18:00:00+08:00|{{state_before}}|{{state_after}}|{{range}}|{{blocks}}|你|m|{{unknown}}"
	if title != wantTitle {
		t.Fatalf("title 占位符 = %q，想要 %q", title, wantTitle)
	}

	// 未知能力不注入能力占位符，但会话展示宏照旧可用。
	unknown := RenderPrompt("{{system_time}}/{{user_name}}", "unknown", macros, values)
	if unknown != "{{system_time}}/你" {
		t.Fatalf("未知能力占位符 = %q", unknown)
	}
}
