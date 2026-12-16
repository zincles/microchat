package compact

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"microchat/internal/abilities"
	"microchat/internal/config"
)

// 压缩模板里的能力占位符按当前区间渲染；未知宏保留，prompt_version 仍算原始模板。
func TestCompactPromptPlaceholders(t *testing.T) {
	var body []byte
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"一段前情提要"}}]}`))
	}))
	defer stub.Close()

	const rawPrompt = "时间={{system_time}}|前={{state_before}}|后={{state_after}}|范围={{range}}|块={{blocks}}|用户={{user_name}}|未知={{unknown}}"
	h := newHarness(t, config.AgentsConfig{Agents: []config.Agent{{
		ID: "placeholder-agent", Name: "占位符测试", SystemPrompt: "x",
		Abilities: map[string]config.AbilityToggle{
			abilities.Compact: {Prompt: new(rawPrompt)},
		},
	}}})
	if err := config.SaveJSON(h.paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	h.session.Provider, h.session.Model = "stub", "m"
	h.turn(t, "第一句")
	h.turn(t, "第二句")

	result, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.PromptVersion != abilities.PromptVersion(rawPrompt) {
		t.Fatalf("prompt_version 应由原始模板算：%d，想要 %d", result.PromptVersion, abilities.PromptVersion(rawPrompt))
	}
	system, _ := compactMessages(t, body)
	for _, want := range []string{
		"|前=|", "|范围=第 1–2 条|块=1|", "|用户=你|", "|未知={{unknown}}", "|后=<current_state>\n第几轮 = ",
	} {
		if !strings.Contains(system, want) {
			t.Fatalf("system 缺少 %q：%s", want, system)
		}
	}
	if !strings.Contains(system, "时间=") || strings.Contains(system, "{{system_time}}") {
		t.Fatalf("system_time 没替换：%s", system)
	}
}
