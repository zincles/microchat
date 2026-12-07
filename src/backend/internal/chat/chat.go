// Package chat：**一轮生成怎么跑**。
//
// 形状（照 `AGENTS.md` 的「一轮生成（202 + 轮询）」）：
//
//	受理（同步）：铸 id → 登记 turn（**唯一的并发闸门**）→ 落用户消息 → 出站定稿
//	生成（后台）：调 `providers` → 增量喂 `turn`（只服务动画）→ **整段拿到才 INSERT** → 起标题
//
// 一条铁律：**整段拿到才 INSERT** —— 停止 / 失败 / 被杀都不留半条，也没有"清理占位"要维护；
// 落库用的 id 是**受理那一刻**就算好、并发给客户端的那个。
//
// 三份状态各管一段（不许互为镜像）：`task` = 身份与生死，`turn` = 流细节（几个字、怎么停），
// 这里 = 一轮怎么跑。
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"microchat/internal/abilities"
	"microchat/internal/config"
	"microchat/internal/logx"
	"microchat/internal/macro"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/state"
	"microchat/internal/statelang"
	"microchat/internal/store"
	"microchat/internal/task"
	"microchat/internal/tavern"
	"microchat/internal/title"
	"microchat/internal/turn"
)

// Service：一轮生成的唯一实现处。
// Compactor：自动压缩要的"压 N 块"那一口 —— **消费方定义接口**（与 reroll 那三个一个套路），
// `compact.Service` 在 main.go 里适配（各包不互相 import ⇒ 不报环）。nil = 没接 ⇒ 自动压缩不跑。
type Compactor interface {
	Compact(ctx context.Context, session model.Session, blocks int) error
}
// ChangeNotifier is defined by the chat consumer to avoid a dependency on server.
type ChangeNotifier interface {
	PublishSessionChanged(sessionID string)
}

type Service struct {
	Store *store.Store
	Turns *turn.Registry
	Tasks *task.Registry
	Paths config.Paths
	// Titles：起标题（**只在标题还空着时**自动一次）—— 由 main / 直操模式接上；
	// 没接（比如只跑一轮生成的单测）就只是"没人起名"，不影响这一轮。
	Titles *title.Service
	// Candidates：重摇模式的候选列表（`reroll.Service` 实现它）。**新消息一到就清空消息重摇的候选** ——
	// 候选说的只是"当前路径尾条"的替代版本，一旦往下走了，它们就不再指向那条尾巴了
	// （message 保留当前这版 ✓，候选全删 ✓）。**摘要重摇的候选不受影响** —— 摘要盖的区间已经定了，
	// 再往下说一句也不改变"那条根摘要"（`ClearMessages` 只清消息那一类）。
	//
	// 类型是接口（在下面定义）：`chat` 与 `reroll` 于是**互不依赖** —— 装配与候选各归各的包，
	// 只在这一处点一下。没接（单测 / 直操模式）就是"没人维护候选"，不影响这一轮。
	Candidates CandidateOwner
	// Compactor：自动压缩的那一口（见上面接口）—— main.go 里接上；没接（单测 / 直操模式）
	// 就是"没人自动压"，手动 `/compact` 照旧。
	Compactor Compactor
	Notifier ChangeNotifier
	// FlowTrace 的最近一次图执行（进程内；重启即失，和 turn/task 一样）。
	flowTraceMu sync.Mutex
	flowTraces  map[string]FlowRunTrace
}

// CandidateOwner：候选列表的持有者（唯一实现是 `reroll.Service`）。
type CandidateOwner interface {
	ClearMessages(sessionID string)
}

func New(st *store.Store, paths config.Paths, turns *turn.Registry, tasks *task.Registry) *Service {
	return &Service{Store: st, Turns: turns, Tasks: tasks, Paths: paths}
}

// 本地假上游的两句话术（都**不联网**）。dummy 那句照旧版逐字 —— 联调与验收靠它认得出。
const (
	dummyReply    = "（测试用空模型）"
	fallbackReply = "未配置模型"
	// 一次用户输入最多几轮客户端工具调用（不含最终 assistant）。
	maxToolRounds = 4
)

// localReply：这一发要不要走本地假上游、吐哪句话（非空 ⇒ 不联网）。
//
// 选后端（哪条渠道来答）**规则只有一处**：`providers.SelectBackend`；这里只把它的结论
// 翻成本地话术 —— 真上游的 `Name` 是渠道的 kind，翻不出话术（回空串 = 真发）。
func localReply(chosen providers.Backend) string {
	switch chosen.Name {
	case providers.BackendDummy:
		return dummyReply
	case providers.BackendFallback:
		return fallbackReply
	}
	return ""
}

