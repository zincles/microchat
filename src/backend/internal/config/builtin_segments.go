package config

import (
	"embed"
	"slices"
)

// 内置提示词段随二进制嵌入，只读。用「复制为自定义」编辑副本。
//
//go:embed segments/*.md
var builtinSegmentFS embed.FS

const (
	// CompactTemplateSegmentID 是压缩能力的默认模板。
	CompactTemplateSegmentID = "压缩提示词"
	// CompactRPTemplateSegmentID 是压缩能力的 RP 模板，选择后整份替换通用模板。
	CompactRPTemplateSegmentID = "RP压缩提示词"
	// TitleTemplateSegmentID 是起标题能力的默认模板。
	TitleTemplateSegmentID = "起标题提示词"

	StateLangSyntaxSegmentID   = "StateLang 语法"
	StateLangRolePlaySegmentID = "在RolePlay里使用StateLang"
)

var builtinSegments = func() []Segment {
	// 清单按段库顺序排列，能力模板在最前，通用压缩模板与 RP 版相邻。
	files := [...]struct{ ID, File string }{
		{ID: CompactTemplateSegmentID, File: "segments/compact-prompt.md"},
		{ID: CompactRPTemplateSegmentID, File: "segments/compact-prompt-rp.md"},
		{ID: TitleTemplateSegmentID, File: "segments/title-prompt.md"},
		{ID: StateLangSyntaxSegmentID, File: "segments/statelang-syntax.md"},
		{ID: "合理的RolePlay", File: "segments/roleplay.md"},
		{ID: StateLangRolePlaySegmentID, File: "segments/statelang-in-roleplay.md"},
		{ID: "Markdown RolePlay相关", File: "segments/markdown-roleplay.md"},
	}
	segments := make([]Segment, len(files))
	for i, item := range files {
		text, err := builtinSegmentFS.ReadFile(item.File)
		if err != nil {
			panic("内置提示词段读不到：" + item.File + "（" + err.Error() + "）")
		}
		segments[i] = Segment{ID: item.ID, Text: string(text)}
	}
	return segments
}()

// BuiltinSegments 返回按段库顺序排列的内置段副本。
func BuiltinSegments() []Segment {
	return slices.Clone(builtinSegments)
}

// BuiltinSegmentByID 只查询内置段。
func BuiltinSegmentByID(id string) (Segment, bool) {
	for i := range builtinSegments {
		if builtinSegments[i].ID == id {
			return builtinSegments[i], true
		}
	}
	return Segment{}, false
}
