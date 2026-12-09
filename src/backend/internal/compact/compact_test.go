package compact

// 压缩的五条验证，一条条钉住（**dummy 渠道**：确定性、不联网）：
// ① 剔 `<state>`；② 非空；③ 区间自洽；④ 不许覆盖已压缩的区间；⑤ 落库带上 prompt_version / usage。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"microchat/internal/abilities"
	"microchat/internal/blocks"
	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/state"
	"microchat/internal/store"
	"microchat/internal/task"
	"microchat/internal/turn"
)

// harness：一条会话 + dummy 渠道 + 一个进程内的压缩服务。
type harness struct {
	service   *Service
	store     *store.Store
	paths     config.Paths
	session   model.Session
	sessionID string
	turns     *turn.Registry
	tasks     *task.Registry
}

type notifierRecorder struct {
	events chan string
}

func (r *notifierRecorder) PublishSessionChanged(sessionID string) {
	r.events <- sessionID
}

func newHarness(t *testing.T, agents config.AgentsConfig) *harness {
	t.Helper()
	dir := t.TempDir()
	paths := config.Paths{ConfigDir: dir, DataDir: dir}
	// dummy 渠道：不联网，压缩会走本地假摘要
	if err := config.SaveJSON(dir+"/providers.json",
		mustJSON(t, `{"providers":[{"id":"dummy","vendor":"dummy"}]}`)); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveJSON(dir+"/agents.json", agents); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir + "/microchat.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	session, err := st.CreateSession("dummy", "dummy", "", "")
	if err != nil {
		t.Fatal(err)
	}
	agentID := session.AgentID
	if len(agents.Agents) > 0 {
		agentID = agents.Agents[0].ID
		if err := st.SetSessionAgent(session.ID, agentID); err != nil {
			t.Fatal(err)
		}
		session.AgentID = agentID
	}
	turns, tasks := turn.NewRegistry(), task.NewRegistry()
	return &harness{
		service: New(st, paths, turns, tasks), store: st, paths: paths,
		session: session, sessionID: session.ID, turns: turns, tasks: tasks,
	}
}

// turn：落一轮对话（用户 + 助手，顺序就是 id）—— 一个块。
//
// 用户那半句里带一个 `<state>` 块：压缩的材料必须把它剔掉（验证 ①）。
func (h *harness) turn(t *testing.T, text string) {
	t.Helper()
	ids, err := store.MintOrderedIDs(2)
	if err != nil {
		t.Fatal(err)
	}
	for index, message := range []model.Message{
		{ID: ids[0], SessionID: h.sessionID, Role: model.RoleUser,
			Content: text + "\n<state>第几轮 = " + ids[0][:4] + "</state>"},
		{ID: ids[1], SessionID: h.sessionID, Role: model.RoleAssistant, Content: "收到：" + text},
	} {
		if _, err := h.store.InsertMessage(message); err != nil {
			t.Fatalf("第 %d 条落库失败：%v", index, err)
		}
	}
}

func (h *harness) messages(t *testing.T) []model.Message {
	t.Helper()
	messages, err := h.store.ListMessages(h.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return messages
}

func (h *harness) summaries(t *testing.T) []model.Summary {
	t.Helper()
	summaries, err := h.store.ListSummaries(h.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return summaries
}

func mustJSON(t *testing.T, raw string) any {
	t.Helper()
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatal(err)
	}
	return parsed
}

// 走的完整条路：三块 → 压最老的两块 ⇒ summaries 一行（区间 / 块数 / prompt_version / usage）
// + 那一段消息的 `summary_id` 指过去 + 装配里变成**一条** type=summary。
func TestCompactWritesOneSummaryAndPointsTheSpan(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句") // 最后一块是开着的（永不压）

	messages := h.messages(t)
	result, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 2})
	if err != nil {
		t.Fatal(err)
	}
	if result.BeginMessageID != messages[0].ID || result.EndMessageID != messages[3].ID {
		t.Fatalf("区间 = %s..%s，想要 %s..%s", result.BeginMessageID, result.EndMessageID,
			messages[0].ID, messages[3].ID)
	}
	if result.FromIdx != 1 || result.ToIdx != 4 || result.Merged {
		t.Fatalf("结局该带区间 1–4 且不是合并：%+v", result)
	}
	if result.PromptVersion != abilities.PromptVersion(abilities.DefaultTemplate(abilities.Compact)) || result.PromptVersion == 0 {
		t.Fatalf("prompt_version = %d（想要默认模板的指纹）", result.PromptVersion)
	}
	if !strings.Contains(result.Text, dummyReply) {
		t.Fatalf("dummy 渠道该回本地假摘要：%q", result.Text)
	}

	rows := h.summaries(t)
	if len(rows) != 1 {
		t.Fatalf("该只插一行摘要：%+v", rows)
	}
	row := rows[0]
	if row.Type != model.TypeMessages || row.Blocks != 2 || row.Dirty {
		t.Fatalf("摘要那一行 = %+v", row)
	}
	if row.BeginMessageID == nil || *row.BeginMessageID != messages[0].ID ||
		row.EndMessageID == nil || *row.EndMessageID != messages[3].ID {
		t.Fatalf("区间没写对：%+v", row)
	}
	if len(row.SourceIDs) != 4 || row.Provider != "dummy" || row.Model != "dummy" || row.Tokens <= 0 {
		t.Fatalf("source_ids / 渠道 / tokens = %+v", row)
	}
	// 那一段消息的指针指过去；**最后那块一个字都没动**
	after := h.messages(t)
	for index := range 4 {
		if after[index].SummaryID == nil || *after[index].SummaryID != row.ID {
			t.Fatalf("第 %d 条该被这一份摘要盖住：%+v", index, after[index].SummaryID)
		}
		if after[index].Content != messages[index].Content {
			t.Fatalf("第 %d 条的正文被改了（压缩只许改 summary_id）：%q", index, after[index].Content)
		}
	}
	if after[4].SummaryID != nil {
		t.Fatal("最后那块（开着的）不该被盖")
	}

	// 装配：被压的那一段变成**一条** type=summary
	outgoing := state.BuildOutgoing("", after, rows, nil, false)
	summaries := 0
	for _, item := range outgoing {
		if item.Type == "summary" {
			summaries++
			if item.SummaryID == nil || *item.SummaryID != row.ID || item.Blocks == nil || *item.Blocks != 2 {
				t.Fatalf("装配出来的摘要那条 = %+v", item)
			}
		}
	}
	if summaries != 1 {
		t.Fatalf("装配里该正好一条摘要：%+v", outgoing)
	}
}

// ④ 不许覆盖已压缩的区间：再压一次同一段 ⇒ **报错**（不是又插一行）。
func TestCompactRefusesToCoverACompactedRange(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句")

	_, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 2})
	if err != nil {
		t.Fatal(err)
	}
	// 按区间来（同一段，现在整段被那一条摘要盖住）⇒ 合并级但只有一条孩子 ⇒ 报错
	_, err = h.service.Compact(context.Background(), h.session,
		Request{BeginIdx: 1, EndIdx: 4})
	if err == nil {
		t.Fatal("这一段已经全被一条摘要盖住：并不了（至少要两条同层）")
	}
	// 按块数来：底层只剩开着的那块 ⇒ 摘要层只有一条顶层 ⇒ 凑不齐 2 坨 ⇒ 无可压缩
	_, err = h.service.Compact(context.Background(), h.session, Request{Blocks: 2})
	if err == nil || !strings.Contains(err.Error(), "无可压缩") {
		t.Fatalf("顶层只有一条时该报无可压缩：%v", err)
	}
	if len(h.summaries(t)) != 1 {
		t.Fatal("失败的那两次不许留下任何摘要行")
	}
}

