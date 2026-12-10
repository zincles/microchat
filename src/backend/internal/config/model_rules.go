// Package config：模型定义规则（model_define_rules）。
//
// 这是一组**纯数据 override**：按顺序匹配模型的 raw `upstream_id`（可选 provider），
// 命中的规则把 `brand` / `icon` / `thinking_levels` / `image_family` 覆盖到模型画像上；`is_final` 让它
// 可以退化成“首个命中即停止”。规则不执行任何代码，也不碰 wire 协议。
//
// 三条不能松的口径：
//  1. 模型行是发现数据，刷新会消失；规则是配置，必须能独立存活；
//  2. 匹配 raw id，不匹配用户改过的 display_name；
//  3. 未知思考档位 / 空规则 / 空匹配在读取与写入时都报错，不静默跳过。
package config

import (
	"fmt"
	"slices"
	"strings"

	"microchat/internal/model"
)

// ModelDefineRule：一条模型定义规则。字段名用 snake_case，与 config.json 其余部分一致。
//
// `ThinkingLevels` / `Brand` / `Icon` / `ImageFamily` 都是指针：nil = 这条规则不碰该字段；
// 空数组（`[]`）与空串是明确的“覆写成空”，与“没写”不是一回事。
//
// `ServerTools` 是**追加**语义：命中的规则把列出的 provider-native tool 并进画像，
// 不是替换。多个规则命中按顺序去重追加；下游发请求时再按 provider/协议能力展开/校验。
type ModelDefineRule struct {
	ID                       string            `json:"id,omitempty"`
	Kind                     string            `json:"kind,omitempty"`
	Name                     string            `json:"name,omitempty"`
	Rules                    []ModelDefineRule `json:"rules,omitempty"`
	MatchContains            string            `json:"match_contains,omitempty"`
	MatchExact               string            `json:"match_exact,omitempty"`
	MatchProvider            string            `json:"match_provider,omitempty"`
	MatchProtocol            string            `json:"match_protocol,omitempty"`
	MatchAll                 bool              `json:"match_all,omitempty"`
	IsFinal                  bool              `json:"is_final,omitempty"`
	ThinkingLevels           *[]string         `json:"thinking_levels,omitempty"`
	Brand                    *string           `json:"brand,omitempty"`
	Icon                     *string           `json:"icon,omitempty"`
	ImageFamily              *string           `json:"image_family,omitempty"`
	ServerTools              *[]string         `json:"server_tools,omitempty"`
	LocalTools               *[]string         `json:"local_tools,omitempty"`
	ReplayReasoning          *bool             `json:"replay_reasoning,omitempty"`
	ReplayReasoningWithTools *bool             `json:"replay_reasoning_with_tools,omitempty"`

	builtinImageName string
}

func cloneModelRules(rules []ModelDefineRule) []ModelDefineRule {
	cloned := slices.Clone(rules)
	for i := range cloned {
		cloned[i] = cloned[i].clone()
	}
	return cloned
}

func (r ModelDefineRule) clone() ModelDefineRule {
	r.Rules = cloneModelRules(r.Rules)
	r.Brand = cloneRuleValue(r.Brand)
	r.Icon = cloneRuleValue(r.Icon)
	r.ImageFamily = cloneRuleValue(r.ImageFamily)
	r.ThinkingLevels = cloneRuleStrings(r.ThinkingLevels)
	r.ServerTools = cloneRuleStrings(r.ServerTools)
	r.LocalTools = cloneRuleStrings(r.LocalTools)
	r.ReplayReasoning = cloneRuleValue(r.ReplayReasoning)
	r.ReplayReasoningWithTools = cloneRuleValue(r.ReplayReasoningWithTools)
	return r
}

func cloneRuleValue[T any](value *T) *T {
	if value == nil {
		return nil
	}
	return new(*value)
}

func cloneRuleStrings(value *[]string) *[]string {
	if value == nil {
		return nil
	}
	return new(slices.Clone(*value))
}

