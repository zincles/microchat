package config

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"microchat/internal/model"
)

func stringPtr(value string) *string { return new(value) }

func stringSlicePtr(values ...string) *[]string { return new(values) }

// withoutBuiltins：测试用户规则本身时停用全部系统内置规则，避免品牌/工具规则串入。
func withoutBuiltins(rules []ModelDefineRule) Config {
	cfg := Config{ModelDefineRules: rules}
	for id := range builtinRuleIDsForDisable() {
		cfg.DisabledBuiltinModelRules = append(cfg.DisabledBuiltinModelRules, id)
	}
	return cfg
}

// 顺序覆写：后命中的覆盖前面的；is_final 应用完就停。
func TestModelDefineRulesOverrideAndFinal(t *testing.T) {
	levels := []string{"low", "high"}
	cfg := withoutBuiltins([]ModelDefineRule{
		{ID: "brand", MatchContains: "grok", Brand: stringPtr("xAI")},
		{ID: "icon", MatchContains: "grok", Icon: stringPtr("grok")},
		{ID: "thinking", MatchContains: "grok", ThinkingLevels: &levels},
		{ID: "stop", MatchContains: "grok", IsFinal: true, Brand: stringPtr("stop")},
		{ID: "late", MatchContains: "grok", Brand: stringPtr("late")},
	})
	got := cfg.ModelProfile("xai", "x-ai/grok-4.7", ModelProfile{ThinkingLevels: []string{"off", "max"}})
	if got.Brand != "stop" || got.Icon != "grok" {
		t.Fatalf("覆盖顺序不对：%+v", got)
	}
	if !reflect.DeepEqual(got.ThinkingLevels, levels) {
		t.Fatalf("thinking_levels 该整组替换：%+v", got.ThinkingLevels)
	}
	want := []string{"global:brand", "global:icon", "global:thinking", "global:stop"}
	if !reflect.DeepEqual(got.MatchedRules, want) {
		t.Fatalf("matched_rules = %v，想要 %v", got.MatchedRules, want)
	}
}

// 全局先、渠道后；全局的 is_final 不能挡住渠道覆盖。
func TestProviderRulesWinOverGlobal(t *testing.T) {
	globalLevels := []string{"low"}
	providerLevels := []string{"high", "max"}
	cfg := withoutBuiltins([]ModelDefineRule{
		{ID: "global", MatchContains: "grok", IsFinal: true, Brand: stringPtr("global"),
			ThinkingLevels: &globalLevels},
	})
	got := cfg.ModelProfileWithRules("xai", "grok-4.7", ModelProfile{}, []ModelDefineRule{
		{ID: "custom", MatchContains: "grok", Brand: stringPtr("custom"),
			ThinkingLevels: &providerLevels},
	})
	if got.Brand != "custom" || !reflect.DeepEqual(got.ThinkingLevels, providerLevels) {
		t.Fatalf("渠道规则该覆盖全局：%+v", got)
	}
	if !reflect.DeepEqual(got.MatchedRules, []string{"global:global", "provider:custom"}) {
		t.Fatalf("matched_rules = %v", got.MatchedRules)
	}
}

// 匹配 raw id（大小写不敏感）+ provider；空规则集保留 fallback。
func TestModelDefineRulesMatchRawIDAndProvider(t *testing.T) {
	cfg := withoutBuiltins([]ModelDefineRule{
		{ID: "only-xai", MatchContains: "GROK", MatchProvider: "xai", Brand: stringPtr("xAI")},
	})
	if got := cfg.ModelProfile("other", "grok-4.7", ModelProfile{}); got.Brand != "" {
		t.Fatalf("provider 不匹配却命中了：%+v", got)
	}
	if got := cfg.ModelProfile("xai", "grok-4.7", ModelProfile{}); got.Brand != "xAI" {
		t.Fatalf("大小写/provider 匹配失败：%+v", got)
	}
	if got := (withoutBuiltins(nil)).ModelProfile("xai", "grok-4.7", ModelProfile{ThinkingLevels: []string{"low"}}); got.Brand != "" ||
		!reflect.DeepEqual(got.ThinkingLevels, []string{"low"}) {
		t.Fatalf("空规则集该保留 fallback：%+v", got)
	}
}