// Accepted：受理回执（`POST /sessions/{session_id}/messages` 的 **202** 体）。
//
// **不含回复正文**：回复还在生成。客户端拿 `turn.message_id` 指认它（那会儿还没进库），
// 再按 `turn.phase` 轮询到 `idle` / `error`。
type Accepted struct {
	User    *model.Message   `json:"user,omitempty"`
	Backend string           `json:"backend"`
	Turn    model.TurnStatus `json:"turn"`
}

// Accept：受理一轮 —— 同步做完"落用户消息 + 登记 + 出站定稿"，然后把生成丢给后台。
//
// 顺序是刻意的：**登记（并发闸门）在写用户消息之前**（挤不进来就 409，且一个字节都还没写）；
// 用户消息在后端失败时也留在库里（用户的话不该丢，换个模型接着聊）。
func (s *Service) Accept(session model.Session, content string) (Accepted, error) {
	files, err := s.files()
	if err != nil {
		return Accepted{}, err
	}
	if err := s.checkSessionChannel(session, files); err != nil {
		return Accepted{}, err
	}
	// 预留多条 assistant 消息的 id：用户那句在最前、最终回复在最后；中间留给工具轮。
	ids, err := store.MintOrderedIDs(2 + maxToolRounds)
	if err != nil {
		return Accepted{}, err
	}
	userID, replyID := ids[0], ids[len(ids)-1]
	assistantIDs := ids[1 : len(ids)-1]

	// **唯一的并发闸门**：同会话已经在跑 ⇒ 直接拒（不排队）
	token, err := s.Turns.Begin(session.ID, replyID, userID)
	if err != nil {
		return Accepted{}, err
	}

	storedContent := statelang.Scan(content).Cleaned
	user, err := s.Store.InsertMessage(model.Message{
		// 用户 `<state>` 注入一律剔除再入库（只 system prompt 与 assistant 的块算数）。
		ID: userID, SessionID: session.ID, Role: model.RoleUser, RunID: userID,
		Content: storedContent,
	})
	if err != nil {
		s.Turns.Stop(session.ID) // 登记了却写不进去 ⇒ 摘掉，别留下一个假的"在跑"
		return Accepted{}, err
	}
	// **一发出新消息 ⇒ 消息重摇的候选全删**（用户口径：候选只属于"当前这条尾巴"）——
	// message 保留当前这版（候选从没进过库，删掉它们一个字节都不用回退）；摘要重摇的候选不受影响。
	if s.Candidates != nil {
		s.Candidates.ClearMessages(session.ID)
	}
	// 起标题**不在这儿**：它是 title 能力的事（`title.Service.Auto`，在拿到回复之后起）——
	// 这里只落用户那句（用户的话不该丢，换个模型接着聊）。
	accepted, err := s.launch(session, replyID, token, files, assistantIDs, userID, storedContent)
	if err != nil {
		if s.Notifier != nil {
			s.Notifier.PublishSessionChanged(session.ID)
		}
		return Accepted{}, err
	}
	accepted.User = &user
	return accepted, nil
}

// Resend：重发历史 —— **不落新消息**，拿现有历史再跑一轮生成（尾条 user 没回复 / 尾条 assistant 想再要一版）。
//
// 与 Accept 共用 `launch`（出站定稿 + 选后端 + 丢后台）：差别只有"落不落用户那句"。
// 空会话（0 条消息）⇒ InvalidError（没历史发什么，system prompt 自己不算一轮）。
func (s *Service) Resend(session model.Session) (Accepted, error) {
	files, err := s.files()
	if err != nil {
		return Accepted{}, err
	}
	if err := s.checkSessionChannel(session, files); err != nil {
		return Accepted{}, err
	}
	messages, err := s.Store.ListMessages(session.ID)
	if err != nil {
		return Accepted{}, err
	}
	if len(messages) == 0 {
		return Accepted{}, store.InvalidError("空会话没有历史可重发：先说一句话")
	}
	ids, err := store.MintOrderedIDs(1 + maxToolRounds)
	if err != nil {
		return Accepted{}, err
	}
	replyID := ids[len(ids)-1]
	assistantIDs := ids[:len(ids)-1]
	// **唯一的并发闸门**：同会话已经在跑 ⇒ 直接拒（不排队，与 Accept 同一把）
	token, err := s.Turns.Begin(session.ID, replyID, replyID)
	if err != nil {
		return Accepted{}, err
	}
	lastUser := ""
	for index := len(messages) - 1; index >= 0; index-- {
		if messages[index].Role == model.RoleUser {
			lastUser = statelang.Scan(messages[index].Content).Cleaned
			break
		}
	}
	return s.launch(session, replyID, token, files, assistantIDs, replyID, lastUser)
}