// ③ 区间自洽：两端必须都在这条会话里、begin ≤ end。
func TestCompactRangeMustBeSelfConsistent(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")

	cases := map[string]Request{
		"越界":             {BeginIdx: 1, EndIdx: 99},
		"begin 在 end 之后": {BeginIdx: 3, EndIdx: 1},
		"只给一端":           {BeginIdx: 1},
	}
	for name, request := range cases {
		if _, err := h.service.Compact(context.Background(), h.session, request); err == nil {
			t.Fatalf("%s：该报错", name)
		}
	}
	if len(h.summaries(t)) != 0 {
		t.Fatal("失败不许落库")
	}
}

// 块不被劈开 + 最后那个开着的块永不压。
func TestCompactRangeMustAlignToWholeBlocks(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句")

	// 从中间那条起（不是块首）⇒ 报错
	if _, err := h.service.Compact(context.Background(), h.session,
		Request{BeginIdx: 2, EndIdx: 4}); err == nil ||
		!strings.Contains(err.Error(), "对话段") {
		t.Fatalf("劈开块该报错：%v", err)
	}
	// 一直盖到最后那条（开着的块）⇒ 报错
	if _, err := h.service.Compact(context.Background(), h.session,
		Request{BeginIdx: 1, EndIdx: 6}); err == nil {
		t.Fatal("开着的块永不压")
	}
	// 整块对齐 ⇒ 通过
	if _, err := h.service.Compact(context.Background(), h.session,
		Request{BeginIdx: 1, EndIdx: 2}); err != nil {
		t.Fatalf("整块对齐该通过：%v", err)
	}
}

