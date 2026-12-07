package registry

import "testing"

func TestPrettify(t *testing.T) {
	cases := []struct{ in, want string }{
		{"deepseek-v4-flash", "DeepSeek V4 Flash"},
		{"gpt-6-2-astra", "GPT 6.2 Astra"},
		{"provider/gLm_5_3", "GLM 5.3"},
		{"chatgpt-glmish-gptx", "ChatGPT GLMish GPTx"},
		{"minimax-mimo", "MiniMax MiMo"},
		{"xMINIMAXmImOdeepseek", "XMiniMaxMiMoDeepSeek"},
		{"provider/some-name", "Some Name"},
		{"x", "X"},
	}
	for _, tc := range cases {
		if got := Prettify(tc.in); got != tc.want {
			t.Fatalf("Prettify(%q) = %q，想要 %q", tc.in, got, tc.want)
		}
	}
}

// 显示名三级回退：用户覆盖 → 上游名 → prettify。
func TestDisplayName(t *testing.T) {
	name := "自定义"
	upstream := "Gpt 6.2 Astra"
	if got := DisplayName(&name, &upstream, "gpt-6-2-astra"); got != "自定义" {
		t.Fatalf("用户覆盖该赢：%q", got)
	}
	if got := DisplayName(nil, &upstream, "gpt-6-2-astra"); got != upstream {
		t.Fatalf("上游名该赢过 prettify：%q", got)
	}
	if got := DisplayName(nil, nil, "deepseek-v4-flash"); got != "DeepSeek V4 Flash" {
		t.Fatalf("回落到 prettify：%q", got)
	}
	if got := DisplayName(nil, nil, "claude-opus-5-5"); got != "Claude Opus 5.5" {
		t.Fatalf("版本号该合成点号：%q", got)
	}
	if got := DisplayName(nil, nil, "claude-opus-4-5-20251101"); got != "Claude Opus 4.5 20251101" {
		t.Fatalf("日期段不该被拼成点号：%q", got)
	}
	blank := "  "
	if got := DisplayName(&blank, &upstream, "gpt-6-2-astra"); got != upstream {
		t.Fatalf("空白覆盖视同没覆盖：%q", got)
	}
}

// 上下文口径：覆盖 > 上游发现 > 配置兜底。
func TestContextLen(t *testing.T) {
	override, discovered := int64(200000), int64(131072)
	if got := ContextLen(&override, &discovered, 40000); got != 200000 {
		t.Fatalf("覆盖该赢：%d", got)
	}
	if got := ContextLen(nil, &discovered, 40000); got != 131072 {
		t.Fatalf("发现该赢过兜底：%d", got)
	}
	if got := ContextLen(nil, nil, 40000); got != 40000 {
		t.Fatalf("兜底：%d", got)
	}
}