// Flow 由各节点选渠道，会话渠道可以不参与本次执行。
func (s *Service) checkSessionChannel(session model.Session, files *configSnapshot) error {
	if p, ok := files.providers.Get(session.Provider); ok && p.Disabled {
		if _, isFlow := files.flowAgentOf(session); !isFlow {
			return store.InvalidError("当前渠道已停用，请切换模型或重新启用渠道")
		}
	}
	return nil
}

// launch：出站定稿 + 选后端 + 丢给后台跑。调用方已登记（Begin 过了）⇒ 失败摘登记。
func (s *Service) launch(session model.Session, replyID string, token uint64, files *configSnapshot,
	assistantIDs []string, runID, input string) (Accepted, error) {
	// FlowAgent 不经过普通 Chat 的单请求装配：图自己决定每个 LLM 节点的 messages。
	if agent, ok := files.flowAgentOf(session); ok {
		chosen := providers.SelectBackend(session.Provider, session.Model, files.providers)
		if s.Notifier != nil {
			s.Notifier.PublishSessionChanged(session.ID)
		}
		go s.runFlow(session, replyID, token, runID, input, agent, files.providers, "")
		return Accepted{Backend: chosen.Name, Turn: statusView(s.Turns.Status(session.ID))}, nil
	}
	// 出站**此刻定稿**（受理时捕获的上文）：后台不再重算，期间别人改了库也不影响这一轮
	outgoing, messages, err := s.outgoing(session, files)
	if err != nil {
		s.Turns.Stop(session.ID)
		return Accepted{}, err
	}
	call, err := s.prepareChat(session, outgoing, messages, files, nil)
	if err != nil {
		s.Turns.StopToken(session.ID, token)
		return Accepted{}, err
	}
	if s.Notifier != nil {
		s.Notifier.PublishSessionChanged(session.ID)
	}
	go s.run(session, replyID, token, call, files, time.Now(), assistantIDs, runID)
	return Accepted{Backend: call.backend.Name, Turn: statusView(s.Turns.Status(session.ID))}, nil
}

