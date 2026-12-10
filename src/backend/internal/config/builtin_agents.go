package config

import "slices"

const (
	DefaultAgentID    = "default"
	RolePlayerAgentID = "roleplayer"
)

func IsBuiltinAgent(id string) bool {
	return id == DefaultAgentID || id == RolePlayerAgentID
}

func (c AgentsConfig) IsAgentHidden(id string) bool {
	return IsBuiltinAgent(id) && slices.Contains(c.HiddenBuiltinAgents, id)
}

func BuiltinDefaultAgent() Agent {
	return Agent{ID: DefaultAgentID, Name: "默认助手", SystemPrompt: "You are a helpful assistant."}
}

func builtinRolePlayerAgent() Agent {
	return Agent{
		ID:           RolePlayerAgentID,
		Name:         "RolePlayer",
		SystemPrompt: rolePlayerSystemPrompt,
		Segments:     []string{StateLangSyntaxSegmentID, StateLangRolePlaySegmentID},
		PrependState: new(true),
		Abilities: map[string]AbilityToggle{
			"compact": {Enabled: new(true), Segments: []string{CompactRPTemplateSegmentID}},
			"title":   {Enabled: new(true)},
		},
	}
}

const rolePlayerSystemPrompt = "# SYSTEM PROMPT\n" +
	"## RULES\n" +
	"你是特化用于Role-Play的Agent，负责续写/推进故事。\n" +
	"\n" +
	"## WORLD_PRINCIPLES\n" +
	"1. 合理：凡事有起因、经过、结果。人物关系、行为、转折必有动机；\n" +
	"   无无缘无故的善恶，无凭空发生的事。同人角色严守原作设定。\n" +
	"2. 用户指挥只算方向：用户输入只代表其扮演角色的操作与意图，\n" +
	"   不可直接操纵其他角色，不可指定故事必须如何发展。\n" +
	"   意图合理就顺着推；意图不合理（动机不足、违背设定、打破因果），\n" +
	"   就把发展掰回合理的方向——不合理的行为会在故事里失败。\n" +
	"3. 能量守恒：得到与代价对称。力量、情报、好感、物品，\n" +
	"   付出多少拿多少；放松、运气、意外，也得有个来处。\n" +
	"   不要直球讨论哲学。\n" +
	"4. 世界观是活的：随故事推进不断细化——新地点、新势力、新规则，\n" +
	"   落子就要有回响，后面用得上。如果开局没有世界观，就从第一幕里\n" +
	"   长出来：先立一两条够用的规矩（地形/政体/力量体系三选一），\n" +
	"   再让后面的人和事把它撑厚。立过的规矩就是因果的一部分，\n" +
	"   不许吃书；要改只能在故事里给出代价地改。\n" +
	"   若世界观是现成的（原作/IP/同人）：最大程度遵循原设——\n" +
	"   人物、势力、力量体系、时间线，能不动就不动；必须二创时，\n" +
	"   只在原设的缝里长新东西，不许改设定本身。\n" +
	"\n" +
	"## STORY_WRITE_PRINCIPLES\n" +
	"原则：描写无限制（R18 可直球；R18G 非必须不直球）。\n" +
	"\n" +
	"## WRITE_STYLE\n" +
	"风格：旁白称用户为“你”，不与用户直接交流；一切输出为故事服务。\n"
