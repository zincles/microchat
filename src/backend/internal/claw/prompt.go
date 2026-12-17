package claw

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"microchat/internal/config"
	"microchat/internal/macro"
	"microchat/internal/model"
	"microchat/internal/state"
)

const (
	// DefaultPromptTemplate：老 Claw 没有保存模板时使用；保留 `{{base_prompt}}` 并把工作区记忆文件接入系统提示词。
	DefaultPromptTemplate = `{{base_prompt}}

# Claw 工作区

## AGENTS.md
{{AGENTS.md}}

## MEMORY.md
{{MEMORY.md}}`
	MaxPromptTemplateRunes = 200000
	MaxTemplateFileRunes   = 12000
)

// PromptPlaceholder：编辑器里可插入的模板占位符说明。
type PromptPlaceholder struct {
	Token       string `json:"token"`
	Description string `json:"description"`
}

// PromptView：保存模板、默认模板、渲染预览、提示与可插入占位符。
type PromptView struct {
	Template        string              `json:"template"`
	DefaultTemplate string              `json:"default_template"`
	Rendered        string              `json:"rendered"`
	Warnings        []string            `json:"warnings"`
	Placeholders    []PromptPlaceholder `json:"placeholders"`
}

var promptPlaceholderPattern = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

// PromptPlaceholderDefinitions：Claw 模板可用的占位符（`{{workspace:path}}` 之外还包含会话只读宏）。
func PromptPlaceholderDefinitions() []PromptPlaceholder {
	return []PromptPlaceholder{
		{Token: "{{base_prompt}}", Description: "当前智能体的基础系统提示词（会话覆盖 / Agent 提示词）"},
		{Token: "{{AGENTS.md}}", Description: "工作区根目录 AGENTS.md（最多 12000 字）"},
		{Token: "{{MEMORY.md}}", Description: "工作区根目录 MEMORY.md（最多 12000 字）"},
		{Token: "{{workspace:path}}", Description: "任意工作区文件内容，把 path 换成实际相对路径（如 notes/todo.md）"},
		{Token: "{{workspace_tree}}", Description: "工作区文件和目录树概览"},
		{Token: "{{claw_name}}", Description: "Claw 名称"},
		{Token: "{{claw_description}}", Description: "Claw 描述"},
		{Token: "{{system_time}}", Description: "调用时的 RFC3339 时间（每次调用变化，可能影响前缀缓存）"},
		{Token: "{{user_name}}", Description: "当前用户名称（只读宏）"},
		{Token: "{{char_name}}", Description: "当前智能体名称（只读宏）"},
		{Token: "{{model}}", Description: "当前模型"},
	}
}

func (s *Service) templateFile(id, path string, warnings *[]string) string {
	file, err := s.ReadFile(id, path)
	if err != nil {
		*warnings = append(*warnings, fmt.Sprintf("工作区文件 %s 无法读取，已替换为空：%v", path, err))
		return ""
	}
	text := strings.TrimSpace(file.Content)
	runes := []rune(text)
	if len(runes) > MaxTemplateFileRunes {
		*warnings = append(*warnings, fmt.Sprintf("工作区文件 %s 超过 %d 字，已截断", path, MaxTemplateFileRunes))
		text = string(runes[:MaxTemplateFileRunes]) + "\n…（已截断）"
	}
	return text
}

func (s *Service) workspaceTreeText(id string, warnings *[]string) string {
	files, err := s.Files(id)
	if err != nil {
		*warnings = append(*warnings, fmt.Sprintf("读取工作区目录失败：%v", err))
		return ""
	}
	if len(files) == 0 {
		return "（工作区为空）"
	}
	var builder strings.Builder
	for _, entry := range files {
		depth := strings.Count(entry.Path, "/")
		builder.WriteString(strings.Repeat("  ", depth))
		if entry.Kind == "dir" {
			builder.WriteString(entry.Name)
			builder.WriteString("/")
		} else {
			builder.WriteString(entry.Name)
		}
		builder.WriteString("\n")
	}
	text := strings.TrimRight(builder.String(), "\n")
	runes := []rune(text)
	if len(runes) > MaxTemplateFileRunes {
		*warnings = append(*warnings, fmt.Sprintf("工作区目录树超过 %d 字，已截断", MaxTemplateFileRunes))
		text = string(runes[:MaxTemplateFileRunes]) + "\n…（已截断）"
	}
	return text
}