// run：后台那半程 —— **整段拿到才 INSERT**（用受理时定好的 id）。
func (s *Service) run(session model.Session, replyID string, token uint64, call preparedChat, files *configSnapshot,
	started time.Time, assistantIDs []string, runID string) {
	sessionID := session.ID
	// 一个 run 可以发出多次上游请求。每次回填单独挂号，终态后释放同一轮的闸门。
	var guard *task.Guard
	defer func() { guard.Interrupted() }()
	ctx, cancel := context.WithCancel(context.Background())
	s.Turns.Attach(sessionID, token, cancel)
	defer cancel()

	client := providers.NewClient(call.wire).WithCallLog(string(task.KindTurn), s.Store.RecordCallLog)
	request := call.request
	chosen := call.backend
	snapshot := toolNames(request.Tools)
	var result providers.Result
	var progress *roundProgress
	var err error
	for round := 0; ; round++ {
		if round > 0 {
			s.Turns.NextStep(sessionID, token)
		}
		guard = s.Tasks.Begin(task.KindTurn, &sessionID, "生成 · 会话 "+shortID(sessionID))
		guard.Cancellable(func() { s.Turns.StopToken(sessionID, token) })
		progress = &roundProgress{turns: s.Turns, session: sessionID, token: token}
		result, err = client.Chat(ctx, call.wire, request, localReply(chosen), progress.delta)
		if err != nil {
			break
		}
		progress.finish(result)
		if len(result.ToolCalls) == 0 {
			break
		}
		if round >= len(assistantIDs) {
			err = fmt.Errorf("工具调用超过 %d 轮", maxToolRounds)
			break
		}
		if err = call.tools.execute(ctx, result.ToolCalls, progress); err != nil {
			break
		}
		message := generatedMessage(sessionID, assistantIDs[round], runID, result, progress.tools, snapshot, chosen.StoresReasoning())
		if _, err = s.Store.InsertMessage(message); err != nil {
			break
		}
		// 与重载存档共用调用/结果的展开，保留本轮内存中的推理续传项。
		continuation, _ := state.OutgoingMessage(message)
		continuation.Exchange = result.Exchange
		next := wireMessages(renderMacros(files.macroValues(session), []state.Outgoing{continuation}), map[string]string{message.ID: result.Reasoning}, nil)
		request.Messages = append(request.Messages, next...)
		guard.Succeed()
	}
	if !s.Turns.IsMine(sessionID, token) {
		// 前面已经完成的工具轮各有自己的消息，这里只保存当前一发的片段。
		partial := providers.Result{Text: progress.text.String(), Reasoning: progress.reasoning.String()}
		if result.Exchange != nil {
			// 模型已给整段，只在本地工具执行中被取消。
			partial.Text, partial.Reasoning = result.Text, result.Reasoning
		}
		canceled := generatedMessage(sessionID, replyID, runID, partial, progress.tools, snapshot, chosen.StoresReasoning())
		canceled.Status = model.MessageStatusCanceled
		canceled.DurationMS = new(time.Since(started).Milliseconds())
		if _, saveErr := s.Store.InsertMessage(canceled); saveErr != nil {
			guard.Fail(saveErr.Error())
			return
		}
		guard.Cancel()
		if s.Notifier != nil {
			s.Notifier.PublishSessionChanged(sessionID)
		}
		return
	}
	truncated := result.OutputTruncated()
	if err != nil && !truncated {
		s.Turns.Finish(sessionID, token, err.Error())
		if s.Notifier != nil {
			s.Notifier.PublishSessionChanged(sessionID)
		}
		guard.Fail(err.Error())
		return
	}
	message := generatedMessage(sessionID, replyID, runID, result, progress.tools, snapshot, chosen.StoresReasoning())
	if truncated {
		message.Status = model.MessageStatusTruncated
	}
	message.DurationMS = new(time.Since(started).Milliseconds())
	if message.Reasoning != "" && !progress.firstTextAt.IsZero() {
		message.ReasoningMS = new(progress.firstTextAt.Sub(started).Milliseconds())
	}
	if _, err := s.Store.InsertMessage(message); err != nil {
		s.Turns.Finish(sessionID, token, err.Error())
		if s.Notifier != nil {
			s.Notifier.PublishSessionChanged(sessionID)
		}
		guard.Fail(err.Error())
		return
	}
	// **拿到回复之后**：起标题（只在标题还空着时一次）。放在 `Finish` **之前**是刻意的 ——
	// 客户端看到 `idle`（据此重拉列表）时名字已经落库，一次刷新就拿到；直操模式同理。
	// 失败 / 关掉只影响名字（`Auto` 自己退回首句截断兜底并记日志），**不改这一轮的结果**。
	if s.Titles != nil {
		s.Titles.Auto(session)
	}
	s.Turns.Finish(sessionID, token, "") // 成功 ⇒ idle（客户端据此一次性重拉消息）
	if s.Notifier != nil {
		s.Notifier.PublishSessionChanged(sessionID)
	}
	if err != nil {
		guard.Fail(err.Error())
	} else {
		guard.Succeed()
	}
	// 自动压缩（2026-10-11 用户定）：**翻 idle 之后**再看 —— 压缩是好几个上游调用，
	// 别让界面为它多转圈；它自己挂号（compact 的 Task），在"后台任务"行里看得见。
	if s.Compactor != nil {
		go s.MaybeAutoCompact(session)
	}
}

// localToolQueries：给界面卡片显示的一小段检索词/URL（完整参数仍留 Arguments）。
func localToolQueries(call providers.ToolCall) []string {
	var args struct {
		Query string `json:"query"`
		URL   string `json:"url"`
	}
	if json.Unmarshal([]byte(call.Arguments), &args) != nil {
		return nil
	}
	switch call.Name {
	case "web_search":
		if strings.TrimSpace(args.Query) != "" {
			return []string{strings.TrimSpace(args.Query)}
		}
	case "web_fetch":
		if strings.TrimSpace(args.URL) != "" {
			return []string{strings.TrimSpace(args.URL)}
		}
	}
	return nil
}

func generatedMessage(sessionID, id, runID string, result providers.Result, tools []model.MessageTool, snapshot []string, keepReasoning bool) model.Message {
	m := model.Message{ID: id, SessionID: sessionID, Role: model.RoleAssistant, RunID: runID,
		Status: model.MessageStatusDone, Kind: model.MessageKindChat, Content: result.Text,
		Tools: tools, ToolsSnapshot: snapshot, Usage: result.Usage, Exchanges: result.Archive(keepReasoning)}
	if len(tools) != 0 {
		m.Kind = model.MessageKindToolRun
	}
	if keepReasoning {
		m.Reasoning = result.Reasoning
	}
	return m
}

