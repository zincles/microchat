// Package state：**世界状态**那一层 —— 分层现演、注入渲染、以及**唯一**的出站拼装路径。
//
// 语法（`<state>` 的解析与折叠）在 `statelang` 里；这一层负责"按会话顺序把各层折出来"
// （线性会话 ⇒ 顺序就是全部消息的先后，没有"当前路径"这回事）：
//
//	底子（生效的系统提示词里的 <state> 块）⇒ 全局 或 本会话（看提示词是谁写的）
//	消息正文里的块，按顺序 ⇒ 本会话
//
// **没有派生表**：文本一改，现演结果自然就变 —— 编辑/删除消息、改提示词都不存在"重算变量"。
package state

import (
	"encoding/json"
	"microchat/internal/logx"
	"math"
	"sort"
	"strconv"
	"strings"

	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/statelang"
)

// PromptSource：生效的那份系统提示词是从哪儿来的 —— `GET /prompt` 的 `type` 就报它。
type PromptSource string

const (
	// PromptFromAgent：会话没写自己的提示词（用的 agent 的：base + 追加段拼装）。
	PromptFromAgent PromptSource = "agent"
	// PromptFromSession：会话自己写了（整段覆盖 agent 的）。
	PromptFromSession PromptSource = "session"
	// PromptFromBuiltin：会话没写、会话的 agent 也没给出提示词（agent 悬空 / 没写 / 只写了空白）
	// ⇒ 用内置默认 agent 的那句。
	PromptFromBuiltin PromptSource = "builtin"
	// PromptFromPreset：Agent 绑定了酒馆预设 ⇒ 生效的 base 不是 Agent 的（预设 entries 自己带 system）。
	// 会话自己显式写的 system_prompt 仍会覆盖成 PromptFromSession。
	PromptFromPreset PromptSource = "preset"
)

// ResolveSystemPrompt：**生效的系统提示词** —— 全仓**唯一一处**解析（会话覆盖 → agent 的（base+段拼装）→ 内置默认）。
//
// 三级自上而下，落空就往上弹，**永不返回空串**：
//
//	会话自己写了（去空白后非空）⇒ 它的（整段覆盖），来源 PromptFromSession
//	会话的 agent（`agents.json` 里真有这一条）拼装后非空 ⇒ agent 的，来源 PromptFromAgent
//	其余（agent 悬空 / 没写 / 只写了空白）⇒ `config.BuiltinDefaultAgent().SystemPrompt`，来源 PromptFromBuiltin
//
// "只写了空白" 与 "没写" 同待遇 —— 与 `<state>` 的"空值就是清掉"一个口径。
// 出站拼装与 `GET /prompt` 都读这一处，免得两处口径打架（悬空 agent 曾让出站那条链发出空底子）。
func ResolveSystemPrompt(session model.Session, agents config.AgentsConfig) (string, PromptSource) {
	if own := strings.TrimSpace(session.SystemPrompt); own != "" {
		return own, PromptFromSession
	}
	// 只用文件里**真有**的那条：`Resolve` 会把内置默认补进来，
	// 那会把 builtin 那一级伪装成 agent 的（来源就报错了）⇒ 这里用 `Get`。
	if agent, ok := agents.Get(session.AgentID); ok {
		if prompt := AssembleSystemPrompt(agent, agents); strings.TrimSpace(prompt) != "" {
			return prompt, PromptFromAgent
		}
	}
	return config.BuiltinDefaultAgent().SystemPrompt, PromptFromBuiltin
}

// AssembleSystemPrompt：**拼装** agent 的提示词 = base + 追加段（用户定 2026-10-11）。
//
// 规则只有三条：顺序 = `agent.Segments` 的顺序；每段之间隔一个空行（`"\n\n"`）；
// 空 base / 空段跳过。**纯字符串拼接** —— 无替换、无递归、无运行时语义，
// 同一形状永远拼出同一结果（前缀缓存的前提）。
// 缺段（文件被手改）⇒ 跳过 + 日志；正常路径由 `AgentsConfig.ValidateSegments`
// 在写入与启动读取时挡掉。
func AssembleSystemPrompt(agent config.Agent, agents config.AgentsConfig) string {
	return JoinPrompt(agent.SystemPrompt, agent.Segments, agents, "agent "+agent.ID)
}