func compactMessages(t *testing.T, raw []byte) (system, material string) {
	t.Helper()
	var body struct {
		Messages []struct{ Role, Content string }
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[1].Role != "user" {
		t.Fatalf("压缩请求缺少模板或材料：%s", raw)
	}
	return body.Messages[0].Content, body.Messages[1].Content
}

// ⑤ 材料：那一段的 `<state>` 块**不发给上游**；模板进 system。
func TestMaterialStripsStateAndSendsTemplate(t *testing.T) {
	var body []byte
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"一段前情提要"}}],` +
			`"usage":{"prompt_tokens":120,"completion_tokens":8,"total_tokens":128}}`))
	}))
	defer stub.Close()

	h := newHarness(t, config.AgentsConfig{})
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
	system, sent := compactMessages(t, body)
	if strings.Contains(sent, "<state>") {
		t.Fatalf("材料里的 <state> 块该被剔掉：%s", sent)
	}
	// 对话那一段（附状态之前）里不许留下状态键的原文 —— 状态只以段首/段末两份 `<current_state>` 出现
	dialogue, _, _ := strings.Cut(sent, strings.TrimSpace(stateAfterHeader))
	if strings.Contains(dialogue, "第几轮") {
		t.Fatalf("对话材料里不该留状态键：%s", dialogue)
	}
	if !strings.Contains(sent, "第一句") || !strings.Contains(sent, "助手：收到：第一句") {
		t.Fatalf("材料该是这一段正文：%s", sent)
	}
	// 模板在 system 里（改模板 ⇒ prompt_version 跟着变）
	if !strings.Contains(system, "前情提要") {
		t.Fatalf("模板该作为 system 发出去：%s", system)
	}
	// ⑤ usage 落进那一行
	rows := h.summaries(t)
	if len(rows) != 1 || !strings.Contains(string(rows[0].Usage), `"completion_tokens":8`) {
		t.Fatalf("usage 该落进摘要那一行：%+v", rows)
	}
	if result.PromptVersion != abilities.PromptVersion(abilities.DefaultTemplate(abilities.Compact)) {
		t.Fatalf("prompt_version = %d", result.PromptVersion)
	}
	// 换个模板 ⇒ 指纹就变（"改一个字就变"）
	const agentID = "custom-compact"
	agent := config.Agent{ID: agentID, Abilities: map[string]config.AbilityToggle{
		abilities.Compact: {Prompt: new("另一套模板")},
	}}
	if err := config.SaveJSON(h.paths.Config("agents.json"), config.AgentsConfig{Agents: []config.Agent{agent}}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.SetSessionAgent(h.sessionID, agentID); err != nil {
		t.Fatal(err)
	}
	h.session.AgentID = agentID
	h.turn(t, "第三句")
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	rows = h.summaries(t)
	if rows[1].PromptVersion == rows[0].PromptVersion || rows[1].PromptVersion != abilities.PromptVersion("另一套模板") {
		t.Fatalf("换模板该换指纹：%d vs %d", rows[0].PromptVersion, rows[1].PromptVersion)
	}
	// **agent 上覆盖的 prompt 就是发出去的那一段**（不是默认模板）—— 覆盖真的生效，不是摆设
	sent = string(body)
	if !strings.Contains(sent, "另一套模板") || strings.Contains(sent, "前情提要") {
		t.Fatalf("覆盖后的模板该进 system、默认的不该再出现：%s", sent)
	}
}

// 材料里附的那份状态：**算到区间末**（`at_idx` = 区间最后一条），而不是"整个会话此刻的样子"。
//
// 证伪点：把"算到区间末"换成"算到会话最后一条"，第二轮之后写的变量就会出现在**第一段**的材料里 ⇒ 这里红。
// 顺带钉住口气：抬头写清"程序事实，仅供参考，不要写进梗概"。
func TestMaterialCarriesTheStateAtTheRangeEnd(t *testing.T) {
	var body []byte
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"一段前情提要"}}]}`))
	}))
	defer stub.Close()

	h := newHarness(t, config.AgentsConfig{})
	if err := config.SaveJSON(h.paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	h.session.Provider, h.session.Model = "stub", "m"
	// 三轮，每轮改写同一个键（`轮次`）—— 材料里看到几，就说明"算到了第几条"
	//（不借 harness.turn：它那个值是消息 id 的前 4 位，同一毫秒铸出来的会一模一样，证伪不了）
	for round := 1; round <= 3; round++ {
		ids, err := store.MintOrderedIDs(2)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range []model.Message{
			{ID: ids[0], SessionID: h.sessionID, Role: model.RoleUser,
				Content: "第" + strconv.Itoa(round) + "句\n<state>轮次 = " + strconv.Itoa(round) + "</state>"},
			{ID: ids[1], SessionID: h.sessionID, Role: model.RoleAssistant, Content: "收到：" + strconv.Itoa(round)},
		} {
			if _, err := h.store.InsertMessage(message); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 压最老的一块（第 1、2 条）⇒ 段首无状态（第 1 条之前）、段末 `轮次 = 1`
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	sent := string(body)
	if !strings.Contains(sent, "不要写进梗概") || !strings.Contains(sent, "仅供参考") {
		t.Fatalf("材料里那份状态的抬头该写清口气：%s", sent)
	}
	if !strings.Contains(sent, "current_state") || !strings.Contains(sent, "轮次 = 1") {
		t.Fatalf("材料里该附上「算到区间末」的 <current_state>：%s", sent)
	}
	if !strings.Contains(sent, "待压缩段落结束时的状态") {
		t.Fatalf("段末状态该有抬头：%s", sent)
	}
	for _, later := range []string{"轮次 = 2", "轮次 = 3"} {
		if strings.Contains(sent, later) {
			t.Fatalf("区间**之后**才写的变量不该跑进这一段的材料（%s）：%s", later, sent)
		}
	}
	if !strings.Contains(sent, "第1句") || strings.Contains(sent, "第3句") {
		t.Fatalf("该压的是第 1 条那一段（且只有它）：%s", sent)
	}
}

// ①② 剔 `<state>` 之后是空的 ⇒ **不写**（宁可什么都没有，也别塞一条空摘要）。
func TestEmptySummaryIsNotWritten(t *testing.T) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"<state>季节 = 初冬</state>"}}]}`))
	}))
	defer stub.Close()

	h := newHarness(t, config.AgentsConfig{})
	if err := config.SaveJSON(h.paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	h.session.Provider, h.session.Model = "stub", "m"
	h.turn(t, "第一句")
	h.turn(t, "第二句")

	_, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != "upstream" {
		t.Fatalf("该报 upstream 的错：%v", err)
	}
	if len(h.summaries(t)) != 0 {
		t.Fatal("空摘要不许落库")
	}
	for _, message := range h.messages(t) {
		if message.SummaryID != nil {
			t.Fatal("失败时一条消息都不许被盖")
		}
	}
}

// 能力关掉 ⇒ **明确拒绝**（不是静默成功、也不是降级）；会话与库都不动。
func TestDisabledAbilityIsRefusedLoudly(t *testing.T) {
	agents := config.AgentsConfig{Agents: []config.Agent{{
		ID: "闭嘴的", Name: "闭嘴的", SystemPrompt: "x",
		Abilities: map[string]config.AbilityToggle{abilities.Compact: {Enabled: new(false)}},
	}}}
	h := newHarness(t, agents)
	h.turn(t, "第一句")
	h.turn(t, "第二句")

	_, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != "invalid" {
		t.Fatalf("关掉能力该明确拒绝（invalid）：%v", err)
	}
	if !strings.Contains(err.Error(), "abilities.compact.enabled") {
		t.Fatalf("错误里要说清是哪一格：%v", err)
	}
	if len(h.summaries(t)) != 0 {
		t.Fatal("拒绝就是拒绝：一个字节都不许落")
	}
}

// 一个会话同时只许一次压缩：在跑 ⇒ conflict（**不排队**）。
func TestSecondCompactWhileRunningConflicts(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句")
	if _, err := h.turns.BeginCompact(h.sessionID, 1, 1); err != nil {
		t.Fatal(err)
	}
	_, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != "conflict" {
		t.Fatalf("在跑的时候该回 conflict：%v", err)
	}
}

// 受理那条路：202 那一份状态（running）先回，跑完的结局落在压缩状态里。
func TestStartReturnsRunningAndFinishesWithDone(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句")
	recorder := &notifierRecorder{events: make(chan string, 1)}
	h.service.Notifier = recorder

	status, err := h.service.Start(h.session, Request{Blocks: 2})
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "running" || status.Blocks != 2 {
		t.Fatalf("202 那一份 = %+v", status)
	}
	deadline := 5 * time.Second
	for start := time.Now(); time.Since(start) < deadline; {
		got := h.turns.Status(h.sessionID).Compact
		if got != nil && got.State != "running" {
			if got.State != "done" || got.SummaryID == nil || got.Compacted != 2 {
				t.Fatalf("跑完该是 done：%+v", got)
			}
			if sessionID := <-recorder.events; sessionID != h.sessionID {
				t.Fatalf("通知的会话 id = %q", sessionID)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等不到压缩跑完")
}

// findSummary：按 id 在这一串摘要里找（断言用）。
func findSummary(t *testing.T, rows []model.Summary, id string) model.Summary {
	t.Helper()
	for _, row := range rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("摘要 %s 不在：%+v", id, rows)
	return model.Summary{}
}

// 合并级：三块会话先按块压出**两条同层摘要**，再用 idx 区间并成一条父。
//
// 钉住：父的 Type=summary、自己无父、Blocks=子和、两个孩子都指向它、Dirty 传播、
// Begin/End=并集两端；且**消息指针保持指孩子**（升格是装配侧的事，合并绝不改 messages）。
func TestCompactMergesSameLevelSummaries(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句") // 最后一块开着（永不压）

	first, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	if err != nil {
		t.Fatal(err)
	}
	messages := h.messages(t)
	if first.BeginMessageID != messages[0].ID || first.EndMessageID != messages[1].ID ||
		second.BeginMessageID != messages[2].ID || second.EndMessageID != messages[3].ID {
		t.Fatalf("两条孩子该各盖一块（第 1–2、3–4 条）：%+v / %+v", first, second)
	}

	// 改一条孩子覆盖的消息 ⇒ 那条摘要（含祖先）标 dirty；并出来后父该跟着脏（传播）
	if _, err := h.store.UpdateMessage(h.sessionID, messages[0].ID, store.MessageEdit{Content: new("第一句（改过）")}); err != nil {
		t.Fatal(err)
	}
	if !findSummary(t, h.summaries(t), first.SummaryID).Dirty {
		t.Fatal("改被覆盖的消息该把那条摘要标脏")
	}

	merged, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: 1, EndIdx: 4})
	if err != nil {
		t.Fatal(err)
	}
	if merged.SummaryID == first.SummaryID || merged.SummaryID == second.SummaryID {
		t.Fatal("合并该另铸一条父摘要")
	}
	if merged.FromIdx != 1 || merged.ToIdx != 4 || !merged.Merged {
		t.Fatalf("合并的结局该带区间 1–4 且标合并：%+v", merged)
	}
	rows := h.summaries(t)
	parent := findSummary(t, rows, merged.SummaryID)
	if parent.Type != model.TypeSummaries {
		t.Fatalf("父的 type 该是 summary：%+v", parent)
	}
	if parent.ParentSummaryID != nil {
		t.Fatalf("父自己该是顶层：%+v", parent.ParentSummaryID)
	}
	if parent.Blocks != 2 { // 两条各 1 块 ⇒ 子和
		t.Fatalf("父的 blocks 该是子和（1+1）：%d", parent.Blocks)
	}
	if !parent.Dirty {
		t.Fatal("孩子脏了 ⇒ 父该脏（dirty 传播）")
	}
	if parent.BeginMessageID == nil || *parent.BeginMessageID != messages[0].ID ||
		parent.EndMessageID == nil || *parent.EndMessageID != messages[3].ID {
		t.Fatalf("父的两端该是并集（第 1 条 → 第 4 条）：%+v", parent)
	}
	if len(parent.SourceIDs) != 2 || parent.SourceIDs[0] != first.SummaryID || parent.SourceIDs[1] != second.SummaryID {
		t.Fatalf("父的 source_ids 该是按区间排序的孩子：%+v", parent.SourceIDs)
	}
	for _, childID := range []string{first.SummaryID, second.SummaryID} {
		child := findSummary(t, rows, childID)
		if child.ParentSummaryID == nil || *child.ParentSummaryID != merged.SummaryID {
			t.Fatalf("孩子 %s 该指向父：%+v", childID, child.ParentSummaryID)
		}
	}
	// 消息指针保持指孩子（合并绝不改 messages）
	after := h.messages(t)
	if after[0].SummaryID == nil || *after[0].SummaryID != first.SummaryID ||
		after[2].SummaryID == nil || *after[2].SummaryID != second.SummaryID {
		t.Fatal("合并级不许动 messages.summary_id")
	}

	// 装配：这一段变成**一条更粗的**（父），末块照旧逐条
	outgoing := state.BuildOutgoing("", after, rows, nil, false)
	summaries := 0
	for _, item := range outgoing {
		if item.Type != "summary" {
			continue
		}
		summaries++
		if item.SummaryID == nil || *item.SummaryID != merged.SummaryID {
			t.Fatalf("装配该取最粗的父：%+v", item)
		}
	}
	if summaries != 1 {
		t.Fatalf("装配里该正好一条摘要：%+v", outgoing)
	}
}

// 合并级的四条负例：混合（洞）/ 只盖一条摘要 / 不同层 / 最后开着块 —— 都该报错、都不落库。
func TestCompactMergeRefusals(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	for _, text := range []string{"第一句", "第二句", "第三句", "第四句"} {
		h.turn(t, text)
	}
	// 四块：已闭合 [1,2][3,4][5,6]，开着 [7,8]
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}

	refuse := func(name string, request Request, want string) {
		t.Helper()
		_, err := h.service.Compact(context.Background(), h.session, request)
		if err == nil {
			t.Fatalf("%s：该报错", name)
		}
		if want != "" && !strings.Contains(err.Error(), want) {
			t.Fatalf("%s：错误里该说清 %q：%v", name, want, err)
		}
	}
	// 混合（洞）：第 5 条还是新消息
	refuse("混合", Request{BeginIdx: 1, EndIdx: 5}, "洞")
	// 只盖一条摘要
	refuse("只盖一条", Request{BeginIdx: 1, EndIdx: 2}, "两条同层")
	// 最后那个开着的块
	refuse("开着块", Request{BeginIdx: 7, EndIdx: 8}, "最后一段对话还在继续")

	// 先并出一条 level-2 的父（第 1–4 条），再压出一条 level-1 的兄弟（第 5–6 条）
	if _, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: 1, EndIdx: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	// 不同层：level-2 的父 + level-1 的弟 并在一起
	refuse("不同层", Request{BeginIdx: 1, EndIdx: 6}, "同一层")

	if rows := h.summaries(t); len(rows) != 4 { // 两条 level-1 + 一条 level-2 + 一条 level-1，失败的都没落
		t.Fatalf("失败不许落库：%+v", rows)
	}
}

// 重摇的三条闸：目标不存在 / 有父（不是根）/ 区间两端缺失 —— 都该报错，且一个字节都不许落库。
func TestRegenerateSummaryRefusals(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句")

	first, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	parent, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: 1, EndIdx: 4})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 不存在：这条会话里没有这个 id
	if _, err := h.service.RegenerateSummary(ctx, h.session, "查无此摘要"); err == nil {
		t.Fatal("目标不在本会话：该报错")
	}
	// 有父：孩子不是根（重摇只换顶层摘要的正文）
	if _, err := h.service.RegenerateSummary(ctx, h.session, first.SummaryID); err == nil {
		t.Fatal("有父的摘要不该被重摇")
	}
	// 反例的对照：顶层那一条（父）该能重摇
	if _, err := h.service.RegenerateSummary(ctx, h.session, parent.SummaryID); err != nil {
		t.Fatalf("顶层摘要该能重摇：%v", err)
	}

	// 区间两端缺失：造一条**顶层**摘要，两端为空（老数据）—— 材料没法重建
	//（`RecordSummary` 只管落库、不校验区间两端，这里正是要造出"老数据"那一格）
	open := h.messages(t)[4:]
	before := len(h.summaries(t))
	staleID := "00000000-0000-7000-8000-0000000000ff"
	if err := h.store.RecordSummary(model.Summary{
		ID: staleID, SessionID: h.sessionID, Type: model.TypeMessages, Text: "老数据",
	}, []string{open[0].ID, open[1].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.RegenerateSummary(ctx, h.session, staleID); err == nil {
		t.Fatal("区间两端缺失的摘要：该报错")
	}
	if rows := h.summaries(t); len(rows) != before+1 { // 只多了刚造的那一行
		t.Fatalf("重摇不落库：%+v", rows)
	}
	if after := h.messages(t); after[4].SummaryID == nil || *after[4].SummaryID != staleID {
		t.Fatalf("重摇不许动 messages：%+v", after[4].SummaryID)
	}
}

// 消息级根：按那段消息的**当前正文**重跑一次 ⇒ 正常回文本，且 summaries 行数不变（不落库）。
func TestRegenerateSummaryMessageRootWritesNothing(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句")

	original, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 2})
	if err != nil {
		t.Fatal(err)
	}
	rows := h.summaries(t)
	messages := h.messages(t)

	generated, err := h.service.RegenerateSummary(context.Background(), h.session, original.SummaryID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(generated.Text, dummyReply) {
		t.Fatalf("dummy 渠道该回本地假摘要：%q", generated.Text)
	}
	if generated.Tokens <= 0 || generated.Provider != "dummy" || generated.Model != "dummy" {
		t.Fatalf("产出 = %+v", generated)
	}
	if generated.PromptVersion != abilities.PromptVersion(abilities.DefaultTemplate(abilities.Compact)) {
		t.Fatalf("prompt_version = %d（想要默认模板的指纹）", generated.PromptVersion)
	}
	// 不落库：行数不变、原来那一行一个字都没改、消息的指针也没动
	after := h.summaries(t)
	if len(after) != len(rows) {
		t.Fatalf("重摇不落库：%d → %d 行", len(rows), len(after))
	}
	if after[0].Text != rows[0].Text || after[0].Blocks != rows[0].Blocks {
		t.Fatalf("原来那一行不该被改：%+v → %+v", rows[0], after[0])
	}
	for index, message := range h.messages(t) {
		if (message.SummaryID == nil) != (messages[index].SummaryID == nil) {
			t.Fatalf("重摇不许动 messages：第 %d 条", index)
		}
		if message.SummaryID != nil && *message.SummaryID != *messages[index].SummaryID {
			t.Fatalf("重摇不许动 messages：第 %d 条", index)
		}
	}
}

// 合并级根：材料是孩子的**轻抬头 + 正文**（不是对话原文）—— httptest 假上游捕获请求体断言。
//
// 照 `TestMaterialStripsStateAndSendsTemplate` 的写法。
func TestRegenerateSummaryMergeRootKeepsChildHeaders(t *testing.T) {
	var body []byte
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"重摇出来的一段前情提要"}}],` +
			`"usage":{"prompt_tokens":80,"completion_tokens":6,"total_tokens":86}}`))
	}))
	defer stub.Close()

	h := newHarness(t, config.AgentsConfig{})
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句")

	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	parent, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: 1, EndIdx: 4})
	if err != nil {
		t.Fatal(err)
	}

	// 重摇走 custom 假上游（与 `prepare` 同一套解析：能力没覆盖 ⇒ 骑会话的渠道 / 模型）
	if err := config.SaveJSON(h.paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	h.session.Provider, h.session.Model = "stub", "m"

	rows := h.summaries(t)
	generated, err := h.service.RegenerateSummary(context.Background(), h.session, parent.SummaryID)
	if err != nil {
		t.Fatal(err)
	}
	if generated.Text != "重摇出来的一段前情提要" ||
		!strings.Contains(string(generated.Usage), `"completion_tokens":6`) {
		t.Fatalf("产出该带上游回的正文与 usage：%+v", generated)
	}
	if generated.Provider != "stub" || generated.Model != "m" {
		t.Fatalf("生效渠道 / 模型 = %s / %s", generated.Provider, generated.Model)
	}

	_, sent := compactMessages(t, body)
	// 材料是各段孩子的**轻抬头 + 正文**（不是那段对话原文）
	for _, want := range []string{
		"【第 1–2 条（1 块）】",
		"【第 3–4 条（1 块）】",
		dummyReply, // 两条孩子当初就是 dummy 压出来的正文
		"不是对话原文",   // mergeHeader 把口气说清
	} {
		if !strings.Contains(sent, want) {
			t.Fatalf("合并级的材料里该有 %q：%s", want, sent)
		}
	}
	if strings.Contains(sent, "第一句") || strings.Contains(sent, "<state>") {
		t.Fatalf("合并级材料不该发对话原文 / 状态块：%s", sent)
	}

	// 不落库：行数不变
	if after := h.summaries(t); len(after) != len(rows) {
		t.Fatalf("重摇不落库：%d → %d 行", len(rows), len(after))
	}
}