// ModelProfile：一个模型经过规则覆写后的展示/能力画像（派生结果，不落库）。
type ModelProfile struct {
	Brand                    string   `json:"brand,omitempty"`
	Icon                     string   `json:"icon,omitempty"`
	ImageFamily              string   `json:"image_family,omitempty"`
	ThinkingLevels           []string `json:"thinking_levels,omitempty"`
	ServerTools              []string `json:"server_tools,omitempty"`
	LocalTools               []string `json:"local_tools,omitempty"`
	MatchedRules             []string `json:"matched_rules,omitempty"`
	ReplayReasoning          bool     `json:"replay_reasoning"`
	replayReasoningPolicy    *bool
	replayReasoningWithTools *bool
}

func (p ModelProfile) ReplayReasoningForToolCount(toolCount int) bool {
	if toolCount == 0 {
		return false
	}
	if p.replayReasoningWithTools != nil {
		return *p.replayReasoningWithTools
	}
	if p.replayReasoningPolicy != nil {
		return *p.replayReasoningPolicy
	}
	return p.ReplayReasoning
}

// ModelRulesConfig：HTTP 写 model_define_rules 的外壳（与 config.json 的字段同名）。
// DisabledBuiltinModelRules 省略（nil）= 不改停用列表；显式 [] = 全部启用。
type ModelRulesConfig struct {
	Rules                     []ModelDefineRule `json:"model_define_rules"`
	DisabledBuiltinModelRules []string          `json:"disabled_builtin_model_rules,omitempty"`
}

// BuiltinModelRuleView：系统内建全局规则 + 只读/停用标记（GET /config/model-rules）。
type BuiltinModelRuleView struct {
	ModelDefineRule
	Rules            []BuiltinModelRuleView `json:"rules,omitempty"`
	MatchDescription string                 `json:"match_description,omitempty"`
	Builtin          bool                   `json:"builtin"`
	Disabled         bool                   `json:"disabled"`
}

// ModelRulesView：全局规则视图 = 用户规则 + 系统内置规则（含停用状态）。
type ModelRulesView struct {
	ModelDefineRules          []ModelDefineRule      `json:"model_define_rules"`
	BuiltinModelRules         []BuiltinModelRuleView `json:"builtin_model_rules"`
	DisabledBuiltinModelRules []string               `json:"disabled_builtin_model_rules"`
}

// ModelRulesView：按配置生成只读/停用标记；内置规则永远全部列出。
func (c Config) ModelRulesView() ModelRulesView {
	user := cloneModelRules(c.ModelDefineRules)
	if user == nil {
		user = []ModelDefineRule{}
	}
	disabled := make(map[string]bool, len(c.DisabledBuiltinModelRules))
	for _, id := range c.DisabledBuiltinModelRules {
		disabled[id] = true
	}
	var mark func([]ModelDefineRule) []BuiltinModelRuleView
	mark = func(rules []ModelDefineRule) []BuiltinModelRuleView {
		views := make([]BuiltinModelRuleView, 0, len(rules))
		for _, rule := range rules {
			children := rule.Rules
			rule.Rules = nil
			view := BuiltinModelRuleView{ModelDefineRule: rule.clone(), Builtin: true, Disabled: disabled[rule.ID]}
			if rule.Kind == "group" {
				view.Rules = mark(children)
			}
			if rule.builtinImageName != "" {
				view.MatchDescription = builtinImageMatchDescription(rule.builtinImageName)
			}
			views = append(views, view)
		}
		return views
	}
	return ModelRulesView{ModelDefineRules: user, BuiltinModelRules: mark(builtinModelRules), DisabledBuiltinModelRules: append([]string{}, c.DisabledBuiltinModelRules...)}
}

// ModelIconIDs：允许写进规则里的图标 id（**封闭集合**，前端只出这些选项）。
// 只影响展示；新增品牌要同时在 ModelIcon.vue / modelIcons.ts 里加图形。
var ModelIconIDs = []string{"gpt", "gemini", "grok", "claude", "deepseek", "mimo", "glm", "kimi",
	"longcat", "mistral", "qwen", "minimax", "tencent", "meta", "stepfun", "bytedance"}

