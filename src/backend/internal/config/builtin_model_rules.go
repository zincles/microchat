package config

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"microchat/internal/model"
)

// 内置规则随版本发布，用户配置只存停用 ID 和自定义规则。
var builtinModelRules = mustValidateBuiltinModelRules([]ModelDefineRule{
	{Kind: "group", ID: "model-icons", Name: "模型图标", Rules: []ModelDefineRule{
		builtinBrandRule("gpt", "gpt", "OpenAI", "gpt"),
		{
			ID: "openai-image", builtinImageName: "gpt-image", IsFinal: true,
			Brand: new("OpenAI"), Icon: new("gpt"), ImageFamily: new(model.ImageFamilyGPT),
		},
		{
			ID: "xai-image", builtinImageName: "grok-imagine-image", IsFinal: true,
			Brand: new("xAI"), Icon: new("grok"), ImageFamily: new(model.ImageFamilyGrok),
			ThinkingLevels: new([]string{}),
		},
		builtinBrandRule("grok", "grok", "xAI", "grok"),
		builtinBrandRule("gemini", "gemini", "Google", "gemini"),
		builtinBrandRule("claude", "claude", "Anthropic", "claude"),
		builtinBrandRule("deepseek", "deepseek", "DeepSeek", "deepseek"),
		builtinBrandRule("mimo", "mimo", "Xiaomi", "mimo"),
		builtinBrandRule("glm", "glm", "Zhipu", "glm"),
		builtinBrandRule("kimi", "kimi", "Moonshot", "kimi"),
		builtinBrandRule("longcat", "longcat", "LongCat", "longcat"),
		builtinBrandRule("mistral", "mistral", "Mistral", "mistral"),
		builtinBrandRule("qwen", "qwen", "Qwen", "qwen"),
		builtinBrandRule("minimax", "minimax", "MiniMax", "minimax"),
		builtinBrandRule("tencent-hunyuan", "hunyuan", "Tencent", "tencent"),
		builtinBrandRule("tencent-hy-mt", "hy-mt", "Tencent", "tencent"),
		builtinBrandRule("tencent-hy3", "hy3", "Tencent", "tencent"),
		builtinBrandRule("tencent-hy4", "hy4", "Tencent", "tencent"),
		builtinBrandRule("meta-llama", "llama", "Meta", "meta"),
		builtinBrandRule("meta-muse", "muse", "Meta", "meta"),
		builtinBrandRule("stepfun", "stepfun", "StepFun", "stepfun"),
		builtinBrandRule("stepfun-step", "step-", "StepFun", "stepfun"),
		builtinBrandRule("bytedance-doubao", "doubao", "ByteDance", "bytedance"),
		builtinBrandRule("bytedance-seed", "seed", "ByteDance", "bytedance"),
	}},
	{ID: "openai-gpt-native", MatchContains: "gpt", MatchProtocol: "openai-response", ServerTools: new([]string{"web_search"})},
	{ID: "gemini-native", MatchContains: "gemini", ServerTools: new([]string{"web_search"})},
	{ID: "xai-grok-4-native", MatchContains: "grok-4", MatchProtocol: "openai-response", ServerTools: new([]string{"x_search", "web_search", "code_execution"})},
	{ID: "deepseek-web", MatchContains: "deepseek", LocalTools: new([]string{"web_search", "web_fetch"})},
	{ID: "replay-reasoning-with-tools", MatchAll: true, ReplayReasoningWithTools: new(true)},
})

var flatBuiltinModelRules = flattenModelRules(builtinModelRules)

func builtinBrandRule(id, match, brand, icon string) ModelDefineRule {
	return ModelDefineRule{ID: id, MatchContains: match, Brand: new(brand), Icon: new(icon)}
}

func mustValidateBuiltinModelRules(rules []ModelDefineRule) []ModelDefineRule {
	if err := ValidateModelDefineRules(rules); err != nil {
		panic(fmt.Sprintf("内置模型规则：%v", err))
	}
	for _, rule := range flattenModelRules(rules) {
		if strings.TrimSpace(rule.ID) == "" {
			panic("内置模型规则必须有非空 ID，才能按 ID 停用")
		}
	}
	return rules
}

// BuiltinModelDefineRules 返回内置规则目录的独立副本。
func BuiltinModelDefineRules() []ModelDefineRule {
	return cloneModelRules(builtinModelRules)
}

// BuiltinModelRuleIDs 返回内置规则的 ID 集合，含分组 ID。
func BuiltinModelRuleIDs() map[string]bool {
	ids := builtinRuleIDsForDisable()
	for _, rule := range builtinModelRules {
		if rule.Kind == "group" {
			ids[rule.ID] = true
		}
	}
	return ids
}

func builtinRuleIDsForDisable() map[string]bool {
	ids := make(map[string]bool, len(flatBuiltinModelRules))
	for _, rule := range flatBuiltinModelRules {
		ids[rule.ID] = true
	}
	return ids
}

func enabledBuiltinModelRules(disabledIDs []string) []ModelDefineRule {
	if len(disabledIDs) == 0 {
		return flatBuiltinModelRules
	}
	rules := make([]ModelDefineRule, 0, len(flatBuiltinModelRules))
	for _, rule := range flatBuiltinModelRules {
		if !slices.Contains(disabledIDs, rule.ID) {
			rules = append(rules, rule)
		}
	}
	return rules
}

// BuiltinImageModelIDs 返回生图工作区的官方候选型号，渠道能力与生效规则决定实际可用型号。
func BuiltinImageModelIDs() []string {
	return []string{
		"gpt-image-2.6-flare",
		"gpt-image-2.6-sunburst",
		"gpt-image-2.5-flare",
		"gpt-image-2.5-sunburst",
		"grok-imagine-image-2.0",
	}
}

var (
	imageNameSuffix    = regexp.MustCompile(`(?i)^(?:[-._:][a-z0-9]+)*$`)
	nonImageNameSuffix = regexp.MustCompile(`(?i)[-._:](?:chat|video)(?:[-._:]|$)`)
)

func matchesBuiltinImageName(upstreamID, familyName string) bool {
	name := upstreamID[strings.LastIndexByte(upstreamID, '/')+1:]
	for i := 0; i+len(familyName) <= len(name); i++ {
		if i > 0 && !strings.ContainsRune("-._:", rune(name[i-1])) {
			continue
		}
		end := i + len(familyName)
		if strings.EqualFold(name[i:end], familyName) {
			suffix := name[end:]
			if imageNameSuffix.MatchString(suffix) && !nonImageNameSuffix.MatchString(suffix) {
				return true
			}
		}
	}
	return false
}

func builtinImageMatchDescription(name string) string {
	return fmt.Sprintf("匹配完整型号名称 %s，可带网关前缀和型号后缀，排除 chat 和 video 后缀变体", name)
}