// 策略抬头两跳：A B C D E F G 压成 AB/CD/EF+G → 再压 2 块 ⇒ 并 AB+CD（AD）；
// 再压 ⇒ EF 是一坨、G 不是坨 ⇒ 凑不齐 2 坨 ⇒ 报无可压缩。
func TestStrategyMergesTopLevelSummariesPyramid(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	for _, text := range []string{"A", "B", "C", "D", "E", "F", "G"} {
		h.turn(t, text)
	}
	ctx := context.Background()
	// 七块：已闭合 [1,2]…[11,12]，开着 [13,14]。先压成 AB/CD/EF+G。
	ab, err := h.service.Compact(ctx, h.session, Request{Blocks: 2})
	if err != nil {
		t.Fatal(err)
	}
	cd, err := h.service.Compact(ctx, h.session, Request{Blocks: 2})
	if err != nil {
		t.Fatal(err)
	}
	ef, err := h.service.Compact(ctx, h.session, Request{Blocks: 2})
	if err != nil {
		t.Fatal(err)
	}
	if ab.FromIdx != 1 || ab.ToIdx != 4 || ab.Merged {
		t.Fatalf("AB 该是消息级 1–4：%+v", ab)
	}
	if ef.FromIdx != 9 || ef.ToIdx != 12 || ef.Merged {
		t.Fatalf("EF 该是消息级 9–12：%+v", ef)
	}
	messages := h.messages(t)
	tops := map[string]bool{}
	for _, row := range h.summaries(t) {
		if row.ParentSummaryID == nil {
			tops[row.ID] = true
		}
	}
	for _, id := range []string{ab.SummaryID, cd.SummaryID, ef.SummaryID} {
		if !tops[id] {
			t.Fatalf("孩子 %s 该是顶层：%v", id, tops)
		}
	}

	// 第一跳：底层只剩开着的那块 ⇒ 并最老的连续两坨 AB+CD
	ad, err := h.service.Compact(ctx, h.session, Request{Blocks: 2})
	if err != nil {
		t.Fatal(err)
	}
	if ad.FromIdx != 1 || ad.ToIdx != 8 || !ad.Merged {
		t.Fatalf("AD 该是合并级 1–8：%+v", ad)
	}
	rows := h.summaries(t)
	parent := findSummary(t, rows, ad.SummaryID)
	if len(parent.SourceIDs) != 2 || parent.SourceIDs[0] != ab.SummaryID || parent.SourceIDs[1] != cd.SummaryID {
		t.Fatalf("AD 的 source_ids 该是 AB+CD：%+v", parent.SourceIDs)
	}
	if parent.BeginMessageID == nil || *parent.BeginMessageID != messages[0].ID ||
		parent.EndMessageID == nil || *parent.EndMessageID != messages[7].ID {
		t.Fatalf("AD 的两端该是第 1 条 → 第 8 条：%+v", parent)
	}
	for _, childID := range []string{ab.SummaryID, cd.SummaryID} {
		child := findSummary(t, rows, childID)
		if child.ParentSummaryID == nil || *child.ParentSummaryID != ad.SummaryID {
			t.Fatalf("孩子 %s 该指向 AD：%+v", childID, child.ParentSummaryID)
		}
	}
	got := h.turns.Status(h.sessionID).Compact
	if got == nil || got.State != "done" || got.FromIdx != 1 || got.ToIdx != 8 || !got.Merged || got.Compacted != int(parent.Blocks) {
		t.Fatalf("turn 收尾该带区间 1–8 与合并位：%+v", got)
	}

	// 第二跳：底层只剩开着的那块（G 在上面，不整块可压）⇒ 看摘要层。
	// 顶层剩下 AD（1–8）+ EF（9–12）：相邻但跨层（AD 是 level-2、EF 是 level-1）⇒ 不凑；
	// G 只是开着块上的一条单消息、不是坨 ⇒ 凑不齐 2 坨 ⇒ 无可压缩。
	before := len(h.summaries(t))
	if _, err := h.service.Compact(ctx, h.session, Request{Blocks: 2}); err == nil ||
		!strings.Contains(err.Error(), "无可压缩") {
		t.Fatalf("跨层 + G 不是坨 ⇒ 该报无可压缩：%v", err)
	}
	if after := len(h.summaries(t)); after != before {
		t.Fatalf("失败不许落库：%d → %d", before, after)
	}
}