// renderPromptTemplate：按 Claw 占位符做一次单遍替换；未知宏与身份宏原样保留，交给后续 macro.Render。
func (s *Service) renderPromptTemplate(claw *model.Claw, template, basePrompt string) (string, []string) {
	if strings.TrimSpace(template) == "" {
		template = DefaultPromptTemplate
	}
	warnings := []string{}
	rendered := promptPlaceholderPattern.ReplaceAllStringFunc(template, func(match string) string {
		sub := promptPlaceholderPattern.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		name := strings.TrimSpace(sub[1])
		switch {
		case name == "base_prompt" || name == "agent_prompt":
			return basePrompt
		case name == "claw_name":
			return claw.Name
		case name == "claw_description":
			return claw.Description
		case name == "system_time":
			return time.Now().Format(time.RFC3339)
		case name == "workspace_tree":
			return s.workspaceTreeText(claw.ID, &warnings)
		case name == "AGENTS.md" || name == "MEMORY.md":
			return s.templateFile(claw.ID, name, &warnings)
		case strings.HasPrefix(name, "workspace:"):
			path := strings.TrimSpace(strings.TrimPrefix(name, "workspace:"))
			if path == "" {
				warnings = append(warnings, "模板占位符 {{workspace:}} 缺少文件路径")
				return ""
			}
			return s.templateFile(claw.ID, path, &warnings)
		default:
			return match
		}
	})
	return rendered, warnings
}

func templateMacroWarnings(template string) []string {
	warnings := []string{}
	seen := map[string]bool{}
	for _, sub := range promptPlaceholderPattern.FindAllStringSubmatch(template, -1) {
		name := strings.TrimSpace(sub[1])
		if name == "" || seen[name] {
			continue
		}
		switch name {
		case "base_prompt", "agent_prompt", "claw_name", "claw_description", "system_time",
			"workspace_tree", "AGENTS.md", "MEMORY.md":
			seen[name] = true
			continue
		}
		if strings.HasPrefix(name, "workspace:") && strings.TrimSpace(strings.TrimPrefix(name, "workspace:")) != "" {
			seen[name] = true
			continue
		}
		if macro.IsKnown(name) {
			seen[name] = true
			continue
		}
		seen[name] = true
		warnings = append(warnings, fmt.Sprintf("未识别的模板占位符：{{%s}}（会原样发送）", name))
	}
	return warnings
}

// PreviewPrompt 渲染指定模板（nil = 使用已保存模板；空串 = 使用默认模板）并返回诊断与占位符说明。
func (s *Service) PreviewPrompt(claw *model.Claw, templateOverride *string) (PromptView, error) {
	session, err := s.sessionFor(claw)
	if err != nil {
		return PromptView{}, err
	}
	agents, err := config.LoadAgents(s.Paths)
	if err != nil {
		return PromptView{}, fmt.Errorf("读取智能体配置失败：%w", err)
	}
	base, _ := state.ResolveSystemPrompt(*session, agents)
	template := claw.PromptTemplate
	if templateOverride != nil {
		template = *templateOverride
	}
	if strings.TrimSpace(template) == "" {
		template = DefaultPromptTemplate
	}
	rendered, warnings := s.renderPromptTemplate(claw, template, base)
	warnings = append(warnings, templateMacroWarnings(template)...)
	prefs, err := config.LoadPrefs(s.Paths)
	if err != nil {
		prefs = config.DefaultPrefs()
	}
	values := state.MacroValues(prefs, agents, claw.AgentID, claw.Model)
	rendered = macro.Render(rendered, values)
	return PromptView{
		Template:        template,
		DefaultTemplate: DefaultPromptTemplate,
		Rendered:        rendered,
		Warnings:        warnings,
		Placeholders:    PromptPlaceholderDefinitions(),
	}, nil
}