// 空数组 = 明确覆写成没有档位（与 nil = 不动不同）。
func TestModelDefineRulesEmptyThinkingLevels(t *testing.T) {
	empty := []string{}
	cfg := withoutBuiltins([]ModelDefineRule{
		{ID: "no-thinking", MatchContains: "grok", ThinkingLevels: &empty},
	})
	got := cfg.ModelProfile("xai", "grok", ModelProfile{ThinkingLevels: []string{"low"}})
	if len(got.ThinkingLevels) != 0 {
		t.Fatalf("空数组该明确清空：%+v", got.ThinkingLevels)
	}
}

// 系统内置规则保持品牌、图标及原分组顺序。
func TestBuiltinModelDefineRules(t *testing.T) {
	cfg := DefaultConfig()
	builtins := BuiltinModelDefineRules()
	if len(builtins) == 0 || builtins[0].ID != "model-icons" || builtins[0].Kind != "group" {
		t.Fatalf("内置规则首项应为 model-icons 分组：%+v", builtins)
	}
	if got := cfg.ModelProfile("openai", "gpt-5", ModelProfile{}); got.Brand != "OpenAI" || got.Icon != "gpt" {
		t.Fatalf("gpt 默认规则 = %+v", got)
	}
	if got := cfg.ModelProfile("xai", "grok-4.7", ModelProfile{}); got.Brand != "xAI" || got.Icon != "grok" {
		t.Fatalf("grok 默认规则 = %+v", got)
	}
	// 图像模型也带 grok：默认规则要清空思考档，而不是露出七档。
	if got := cfg.ModelProfile("xai", "grok-imagine-image-2.0", ModelProfile{ThinkingLevels: []string{"low"}}); len(got.ThinkingLevels) != 0 ||
		len(got.MatchedRules) != 1 || got.MatchedRules[0] != "global:xai-image" {
		t.Fatalf("grok-imagine 默认规则 = %+v", got)
	}
	for _, tc := range []struct {
		model string
		icon  string
	}{
		{"gemini-4-argon", "gemini"},
		{"claude-opus-5-5", "claude"},
		{"deepseek-v4-flash", "deepseek"},
		{"mimo-v2.6-flash", "mimo"},
		{"glm-5.2", "glm"},
		{"kimi-k2", "kimi"},
		{"LongCat-2.5-Preview", "longcat"},
		{"mistral-large-2512", "mistral"},
		{"Qwen3-Coder-Plus", "qwen"},
		{"MiniMax-M2.5", "minimax"},
		{"hunyuan-t1", "tencent"},
		{"hy3-preview", "tencent"},
		{"hy4", "tencent"},
		{"hy-mt2-plus", "tencent"},
		{"llama-4-scout-17b-16e-instruct", "meta"},
		{"muse-spark-1.3", "meta"},
		{"stepfun-ai/step-3.5-flash", "stepfun"},
		{"step-3.5-flash", "stepfun"},
		{"doubao-seed-1-6-251015", "bytedance"},
		{"seed-oss-36b-instruct", "bytedance"},
	} {
		if got := cfg.ModelProfile("p", tc.model, ModelProfile{}); got.Icon != tc.icon {
			t.Fatalf("%s 默认图标 = %q，想要 %q", tc.model, got.Icon, tc.icon)
		}
	}
	// 保守匹配：裸 hy / volcengine 前缀不能抢走别的家族。
	for _, model := range []string{"hymba-1.5b", "hybrid-model-x"} {
		if got := cfg.ModelProfile("p", model, ModelProfile{}); got.Icon != "" {
			t.Fatalf("%s 不该被 Hy 规则匹配，得到 %q", model, got.Icon)
		}
	}
	if got := cfg.ModelProfile("volcengine", "volcengine/deepseek-v4-pro", ModelProfile{}); got.Icon != "deepseek" {
		t.Fatalf("volcengine 上的 deepseek 被抢成 %q", got.Icon)
	}
	if err := ValidateModelDefineRules(cfg.ModelDefineRules); err != nil {
		t.Fatalf("默认规则该合法：%v", err)
	}
}