// 查表那一行：model_route 有 responses 行 ⇒ 这一发走 /responses，正文从 output_text 来；
// 无行 ⇒ 还是 /chat/completions（零行为变化）。
func TestCompactRoutesByModelRouteTable(t *testing.T) {
	var path string
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(path, "/responses") {
			_, _ = w.Write([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"一段前情提要"}]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"一段前情提要"}}]}`))
	}))
	defer stub.Close()

	providersJSON := mustJSON(t, `{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)

	// 有行 ⇒ /responses。
	h := newHarness(t, config.AgentsConfig{})
	if err := config.SaveJSON(h.paths.Config("providers.json"), providersJSON); err != nil {
		t.Fatal(err)
	}
	if err := h.store.ReplaceModelRoutes("stub", map[string]string{"m": "openai-responses"}, 7); err != nil {
		t.Fatal(err)
	}
	h.session.Provider, h.session.Model = "stub", "m"
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	result, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/responses" {
		t.Fatalf("有 responses 行该走 /responses：path = %q", path)
	}
	if !strings.Contains(result.Text, "一段前情提要") {
		t.Fatalf("正文该从 output_text 来：%q", result.Text)
	}

	// 无行 ⇒ 还是 /chat/completions。
	g := newHarness(t, config.AgentsConfig{})
	if err := config.SaveJSON(g.paths.Config("providers.json"), providersJSON); err != nil {
		t.Fatal(err)
	}
	g.session.Provider, g.session.Model = "stub", "m"
	g.turn(t, "第一句")
	g.turn(t, "第二句")
	if _, err := g.service.Compact(context.Background(), g.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	if path != "/chat/completions" {
		t.Fatalf("无行该还是 /chat/completions：path = %q", path)
	}
}

