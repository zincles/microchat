package title

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"microchat/internal/abilities"
	"microchat/internal/config"
)

func TestTitlePromptPlaceholders(t *testing.T) {
	var body []byte
	stub := stubJSON(t, "山雨欲来", &body)
	const rawPrompt = "时间={{system_time}} 状态={{state_before}} 未知={{unknown}} 用户={{user_name}}"
	agent := &config.Agent{ID: "placeholder-title", Name: "占位符标题", SystemPrompt: "x",
		Abilities: map[string]config.AbilityToggle{
			abilities.Title: {ModelSource: "agent", Provider: new("stub"), Model: new("m"), Prompt: new(rawPrompt)},
		}}
	h := newHarness(t, config.ProvidersConfig{Providers: []config.Provider{
		{ID: "dummy", Vendor: "dummy"},
		{ID: "stub", Vendor: "custom", BaseURL: stub.URL, Identity: "bare"},
	}}, agent)
	h.session.Provider, h.session.Model = "stub", "m"
	h.say(t, "帮我写一段跑团的开幕词", "好的，山雨欲来……")

	result, err := h.service.Generate(context.Background(), h.session)
	if err != nil {
		t.Fatal(err)
	}
	if result.PromptVersion != abilities.PromptVersion(rawPrompt) {
		t.Fatalf("prompt_version 应由原始模板算：%d，想要 %d", result.PromptVersion, abilities.PromptVersion(rawPrompt))
	}
	system := systemOf(t, body)
	if !regexp.MustCompile(`时间=\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}`).MatchString(system) {
		t.Fatalf("system_time 没替换为 RFC3339 时间：%s", system)
	}
	if !strings.Contains(system, "状态={{state_before}}") || !strings.Contains(system, "未知={{unknown}}") {
		t.Fatalf("title 不应替换 compact 专属/未知占位符：%s", system)
	}
	if !strings.Contains(system, "用户=你") {
		t.Fatalf("会话展示宏应继续替换：%s", system)
	}
}