// JoinPrompt：**拼装的唯一实现** = base + 追加段（规则就是 `AssembleSystemPrompt` 那三条：
// 顺序 = 列表顺序、段间一个空行、空 base / 空段跳过；缺段跳过 + 日志）。
//
// 抽成通用形是因为 2026-10-28 起**能力也能拼段**（`abilities.<id>.segments`）：
// agent 的提示词与能力的提示词模板是两处调用、一条规则 —— 别让后加的那处自己再写一遍
// （写第二遍的代价不是重复几行，是"两处拼接规则慢慢不一样"）。
//
// `who` 只进日志（"谁引用了的段不见了"要能一眼看出是 agent 还是哪个能力）。
func JoinPrompt(base string, segments []string, agents config.AgentsConfig, who string) string {
	parts := make([]string, 0, 1+len(segments))
	if text := strings.TrimSpace(base); text != "" {
		parts = append(parts, text)
	}
	for _, id := range segments {
		segment, ok := agents.SegmentByID(id)
		if !ok {
			logx.Warnf("提示词段 %q 不在库里（%s）—— 已跳过", id, who)
			continue
		}
		if text := strings.TrimSpace(segment.Text); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// OpRow：一条"可现演的操作"—— 带上它来自哪条消息，于是"哪句话带来的状态"追得回来。
type OpRow struct {
	Seq       int64          `json:"seq"`
	Table     string         `json:"table"`
	Kind      statelang.Kind `json:"kind"`
	Key       string         `json:"key"`
	Value     *string        `json:"value"`
	MessageID *string        `json:"message_id"`
	SessionID *string        `json:"session_id"`
	CreatedAt int64          `json:"created_at"`
}

// View：面板与接口要的一份快照。
//
// 操作流水只有 `session`（正文里的块，按顺序；系统提示词的块一律无视）。
// `effective`（global 那张表算完的值，与 `tables[global]` 同一份）；`tables` 才是全貌。
type View struct {
	Session   []OpRow                      `json:"session"`
	Effective map[string]string            `json:"effective"`
	Tables    map[string]map[string]string `json:"tables"`
}

// Tables：表名 → 键 → 值。不写表名的块进 `global` 表（`statelang.DefaultTable`）——
// **`global` 恒在**（算完是空的也回 `{}`，见 `statelang.EnsureDefaultTable`）。
type Tables = map[string]map[string]string

// FromSources：**现演一份快照**（顺序就是 fold 的顺序）。
//
// 状态**只从消息正文里来**（assistant 输出的块；用户注入入库前已剔）——系统提示词是说明文，
// 里面的 `<state>` 块不算数（底子层 2026-10-07 已删；提示词原样出站，见 `BuildOutgoing`）。
func FromSources(sessionID string, messages []model.Message) View {
	sessionRows := []OpRow{}

	// 消息，按顺序追加。
	for index := range messages {
		message := messages[index]
		messageID := message.ID
		createdAt := message.CreatedAt
		for _, statement := range statelang.Scan(message.Content).Statements {
			sessionRows = append(sessionRows, OpRow{
				Table:     statement.Table,
				Kind:      statement.Kind,
				Key:       statement.Key,
				Value:     statement.Value,
				MessageID: &messageID,
				SessionID: &sessionID,
				CreatedAt: createdAt,
			})
		}
	}

	for index := range sessionRows {
		sessionRows[index].Seq = int64(index)
	}

	tables := statelang.EnsureDefaultTable(foldRows(sessionRows))
	return View{
		Session:   sessionRows,
		Effective: defaultTable(tables),
		Tables:    tables,
	}
}

// StateAt：**`at_idx` 的那条链** —— 正文只 fold 到第 N 条（含）算出来的状态。
//
// `at` 是**序号**：`0` ⇒ 一条消息都不 fold（空状态）；`1..N` ⇒ 前 N 条；
// 越界（超过现有条数）当作"到最后一条" —— 与 `/messages` 的区间查询一个口吻（越界不是错）。
// 参数层的错（负数 / 非整数）由调用方拦（HTTP 层回 400），这里只做防御：负数当 0。
func StateAt(sessionID string, messages []model.Message, at int) View {
	return FromSources(sessionID, messagesUpTo(messages, at))
}

// messagesUpTo：`at_idx` 的**唯一**一处落地 —— 取"要 fold 的那一段正文"。
//
// 序号 `idx` 是**派生的**（`store.IndexMessages`：按 `id` 排第几条，`0` = 合成的系统提示词）
// ⇒ 前 `at` 条就是 `messages[:at]`（不重算、不落库）。越界 ⇒ 全部；负数 ⇒ 空（防御，参数层已拦过）。
func messagesUpTo(messages []model.Message, at int) []model.Message {
	if at < 0 {
		at = 0
	}
	if at > len(messages) {
		at = len(messages)
	}
	return messages[:at]
}

func foldRows(rows []OpRow) Tables {
	statements := make([]statelang.Statement, 0, len(rows))
	for index := range rows {
		statements = append(statements, statelang.Statement{
			Kind: rows[index].Kind, Table: rows[index].Table,
			Key: rows[index].Key, Value: rows[index].Value,
		})
	}
	return foldStatements(statements)
}

func foldStatements(statements []statelang.Statement) Tables {
	tables := Tables{}
	for _, statement := range statements {
		applyStatement(tables, statement)
	}
	return tables
}

func applyStatement(tables Tables, statement statelang.Statement) {
	table := tables[statement.Table]
	if clears(statement) {
		delete(table, statement.Key)
		if len(table) == 0 {
			delete(tables, statement.Table)
		}
		return
	}
	if table == nil {
		table = make(map[string]string)
		tables[statement.Table] = table
	}
	table[statement.Key] = *statement.Value
}

// clears：这条语句是不是"把这个键清掉" —— `delete(键)`，或**赋成空值** `键 =`（§37）。
func clears(statement statelang.Statement) bool {
	return statement.Kind == statelang.KindDelete || statement.Value == nil || *statement.Value == ""
}

// defaultTable：那层里 `global` 表的值（不写表名的块都住那儿）—— 空就回空 map，**永不给 nil**。
func defaultTable(tables Tables) map[string]string {
	table := tables[statelang.DefaultTable]
	if table == nil {
		return map[string]string{}
	}
	return table
}

// RenderTable：注入给模型的变量表 —— **按表分组**渲染；`global` 那张不写表头；空 ⇒ false。
//
// 这是"告诉模型现在是什么值"的唯一渲染处；标签（`<state>`）**永远不出现**在里面。
// ⚠ `global` 恒在（算完为空也留着，见 `statelang.EnsureDefaultTable`）⇒ 这里**必须**把空表跳过，
// 否则"一个变量都没有"也会给提示词添一句空的"当前变量:"（那会改变出站内容的语义）。
func RenderTable(tables Tables) (string, bool) {
	var body strings.Builder
	for _, name := range sortedKeys(tables) {
		table := tables[name]
		if len(table) == 0 {
			continue
		}
		if name == statelang.DefaultTable {
			for _, key := range sortedKeys(table) {
				body.WriteString("\n  " + key + " = " + table[key])
			}
			continue
		}
		body.WriteString("\n  〔" + name + "〕")
		for _, key := range sortedKeys(table) {
			body.WriteString("\n    " + key + " = " + table[key])
		}
	}
	rendered := body.String()
	if rendered == "" {
		return "", false
	}
	return "当前变量:" + rendered, true
}

// OutgoingRole：发往上游时 `messages[].role` 的取值。
type OutgoingRole string

const (
	RoleSystem    OutgoingRole = "system"
	RoleUser      OutgoingRole = "user"
	RoleAssistant OutgoingRole = "assistant"
)

// Outgoing：发给模型的一条消息。角色含 system —— 系统提示词不落库，但必须出现在请求里。
//
// `Type` 那一组是**给自己看的出处**（不发给上游）：检查"压缩后到底发了什么"只能靠它，
// 否则界面只能靠正文里的抬头去猜（猜法一改就散 ✗）。
type Outgoing struct {
	Role    OutgoingRole `json:"role"`
	Content string       `json:"content"`

	Type      string  `json:"type"`                 // system | message | summary
	MessageID *string `json:"message_id,omitempty"` // type=message
	// Tools：这条消息上的**客户端**工具调用记录（服务端工具不参与回放）。
	// 只给 wire 层重建 assistant.tool_calls + role:"tool" 历史用；它不是出站 JSON 的一部分。
	Exchange  *model.Exchange     `json:"-"`
	Tools     []model.MessageTool `json:"-"`
	SummaryID *string             `json:"summary_id,omitempty"` // type=summary
	Blocks    *int64              `json:"blocks,omitempty"`     // type=summary：它覆盖几个块
	// Idx：这一项对应**第几条消息**（派生字段，同 `model.Message.Idx`）。
	// `type=system` ⇒ **0**（合成的系统提示词，它不是消息）；`type=message` ⇒ 它自己那条的序号。
	Idx *int `json:"idx,omitempty"`
	// FromIdx / ToIdx：`type=summary` 时它**替代了**第几条到第几条（闭区间）。
	// 摘要不是谁说的话（它没自己的 idx）；有这两个数 ⇒ "第 5–10 条被压成了哪一条"一眼可见。
	// 区间缺失（老数据 / 指针悬空）⇒ 不带这一对。
	FromIdx *int `json:"from_idx,omitempty"`
	ToIdx   *int `json:"to_idx,omitempty"`
	// Pending：这一项**还没进库**（只有 (c) 里那条"待发的 user"会带）。
	// 它的 `message_id` 是**预测值** —— 给出去只为让这一项与别的 message 项同形状（逐字段可比），
	// 别拿它去查消息（真发那一刻会另铸一个 id，库里永远没有这个）。
	Pending bool `json:"pending,omitempty"`
	// Children：只在 GET/POST /outgoing 里填（`ExpandChildren` 现算一层）—— 真发那一发保持扁平。
	// 摘要的成员是哪些 id（消息 child 只给 id+idx，不给正文；摘要 child 再带它自己的范围）。
	Children []Outgoing `json:"children,omitempty"`
	// PromptID / Depth / Order：只给 PromptEntry 生成的临时项（prompt / injection）用；
	// 普通消息不带。`Type` = "prompt"（relative）或 "injection"（absolute）。
	PromptID string `json:"prompt_id,omitempty"`
	Depth    *int   `json:"depth,omitempty"`
	Order    *int   `json:"order,omitempty"`
}

// BuildOutgoing：组装**真正要发出去的东西** —— 系统提示词（+ 当前变量表）+ 历史
// （标签已剔除、有摘要就不发明文）。
//
// 这是"剔除标签、只发当前状态、按摘要收拢"的**唯一**实现处；谁都不许再写第二条拼装路径。
// 摘要在**装配**里取代原文（Mask），存放处一个字节都不动。
//
// prependState：Agent 开了 `prepend_state` 时，把当前状态表渲染成 `<current_state>` 块
// 贴到**最后一条用户消息**开头（只贴待发那句，历史不动）。关 ⇒ 老样子。
func BuildOutgoing(systemPrompt string, messages []model.Message, summaries []model.Summary, tables Tables, prependState bool) []Outgoing {
	return BuildOutgoingWithPromptEntries(systemPrompt, messages, summaries, tables, prependState, nil)
}

// BuildOutgoingWithPromptEntries：在同一个装配里接上 ST 导入的提示词计划。
//
// relative 条目按数组顺序放在系统提示词之后、历史之前；absolute 条目按 depth 插进历史
// （0 = 最后一条之后，1 = 最后一条之前……），同 depth 按 order 升序。
// 它们都是**临时出站项**，不落库、不占消息 idx、不参与世界状态。
func BuildOutgoingWithPromptEntries(systemPrompt string, messages []model.Message, summaries []model.Summary,
	tables Tables, prependState bool, entries []config.PromptEntry) []Outgoing {
	// 系统提示词**原样出站**（2026-10-11 改）：它是说明文，不是状态来源（底子层早已删）——
	// 从前这里也剔块，把提示词里的语法示例剪得七零八落（实测："块长这样（…）：" 后面空空如也）。
	// 剔块只对**消息正文**做（那儿才是块的家）。
	system := strings.TrimSpace(systemPrompt)
	if table, ok := RenderTable(tables); ok {
		if system != "" {
			system += "\n\n"
		}
		system += table
	}

	outgoing := []Outgoing{}
	if system != "" {
		// 合成项：`idx = 0`（**它不是消息** —— 消息从 1 起）。与 `/outgoing` 第一条天然对齐。
		zero := 0
		outgoing = append(outgoing, Outgoing{Role: RoleSystem, Content: system, Type: "system", Idx: &zero})
	}
	// relative PromptEntry：按数组顺序插在系统提示词之后、历史之前（role 保留）。
	for _, entry := range entries {
		if strings.TrimSpace(entry.Content) == "" {
			continue
		}
		position := strings.TrimSpace(entry.Position)
		if position != "" && position != "relative" {
			continue
		}
		outgoing = append(outgoing, Outgoing{
			Role: promptRole(entry.Role), Content: entry.Content, Type: "prompt", PromptID: entry.ID,
		})
	}
	historyStart := len(outgoing)
	// 序号是**派生**的（`store.IndexMessages` 按排序编好）⇒ 这里只查表，不重算。
	// 摘要不是消息、没有自己的 idx ⇒ 它只带"替代了第几条到第几条"。
	idxByID := make(map[string]int, len(messages))
	for index := range messages {
		if messages[index].Idx > 0 {
			idxByID[messages[index].ID] = messages[index].Idx
		}
	}
	for _, part := range walk(messages, summaries) {
		if part.message != nil {
			if item, ok := OutgoingMessage(*part.message); ok {
				outgoing = append(outgoing, item)
			}
			continue
		}
		// 摘要：它是 AI 生成的前情提要（compact 那一发的产出）⇒ 用 assistant 角色；
		// 且块以 assistant 收尾、下一条通常是 user ⇒ 标 assistant 才不破坏 user/assistant 交替。
		// 抬头照旧保留，标明它是**程序摆的**前情，不是谁说的话。
		text := strings.TrimSpace(part.summary.Text)
		if text == "" {
			continue
		}
		blocks := part.summary.Blocks
		if blocks < 1 {
			blocks = 1
		}
		id, count := part.summary.ID, blocks
		item := Outgoing{
			Role:      RoleAssistant,
			Content:   "【前情提要·" + strconv.FormatInt(blocks, 10) + " 块】\n" + text,
			Type:      "summary",
			SummaryID: &id,
			Blocks:    &count,
		}
		// 它**替代了**第几条到第几条（闭区间）—— 于是"第 5–10 条被压成了哪一条"一眼可见。
		if from, to, ok := spanIndexes(part.summary, idxByID); ok {
			item.FromIdx, item.ToIdx = &from, &to
		}
		outgoing = append(outgoing, item)
	}
	// Agent 开了 `prepend_state`：当前状态表渲染成 `<current_state>` 块，贴到最后一条用户消息开头。
	// 只贴待发那句（历史不动）；没有用户消息 / 没有状态 ⇒ 不贴。
	if prependState {
		if block, ok := RenderCurrentState(tables); ok {
			for i := len(outgoing) - 1; i >= 0; i-- {
				if outgoing[i].Role == RoleUser && outgoing[i].Type == "message" {
					outgoing[i].Content = block + "\n\n" + outgoing[i].Content
					break
				}
			}
		}
	}
	// absolute PromptEntry：按 depth 插进历史；同 depth 按 order 升序。
	// 先把索引都按**插完之前的**长度算好，再逐位置拼 —— 连续插入会互相改下标。
	type injection struct {
		index int
		seq   int
		item  Outgoing
	}
	injections := make([]injection, 0)
	for seq, entry := range entries {
		if strings.TrimSpace(entry.Content) == "" || strings.TrimSpace(entry.Position) != "absolute" {
			continue
		}
		depth, order := entry.Depth, entry.Order
		if depth < 0 {
			depth = 0
		}
		if order < 0 {
			order = 100
		}
		index := len(outgoing) - depth
		if index < historyStart {
			index = historyStart
		}
		if index > len(outgoing) {
			index = len(outgoing)
		}
		d, o := depth, order
		injections = append(injections, injection{index: index, seq: seq, item: Outgoing{
			Role: promptRole(entry.Role), Content: entry.Content, Type: "injection", PromptID: entry.ID,
			Depth: &d, Order: &o,
		}})
	}
	if len(injections) > 0 {
		sort.SliceStable(injections, func(i, j int) bool {
			if injections[i].index != injections[j].index {
				return injections[i].index < injections[j].index
			}
			if injections[i].item.Order != injections[j].item.Order {
				return *injections[i].item.Order < *injections[j].item.Order
			}
			return injections[i].seq < injections[j].seq
		})
		merged := make([]Outgoing, 0, len(outgoing)+len(injections))
		at := 0
		for index := 0; index <= len(outgoing); index++ {
			for at < len(injections) && injections[at].index == index {
				merged = append(merged, injections[at].item)
				at++
			}
			if index < len(outgoing) {
				merged = append(merged, outgoing[index])
			}
		}
		outgoing = merged
	}
	return outgoing
}

// AppendLatestUserPrompt 只修改本次出站序列中最后一条存档用户消息。
// 输入消息及其数据库副本保持原文，后续轮次不会继承这段补充文本。
func AppendLatestUserPrompt(outgoing []Outgoing, prompt string) []Outgoing {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return outgoing
	}
	for index := len(outgoing) - 1; index >= 0; index-- {
		item := &outgoing[index]
		if item.Role != RoleUser || item.Type != "message" {
			continue
		}
		if item.Content != "" {
			item.Content += "\n\n"
		}
		item.Content += prompt
		break
	}
	return outgoing
}

// promptRole：PromptEntry 的 role → wire role（未知 role 已在 config 校验时拒绝）。
func promptRole(role string) OutgoingRole {
	switch strings.TrimSpace(role) {
	case "user":
		return RoleUser
	case "assistant":
		return RoleAssistant
	default:
		return RoleSystem
	}
}

// RenderCurrentState：状态表 → `<current_state>` 块文本（global 不写表名，命名表写表名）。
// 空（一个变量都没有）⇒ ("", false)。compact 的段首/段末与出站拼装共用这一处。
func RenderCurrentState(tables Tables) (string, bool) {
	var body strings.Builder
	for _, name := range sortedKeys(tables) {
		table := tables[name]
		if len(table) == 0 {
			continue
		}
		if name == statelang.DefaultTable {
			body.WriteString("<" + statelang.CurrentTag + ">\n")
		} else {
			body.WriteString("<" + statelang.CurrentTag + " " + name + ">\n")
		}
		for _, key := range sortedKeys(table) {
			body.WriteString(key + " = " + table[key] + "\n")
		}
		body.WriteString("</" + statelang.CurrentTag + ">\n\n")
	}
	rendered := strings.TrimSpace(body.String())
	if rendered == "" {
		return "", false
	}
	return rendered, true
}

// RenderCurrentStatesAt renders the states at ascending message counts, using
// the same indexing as StateAt. visit may reuse each scanned message's cleaned
// body without parsing its state blocks again.
func RenderCurrentStatesAt(messages []model.Message, positions []int, visit func(index int, cleaned string)) []string {
	sections := make([]string, len(positions))
	tables := Tables{}
	var rendered string
	next := 0
	for i, count := range positions {
		changed := false
		for next < min(count, len(messages)) {
			document := statelang.Scan(messages[next].Content)
			for _, statement := range document.Statements {
				applyStatement(tables, statement)
			}
			changed = changed || len(document.Statements) > 0
			if visit != nil {
				visit(next, document.Cleaned)
			}
			next++
		}
		if changed {
			rendered, _ = RenderCurrentState(tables)
		}
		sections[i] = rendered
	}
	return sections
}

// ExpandChildren：
// ExpandChildren：给 `GET/POST /outgoing` 的那一层装配后处理 —— 把每个 type=summary 的项
// 按它 `SourceIDs` 的顺序展开**一层**孩子（孙辈不展开：孩子的 Children 保持空）。
//
// 纯函数：只读 items/messages/summaries，不碰库。`BuildOutgoing` 本体**不调它**
// （真发那一发保持扁平）；调它的只有出站查询路由。
//
// 孩子只给 id+idx，不给正文（Content 空串）：
//   - 孩子是摘要 ⇒ {Type:summary, SummaryID, Blocks, FromIdx/ToIdx（spanIndexes 现算）}；
//   - 孩子是消息 ⇒ {Type:message, MessageID, Idx}（Role 按那条消息的角色照填）；
//   - 叶子（SourceIDs 空 / 一个都指不着）⇒ Children 置空数组（omitempty 下不序列化）。
//
// system/message 项与 pending 项原样过（pending 那条无摘要可展）。
func ExpandChildren(items []Outgoing, messages []model.Message, summaries []model.Summary) []Outgoing {
	idxByID := make(map[string]int, len(messages))
	roleByID := make(map[string]model.Role, len(messages))
	for index := range messages {
		if messages[index].Idx > 0 {
			idxByID[messages[index].ID] = messages[index].Idx
		}
		roleByID[messages[index].ID] = messages[index].Role
	}
	bySummaryID := make(map[string]*model.Summary, len(summaries))
	for index := range summaries {
		bySummaryID[summaries[index].ID] = &summaries[index]
	}
	out := make([]Outgoing, len(items))
	copy(out, items)
	for index := range out {
		item := &out[index]
		if item.Type != "summary" || item.SummaryID == nil {
			continue
		}
		summary, ok := bySummaryID[*item.SummaryID]
		if !ok || len(summary.SourceIDs) == 0 {
			item.Children = []Outgoing{}
			continue
		}
		children := []Outgoing{}
		for _, sourceID := range summary.SourceIDs {
			if child, ok := bySummaryID[sourceID]; ok {
				blocks := child.Blocks
				if blocks < 1 {
					blocks = 1
				}
				id, count := child.ID, blocks
				entry := Outgoing{Role: RoleAssistant, Type: "summary", SummaryID: &id, Blocks: &count}
				if from, to, ok := spanIndexes(child, idxByID); ok {
					entry.FromIdx, entry.ToIdx = &from, &to
				}
				children = append(children, entry)
				continue
			}
			if idx, ok := idxByID[sourceID]; ok {
				id, at := sourceID, idx
				role := RoleAssistant
				if roleByID[sourceID] == model.RoleUser {
					role = RoleUser
				}
				children = append(children, Outgoing{Role: role, Type: "message", MessageID: &id, Idx: &at})
			}
		}
		item.Children = children
	}
	return out
}

// spanIndexes：这条摘要盖住的消息**序号**区间（闭区间）—— 摘要没有自己的 idx，只有覆盖范围。
// 两端缺一、或指不着（悬空指针 / 老数据没有区间）⇒ false：那一项就不带范围（宁可不说，不许瞎说）。
func spanIndexes(summary *model.Summary, idxByID map[string]int) (int, int, bool) {
	if summary == nil || summary.BeginMessageID == nil || summary.EndMessageID == nil {
		return 0, 0, false
	}
	begin, beginOK := idxByID[*summary.BeginMessageID]
	end, endOK := idxByID[*summary.EndMessageID]
	if !beginOK || !endOK || end < begin {
		return 0, 0, false
	}
	return begin, end, true
}

type part struct {
	message *model.Message
	summary *model.Summary
}

// walk：装配时的行走算法 —— **能取粗的不取精**。
//
// 线性会话 + 摘要记区间（`begin_message_id` / `end_message_id`）⇒ 一次查表就跳一段，
// O(1)（不再"数过去"）。**也不需要"父的孩子一个不缺"那道闸**：区间就是覆盖范围本身 ——
// 父盖的必然是一段连着的消息（块不被劈开、压缩只吃连续的段），两端还在就说明这一段没被动过
// （删消息的级联会把"区间被碰过"的摘要连同父链一起作废，见 `store.DeletionPlan`）。
//
// 两次"宁可用细的也不许漏内容"的退让：指针悬空、区间缺失（老数据）或区间与眼前这条对不上
// ⇒ 这一条照原文发，往前一步。
func walk(messages []model.Message, summaries []model.Summary) []part {
	byID := make(map[string]*model.Summary, len(summaries))
	for index := range summaries {
		byID[summaries[index].ID] = &summaries[index]
	}
	// 区间两端是**消息 id** ⇒ 先换算成这条会话里的下标，之后每跳一次都是 O(1)
	indexOf := make(map[string]int, len(messages))
	for index := range messages {
		indexOf[messages[index].ID] = index
	}
	// span：这条摘要盖住的下标区间（闭区间）。两端缺一、或指不着这条会话里的消息 ⇒ false。
	span := func(summary *model.Summary) (int, int, bool) {
		if summary == nil || summary.BeginMessageID == nil || summary.EndMessageID == nil {
			return 0, 0, false
		}
		begin, beginOK := indexOf[*summary.BeginMessageID]
		end, endOK := indexOf[*summary.EndMessageID]
		if !beginOK || !endOK || end < begin {
			return 0, 0, false
		}
		return begin, end, true
	}

	parts := []part{}
	index := 0
	for index < len(messages) {
		message := &messages[index]

		summary := (*model.Summary)(nil)
		if message.SummaryID != nil {
			summary = byID[*message.SummaryID]
		}
		// 摘要**只在它区间的左端**被用上：区间不从这条起（指针悬空 / 区间缺失 / 数据对不上）
		// 就照原文发这一条，往前一步 —— 宁可用细的，也不许漏内容。
		begin, end, ok := span(summary)
		if !ok || begin != index {
			parts = append(parts, part{message: message})
			index++
			continue
		}

		// 能再粗一层吗：祖先与自己的**左端同起点**（金字塔左端对齐）⇒ 用最粗的那个。
		// 左端不同就不许升 —— 那说明父盖的前半截已经发过了（同一批孩子里的老二）。
		coarsest := summary
		for coarsest.ParentSummaryID != nil {
			parent := byID[*coarsest.ParentSummaryID]
			parentBegin, parentEnd, ok := span(parent)
			if !ok || parentBegin != begin || parentEnd < end {
				break
			}
			coarsest = parent
		}
		if _, coarsestEnd, ok := span(coarsest); ok {
			end = coarsestEnd
		}
		parts = append(parts, part{summary: coarsest})
		index = end + 1
	}
	return parts
}

// DefaultTokenizerRatio：`models.tokenizer` 里 ratio 的缺省值。
const DefaultTokenizerRatio = 1.3

// TokenizerRatio：从 `models.tokenizer` 的 JSON 文本里解出比率（每个 token 多少字符）。
//
// 解不出（字段缺失 / 不是 JSON / 值离谱）就用缺省 —— 一个写坏的配置不该把预算算崩。
func TokenizerRatio(tokenizer json.RawMessage) float64 {
	var parsed struct {
		Ratio *float64 `json:"ratio"`
	}
	if len(tokenizer) == 0 || json.Unmarshal(tokenizer, &parsed) != nil || parsed.Ratio == nil {
		return DefaultTokenizerRatio
	}
	ratio := *parsed.Ratio
	if !(ratio > 0) || math.IsInf(ratio, 0) || ratio > 100 {
		return DefaultTokenizerRatio
	}
	return ratio
}

// EstimateTokens：**唯一**的 token 估算处：`tokens = ceil(字符数 / ratio)`。
//
// 只用于排预算与显示占用 —— 绝不参与计费、也绝不参与任何正确性判断。别处一律调它。
func EstimateTokens(text string, ratio float64) int {
	if text == "" {
		return 0
	}
	if !(ratio > 0) || math.IsInf(ratio, 0) || ratio > 100 {
		ratio = DefaultTokenizerRatio
	}
	count := len([]rune(text))
	estimated := int(math.Ceil(float64(count) / ratio))
	if estimated < 1 {
		return 1
	}
	return estimated
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// OutgoingMessage 是存档消息进入模型历史的唯一投影，同轮工具续传也使用它。
func OutgoingMessage(m model.Message) (Outgoing, bool) {
	content := statelang.Scan(m.Content).Cleaned
	tools := clientMessageTools(m.Tools)
	if strings.TrimSpace(content) == "" && len(tools) == 0 && !hasHostedOutput(m) {
		return Outgoing{}, false
	}
	item := Outgoing{Role: OutgoingRole(m.Role), Content: content, Type: "message", MessageID: &m.ID, Tools: tools, Exchange: m.DirectExchange()}
	if m.Idx > 0 {
		item.Idx = &m.Idx
	}
	return item, true
}

func hasHostedOutput(m model.Message) bool {
	if m.DirectExchange() == nil {
		return false
	}
	for _, t := range m.Tools {
		if t.Source == "server" && t.Status == "done" {
			return true
		}
	}
	return false
}

// clientMessageTools：只保留客户端执行过的工具调用。服务端工具由上游执行，
// 回放成 function_call 会伪造一次不存在的客户端调用。
func clientMessageTools(tools []model.MessageTool) []model.MessageTool {
	var out []model.MessageTool
	for _, tool := range tools {
		if tool.Source == "client" && strings.TrimSpace(tool.ItemID) != "" {
			out = append(out, tool)
		}
	}
	return out
}