// ── RP 版压缩模板：内容契约 + 与真实材料抬头对齐 ────────────────────────────

// 提示词里写着「看到某个抬头就按某种方式处理」，而抬头原文住在 `materialHeader` /
// `mergeHeader` 里。两边一分岔就没人会发现：模型照着提示词找不到那个抬头，
// 于是把"各段已有梗概"当成对话原文来压 —— 产出看起来正常，实际是把梗概又抄了一遍。
//
// 这条把两者的字面**绑在一起**。改抬头名是个正当的改动，但改了就得回来改提示词。
func TestCompactRPPromptKnowsTheRealMaterialHeaders(t *testing.T) {
	segment, ok := config.BuiltinSegmentByID(config.CompactRPTemplateSegmentID)
	if !ok {
		t.Fatalf("内置段库里没有 %q", config.CompactRPTemplateSegmentID)
	}
	// 抬头在材料里是「【…】」，提示词里引用的也是这一对，所以直接比括号里的那截。
	for _, header := range []string{materialHeader, mergeHeader} {
		name := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(header), "【"), "】")
		if name == strings.TrimSpace(header) {
			t.Fatalf("抬头格式变了（不是【…】）：%q", header)
		}
		// 提示词里引的是抬头的前缀（后面可能接「…」），比前 8 个字就够认出来
		prefix := []rune(name)
		if len(prefix) > 8 {
			prefix = prefix[:8]
		}
		if !strings.Contains(segment.Text, string(prefix)) {
			t.Fatalf("RP 版模板没提这个抬头：%q（抬头的部分：%q）\n"+
				"模型照着提示词找不到它，就会把梗概当原文重抄一遍。", name, string(prefix))
		}
	}
}

// RP 版该比通用版多出来的东西（这些都是 RP 特有的，通用版不必有）。
//
// 不是为了"越长越好"：每一条都对应一种**下一段会写错**的具体失败。
func TestCompactRPPromptCoversRoleplaySpecifics(t *testing.T) {
	segment, ok := config.BuiltinSegmentByID(config.CompactRPTemplateSegmentID)
	if !ok {
		t.Fatal("内置段库里没有 RP 版")
	}
	text := segment.Text
	checks := []struct{ want, why string }{
		{"停在哪", "不写停点 ⇒ 下一段要么跳回去要么把最后一段重演一遍"},
		{"第二人称", "RP 的旁白用「你」称呼玩家；梗概换了人称，接上去就会文风断裂"},
		{"合并", "材料可能是「各段已有梗概」而不是原文 —— 不说清就会把梗概并列抄一遍"},
		{"已经消耗掉的", "用掉的资源/受的伤/失去的信任若在梗概里消失，下一段会当成还在"},
		{"替玩家决定", "摘要替玩家做了决定，等于把玩家的选择权偷走了"},
		{"<state>", "状态由程序现算，写进梗概就是过期的第二份事实"},
	}
	for _, check := range checks {
		if !strings.Contains(text, check.want) {
			t.Errorf("RP 版模板少了 %q —— %s", check.want, check.why)
		}
	}
	// 通用版的招牌句不该出现（出现了说明是抄的通用版）
	if strings.Contains(text, "你是Compactor") {
		t.Error("RP 版里混进了通用版的开头")
	}
}

// waitAdvanced：等一个高级作业收尾（进程内状态；测试每 5ms 看一次）。
func waitAdvanced(t *testing.T, h *harness, id string) AdvancedJob {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		job, err := h.service.AdvancedJobStatus(h.sessionID, id)
		if err != nil {
			t.Fatal(err)
		}
		if job.State != "running" {
			return job
		}
	}
	t.Fatal("高级压缩作业没有在 2s 内收尾")
	return AdvancedJob{}
}