// toolNames：请求里工具声明的名字（server 工具用 type，function 工具用 name），
// 存进消息的 tools_snapshot —— 记录"生成时可用什么"，不表示实际调用。
func toolNames(tools []providers.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		name := tool.Type
		if tool.Function != nil && tool.Function.Name != "" {
			name = tool.Function.Name
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

// Outgoing 装配普通 Agent 的模型上下文。pending 只在预演时追加。
// 同时返回参与装配的历史，供思考回放与用量统计使用。
func (s *Service) Outgoing(session model.Session, pending ...model.Message) ([]state.Outgoing, []model.Message, error) {
	files, err := s.files()
	if err != nil {
		return nil, nil, err
	}
	return s.outgoing(session, files, pending...)
}

func (s *Service) outgoing(session model.Session, files *configSnapshot, pending ...model.Message) ([]state.Outgoing, []model.Message, error) {
	messages, err := s.Store.ListMessages(session.ID)
	if err != nil {
		return nil, nil, err
	}
	messages = append(messages, pending...)
	outgoing, err := s.assembleMessages(session, messages, files)
	return outgoing, messages, err
}

// assembleMessages：**装配的唯一实现**（历史已经是最终那份清单）—— 状态现演 + 出站拼装。
//
// 序号在这儿整段重编一遍（`store.IndexMessages`：对已编过号的那些是幂等的）——
// **"下一个序号是多少"也只有这一处算**，别在别处再写一遍。
func (s *Service) assembleMessages(session model.Session, messages []model.Message, files *configSnapshot) ([]state.Outgoing, error) {
	store.IndexMessages(messages)
	summaries, err := s.Store.ListSummaries(session.ID)
	if err != nil {
		return nil, err
	}
	values := files.macroValues(session)
	entries, presetActive, latestUserPrompt := s.promptEntries(session, messages, files.agents, values)
	prompt, _ := files.systemPrompt(session, presetActive)
	tables := state.FromSources(session.ID, messages).Tables
	outgoing := state.BuildOutgoingWithPromptEntries(prompt, messages, summaries, tables, files.prependState(session), entries)
	outgoing = state.AppendLatestUserPrompt(outgoing, latestUserPrompt)
	return renderMacros(values, outgoing), nil
}

// promptEntries：系统提示词计划与仅对本轮最新 user message 生效的补充文本。
// Agent 绑定预设时，预设接管系统提示词，但最新用户消息片段仍独立追加。
// 第二个返回值表示预设是否生效；第三个是最新用户消息的临时补充。
func (s *Service) promptEntries(session model.Session, messages []model.Message, agents config.AgentsConfig, values map[string]string) ([]config.PromptEntry, bool, string) {
	agent, ok := agents.Get(session.AgentID)
	if !ok {
		return nil, false, ""
	}
	latestUserPrompt := state.JoinPrompt("", agent.LatestPromptSegments, agents, "agent "+agent.ID+" latest user message")
	if strings.TrimSpace(agent.PresetID) == "" {
		return agent.PromptEntries, false, latestUserPrompt
	}
	preset, data, err := s.Store.GetTavernPreset(agent.PresetID)
	if err != nil || preset == nil {
		logx.Warnf("会话 %s 的 Agent 预设 %q 读不到（回落 Agent 提示词）：%v", shortID(session.ID), agent.PresetID, err)
		return agent.PromptEntries, false, latestUserPrompt
	}
	// 真正进模型的不是原始 entries，而是执行 setvar/getvar/trim/注释后留下的那 24 条。
	// lastUserMessage 用这一轮的最后一条 user（pending 已包含），于是 User_Input 段也是活的。
	var lastUser *string
	for index := len(messages) - 1; index >= 0; index-- {
		if messages[index].Role == model.RoleUser {
			text := strings.TrimSpace(statelang.Scan(messages[index].Content).Cleaned)
			lastUser = &text
			break
		}
	}
	extracted, err := tavern.Extract(data, tavern.ExtractOptions{
		Values: values, LastUserMessage: lastUser,
	})
	if err != nil {
		logx.Warnf("会话 %s 的 Agent 预设 %q 求值失败（回落 Agent 提示词）：%v", shortID(session.ID), agent.PresetID, err)
		return agent.PromptEntries, false, latestUserPrompt
	}
	entries := make([]config.PromptEntry, 0, len(extracted.Entries))
	for _, entry := range extracted.Entries {
		entries = append(entries, config.PromptEntry{
			ID: entry.Identifier, Name: entry.Name, Content: entry.Content, Role: entry.Role,
			Position: entry.Position, Depth: entry.Depth, Order: entry.Order, SystemPrompt: entry.SystemPrompt,
		})
	}
	return entries, true, latestUserPrompt
}

// prependState：这个会话的 Agent 开了 `prepend_state` 才往用户句首贴 `<current_state>`。
// 缺省关（只有 RP 这类 Agent 需要；`nil` = 没写 = 关）。
func (files *configSnapshot) prependState(session model.Session) bool {
	agent, ok := files.agents.Get(session.AgentID)
	return ok && agent.PrependState != nil && *agent.PrependState
}

// RerollMessages：**重摇那一趟**要发给上游的消息 —— 把最后那条 assistant 回复**摘掉**之后，
// 与一轮对话**同一份装配**（`assembleMessages`）。
//
// 为什么不另写一份拼装：重摇不是另一个功能，它就是"把最后那条回复重来一遍"——
// 世界状态现演（`FromSources`）与出站拼装（`BuildOutgoing`）一个字都不该不同。
// 唯一的差别是**那条回复不在历史里**（它正文里的 `<state>` 块当然也跟着不算数 ——
// 世界状态本来就跟着候选变，这正是想要的效果）。
//
// 摘掉的**永远是最后一条**（重摇只针对"当前路径上的最后一条 assistant 消息"）；
// 尾条不是 assistant ⇒ 报错（那是"重发"，不是重摇）。
func (s *Service) RerollMessages(session model.Session) ([]providers.ChatMessage, error) {
	files, err := s.files()
	if err != nil {
		return nil, err
	}
	messages, err := s.Store.ListMessages(session.ID)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 || messages[len(messages)-1].Role != model.RoleAssistant {
		return nil, errors.New("这条会话的最后一条不是 assistant 回复，没有什么可重摇的")
	}
	kept := messages[:len(messages)-1]
	outgoing, err := s.assembleMessages(session, kept, files)
	if err != nil {
		return nil, err
	}
	chosen := providers.SelectBackend(session.Provider, session.Model, files.providers)
	wire := providers.ForModel(chosen.Provider, session.Model, s.Store.ModelRoute)
	tools, err := toolsFor(session, chosen, wire.EffectiveProtocol(), files)
	if err != nil {
		return nil, err
	}
	return wireMessages(outgoing, s.reasoningTable(kept, tools.replayReasoning), nil), nil
}

// MacroValues：当前会话可用的**只读替换宏**的值（user_name / char_name / model …）。
//
// 与 `<state>` 完全分开：宏没有 setter、没有作用域、没有历史；只在这里供出站/预览查表。
func (s *Service) MacroValues(session model.Session) (map[string]string, error) {
	files, err := s.files()
	if err != nil {
		return nil, err
	}
	return files.macroValues(session), nil
}

func (files *configSnapshot) macroValues(session model.Session) map[string]string {
	agentName := ""
	if agent, ok := files.agents.Get(session.AgentID); ok {
		agentName = agent.Name
		if strings.TrimSpace(agentName) == "" {
			agentName = agent.ID
		}
	}
	return macro.Values(files.prefs.UserName, agentName, session.Model)
}

// renderMacros：**只在这里**（以及 ContextUsage）把出站文本里的宏换成值。
// 存库、接口回包、前端编辑框都保持 `{{...}}` 原文 —— 这是“原文进库”的唯一口径。
func renderMacros(values map[string]string, outgoing []state.Outgoing) []state.Outgoing {
	for index := range outgoing {
		outgoing[index].Content = macro.Render(outgoing[index].Content, values)
	}
	return outgoing
}

// reasoningTable selects only stored reasoning that the resolved model policy permits.
func (s *Service) reasoningTable(messages []model.Message, replay bool) map[string]string {
	reasoningByID := map[string]string{}
	if replay { for _, message := range messages { if message.Reasoning != "" { reasoningByID[message.ID] = message.Reasoning } } }
	return reasoningByID
}

// PreviewWire："把这句发出去"会拼出的**真请求** —— 同一段装配 + 同一段 Build，不发。
//
// 与真发共用 Outgoing、prepareChat 和 SDK 请求构造。
//
// 回的是 `providers.LastPayload` 同形状（method/url/headers/体；密钥打码）——
// 与 (a) `GET /debug/last-payload` 同一支笔（`Snapshot`），两份对得上才叫调试可靠。
func (s *Service) PreviewWire(session model.Session, content string) (providers.LastPayload, error) {
	files, err := s.files()
	if err != nil {
		return providers.LastPayload{}, err
	}
	// 合成消息的 id 只用来**定序**（`IndexMessages` 按 id 排）：`preview-1` < `preview-2`。
	pending := []model.Message{{ID: "preview-2", SessionID: session.ID, Role: model.RoleUser, Content: content}}
	// 草稿（这条会话**还不存在**）：`POST /sessions` 会把 agent 的"首段对话"插成第一条 assistant ——
	// 预演必须把它算进去，不然"预演 = 真发"这条不变量当场破（真发那条会多出一条 assistant）。
	// 已存在的会话不用模拟：首段已经在库里了。
	if existing, err := s.Store.GetSession(session.ID); err == nil && existing == nil {
		if first := files.agents.FirstMessageOf(session.AgentID); first != "" {
			greeting := model.Message{ID: "preview-1", SessionID: session.ID, Role: model.RoleAssistant, Content: first}
			pending = append([]model.Message{greeting}, pending...)
		}
	}
	outgoing, messages, err := s.outgoing(session, files, pending...)
	if err != nil {
		return providers.LastPayload{}, err
	}
	return s.buildWire(session, outgoing, messages, files)
}

// PreviewHistoryWire："空输入点发送"会发出去的真请求 —— 现有历史、不追新句。
// 与 Resend 共用已归档历史的装配。
// 空会话（0 条消息）⇒ 与 Resend 同错（InvalidError），前端右栏保持空话。
func (s *Service) PreviewHistoryWire(session model.Session) (providers.LastPayload, error) {
	files, err := s.files()
	if err != nil {
		return providers.LastPayload{}, err
	}
	outgoing, messages, err := s.outgoing(session, files)
	if err != nil {
		return providers.LastPayload{}, err
	}
	if len(messages) == 0 {
		return providers.LastPayload{}, store.InvalidError("空会话没有历史可重发：先说一句话")
	}
	return s.buildWire(session, outgoing, messages, files)
}

type preparedChat struct {
	backend providers.Backend
	wire    providers.Provider
	request providers.Request
	tools   turnTools
}

// 预演和生成共用模型路由、工具清单和出站装配。
func (s *Service) prepareChat(session model.Session, outgoing []state.Outgoing, messages []model.Message, files *configSnapshot, sources map[int]providers.MessageAnnotation) (preparedChat, error) {
	chosen := providers.SelectBackend(session.Provider, session.Model, files.providers)
	if chosen.Provider.Disabled {
		return preparedChat{}, store.InvalidError("当前渠道已停用，请切换模型或重新启用渠道")
	}
	wire := providers.ForModel(chosen.Provider, session.Model, s.Store.ModelRoute)
	tools, err := toolsFor(session, chosen, wire.EffectiveProtocol(), files)
	if err != nil {
		return preparedChat{}, err
	}
	replayReasoning := tools.replayReasoning
	req := providers.Request{Model: session.Model, SessionID: session.ID, Messages: wireMessages(outgoing, s.reasoningTable(messages, replayReasoning), sources),
		ThinkingLevel: session.ThinkingLevel, Tools: tools.declared, Override: session.RequestOverrides, Stream: true}
	return preparedChat{backend: chosen, wire: wire, request: req, tools: tools}, nil
}

func (s *Service) buildWire(session model.Session, outgoing []state.Outgoing, messages []model.Message, files *configSnapshot) (providers.LastPayload, error) {
	sources := make(map[int]providers.MessageAnnotation)
	call, err := s.prepareChat(session, outgoing, messages, files, sources)
	if err != nil {
		return providers.LastPayload{}, err
	}
	return providers.Preview(call.wire, call.request, sources)
}

// wireMessages：出站消息 → 上游形状（正文照抄，只把思考贴回 assistant 那几条）。
func wireMessages(outgoing []state.Outgoing, reasoningByID map[string]string, sources map[int]providers.MessageAnnotation) []providers.ChatMessage {
	messages := make([]providers.ChatMessage, 0, len(outgoing))
	for _, item := range outgoing {
		message := providers.ChatMessage{Role: string(item.Role), Content: item.Content}
		if item.Role == state.RoleAssistant && item.MessageID != nil {
			message.Reasoning = reasoningByID[*item.MessageID]
		}
		message.Exchange = item.Exchange
		var outputs []providers.ChatMessage
		for _, tool := range item.Tools {
			if item.Role != state.RoleAssistant || tool.Source != "client" || tool.ItemID == "" {
				continue
			}
			arguments := tool.Arguments
			if strings.TrimSpace(arguments) == "" {
				arguments = "{}"
			}
			message.ToolCalls = append(message.ToolCalls, providers.ToolCall{ID: tool.ItemID, Name: tool.ToolName, Arguments: arguments})
			outputs = append(outputs, providers.ChatMessage{Role: "tool", ToolCallID: tool.ItemID, Name: tool.ToolName, Content: tool.Result})
		}
		if len(message.ToolCalls) == 0 && message.Reasoning == "" {
			// 单独的历史推理遵守 replay_reasoning；本地工具结果需带原生续传项。
			message.Exchange = message.Exchange.ForStorage(false)
		}
		if sources != nil && (item.Type == "prompt" || item.Type == "injection") {
			sources[len(messages)] = providers.MessageAnnotation{
				Type: item.Type, PromptID: item.PromptID, Depth: item.Depth, Order: item.Order,
			}
		}
		messages = append(messages, message)
		messages = append(messages, outputs...)
	}
	return messages
}

// EffectiveSystemPrompt：生效的系统提示词 —— 会话级覆盖优先，否则用 agent 的，再不然用内置默认那句。
//
// **这就是真会发给模型的那份**：世界状态底子、出站消息、界面显示都用它 ——
// "生效提示词由一处解析"那条规矩的落点就是这里（第二项是它的来源：底子算哪一层由它决定）。
// 解析本身在 `state.ResolveSystemPrompt`（唯一实现，**永不返回空串**）；这里只是把现读的
// agent 配置喂给它，没有第二份算法。
func (s *Service) EffectiveSystemPrompt(session model.Session) (string, state.PromptSource, error) {
	files, err := s.files()
	if err != nil {
		return "", "", err
	}
	_, presetActive, _ := s.promptEntries(session, nil, files.agents, files.macroValues(session))
	prompt, source := files.systemPrompt(session, presetActive)
	return prompt, source, nil
}

func (files *configSnapshot) systemPrompt(session model.Session, presetActive bool) (string, state.PromptSource) {
	if presetActive {
		if own := strings.TrimSpace(session.SystemPrompt); own != "" {
			return own, state.PromptFromSession
		}
		return "", state.PromptFromPreset
	}
	return state.ResolveSystemPrompt(session, files.agents)
}

// Status：这一轮现在的状态（进程内的事实；没登记过就是 `idle`）。
func (s *Service) Status(sessionID string) turn.Status { return s.Turns.Status(sessionID) }

// StatusView：会话列表那一栏的形状（`GET /sessions` 每项里的 `turn`）。
func (s *Service) StatusView(sessionID string) model.TurnStatus {
	return statusView(s.Turns.Status(sessionID))
}

// statusView：登记表的状态 → 接口上的形状（`GET /sessions` 那一栏要它）。
func statusView(status turn.Status) model.TurnStatus {
	return model.TurnStatus{
		Phase: model.TurnPhase(status.Phase), MessageID: status.MessageID, RunID: status.RunID,
		ElapsedMS: status.ElapsedMS, Chars: status.Chars,
		ThinkingChars: status.ThinkingChars, Error: status.Error,
	}
}

// StreamSince：游标读（正文与思考各一条游标）—— 转发给登记表，server 只跟这一层说话。
func (s *Service) StreamSince(sessionID string, from, thinkFrom int) turn.StreamSlice {
	return s.Turns.StreamSince(sessionID, from, thinkFrom)
}

// Snapshot：同时读取这一轮的状态、增量和缓冲身份。
func (s *Service) Snapshot(sessionID string, from, thinkFrom int, resume *turn.StreamScope) (turn.Status, turn.StreamSlice, turn.StreamScope) {
	return s.Turns.Snapshot(sessionID, from, thinkFrom, resume)
}

// Stop：按停这一轮（摘登记 + abort 后台任务）。**幂等**：没在跑也回 false。
func (s *Service) Stop(sessionID string) bool { return s.Turns.Stop(sessionID) }

// 一次操作读一份配置，修改立即生效；已受理的出站装配和工具续传沿用同一份快照。
type configSnapshot struct {
	cfg       config.Config
	agents    config.AgentsConfig
	providers config.ProvidersConfig
	prefs     config.Prefs
}

func (s *Service) files() (*configSnapshot, error) {
	cfg, err := config.LoadConfig(s.Paths)
	if err != nil {
		return nil, err
	}
	agents, err := config.LoadAgents(s.Paths)
	if err != nil {
		return nil, err
	}
	if err := abilities.Validate(agents); err != nil {
		return nil, fmt.Errorf("agents.json：%w", err)
	}
	channels, err := config.LoadProviders(s.Paths)
	if err != nil {
		return nil, err
	}
	prefs, err := config.LoadPrefs(s.Paths)
	if err != nil {
		return nil, err
	}
	return &configSnapshot{cfg: cfg, agents: agents, providers: channels, prefs: prefs}, nil
}

// shortID：日志与面板上认得出是哪个就够。
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