// ServerToolIDs：规则里允许追加的 provider-native tool id（封闭集合）。
// 真正可发不可发还要看 provider/协议/模型；这里只保证规则文件不写出错字。
var ServerToolIDs = []string{"x_search", "web_search", "code_execution"}

// ModelRuleProtocols：MatchProtocol 可写的协议 id（空串 = 不限制）。
var ModelRuleProtocols = []string{"openai-chat-completion", "openai-response", "anthropic-messages", "gemini-generate-content"}

func NormalizeModelRuleProtocol(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "any":
		return ""
	case "chat", "openai-chat-completion":
		return "openai-chat-completion"
	case "response", "openai-response":
		return "openai-response"
	case "anthropic-messages":
		return "anthropic-messages"
	case "gemini-generate-content":
		return "gemini-generate-content"
	default:
		return strings.TrimSpace(value)
	}
}

func validModelRuleProtocol(value string) bool {
	value = NormalizeModelRuleProtocol(value)
	if value == "" {
		return true
	}
	for _, allowed := range ModelRuleProtocols {
		if strings.EqualFold(value, allowed) {
			return true
		}
	}
	return false
}

func validServerToolID(value string) bool {
	for _, id := range ServerToolIDs {
		if value == id {
			return true
		}
	}
	return false
}

func ValidModelIcon(icon string) bool {
	for _, id := range ModelIconIDs {
		if id == icon {
			return true
		}
	}
	return false
}

// dropBuiltinRuleIDs：旧配置把内置规则也存进用户数组时，丢掉同 id 的副本。
func dropBuiltinRuleIDs(rules []ModelDefineRule) []ModelDefineRule {
	if len(rules) == 0 {
		return rules
	}
	builtin := BuiltinModelRuleIDs()
	out := rules[:0]
	for _, rule := range rules {
		if rule.ID != "" && builtin[rule.ID] {
			continue
		}
		rule.Rules = dropBuiltinRuleIDs(rule.Rules)
		out = append(out, rule)
	}
	return out
}

// ValidateUserModelDefineRules：用户规则校验（额外禁止复用内置 id）。
func ValidateUserModelDefineRules(rules []ModelDefineRule) error {
	if err := ValidateModelDefineRules(rules); err != nil {
		return err
	}
	builtin := BuiltinModelRuleIDs()
	var check func([]ModelDefineRule, string) error
	check = func(entries []ModelDefineRule, prefix string) error {
		for index, rule := range entries {
			path := fmt.Sprintf("%smodel_define_rules[%d]", prefix, index)
			if rule.ID != "" && builtin[rule.ID] {
				return fmt.Errorf("%s：id %q 是系统内置规则，用户规则不能复用", path, rule.ID)
			}
			if err := check(rule.Rules, path+"."); err != nil {
				return err
			}
		}
		return nil
	}
	return check(rules, "")
}