// 高级压缩第一版：按 step_blocks 切 chunk、并发生成、最后一批单事务落库。
func TestAdvancedCompactChunksAndCommitsBatch(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	recorder := &notifierRecorder{events: make(chan string, 1)}
	h.service.Notifier = recorder
	for i := 0; i < 6; i++ {
		h.turn(t, "第 "+strconv.Itoa(i+1)+" 轮")
	}
	// 6 块：第 6 块是开着的；1–10 条 = 前 5 块。
	preview, err := h.service.PreviewAdvanced(h.session, AdvancedRequest{
		BeginIdx: 1, EndIdx: 10, StepBlocks: 2, Concurrency: 2, MaxAttempts: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if preview.TotalRequests != 3 || preview.TotalBlocks != 5 || len(preview.Chunks) != 3 {
		t.Fatalf("计划不对：%+v", preview)
	}
	want := [][2]int{{1, 4}, {5, 8}, {9, 10}}
	for i, chunk := range preview.Chunks {
		if chunk.FromIdx != want[i][0] || chunk.ToIdx != want[i][1] {
			t.Fatalf("第 %d chunk = %d–%d，想要 %v", i, chunk.FromIdx, chunk.ToIdx, want[i])
		}
	}
	job, err := h.service.StartAdvanced(h.session, AdvancedRequest{
		BeginIdx: 1, EndIdx: 10, StepBlocks: 2, Concurrency: 2, MaxAttempts: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := waitAdvanced(t, h, job.ID)
	if done.State != "done" {
		t.Fatalf("高级压缩该完成：%+v", done)
	}
	if sessionID := <-recorder.events; sessionID != h.sessionID {
		t.Fatalf("高级压缩通知的会话 id = %q", sessionID)
	}
	if len(h.summaries(t)) != 3 {
		t.Fatalf("三块应该落三行摘要：%+v", h.summaries(t))
	}
	after := h.messages(t)
	for index := 0; index < 10; index++ {
		if after[index].SummaryID == nil {
			t.Fatalf("第 %d 条没被盖住：高级压缩留下了洞", index+1)
		}
	}
	if after[10].SummaryID != nil || after[11].SummaryID != nil {
		t.Fatal("开着的最后一块不该被盖")
	}
}

// 修洞：先制造 1–4 与 9–10 两段摘要，5–8 是空洞；修洞只压 5–8，
// 完成后三段首尾相接，不留洞。
func TestRepairHolesFillsOnlyGaps(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	for i := 0; i < 6; i++ {
		h.turn(t, "第 "+strconv.Itoa(i+1)+" 轮")
	}
	// 先压 1–4（两块）与 9–10（最后一块的前一块）⇒ 5–8 空洞。
	if _, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: 1, EndIdx: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: 9, EndIdx: 10}); err != nil {
		t.Fatal(err)
	}
	preview, err := h.service.PreviewAdvanced(h.session, AdvancedRequest{Repair: true, StepBlocks: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Holes) != 1 || preview.Holes[0].FromIdx != 5 || preview.Holes[0].ToIdx != 8 {
		t.Fatalf("空洞应只有 5–8：%+v", preview.Holes)
	}
	if preview.TotalRequests != 2 || len(preview.Chunks) != 2 {
		t.Fatalf("5–8 应切成两个块 chunk：%+v", preview.Chunks)
	}
	job, err := h.service.StartAdvanced(h.session, AdvancedRequest{Repair: true, StepBlocks: 1})
	if err != nil {
		t.Fatal(err)
	}
	done := waitAdvanced(t, h, job.ID)
	if done.State != "done" {
		t.Fatalf("修洞该完成：%+v", done)
	}
	for index := 0; index < 10; index++ {
		if h.messages(t)[index].SummaryID == nil {
			t.Fatalf("修洞后第 %d 条仍有洞", index+1)
		}
	}
	if len(h.summaries(t)) != 4 { // 原有两条 + 修洞两条
		t.Fatalf("摘要数不对：%+v", h.summaries(t))
	}
}

func TestMaterialOfIncludesToolCalls(t *testing.T) {
	got := materialOf([]model.Message{{
		Role: model.RoleAssistant, Content: "",
		Tools: []model.MessageTool{{
			Source: "client", ToolName: "web_search",
			Queries: []string{"xAI news"},
			Sources: []model.MessageToolSource{{URL: "https://example.com/a"}},
			Result:  "结果正文",
		}},
	}}, []string{""})
	for _, want := range []string{"[工具 web_search", "client", "xAI news", "结果正文", "https://example.com/a"} {
		if !strings.Contains(got, want) {
			t.Fatalf("材料没有 %q：%s", want, got)
		}
	}
}

func TestStrategySpanStopsAtCoveredBlock(t *testing.T) {
	covered := "covered"
	messages := make([]model.Message, 10)
	for index := range messages {
		messages[index] = model.Message{ID: "m" + strconv.Itoa(index), Role: model.RoleUser}
		if index%2 == 1 {
			messages[index].Role = model.RoleAssistant
		}
	}
	messages[2].SummaryID = &covered
	messages[3].SummaryID = &covered
	got, err := strategySpan(messages, nil, blocks.Split(messages), 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Begin != 0 || got.End != 1 || got.Blocks != 1 {
		t.Fatalf("策略不能跨已覆盖块，实际 span=%+v", got)
	}
}

func TestCompactRejectsMessageEditedDuringGeneration(t *testing.T) {
	var h *harness
	handlerErr := make(chan error, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		messages, err := h.store.ListMessages(h.sessionID)
		if err != nil {
			handlerErr <- err
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if _, err := h.store.UpdateMessage(h.sessionID, messages[0].ID, store.MessageEdit{Content: new("生成期间被改过")}); err != nil {
			handlerErr <- err
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"摘要"}}]}`))
	}))
	defer stub.Close()
	h = newHarness(t, config.AgentsConfig{})
	if err := config.SaveJSON(h.paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	h.session.Provider, h.session.Model = "stub", "m"
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err == nil {
		t.Fatal("生成期间消息正文变化后该拒绝提交")
	}
	select {
	case err := <-handlerErr:
		t.Fatal(err)
	default:
	}
	if len(h.summaries(t)) != 0 {
		t.Fatal("来源变化失败不许留下摘要")
	}
}

func TestCompactRejectsMergeSourceEditedDuringGeneration(t *testing.T) {
	var h *harness
	var childID string
	handlerErr := make(chan error, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if childID != "" {
			messages, err := h.store.ListMessages(h.sessionID)
			if err != nil {
				handlerErr <- err
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if _, err := h.store.UpdateMessage(h.sessionID, messages[0].ID, store.MessageEdit{Content: new("生成期间区间消息被改过")}); err != nil {
				handlerErr <- err
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"父摘要"}}]}`))
	}))
	defer stub.Close()
	h = newHarness(t, config.AgentsConfig{})
	if err := config.SaveJSON(h.paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	h.session.Provider, h.session.Model = "stub", "m"
	h.turn(t, "第一句")
	h.turn(t, "第二句")
	h.turn(t, "第三句")
	first, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Compact(context.Background(), h.session, Request{Blocks: 1}); err != nil {
		t.Fatal(err)
	}
	childID = first.SummaryID
	if _, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: 1, EndIdx: 4}); err == nil {
		t.Fatal("生成期间区间消息变化后该拒绝提交")
	}
	select {
	case err := <-handlerErr:
		t.Fatal(err)
	default:
	}
	if len(h.summaries(t)) != 2 {
		t.Fatal("合并来源变化失败不许留下父摘要")
	}
	child := findSummary(t, h.summaries(t), childID)
	if child.Text != first.Text || !child.Dirty {
		t.Fatalf("区间消息变化应只翻转子摘要 dirty、不改变正文：%+v", child)
	}
}