func TestModelIconsAreClosedSet(t *testing.T) {
	for _, icon := range ModelIconIDs {
		if !ValidModelIcon(icon) {
			t.Fatalf("%q 该是合法图标", icon)
		}
	}
	if ValidModelIcon("openai") || ValidModelIcon("xai") {
		t.Fatal("旧图标名不该再是合法写入值")
	}
	if err := ValidateModelDefineRules([]ModelDefineRule{{MatchContains: "x", Icon: stringPtr("openai")}}); err == nil {
		t.Fatal("未知图标该报错")
	}
}

func TestValidateModelDefineRules(t *testing.T) {
	badLevel := []string{"ultra"}
	for _, tc := range []struct {
		name  string
		rules []ModelDefineRule
	}{
		{"空匹配", []ModelDefineRule{{Brand: stringPtr("x")}}},
		{"空定义", []ModelDefineRule{{MatchContains: "x"}}},
		{"match_all without effect", []ModelDefineRule{{MatchAll: true}}},
		{"nested group", []ModelDefineRule{{Kind: "group", ID: "g", Name: "g", Rules: []ModelDefineRule{{Kind: "group", ID: "nested", Name: "nested", Rules: []ModelDefineRule{{MatchAll: true, ReplayReasoning: new(true)}}}}}}},
		{"duplicate child id", []ModelDefineRule{{Kind: "group", ID: "g", Name: "g", Rules: []ModelDefineRule{{ID: "x", MatchAll: true, ReplayReasoning: new(true)}}}, {ID: "x", MatchAll: true, ReplayReasoning: new(true)}}},
		{"group override", []ModelDefineRule{{Kind: "group", ID: "g", Name: "g", MatchContains: "x", Rules: []ModelDefineRule{{MatchAll: true, ReplayReasoning: new(true)}}}}},
		{"未知档位", []ModelDefineRule{{MatchContains: "x", ThinkingLevels: &badLevel}}},

		{"重复 id", []ModelDefineRule{{ID: "a", MatchContains: "x", Brand: stringPtr("x")}, {ID: "a", MatchContains: "y", Brand: stringPtr("y")}}},
		{"both reasoning policies", []ModelDefineRule{{MatchAll: true, ReplayReasoning: new(true), ReplayReasoningWithTools: new(false)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateModelDefineRules(tc.rules); err == nil {
				t.Fatalf("该报错：%+v", tc.rules)
			}
		})
	}
	if err := ValidateModelDefineRules(nil); err != nil {
		t.Fatalf("空规则集是合法清空：%v", err)
	}
}

func TestLoadConfigMigratesLegacyModelRules(t *testing.T) {
	dir := t.TempDir()
	old := `{"model_define_rules":[
		{"id":"gpt","match_contains":"gpt","brand":"OpenAI","icon":"gpt"},
		{"id":"xai-image","match_contains":"grok-imagine","is_final":true,"thinking_levels":[]},
		{"id":"grok","match_contains":"grok","brand":"xAI","icon":"grok"},
		{"id":"gemini","match_contains":"gemini","brand":"Google","icon":"gemini"},
		{"id":"claude","match_contains":"claude","brand":"Anthropic","icon":"claude"},
		{"id":"deepseek","match_contains":"deepseek","brand":"DeepSeek","icon":"deepseek"},
		{"id":"mimo","match_contains":"mimo","brand":"Xiaomi","icon":"mimo"},
		{"id":"glm","match_contains":"glm","brand":"Zhipu","icon":"glm"},
		{"id":"kimi","match_contains":"kimi","brand":"Moonshot","icon":"kimi"},
		{"id":"custom","match_contains":"alias","brand":"自定义"}
	],"disabled_builtin_model_rules":["xai-image","old-id","xai-image","xai-grok-4-native"]}`
	paths := Paths{ConfigDir: dir}
	if err := os.WriteFile(paths.Config("config.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ModelDefineRules) != 1 || cfg.ModelDefineRules[0].ID != "custom" || cfg.ModelDefineRules[0].MatchProtocol != "" || cfg.ModelDefineRules[0].ServerTools != nil || cfg.ModelDefineRules[0].ImageFamily != nil {
		t.Fatalf("旧内置规则副本应该移除，自定义规则应原样读取：%+v", cfg.ModelDefineRules)
	}
	if !slices.Equal(cfg.DisabledBuiltinModelRules, []string{"xai-image", "xai-grok-4-native"}) {
		t.Fatalf("旧配置的内置规则停用状态没有保留：%v", cfg.DisabledBuiltinModelRules)
	}
	if got := cfg.ModelProfile("xai", "grok-imagine-image-2.0", ModelProfile{}); got.ImageFamily != "" {
		t.Fatalf("旧配置停用 xai-image 后仍有生图系列：%+v", got)
	}
}

func TestConfiguredSearchToolRules(t *testing.T) {
	// 这些条目住在「全局模型规则」里（用户或内置），不在 Go 内存里的特例分支。
	// 这里验证规则机制与内置 GPT 规则的协议闸：GPT 的 web_search 只属于 Responses；
	// 不带 match_protocol 的规则（gemini 那条）仍然两种协议都命中。
	cfg := withoutBuiltins([]ModelDefineRule{
		{ID: "openai-image", MatchContains: "gpt-image", IsFinal: true},
		{ID: "openai-gpt-native", MatchContains: "gpt", MatchProtocol: "openai-response", ServerTools: stringSlicePtr("web_search")},
		{ID: "gemini-native", MatchContains: "gemini", ServerTools: stringSlicePtr("web_search")},
		{ID: "xai-grok-4-native", MatchContains: "grok-4", MatchProtocol: "openai-response",
			ServerTools: stringSlicePtr("x_search", "web_search", "code_execution")},
	})
	cases := []struct {
		name     string
		model    string
		protocol string
		want     []string
	}{
		{"gpt response", "gpt-5", "openai-response", []string{"web_search"}},
		{"gpt chat 受内置规则协议限制", "gpt-5", "openai-chat-completion", nil},
		{"gemini response", "gemini-4-argon", "openai-response", []string{"web_search"}},
		{"gemini chat", "gemini-4-argon", "openai-chat-completion", []string{"web_search"}},
		{"gpt 图像排除", "gpt-image-1", "openai-response", nil},
		{"grok response", "grok-4.7", "openai-response", []string{"x_search", "web_search", "code_execution"}},
		{"grok chat 受规则协议限制", "grok-4.7", "openai-chat-completion", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cfg.ModelProfileFor("p", tc.model, tc.protocol, ModelProfile{})
			if len(got.ServerTools) != len(tc.want) {
				t.Fatalf("server_tools = %v，想要 %v", got.ServerTools, tc.want)
			}
			for i := range tc.want {
				if got.ServerTools[i] != tc.want[i] {
					t.Fatalf("server_tools = %v，想要 %v", got.ServerTools, tc.want)
				}
			}
		})
	}
}

func TestBuiltinGPTWebSearchOnlyOnResponses(t *testing.T) {
	cfg := DefaultConfig()
	if got := cfg.ModelProfileFor("p", "gpt-5", "openai-response", ModelProfile{}); len(got.ServerTools) != 1 || got.ServerTools[0] != "web_search" {
		t.Fatalf("GPT responses server_tools = %v", got.ServerTools)
	}
	if got := cfg.ModelProfileFor("p", "gpt-5", "openai-chat-completion", ModelProfile{}); len(got.ServerTools) != 0 {
		t.Fatalf("GPT chat 不该带 web_search：%v", got.ServerTools)
	}
}

func TestBuiltinGrokNativeTools(t *testing.T) {
	cfg := DefaultConfig()
	want := []string{"x_search", "web_search", "code_execution"}
	if got := cfg.ModelProfileFor("gateway", "xai/grok-4.7", "openai-response", ModelProfile{}); !slices.Equal(got.ServerTools, want) {
		t.Fatalf("Grok 4 Responses server_tools = %v，想要 %v", got.ServerTools, want)
	}
	for _, input := range [][2]string{{"grok-4.7", "openai-chat-completion"}, {"grok-3", "openai-response"}} {
		if got := cfg.ModelProfileFor("gateway", input[0], input[1], ModelProfile{}); len(got.ServerTools) != 0 {
			t.Fatalf("%s %s 不应命中 Grok 4 Responses 工具规则：%v", input[0], input[1], got.ServerTools)
		}
	}
}

func TestBuiltinRulesMergeDisableAndValidation(t *testing.T) {
	user := []ModelDefineRule{{ID: "user-gpt", MatchContains: "gpt", Brand: stringPtr("用户品牌")}}
	cfg := Config{ModelDefineRules: user}
	got := cfg.ModelProfile("p", "gpt-5", ModelProfile{})
	if got.Brand != "用户品牌" {
		t.Fatalf("用户规则应覆盖内置品牌：%+v", got)
	}
	if !containsString(got.MatchedRules, "global:gpt") || !containsString(got.MatchedRules, "global:user-gpt") {
		t.Fatalf("matched_rules 应含内置与用户：%v", got.MatchedRules)
	}

	cfg.DisabledBuiltinModelRules = []string{"gpt"}
	got = cfg.ModelProfile("p", "gpt-5", ModelProfile{})
	if containsString(got.MatchedRules, "global:gpt") {
		t.Fatalf("停用后不该命中内置 gpt：%v", got.MatchedRules)
	}
	if got.Brand != "用户品牌" {
		t.Fatalf("停用内置后用户规则仍生效：%+v", got)
	}

	// 内置 grok 工具规则也可停用；停用后没有任何搜索工具。
	grok := Config{DisabledBuiltinModelRules: []string{"xai-grok-4-native"}}
	got = grok.ModelProfileFor("xai", "grok-4.7", "openai-response", ModelProfile{})
	if len(got.ServerTools) != 0 {
		t.Fatalf("停用内置 grok 工具后仍有 tools：%v", got.ServerTools)
	}

	// 用户规则不能复用内置 id；停用列表只能引用真实内置 id。
	if err := ValidateUserModelDefineRules([]ModelDefineRule{{ID: "gpt", MatchContains: "gpt", Brand: stringPtr("x")}}); err == nil {
		t.Fatal("用户规则复用内置 id 该报错")
	}
	if err := ValidateDisabledBuiltinModelRules([]string{"no-such-rule"}); err == nil {
		t.Fatal("未知停用 id 该报错")
	}

	view := cfg.ModelRulesView()
	if len(view.BuiltinModelRules) == 0 || !view.BuiltinModelRules[0].Builtin {
		t.Fatalf("内置规则视图不对：%+v", view.BuiltinModelRules)
	}
	found := false
	for _, group := range view.BuiltinModelRules {
		for _, rule := range group.Rules {
			if rule.ID == "gpt" {
				found = rule.Disabled
			}
		}
	}
	if !found {
		t.Fatal("已停用的内置规则没有标记 disabled")
	}
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestLocalToolsAreSeparateFromServerTools(t *testing.T) {
	cfg := withoutBuiltins([]ModelDefineRule{
		{ID: "local", MatchContains: "grok", MatchProtocol: "response", LocalTools: stringSlicePtr("roll_dice", "roll_dice", "lookup")},
		{ID: "server", MatchContains: "grok", MatchProtocol: "response", ServerTools: stringSlicePtr("x_search")},
	})
	got := cfg.ModelProfileFor("p", "grok-4.7", "openai-response", ModelProfile{})
	if !reflect.DeepEqual(got.LocalTools, []string{"roll_dice", "lookup"}) {
		t.Fatalf("local_tools = %v", got.LocalTools)
	}
	if !reflect.DeepEqual(got.ServerTools, []string{"x_search"}) {
		t.Fatalf("server_tools = %v", got.ServerTools)
	}
}

func TestGroupedRulesAndReasoningPolicy(t *testing.T) {
	group := ModelDefineRule{Kind: "group", ID: "models", Name: "Models", Rules: []ModelDefineRule{
		{ID: "first", MatchContains: "fixture", Brand: stringPtr("first"), IsFinal: true},
		{ID: "unreached", MatchContains: "fixture", Brand: stringPtr("unreached")},
	}}
	tools := withoutBuiltins([]ModelDefineRule{group, {ID: "after", MatchAll: true, Brand: stringPtr("after")}})
	profile := tools.ModelProfileWithRules("p", "fixture-1", ModelProfile{}, []ModelDefineRule{{ID: "provider", MatchAll: true, Brand: stringPtr("provider")}})
	if profile.Brand != "provider" || !reflect.DeepEqual(profile.MatchedRules, []string{"global:first", "provider:provider"}) {
		t.Fatalf("group order/final/profile: %+v", profile)
	}

	serverTools := []string{"web_search"}
	allow := true
	deny := false
	cfg := withoutBuiltins([]ModelDefineRule{
		{ID: "tools", MatchContains: "fixture", ServerTools: &serverTools},
		{ID: "dynamic", MatchAll: true, ReplayReasoningWithTools: &allow},
	})
	if got := cfg.ModelProfile("p", "fixture-1", ModelProfile{}); !got.ReplayReasoning {
		t.Fatalf("tools should enable reasoning replay: %+v", got)
	}
	if got := cfg.ModelProfile("p", "other", ModelProfile{}); got.ReplayReasoning {
		t.Fatalf("no tools should disable reasoning replay: %+v", got)
	}
	if got := cfg.ModelProfileWithRules("p", "fixture-1", ModelProfile{}, []ModelDefineRule{{ID: "provider-policy", MatchAll: true, ReplayReasoning: &deny}}); got.ReplayReasoning {
		t.Fatalf("provider explicit false should override dynamic policy: %+v", got)
	}
	if got := cfg.ModelProfileWithRules("p", "fixture-1", ModelProfile{}, []ModelDefineRule{{ID: "provider-policy", MatchAll: true, ReplayReasoning: &allow}}); !got.ReplayReasoning {
		t.Fatalf("provider explicit true should override dynamic policy: %+v", got)
	}
}

func TestBuiltinFinalDoesNotBlockUserOrProviderRules(t *testing.T) {
	user := ModelDefineRule{ID: "user", MatchAll: true, Brand: stringPtr("user brand")}
	cfg := Config{ModelDefineRules: []ModelDefineRule{user}}
	profile := cfg.ModelProfile("xai", "grok-imagine-image-2.0", ModelProfile{})
	if profile.Brand != "user brand" || !containsString(profile.MatchedRules, "global:xai-image") || !containsString(profile.MatchedRules, "global:user") {
		t.Fatalf("builtin final must not block user layer: %+v", profile)
	}
	provider := ModelDefineRule{ID: "provider", MatchAll: true, Brand: stringPtr("provider brand")}
	profile = cfg.ModelProfileWithRules("xai", "grok-imagine-image-2.0", ModelProfile{}, []ModelDefineRule{provider})
	if profile.Brand != "provider brand" || !containsString(profile.MatchedRules, "provider:provider") {
		t.Fatalf("builtin final must not block provider layer: %+v", profile)
	}
}

func TestBuiltinImageModelFamilies(t *testing.T) {
	cfg := DefaultConfig()
	for _, tc := range []struct{ id, family string }{
		{"gpt-image", model.ImageFamilyGPT},
		{"gateway/openai/GPT-IMAGE-2.6-flare", model.ImageFamilyGPT},
		{"gateway_gpt-image-1.5:free", model.ImageFamilyGPT},
		{"grok-imagine-image", model.ImageFamilyGrok},
		{"gateway-xAI-Grok-Imagine-Image-2.0", model.ImageFamilyGrok},
		{"xai:grok-imagine-image-2.0", model.ImageFamilyGrok},
		{"gateway/badgpt-image", ""},
		{"gpt-imagebuilder", ""},
		{"gpt-image-2.6-chat-latest", ""},
		{"gpt-image:video-2", ""},
		{"gpt-image/video", ""},
		{"grok-imagine", ""},
		{"grok-imagine-video", ""},
		{"grok-imagine-2.0", ""},
		{"grok-imagine-image2", ""},
		{"grok-imagine-image-to-video", ""},
		{"grok-imagine-image_chat", ""},
	} {
		t.Run(tc.id, func(t *testing.T) {
			got := cfg.ModelProfileFor("gateway", tc.id, "openai-response", ModelProfile{})
			if got.ImageFamily != tc.family {
				t.Fatalf("image_family = %q，想要 %q", got.ImageFamily, tc.family)
			}
			if tc.family != "" && len(got.ServerTools) != 0 {
				t.Fatalf("生图规则应终止内置层的工具规则：%v", got.ServerTools)
			}
		})
	}
}

func TestBuiltinImageModelIDs(t *testing.T) {
	want := []string{"gpt-image-2.6-flare", "gpt-image-2.6-sunburst", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "grok-imagine-image-2.0"}
	ids := BuiltinImageModelIDs()
	if !slices.Equal(ids, want) {
		t.Fatalf("官方候选型号 = %v，想要 %v", ids, want)
	}
	ids[0] = "changed"
	if got := BuiltinImageModelIDs(); !slices.Equal(got, want) {
		t.Fatalf("官方候选型号被调用方修改：%v", got)
	}
}

func TestImageFamilyRuleLayers(t *testing.T) {
	const id = "gpt-image-2.6-flare"
	cfg := Config{ModelDefineRules: []ModelDefineRule{{MatchAll: true, Brand: new("用户品牌")}}}
	if got := cfg.ModelProfile("gateway", id, ModelProfile{}); got.ImageFamily != model.ImageFamilyGPT {
		t.Fatalf("缺省生图系列应继承内置规则：%+v", got)
	}
	cfg.DisabledBuiltinModelRules = []string{"openai-image"}
	if got := cfg.ModelProfile("gateway", id, ModelProfile{}); got.ImageFamily != "" {
		t.Fatalf("停用内置规则后应清除对应分类：%+v", got)
	}
	cfg.DisabledBuiltinModelRules = nil
	cfg.ModelDefineRules[0] = ModelDefineRule{MatchAll: true, ImageFamily: new(model.ImageFamilyGrok), IsFinal: true}
	if got := cfg.ModelProfile("gateway", id, ModelProfile{}); got.ImageFamily != model.ImageFamilyGrok {
		t.Fatalf("用户规则应覆盖内置系列：%+v", got)
	}
	provider := []ModelDefineRule{{MatchAll: true, ImageFamily: new("")}}
	if got := cfg.ModelProfileWithRules("gateway", id, ModelProfile{}, provider); got.ImageFamily != "" {
		t.Fatalf("渠道空串应覆盖用户系列：%+v", got)
	}
	cfg.ModelDefineRules[0].ImageFamily = new("")
	if got := cfg.ModelProfile("gateway", id, ModelProfile{}); got.ImageFamily != "" {
		t.Fatalf("用户空串应覆盖内置系列：%+v", got)
	}
	provider[0].ImageFamily = new(model.ImageFamilyGPT)
	if got := cfg.ModelProfileWithRules("gateway", "custom-alias", ModelProfile{}, provider); got.ImageFamily != model.ImageFamilyGPT {
		t.Fatalf("渠道系列可覆盖用户清除并识别自定义别名：%+v", got)
	}
}

func TestImageFamilyRuleValidationAndPersistence(t *testing.T) {
	for _, family := range []string{"", model.ImageFamilyGPT, model.ImageFamilyGrok} {
		rules := []ModelDefineRule{{MatchAll: true, ImageFamily: new(family)}}
		if err := ValidateUserModelDefineRules(rules); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(rules)
		if err != nil {
			t.Fatal(err)
		}
		var decoded []ModelDefineRule
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded[0].ImageFamily == nil || *decoded[0].ImageFamily != family {
			t.Fatalf("未保留显式的 image_family %q：%s", family, data)
		}
	}
	var rule ModelDefineRule
	if err := json.Unmarshal([]byte(`{"match_all":true,"brand":"测试","image_family":null}`), &rule); err != nil {
		t.Fatal(err)
	}
	if rule.ImageFamily != nil {
		t.Fatalf("null 应读取为缺省的 image_family：%+v", rule)
	}
	group := ModelDefineRule{Kind: "group", ID: "test", Name: "测试", ImageFamily: new("")}
	if err := ValidateUserModelDefineRules([]ModelDefineRule{group}); err == nil {
		t.Fatal("分组不能设置生图系列")
	}
	for _, family := range []string{"GPT-IMAGE", " gpt-image ", "unknown"} {
		if err := ValidateUserModelDefineRules([]ModelDefineRule{{MatchAll: true, ImageFamily: new(family)}}); err == nil {
			t.Fatalf("写入不应接受 image_family %q", family)
		}
	}
	for _, value := range []string{`"unknown"`, `1`} {
		t.Run(value, func(t *testing.T) {
			paths := Paths{ConfigDir: t.TempDir()}
			rules := `"model_define_rules":[{"match_all":true,"image_family":` + value + `}]`
			if err := os.WriteFile(paths.Config("config.json"), []byte(`{`+rules+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(paths.Config("providers.json"), []byte(`{"providers":[{"id":"test",`+rules+`}]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadConfig(paths); err == nil || !strings.Contains(err.Error(), "image_family") {
				t.Fatalf("LoadConfig 对非法 image_family 的结果：%v", err)
			}
			if _, err := LoadProviders(paths); err == nil || !strings.Contains(err.Error(), "image_family") {
				t.Fatalf("LoadProviders 对非法 image_family 的结果：%v", err)
			}
		})
	}
}

func TestModelRuleReadsAreIndependent(t *testing.T) {
	cfg := Config{ModelDefineRules: []ModelDefineRule{{ID: "user", MatchExact: "alias", ImageFamily: new(model.ImageFamilyGrok)}}}
	builtins := BuiltinModelDefineRules()
	builtins[0].Rules[0].ID = "changed"
	*builtins[0].Rules[1].ImageFamily = ""
	view := cfg.ModelRulesView()
	if view.BuiltinModelRules[0].Rules[0].ID != "gpt" {
		t.Fatal("内置规则目录泄漏了分组内规则")
	}
	image := view.BuiltinModelRules[0].Rules[1]
	if image.ID != "openai-image" || image.MatchContains != "" || !strings.Contains(image.MatchDescription, "gpt-image") {
		t.Fatalf("内置生图规则应公开实际匹配条件：%+v", image)
	}
	*image.Brand = "changed"
	*view.ModelDefineRules[0].ImageFamily = ""
	for _, rule := range cfg.EffectiveModelDefineRules() {
		switch rule.ID {
		case "openai-image", "user":
			*rule.ImageFamily = ""
		case "xai-grok-4-native":
			(*rule.ServerTools)[0] = "changed"
		}
	}
	if got := cfg.ModelProfile("gateway", "gpt-image-2.6-flare", ModelProfile{}); got.Brand != "OpenAI" || got.ImageFamily != model.ImageFamilyGPT {
		t.Fatalf("公开读取修改了内置规则：%+v", got)
	}
	if got := cfg.ModelProfile("gateway", "alias", ModelProfile{}); got.ImageFamily != model.ImageFamilyGrok {
		t.Fatalf("公开读取修改了用户规则：%+v", got)
	}
	if got := cfg.ModelProfileFor("gateway", "grok-4", "openai-response", ModelProfile{}); len(got.ServerTools) == 0 || got.ServerTools[0] != "x_search" {
		t.Fatalf("公开读取修改了内置工具顺序：%v", got.ServerTools)
	}
}