// normalizeDisabledBuiltinModelRules：启动时只保留仍存在且不重复的内置 id。
// 内置规则会随版本增删；旧配置里的已删除 id 不应该把服务卡在启动。
func normalizeDisabledBuiltinModelRules(ids []string) []string {
	known := builtinRuleIDsForDisable()
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if !known[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// ValidateDisabledBuiltinModelRules：停用列表只能引用真实存在的内置规则，且不能重复。
func ValidateDisabledBuiltinModelRules(ids []string) error {
	known := builtinRuleIDsForDisable()
	seen := map[string]bool{}
	for index, id := range ids {
		if !known[id] {
			return fmt.Errorf("disabled_builtin_model_rules[%d]：未知的内置规则 id %q", index, id)
		}
		if seen[id] {
			return fmt.Errorf("disabled_builtin_model_rules[%d]：id %q 重复", index, id)
		}
		seen[id] = true
	}
	return nil
}

// ValidateModelDefineRules validates rules and enforces one-level group nesting.
func ValidateModelDefineRules(rules []ModelDefineRule) error {
	seen := map[string]bool{}
	var validate func([]ModelDefineRule, bool, string) error
	validate = func(entries []ModelDefineRule, child bool, prefix string) error {
		for index, rule := range entries {
			path := fmt.Sprintf("%smodel_define_rules[%d]", prefix, index)
			if rule.ID != "" {
				if seen[rule.ID] {
					return fmt.Errorf("%s：id %q 重复", path, rule.ID)
				}
				seen[rule.ID] = true
			}
			if rule.Kind == "group" {
				if child {
					return fmt.Errorf("%s：分组不能嵌套", path)
				}
				if strings.TrimSpace(rule.ID) == "" || strings.TrimSpace(rule.Name) == "" {
					return fmt.Errorf("%s：分组 id 和 name 不能为空", path)
				}
				if rule.MatchContains != "" || rule.MatchExact != "" || rule.MatchProvider != "" || rule.MatchProtocol != "" || rule.MatchAll || rule.IsFinal || rule.builtinImageName != "" || rule.ThinkingLevels != nil || rule.Brand != nil || rule.Icon != nil || rule.ImageFamily != nil || rule.ServerTools != nil || rule.LocalTools != nil || rule.ReplayReasoning != nil || rule.ReplayReasoningWithTools != nil {
					return fmt.Errorf("%s：分组不能包含匹配或覆写字段", path)
				}
				if err := validate(rule.Rules, true, path+"."); err != nil {
					return err
				}
				continue
			}
			if rule.Kind != "" {
				return fmt.Errorf("%s：未知 kind %q", path, rule.Kind)
			}
			if rule.Rules != nil || rule.Name != "" {
				return fmt.Errorf("%s：普通规则不能包含 name/rules", path)
			}
			if err := rule.validate(); err != nil {
				return fmt.Errorf("%s：%w", path, err)
			}
		}
		return nil
	}
	return validate(rules, false, "")
}

func (r ModelDefineRule) validate() error {
	if !r.hasMatchCondition() {
		return fmt.Errorf("规则至少需要一个匹配条件（match_contains / match_exact / match_provider）或 match_all=true")
	}
	if r.ReplayReasoning != nil && r.ReplayReasoningWithTools != nil {
		return fmt.Errorf("replay_reasoning 与 replay_reasoning_with_tools 不能同时设置")
	}
	if r.ThinkingLevels == nil && r.Brand == nil && r.Icon == nil && r.ImageFamily == nil && (r.ServerTools == nil || len(*r.ServerTools) == 0) && (r.LocalTools == nil || len(*r.LocalTools) == 0) && r.ReplayReasoning == nil && r.ReplayReasoningWithTools == nil {
		return fmt.Errorf("规则没有任何要覆写的字段（thinking_levels / brand / icon / image_family / server_tools / local_tools / replay_reasoning）")
	}
	if r.MatchProtocol != "" && !validModelRuleProtocol(r.MatchProtocol) {
		return fmt.Errorf("未知匹配协议 %q（可用协议：%s）", r.MatchProtocol, strings.Join(ModelRuleProtocols, " / "))
	}
	if (r.ServerTools != nil || r.LocalTools != nil) && (r.Brand != nil || r.Icon != nil || r.ThinkingLevels != nil) {
		return fmt.Errorf("追加工具与品牌/图标/思考不能写在同一条规则里（拆成两条）")
	}
	if r.ServerTools != nil {
		if len(*r.ServerTools) == 0 {
			return fmt.Errorf("server_tools 不能是空数组（不想追加就整格省略）")
		}
		seenTools := map[string]bool{}
		for _, id := range *r.ServerTools {
			if !validServerToolID(id) {
				return fmt.Errorf("未知 native tool %q（只能是 %s）", id, strings.Join(ServerToolIDs, " / "))
			}
			if seenTools[id] {
				return fmt.Errorf("native tool %q 重复", id)
			}
			seenTools[id] = true
		}
	}
	if r.Icon != nil && strings.TrimSpace(*r.Icon) != "" && !ValidModelIcon(*r.Icon) {
		return fmt.Errorf("未知图标 %q（只能是 %s）", *r.Icon, strings.Join(ModelIconIDs, " / "))
	}
	if r.ImageFamily != nil {
		switch *r.ImageFamily {
		case "", model.ImageFamilyGPT, model.ImageFamilyGrok:
		default:
			return fmt.Errorf("未知 image_family %q（只能是空串 / %s / %s）", *r.ImageFamily, model.ImageFamilyGPT, model.ImageFamilyGrok)
		}
	}
	if r.ThinkingLevels != nil {
		seen := map[string]bool{}
		for _, level := range *r.ThinkingLevels {
			if !model.ValidThinkingLevel(level) {
				return fmt.Errorf("未知思考档位 %q（只能是 %s）", level, strings.Join(model.ThinkingLevelOrder, " / "))
			}
			if seen[level] {
				return fmt.Errorf("思考档位 %q 重复", level)
			}
			seen[level] = true
		}
	}
	return nil
}

// ModelProfile：按顺序把命中的**全局**规则覆盖到 fallback 画像上。
//
// fallback.ThinkingLevels 是代码里的默认能力（providers.ThinkingLevels）；
// 规则没有写 thinking_levels 时保留它。Brand/Icon 留空 = 界面自己回退。
func (c Config) ModelProfile(providerID, upstreamID string, fallback ModelProfile) ModelProfile {
	return c.ModelProfileFor(providerID, upstreamID, "", fallback)
}

// ModelProfileFor：带渠道协议（openai-chat-completion / openai-response）的画像。
// 带 `match_protocol` 的规则只在这里生效；老调用方 ModelProfile 传空协议 = 不匹配这类规则。
func (c Config) ModelProfileFor(providerID, upstreamID, protocol string, fallback ModelProfile) ModelProfile {
	return c.ModelProfileWithRulesFor(providerID, upstreamID, protocol, fallback, nil)
}

// ModelProfileWithRules：全局规则先、渠道规则后（渠道永远优先）。
//
// `is_final` 只在各自那一层里停止：全局规则 final 不会挡住渠道自定义规则，
// 否则“渠道覆盖全局”就不成立了。matched_rules 带 `global:` / `provider:` 前缀，
// 方便界面解释这条画像到底是谁给的。
func (c Config) ModelProfileWithRules(providerID, upstreamID string, fallback ModelProfile, providerRules []ModelDefineRule) ModelProfile {
	return c.ModelProfileWithRulesFor(providerID, upstreamID, "", fallback, providerRules)
}

func flattenModelRules(entries []ModelDefineRule) []ModelDefineRule {
	var out []ModelDefineRule
	var walk func([]ModelDefineRule)
	walk = func(rules []ModelDefineRule) {
		for _, rule := range rules {
			if rule.Kind == "group" {
				walk(rule.Rules)
			} else {
				out = append(out, rule)
			}
		}
	}
	walk(entries)
	return out
}

// EffectiveModelDefineRules 返回内置（未停用）和用户规则的深度优先展开副本。
func (c Config) EffectiveModelDefineRules() []ModelDefineRule {
	builtin := enabledBuiltinModelRules(c.DisabledBuiltinModelRules)
	user := flattenModelRules(c.ModelDefineRules)
	rules := make([]ModelDefineRule, 0, len(builtin)+len(user))
	for _, layer := range [][]ModelDefineRule{builtin, user} {
		for _, rule := range layer {
			rules = append(rules, rule.clone())
		}
	}
	return rules
}

func (c Config) ModelProfileWithRulesFor(providerID, upstreamID, protocol string, fallback ModelProfile, providerRules []ModelDefineRule) ModelProfile {
	profile := ModelProfile{
		Brand: fallback.Brand, Icon: fallback.Icon, ImageFamily: fallback.ImageFamily,
		ThinkingLevels:  append([]string{}, fallback.ThinkingLevels...),
		ServerTools:     append([]string{}, fallback.ServerTools...),
		LocalTools:      append([]string{}, fallback.LocalTools...),
		ReplayReasoning: fallback.ReplayReasoning,
	}
	profile = applyModelRules(profile, enabledBuiltinModelRules(c.DisabledBuiltinModelRules), providerID, upstreamID, protocol, "global")
	profile = applyModelRules(profile, flattenModelRules(c.ModelDefineRules), providerID, upstreamID, protocol, "global")
	profile = applyModelRules(profile, flattenModelRules(providerRules), providerID, upstreamID, protocol, "provider")
	// 两套原生适配目前只登记本地函数，原有兼容渠道的托管工具规则照常使用。
	if protocol == "anthropic-messages" || protocol == "gemini-generate-content" {
		profile.ServerTools = nil
	}
	profile.ReplayReasoning = profile.ReplayReasoningForToolCount(len(profile.ServerTools) + len(profile.LocalTools))
	return profile
}

func applyModelRules(profile ModelProfile, rules []ModelDefineRule, providerID, upstreamID, protocol, scope string) ModelProfile {
	for index, rule := range rules {
		if !rule.matches(providerID, upstreamID, protocol) {
			continue
		}
		if rule.ThinkingLevels != nil {
			profile.ThinkingLevels = append([]string{}, (*rule.ThinkingLevels)...)
		}
		if rule.Brand != nil {
			profile.Brand = *rule.Brand
		}
		if rule.Icon != nil {
			profile.Icon = *rule.Icon
		}
		if rule.ImageFamily != nil {
			profile.ImageFamily = *rule.ImageFamily
		}
		if rule.ServerTools != nil {
			seen := make(map[string]bool, len(profile.ServerTools)+len(*rule.ServerTools))
			for _, id := range profile.ServerTools {
				seen[id] = true
			}
			for _, id := range *rule.ServerTools {
				if !seen[id] {
					profile.ServerTools = append(profile.ServerTools, id)
					seen[id] = true
				}
			}
		}
		if rule.LocalTools != nil {
			seen := make(map[string]bool, len(profile.LocalTools)+len(*rule.LocalTools))
			for _, id := range profile.LocalTools {
				seen[id] = true
			}
			for _, id := range *rule.LocalTools {
				id = strings.TrimSpace(id)
				if id != "" && !seen[id] {
					profile.LocalTools = append(profile.LocalTools, id)
					seen[id] = true
				}
			}
		}
		if rule.ReplayReasoning != nil {
			profile.replayReasoningPolicy = rule.ReplayReasoning
			profile.replayReasoningWithTools = nil
		}
		if rule.ReplayReasoningWithTools != nil {
			profile.replayReasoningWithTools = rule.ReplayReasoningWithTools
			profile.replayReasoningPolicy = nil
		}
		label := rule.ID
		if label == "" {
			label = fmt.Sprintf("#%d", index+1)
		}
		profile.MatchedRules = append(profile.MatchedRules, scope+":"+label)
		if rule.IsFinal {
			break
		}
	}
	return profile
}

func (r ModelDefineRule) hasMatchCondition() bool {
	return r.MatchAll || r.builtinImageName != "" || strings.TrimSpace(r.MatchContains) != "" ||
		strings.TrimSpace(r.MatchExact) != "" || strings.TrimSpace(r.MatchProvider) != ""
}

func (r ModelDefineRule) matches(providerID, upstreamID, protocol string) bool {
	if !r.hasMatchCondition() {
		return false
	}
	if value := strings.TrimSpace(r.MatchProvider); value != "" && providerID != value {
		return false
	}
	if value := NormalizeModelRuleProtocol(r.MatchProtocol); value != "" &&
		!strings.EqualFold(value, NormalizeModelRuleProtocol(protocol)) {
		return false
	}
	if value := strings.TrimSpace(r.MatchExact); value != "" && !strings.EqualFold(upstreamID, value) {
		return false
	}
	if value := strings.TrimSpace(r.MatchContains); value != "" &&
		!strings.Contains(strings.ToLower(upstreamID), strings.ToLower(value)) {
		return false
	}
	return r.builtinImageName == "" || matchesBuiltinImageName(upstreamID, r.builtinImageName)
}