func TestAdvancedRetryKeepsPreparedRequestAndRejectsChangedState(t *testing.T) {
	agent := config.Agent{ID: "compact-agent", Name: "原人格", Abilities: map[string]config.AbilityToggle{
		abilities.Compact: {Prompt: new("用 {{char}} 的压缩提示词")},
	}}
	h := newHarness(t, config.AgentsConfig{Agents: []config.Agent{agent}})
	for _, text := range []string{"旧轮", "第一段", "第二段", "开放段"} {
		h.turn(t, text)
	}
	firstID := h.messages(t)[0].ID
	if _, err := h.store.UpdateMessage(h.sessionID, firstID, store.MessageEdit{
		Content: new("旧轮\n<state>先前状态 = 初值</state>"),
	}); err != nil {
		t.Fatal(err)
	}

	bodies := make(chan []byte, 8)
	mutation := make(chan error, 1)
	useAdvancedStub(t, h, func(body []byte) string {
		if len(bodies) == 0 {
			_, mutationErr := h.store.UpdateMessage(h.sessionID, firstID, store.MessageEdit{
				Content: new("旧轮\n<state>先前状态 = 已变化</state>"),
			})
			if mutationErr == nil {
				agent.Name = "修改后的人格"
				mutationErr = config.SaveJSON(h.paths.Config("agents.json"), config.AgentsConfig{Agents: []config.Agent{agent}})
			}
			mutation <- mutationErr
			bodies <- body
			return "" // The first call's empty summary forces a chunk retry.
		}
		bodies <- body
		return "生成的摘要"
	})
	job, err := h.service.StartAdvanced(h.session, AdvancedRequest{
		BeginIdx: 3, EndIdx: 6, StepBlocks: 1, Concurrency: 1, MaxAttempts: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := waitAdvanced(t, h, job.ID)
	select {
	case mutationErr := <-mutation:
		if mutationErr != nil {
			t.Fatal(mutationErr)
		}
	default:
		t.Fatal("没有收到上游请求")
	}
	if done.State != "failed" || !strings.Contains(done.Error, "消息材料已变化") {
		t.Fatalf("修改段首状态来源后应拒绝整批提交：%+v", done)
	}
	if len(bodies) != 3 || len(h.summaries(t)) != 0 {
		t.Fatalf("应发三次请求并回滚整批：请求数 %d，作业 %+v", len(bodies), done)
	}
	firstSystem, firstMaterial := compactMessages(t, <-bodies)
	retrySystem, retryMaterial := compactMessages(t, <-bodies)
	lastSystem, lastMaterial := compactMessages(t, <-bodies)
	if firstSystem != retrySystem || firstMaterial != retryMaterial || firstSystem != lastSystem {
		t.Fatal("重试及后续分段应继续使用受理时的配置和材料")
	}
	if !strings.Contains(firstSystem, "原人格") || !strings.Contains(firstMaterial, "先前状态 = 初值") ||
		!strings.Contains(lastMaterial, "先前状态 = 初值") || !strings.Contains(lastMaterial, "第二段") {
		t.Fatalf("分段应保留受理时的模板和段首状态：%q / %q / %q", firstSystem, firstMaterial, lastMaterial)
	}
	_, firstAfter, _ := strings.Cut(firstMaterial, stateAfterHeader)
	lastBefore, _, _ := strings.Cut(lastMaterial, "\n\n用户：")
	if strings.TrimSpace(firstAfter) == "" || !strings.Contains(lastBefore, strings.TrimSpace(firstAfter)) {
		t.Fatalf("相邻分段必须共享边界状态：%q / %q", firstAfter, lastBefore)
	}
}

func TestAdvancedRepairTracksSummarySourcesAndIgnoresTailAppend(t *testing.T) {
	for _, change := range []string{"tail", "summary"} {
		t.Run(change, func(t *testing.T) {
			h := newHarness(t, config.AgentsConfig{})
			for _, text := range []string{"左界", "空洞", "右界", "开放段"} {
				h.turn(t, text)
			}
			var rightID string
			for _, from := range []int{1, 5} {
				result, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: from, EndIdx: from + 1})
				if err != nil {
					t.Fatal(err)
				}
				rightID = result.SummaryID
			}
			messages := h.messages(t)
			mutation := make(chan error, 1)
			useAdvancedStub(t, h, func(_ []byte) string {
				var mutationErr error
				if change == "tail" {
					_, mutationErr = h.store.InsertMessage(model.Message{
						ID: messages[len(messages)-1].ID + "z", SessionID: h.sessionID, Role: model.RoleUser,
						Content: "无关的新消息\n<state>末尾变量 = 有值</state>",
					})
				} else {
					_, mutationErr = h.store.UpdateSummaryText(h.sessionID, rightID, store.SummaryEdit{Text: new("右界新正文")})
				}
				mutation <- mutationErr
				return "空洞的摘要"
			})
			job, err := h.service.StartAdvanced(h.session, AdvancedRequest{Repair: true, MaxAttempts: 1})
			if err != nil {
				t.Fatal(err)
			}
			done := waitAdvanced(t, h, job.ID)
			select {
			case mutationErr := <-mutation:
				if mutationErr != nil {
					t.Fatal(mutationErr)
				}
			default:
				t.Fatal("没有收到上游请求")
			}
			if change == "tail" {
				if done.State != "done" || len(h.summaries(t)) != 3 {
					t.Fatalf("追加无关消息不应阻止修洞：%+v", done)
				}
			} else if done.State != "failed" || !strings.Contains(done.Error, "修洞边界摘要已变化") || len(h.summaries(t)) != 2 {
				t.Fatalf("修洞边界摘要修改后应拒绝提交：%+v", done)
			}
		})
	}
}

func useAdvancedStub(t *testing.T, h *harness, respond func([]byte) string) {
	t.Helper()
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":`+strconv.Quote(respond(body))+`}}]}`)
	}))
	t.Cleanup(stub.Close)
	if err := config.SaveJSON(h.paths.Config("providers.json"), mustJSON(t,
		`{"providers":[{"id":"stub","vendor":"custom","base_url":"`+stub.URL+`","identity":"bare"}]}`)); err != nil {
		t.Fatal(err)
	}
	h.session.Provider, h.session.Model = "stub", "m"
}

func TestSummaryCandidateVersionTracksPriorStateAndChildText(t *testing.T) {
	h := newHarness(t, config.AgentsConfig{})
	for _, text := range []string{"更早的对话", "第一个孩子", "第二个孩子", "开放段"} {
		h.turn(t, text)
	}
	var childID string
	for _, from := range []int{3, 5} {
		child, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: from, EndIdx: from + 1})
		if err != nil {
			t.Fatal(err)
		}
		childID = child.SummaryID
	}
	parent, err := h.service.Compact(context.Background(), h.session, Request{BeginIdx: 3, EndIdx: 6})
	if err != nil {
		t.Fatal(err)
	}
	base := func() (model.Summary, store.SummaryMaterialVersion) {
		t.Helper()
		summary, token, err := h.store.SummaryRerollBase(h.sessionID, parent.SummaryID)
		if err != nil {
			t.Fatal(err)
		}
		return summary, token
	}
	original, originalToken := base()
	generated, err := h.service.RegenerateSummary(context.Background(), h.session, parent.SummaryID)
	if err != nil {
		t.Fatal(err)
	}
	if originalToken == (store.SummaryMaterialVersion{}) || generated.MaterialVersion != originalToken {
		t.Fatal("原候选和新候选应标记同一份已读取材料")
	}
	version := original
	version.Text, version.Dirty = "切换后的候选", generated.Dirty
	if err := h.store.ReplaceSummaryCandidate(version, generated.MaterialVersion); err != nil {
		t.Fatal(err)
	}
	switched, afterSwitch := base()
	if switched.Dirty || afterSwitch != originalToken {
		t.Fatal("切换目标自身的正文不能改变材料版本")
	}
	if _, err := h.store.UpdateMessage(h.sessionID, h.messages(t)[0].ID, store.MessageEdit{
		Content: new("更早的对话\n<state>新键 = 新值</state>"),
	}); err != nil {
		t.Fatal(err)
	}
	_, afterPriorState := base()
	if afterPriorState == originalToken {
		t.Fatal("更早的消息可改变注入状态，材料版本必须变化")
	}
	if err := h.store.ReplaceSummaryCandidate(original, originalToken); err != nil {
		t.Fatal(err)
	}
	applied, _ := base()
	if !applied.Dirty || applied.Text != original.Text {
		t.Fatalf("旧候选仍可切换，但必须标脏：%+v", applied)
	}
	if _, err := h.store.UpdateSummaryText(h.sessionID, childID, store.SummaryEdit{Text: new("改过的孩子")}); err != nil {
		t.Fatal(err)
	}
	_, afterChildEdit := base()
	if afterChildEdit == afterPriorState {
		t.Fatal("孩子正文变化必须更新材料版本")
	}
}
