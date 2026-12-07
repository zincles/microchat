package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"microchat/internal/abilities"
	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/state"
	"microchat/internal/store"
	"microchat/internal/task"
	"microchat/internal/title"
	"microchat/internal/turn"
)

// providersLastPayload / payloadURL：透一下 providers.LastSent（chat 测只断言 URL 后缀）。
func providersLastPayload() (providers.LastPayload, bool) { return providers.LastSent() }
func payloadURL(payload providers.LastPayload) string     { return payload.URL }

// harness：一条会话 + 一份 providers.json + 三个登记表（真的走 Accept / run 这条路）。
type harness struct {
	service   *Service
	store     *store.Store
	turns     *turn.Registry
	tasks     *task.Registry
	session   model.Session
	configDir string
}

func newHarness(t *testing.T, providersConfig config.ProvidersConfig, sessionProvider, sessionModel string) *harness {
	t.Helper()
	dir := t.TempDir()
	if err := config.SaveJSON(dir+"/providers.json", providersConfig); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir + "/microchat.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	session, err := st.CreateSession(sessionProvider, sessionModel, "", "")
	if err != nil {
		t.Fatal(err)
	}
	turns, tasks := turn.NewRegistry(), task.NewRegistry()
	paths := config.Paths{ConfigDir: dir, DataDir: dir}
	return &harness{
		service: New(st, paths, turns, tasks), store: st, turns: turns, tasks: tasks,
		session: session, configDir: dir,
	}
}

func dummyProviders() config.ProvidersConfig {
	return config.ProvidersConfig{Providers: []config.Provider{{ID: "dummy", Vendor: "dummy"}}}
}

// waitPhase：等到这一轮进到某一档（生成在后台跑，测试得等）。
func (h *harness) waitPhase(t *testing.T, phases ...turn.Phase) turn.Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		status := h.turns.Status(h.session.ID)
		for _, phase := range phases {
			if status.Phase == phase {
				return status
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等不到这些状态：%v（现在是 %+v）", phases, h.turns.Status(h.session.ID))
	return turn.Status{}
}

// 帮手：等这一轮结束、把消息取回来。
func (h *harness) settle(t *testing.T) []model.Message {
	t.Helper()
	h.waitPhase(t, turn.PhaseIdle, turn.PhaseError)
	messages, err := h.store.ListMessages(h.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	return messages
}

// turnTask：面板上最近的那条生成任务（等它收尾 —— 收尾是后台那一轮退出时才写的）。
//
// 注意：按停之后 turn 那一栏会**立刻**变 idle（登记表被摘了），但 goroutine 还没退出 ⇒
// "取消"是稍后才写上去的。所以这里要等，不能立刻断言。
func (h *harness) turnTask(t *testing.T) task.Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, record := range h.tasks.Board().Tasks {
			if record.Kind == task.KindTurn && !record.Running() {
				return record
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("生成任务一直没收尾（僵尸条目）")
	return task.Record{}
}

func TestInvalidAgentsConfigRejectsChatOperations(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "malformed", body: `{"agents": [`},
		{name: "missing segment", body: `{"agents":[{"id":"default","segments":["missing"]}]}`},
		{name: "unknown ability", body: `{"agents":[{"id":"default","abilities":{"unknown":{}}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, dummyProviders(), "dummy", "dummy")
			writeChatConfig(t, h.configDir, config.ChatConfig{AutoCompact: true, CompactTriggerTokens: new(1)})
			if err := os.WriteFile(h.configDir+"/agents.json", []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			wantConfigError := func(err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), "agents.json") {
					t.Fatalf("expected agents.json error, got %v", err)
				}
			}
			_, err := h.service.Accept(h.session, "不应入库")
			wantConfigError(err)
			if messages, err := h.store.ListMessages(h.session.ID); err != nil || len(messages) != 0 {
				t.Fatalf("rejected Accept wrote messages: %+v, %v", messages, err)
			}
			if status := h.service.Status(h.session.ID); status.Phase != turn.PhaseIdle {
				t.Fatalf("rejected Accept registered a turn: %+v", status)
			}
			_, err = h.service.PreviewWire(h.session, "预演")
			wantConfigError(err)
			seedMessages(t, h.store, h.session.ID, 1, 20)
			_, err = h.service.Resend(h.session)
			wantConfigError(err)
			_, err = h.service.PreviewHistoryWire(h.session)
			wantConfigError(err)
			_, _, err = h.service.Outgoing(h.session)
			wantConfigError(err)
			_, err = h.service.ContextUsage(h.session)
			wantConfigError(err)
			_, err = h.service.RerollMessages(h.session)
			wantConfigError(err)
			_, err = h.service.Regenerate(h.session)
			wantConfigError(err)
			_, _, err = h.service.EffectiveSystemPrompt(h.session)
			wantConfigError(err)
			_, err = h.service.MacroValues(h.session)
			wantConfigError(err)
			graph := mustFlow(t, json.RawMessage(`{"version":1,"nodes":[
				{"id":"in","type":"input","position":{"x":0,"y":0},"data":{}},
				{"id":"out","type":"output","position":{"x":1,"y":0},"data":{}}
			],"edges":[{"id":"e1","source":"in","sourceHandle":"out","target":"out","targetHandle":"text"}]}`))
			_, err = h.service.TestFlow(context.Background(), config.Agent{Kind: "flow", Flow: graph}, "预演", "dummy", "dummy")
			wantConfigError(err)
			compactor := &fakeCompactor{}
			h.service.Compactor = compactor
			h.service.MaybeAutoCompact(h.session)
			if len(compactor.calls) != 0 {
				t.Fatalf("invalid config triggered compaction: %v", compactor.calls)
			}
		})
	}
}

type candidateOwnerFunc func(string)

func (f candidateOwnerFunc) ClearMessages(sessionID string) { f(sessionID) }

func TestAcceptUsesValidatedConfigSnapshot(t *testing.T) {
	stub := newLocalSSEStub(t, 200, `data: {"choices":[{"delta":{"content":"好"}}]}`+"\n\n"+"data: [DONE]\n\n")
	h := newHarness(t, config.ProvidersConfig{Providers: []config.Provider{{
		ID: "stub", Vendor: "custom", BaseURL: stub.URL,
	}}}, "stub", "model")
	h.session.AgentID = "snapshot-agent"
	agents := config.AgentsConfig{Agents: []config.Agent{{
		ID: h.session.AgentID, Name: "原角色", SystemPrompt: "快照 {{char}} {{user}}",
	}}}
	if err := config.SaveJSON(h.configDir+"/agents.json", agents); err != nil {
		t.Fatal(err)
	}
	prefs := config.DefaultPrefs()
	prefs.UserName = "原用户"
	if err := config.SaveJSON(h.configDir+"/prefs.json", prefs); err != nil {
		t.Fatal(err)
	}
	// ClearMessages runs after validation and before outbound assembly.
	h.service.Candidates = candidateOwnerFunc(func(string) {
		for _, name := range []string{"config.json", "agents.json", "providers.json", "prefs.json"} {
			if err := os.WriteFile(h.configDir+"/"+name, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	})
	if _, err := h.service.Accept(h.session, "问一句"); err != nil {
		t.Fatal(err)
	}
	if messages := h.settle(t); len(messages) != 2 || messages[1].Content != "好" {
		t.Fatalf("expected reply using validated snapshot, got %+v", messages)
	}
	payload, ok := providersLastPayload()
	if !ok || !strings.Contains(string(payload.Body), "快照 原角色 原用户") {
		t.Fatalf("expected original agent and macro values, got %s", payload.Body)
	}
	if _, err := h.service.PreviewWire(h.session, "下一句"); err == nil {
		t.Fatal("the next operation must read and reject newly corrupted files")
	}
}

// dummy 走完整条路：登记 → 落用户消息 → 首句标题 → 后台生成 → **整段拿到才落库**。
func TestAcceptRoundTripWithDummy(t *testing.T) {
	h := newHarness(t, dummyProviders(), "dummy", "dummy")
	accepted, err := h.service.Accept(h.session, "开个头\n第二行不该进标题")
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Backend != "dummy" || accepted.User == nil {
		t.Fatalf("回执 = %+v", accepted)
	}
	if accepted.Turn.Phase != model.PhasePending {
		t.Fatalf("受理那一刻该是 pending：%+v", accepted.Turn)
	}
	replyID := accepted.Turn.MessageID
	if replyID == nil || *replyID == "" {
		t.Fatal("受理时就该算好回复 id（那会儿还没进库）")
	}
	// 顺序就是 id：用户那句必须在回复前面
	if accepted.User.ID >= *replyID {
		t.Fatalf("用户消息该排在回复前面：%s / %s", accepted.User.ID, *replyID)
	}
	// 起标题**不在这儿**了：它是 title 能力的事（拿到回复之后由 title.Service 起）——
	// 这里只落用户那句（这套 harness 没接 title.Service，所以标题保持空着）
	reloaded, err := h.store.GetSession(h.session.ID)
	if err != nil || reloaded == nil {
		t.Fatalf("取会话失败：%v", err)
	}
	if reloaded.Title != "" {
		t.Fatalf("起标题归 title 能力管，这里不该动：%q", reloaded.Title)
	}
	// 生成中：库里**只有**用户那一句（回复整段拿到才 INSERT）
	if messages, _ := h.store.ListMessages(h.session.ID); len(messages) != 1 {
		t.Fatalf("生成中库里该只有用户那句：%+v", messages)
	}
	messages := h.settle(t)
	if len(messages) != 2 {
		t.Fatalf("该有一条回复了：%+v", messages)
	}
	if messages[1].ID != *replyID || messages[1].Role != model.RoleAssistant {
		t.Fatalf("回复该用受理时那个 id：%+v（受理时给的是 %s）", messages[1], *replyID)
	}
	if messages[1].Content != dummyReply {
		t.Fatalf("正文 = %q", messages[1].Content)
	}
	if messages[1].DurationMS == nil || *messages[1].DurationMS < 0 {
		t.Fatalf("该记下这一轮花了多久：%+v", messages[1])
	}
	if record := h.turnTask(t); record.Outcome != task.StateSucceeded {
		t.Fatalf("task 该是「成功」：%+v", record)
	}
}

// 接上 title 能力之后：**拿到回复之后**自动起一次（标题从此有名字）——
// 这是"能力挂在谁身上"那条线：chat 只负责调用，起名的事全在 title 包里。
func TestTurnTriggersAutoTitle(t *testing.T) {
	h := newHarness(t, dummyProviders(), "dummy", "dummy")
	h.service.Titles = title.New(h.store, config.Paths{ConfigDir: h.configDir, DataDir: h.configDir},
		h.tasks)
	if _, err := h.service.Accept(h.session, "帮我起个名字"); err != nil {
		t.Fatal(err)
	}
	h.settle(t)
	reloaded, err := h.store.GetSession(h.session.ID)
	if err != nil || reloaded == nil {
		t.Fatalf("取会话失败：%v", err)
	}
	// dummy 渠道吐的那句假标题（真渠道时就是模型给的那句话）
	if reloaded.Title != "（测试用假标题）" {
		t.Fatalf("拿到回复之后该自动起一次标题：%q", reloaded.Title)
	}
}

// 标题在**翻 idle 之前**就落库了 —— 客户端（TUI）只在收到 idle 时补拉一趟会话列表，
// 所以它看到 idle 的那一刻，名字必须已经拿得到。
//
// 为什么值得钉住这条顺序：这是**界面那一侧的前提**（`tui.loadSessionsQuiet` 那一趟只在 idle 跑）。
// 谁把 `Titles.Auto` 挪到 `Finish` 之后，这条就会红 —— 否则界面又会回到"第一条消息之后标题不出现、
// 发第二条才出现"（用户实跑抓到的那个 bug 的后端半边）。
func TestTitleLandsBeforeTheTurnGoesIdle(t *testing.T) {
	h := newHarness(t, dummyProviders(), "dummy", "dummy")
	// 标题那一次调用卡在假上游里：它没放行之前，这一轮不许说 idle
	arrived, release := make(chan struct{}, 1), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"慢标题"}}],"usage":{"total_tokens":1}}`))
	}))
	defer upstream.Close()
	// **先放行、再收摊**（defer 是后进先出）：上游收摊会等这一发请求跑完，
	// 而它正卡在 `<-release` 上 —— 顺序颠倒就是把自己锁死（中途 Fatal 也一样）。
	letGo := sync.OnceFunc(func() { close(release) })
	defer letGo()

	// 标题能力被 agent 覆盖到那条慢渠道（对话那一轮仍走本地的 dummy，不联网）
	if err := config.SaveJSON(h.configDir+"/providers.json", config.ProvidersConfig{
		Providers: []config.Provider{
			{ID: "dummy", Vendor: "dummy"},
			{ID: "slow", Vendor: "custom", BaseURL: upstream.URL, Identity: "bare"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveJSON(h.configDir+"/agents.json", config.AgentsConfig{
		Agents: []config.Agent{{ID: "慢标题", Abilities: map[string]config.AbilityToggle{
			abilities.Title: {Provider: new("slow"), Model: new("m"), ModelSource: "agent"},
		}}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.SetSessionAgent(h.session.ID, "慢标题"); err != nil {
		t.Fatal(err)
	}
	h.service.Titles = title.New(h.store, h.service.Paths, h.tasks)

	if _, err := h.service.Accept(h.session, "帮我起个名字"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("标题那一次调用一直没发出来（对话那一轮该早跑完了）")
	}
	// 标题还在路上 ⇒ 这一轮**还没**翻 idle（客户端此刻去拉列表是拿不到名字的）
	if phase := h.turns.Status(h.session.ID).Phase; phase == turn.PhaseIdle {
		t.Fatalf("标题还没落库就翻 idle 了：%v", phase)
	}
	letGo()
	h.waitPhase(t, turn.PhaseIdle, turn.PhaseError)
	reloaded, err := h.store.GetSession(h.session.ID)
	if err != nil || reloaded == nil {
		t.Fatalf("取会话失败：%v", err)
	}
	if reloaded.Title != "慢标题" {
		t.Fatalf("翻 idle 那一刻标题就该落库了（客户端一次刷新就拿到）：%q", reloaded.Title)
	}
}

// 同会话在跑时再受理 ⇒ **直接拒**（不排队），而且**一个字节都不多写**。
func TestSecondAcceptIsRefusedAndWritesNothing(t *testing.T) {
	h := newHarness(t, dummyProviders(), "dummy", "dummy")
	if _, err := h.service.Accept(h.session, "先来一句"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Accept(h.session, "插队的一句"); !errors.Is(err, turn.ErrBusy) {
		t.Fatalf("该回 ErrBusy：%v", err)
	}
	if messages, _ := h.store.ListMessages(h.session.ID); len(messages) != 1 {
		t.Fatalf("被拒的那一次不许写库：%+v", messages)
	}
	h.service.Stop(h.session.ID)
	h.settle(t)
}

// 中途按停 ⇒ 用户句 + 一条 status=canceled 的 assistant；task 记「取消」。
func TestStopKeepsCanceledMessage(t *testing.T) {
	h := newHarness(t, dummyProviders(), "dummy", "dummy")
	accepted, err := h.service.Accept(h.session, "这句会被打断")
	if err != nil {
		t.Fatal(err)
	}
	status := h.waitPhase(t, turn.PhaseStreaming)
	if status.Chars == 0 {
		t.Fatal("该已经开始吐字了（不然测的不是「打断生成中」）")
	}
	if !h.service.Stop(h.session.ID) {
		t.Fatal("在跑 ⇒ stop 该回 true")
	}
	if h.service.Stop(h.session.ID) {
		t.Fatal("幂等：没在跑 ⇒ false")
	}
	// 等后台真正收尾（Stop 会先摘 turn 登记，取消消息是后台随后落的）
	if record := h.turnTask(t); record.Outcome != task.StateCanceled || record.Error != "" {
		t.Fatalf("按停该记成「取消」且没有失败原因：%+v", record)
	}
	messages := h.settle(t)
	if len(messages) != 2 || messages[0].ID != accepted.User.ID ||
		messages[1].Status != model.MessageStatusCanceled {
		t.Fatalf("按停该留用户句 + canceled assistant：%+v", messages)
	}
	// 停完还能接着发（登记表摘干净了，没有僵尸在跑）
	if _, err := h.service.Accept(h.session, "接着聊"); err != nil {
		t.Fatalf("停完之后该能接着发：%v", err)
	}
	if messages := h.settle(t); len(messages) != 4 {
		t.Fatalf("该多出用户那句与回复：%+v", messages)
	}
}

func TestOutputLimitKeepsPartialReply(t *testing.T) {
	const delta = `{"type":"response.output_text.delta","output_index":0,"delta":"已经写出"}`
	const cutoff = `{"type":"response.incomplete","response":{"id":"resp_cut","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`
	const final = `{"type":"response.incomplete","response":{"id":"resp_cut","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","content":[{"type":"output_text","text":"已经写出半句"}]},{"type":"function_call","status":"incomplete","name":"lookup","arguments":"{"}],"usage":{"input_tokens":12,"output_tokens":20}}}`
	for _, tc := range []struct {
		name     string
		protocol providers.Protocol
		frames   []string
		json     string
		want     string
	}{
		{name: "只有增量", frames: []string{delta, cutoff}, want: "已经写出"},
		{name: "终帧补齐", frames: []string{delta, final}, want: "已经写出半句"},
		{name: "非流式覆盖", json: `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","content":[{"type":"output_text","text":"非流式半句"}]}]}`, want: "非流式半句"},
		{name: "Chat Completions", protocol: providers.ProtocolChatCompletion, frames: []string{`{"choices":[{"index":0,"delta":{"content":"补全半句"},"finish_reason":"length"}]}`, "[DONE]"}, want: "补全半句"},
		{name: "无正文", frames: []string{cutoff}},
		{name: "内容过滤", frames: []string{delta, `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"}}}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.json != "" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.json))
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, frame := range tc.frames {
					_, _ = w.Write([]byte("data: " + frame + "\n\n"))
				}
			}))
			defer upstream.Close()
			protocol := tc.protocol
			if protocol == "" {
				protocol = providers.ProtocolOpenAIResponse
			}
			h := newHarness(t, config.ProvidersConfig{Providers: []config.Provider{
				{ID: "fixture", Vendor: "custom", Protocol: string(protocol), BaseURL: upstream.URL},
			}}, "fixture", "gemini-fixture")
			if tc.json != "" {
				h.session.RequestOverrides = map[string]json.RawMessage{"stream": json.RawMessage(`false`)}
			}
			accepted, err := h.service.Accept(h.session, "写一段")
			if err != nil {
				t.Fatal(err)
			}
			messages := h.settle(t)
			if tc.want == "" {
				if status := h.turns.Status(h.session.ID); status.Phase != turn.PhaseError || len(messages) != 1 {
					t.Fatalf("应报错且不新增助手消息：%+v, %+v", status, messages)
				}
				return
			}
			if status := h.turns.Status(h.session.ID); status.Phase != turn.PhaseIdle || len(messages) != 2 {
				t.Fatalf("应保存截断回复并释放会话：%+v, %+v", status, messages)
			}
			m := messages[1]
			if accepted.Turn.MessageID == nil || m.ID != *accepted.Turn.MessageID || m.Content != tc.want || m.Status != model.MessageStatusTruncated || len(m.Tools) != 0 {
				t.Fatalf("截断消息归档错误：%+v", m)
			}
		})
	}
}

// 上游失败 ⇒ 回复**不落库**、turn 进 error 且**原因就在那儿**、task 的原因**单开字段**。
func TestFailureKeepsTheReasonAndWritesNothing(t *testing.T) {
	h := newHarness(t, deadProviders(), "dead", "some-model")
	if _, err := h.service.Accept(h.session, "这一轮一定失败"); err != nil {
		t.Fatal(err)
	}
	status := h.waitPhase(t, turn.PhaseError)
	if !strings.Contains(status.Error, "1") {
		t.Fatalf("失败原因该报出来（连不上哪个地址）：%q", status.Error)
	}
	if messages, _ := h.store.ListMessages(h.session.ID); len(messages) != 1 {
		t.Fatalf("失败的那一轮不许留下半条：%+v", messages)
	}
	record := h.turnTask(t)
	if record.Outcome != task.StateFailed || record.Error == "" {
		t.Fatalf("task 该记「失败」并把原因单开字段：%+v", record)
	}
	if strings.Contains(string(record.Outcome), record.Error) {
		t.Fatal("原因不许塞进状态字段")
	}
}

// 没配那个渠道 / 模型名为空 ⇒ **兜底话术**（不联网），别去打一个不存在的上游。
func TestMissingProviderFallsBack(t *testing.T) {
	h := newHarness(t, dummyProviders(), "ghost", "ghost-model")
	accepted, err := h.service.Accept(h.session, "没配模型也要有回话")
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Backend != "fallback" {
		t.Fatalf("该走兜底：%+v", accepted)
	}
	messages := h.settle(t)
	if len(messages) != 2 || messages[1].Content != fallbackReply {
		t.Fatalf("兜底 = %+v", messages)
	}
	if record := h.turnTask(t); record.Outcome != task.StateSucceeded {
		t.Fatalf("兜底不是失败：%+v", record)
	}
}

// deadProviders：指向一个没人听的端口 —— 连不上就是上游错。
func deadProviders() config.ProvidersConfig {
	return config.ProvidersConfig{Providers: []config.Provider{{
		ID: "dead", Vendor: "custom", BaseURL: "http://127.0.0.1:1/v1",
	}}}
}

// 思考：**流式动画**照旧（切它不影响），留档由渠道的 `store_reasoning` 决定。
func TestReasoningIsStoredWhenAsked(t *testing.T) {
	for _, storeReasoning := range []bool{true, false} {
		stub := newLocalSSEStub(t, 200,
			`data: {"choices":[{"delta":{"reasoning_content":"先想"}}]}`+"\n\n"+
				`data: {"choices":[{"delta":{"reasoning_content":"一下"}}]}`+"\n\n"+
				`data: {"choices":[{"delta":{"content":"答案是 42"}}]}`+"\n\n"+
				`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":2}}`+"\n\n"+
				"data: [DONE]\n\n")
		flag := storeReasoning
		h := newHarness(t, config.ProvidersConfig{Providers: []config.Provider{{
			ID: "stub", Vendor: "custom", BaseURL: stub.URL, StoreReasoning: &flag,
		}}}, "stub", "m")
		if _, err := h.service.Accept(h.session, "问一句"); err != nil {
			t.Fatal(err)
		}
		messages := h.settle(t)
		if len(messages) != 2 {
			t.Fatalf("该落一条回复：%+v", messages)
		}
		reply := messages[1]
		if reply.Content != "答案是 42" {
			t.Fatalf("正文 = %q", reply.Content)
		}
		if storeReasoning {
			if reply.Reasoning != "先想一下" || reply.ReasoningMS == nil {
				t.Fatalf("该把思考留档（连用时一起）：%+v", reply)
			}
		} else if reply.Reasoning != "" || reply.ReasoningMS != nil {
			t.Fatalf("关了留档就不该写思考：%+v", reply)
		}
		// 用量归一化后落库（缓存字段名那几种都归一了）
		if len(reply.Usage) == 0 || !strings.Contains(string(reply.Usage), `"prompt_tokens":9`) {
			t.Fatalf("该落归一化后的用量：%s", reply.Usage)
		}
	}
}

// newLocalSSEStub：一个本地的假上游（瞬时回帧，测试不用等）。
func newLocalSSEStub(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	var hits atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

// Accept 里那一行查表：往 store 先塞一行 model_route 再 Accept ⇒ 假上游看到的 URL 以 /responses 结尾
// （fake provider + last-payload 断言 protocol 进了 wire）。
func TestAcceptRoutesByModelRouteTable(t *testing.T) {
	var lastPath atomic.Value
	lastPath.Store("")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath.Store(r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(
			`data: {"type":"response.created","response":{"id":"r1"}}` + "\n\n" +
				`data: {"type":"response.output_text.delta","delta":"好"}` + "\n\n" +
				`data: {"type":"response.completed","response":{"status":"completed"}}` + "\n\n" +
				"data: [DONE]\n\n"))
	}))
	t.Cleanup(server.Close)
	h := newHarness(t, config.ProvidersConfig{Providers: []config.Provider{{
		ID: "ocgo", Vendor: "opencode-go", BaseURL: server.URL + "/v1",
	}}}, "ocgo", "gpt-5")
	if err := h.store.ReplaceModelRoutes("ocgo",
		map[string]string{"gpt-5": "openai-responses"}, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Accept(h.session, "问一句"); err != nil {
		t.Fatal(err)
	}
	messages := h.settle(t)
	if len(messages) != 2 || messages[1].Content != "好" {
		t.Fatalf("response 路该落正文：%+v", messages)
	}
	if path, _ := lastPath.Load().(string); path != "/v1/responses" {
		t.Fatalf("protocol 该进 wire（URL 以 /responses 结尾）：path = %q", path)
	}
	payload, ok := providersLastPayload()
	if !ok {
		t.Fatal("发过就该留档")
	}
	if !strings.HasSuffix(payloadURL(payload), "/responses") {
		t.Fatalf("last-payload 该是 /responses：%q", payloadURL(payload))
	}
}

// 用户 <state> 注入：落库前剔除（只 system prompt 与 assistant 的块算数）。
func TestAcceptStripsUserStateInjection(t *testing.T) {
	h := newHarness(t, dummyProviders(), "dummy", "dummy")
	accepted, err := h.service.Accept(h.session, "前往了家里。\n<state>\n位置=火星\n</state>")
	if err != nil {
		t.Fatal(err)
	}
	if accepted.User == nil {
		t.Fatal("回执里该有用户那句")
	}
	if got := accepted.User.Content; got != "前往了家里。" {
		t.Fatalf("用户注入的块该剔除再入库：%q", got)
	}
	messages, _ := h.store.ListMessages(h.session.ID)
	if len(messages) != 1 || messages[0].Content != "前往了家里。" {
		t.Fatalf("库里不该有用户的块：%+v", messages)
	}
	h.settle(t)
}

func TestLatestPromptSegmentsAreEphemeral(t *testing.T) {
	h := newHarness(t, dummyProviders(), "dummy", "dummy")
	agents := config.AgentsConfig{
		Segments: []config.Segment{
			{ID: "system-only", Text: "系统级追加"},
			{ID: "latest-only", Text: "只用于本轮的补充"},
		},
		Agents: []config.Agent{{
			ID: "latest-user-agent", Name: "最新用户测试", SystemPrompt: "基础提示词",
			Segments: []string{"system-only"}, LatestPromptSegments: []string{"latest-only"},
		}},
	}
	if err := config.SaveJSON(h.configDir+"/agents.json", agents); err != nil {
		t.Fatal(err)
	}
	session := h.session
	session.AgentID = "latest-user-agent"
	ids, err := store.MintOrderedIDs(3)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []model.Message{
		{ID: ids[0], SessionID: session.ID, Role: model.RoleUser, Content: "第一轮用户"},
		{ID: ids[1], SessionID: session.ID, Role: model.RoleAssistant, Content: "第一轮回复"},
	} {
		if _, err := h.store.InsertMessage(message); err != nil {
			t.Fatal(err)
		}
	}
	contentFor := func(outgoing []state.Outgoing, id string) (string, bool) {
		for _, item := range outgoing {
			if item.Type == "message" && item.MessageID != nil && *item.MessageID == id {
				return item.Content, true
			}
		}
		return "", false
	}
	outgoing, _, err := h.service.Outgoing(session)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := contentFor(outgoing, ids[0]); !ok || got != "第一轮用户\n\n只用于本轮的补充" {
		t.Fatalf("最新用户消息的请求内容 = %q, found=%v", got, ok)
	}
	stored, err := h.store.ListMessages(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 2 || stored[0].Content != "第一轮用户" {
		t.Fatalf("出站补充不能改存档：%+v", stored)
	}
	if _, err := h.store.InsertMessage(model.Message{ID: ids[2], SessionID: session.ID, Role: model.RoleUser, Content: "第二轮用户"}); err != nil {
		t.Fatal(err)
	}
	outgoing, _, err = h.service.Outgoing(session)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := contentFor(outgoing, ids[0]); !ok || got != "第一轮用户" {
		t.Fatalf("旧轮次不能继承临时补充：%q, found=%v", got, ok)
	}
	if got, ok := contentFor(outgoing, ids[2]); !ok || got != "第二轮用户\n\n只用于本轮的补充" {
		t.Fatalf("新轮次应该得到临时补充：%q, found=%v", got, ok)
	}
	stored, err = h.store.ListMessages(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 3 || stored[0].Content != "第一轮用户" || stored[2].Content != "第二轮用户" {
		t.Fatalf("提示词段必须始终不进消息历史：%+v", stored)
	}
}

// 请求体顶层要带上模型规则派生的服务端工具；会话里手动关掉的不带。
func TestPreviewWireCarriesServerTools(t *testing.T) {
	h := newHarness(t, config.ProvidersConfig{Providers: []config.Provider{{
		ID: "xai", Vendor: "xai", Protocol: "openai-response",
	}}}, "xai", "grok-4.7")
	// 工具只来自「全局模型规则」，代码默认值里没有 grok 专用条目。
	cfg := config.DefaultConfig()
	grokTools := []string{"x_search", "web_search", "code_execution"}
	cfg.ModelDefineRules = []config.ModelDefineRule{{
		ID: "xai-grok-4-native", MatchContains: "grok-4", MatchProtocol: "openai-response",
		ServerTools: &grokTools,
	}}
	if err := config.SaveJSON(h.configDir+"/config.json", cfg); err != nil {
		t.Fatal(err)
	}
	payload, err := h.service.PreviewWire(h.session, "你好")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(payload.Body, &body); err != nil {
		t.Fatal(err)
	}
	tools, ok := body["tools"].([]any)
	if !ok || len(tools) != 3 {
		t.Fatalf("tools = %#v", body["tools"])
	}
	if got := tools[0].(map[string]any)["type"]; got != "x_search" {
		t.Fatalf("第一件服务端工具 = %#v", got)
	}
	if _, exists := tools[0].(map[string]any)["function"]; exists {
		t.Fatal("服务端工具不该带 function")
	}

	h.session.NativeToolsDisabled = []string{"web_search"}
	payload, err = h.service.PreviewWire(h.session, "你好")
	if err != nil {
		t.Fatal(err)
	}
	body = map[string]any{}
	if err := json.Unmarshal(payload.Body, &body); err != nil {
		t.Fatal(err)
	}
	tools = body["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["type"] != "x_search" ||
		tools[1].(map[string]any)["type"] != "code_execution" {
		t.Fatalf("关掉 web_search 后 tools = %#v", tools)
	}
}

func TestPreviewWireCarriesServerToolsOnChat(t *testing.T) {
	h := newHarness(t, config.ProvidersConfig{Providers: []config.Provider{{
		ID: "p", Vendor: "custom", Protocol: "openai-chat-completion", BaseURL: "https://x.invalid/v1",
	}}}, "p", "gpt-5")
	// 工具只来自「全局模型规则」，代码默认值里没有 GPT 专用条目。
	cfg := config.DefaultConfig()
	webTools := []string{"web_search"}
	cfg.ModelDefineRules = []config.ModelDefineRule{
		{ID: "gpt-web", MatchContains: "gpt", ServerTools: &webTools},
	}
	if err := config.SaveJSON(h.configDir+"/config.json", cfg); err != nil {
		t.Fatal(err)
	}
	payload, err := h.service.PreviewWire(h.session, "你好")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(payload.Body, &body); err != nil {
		t.Fatal(err)
	}
	tools, ok := body["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("chat 预演的 tools = %#v", body["tools"])
	}
	if got := tools[0].(map[string]any)["type"]; got != "web_search" {
		t.Fatalf("chat 预演的服务端工具 = %#v", got)
	}
}

func TestPrepareChatReplaysReasoningOnlyWithDeclaredTools(t *testing.T) {
	channels := config.ProvidersConfig{Providers: []config.Provider{{ID: "xai", Vendor: "xai", Protocol: "openai-response"}}}
	h := newHarness(t, channels, "xai", "grok-4.7")
	id := "assistant-history"
	outgoing := []state.Outgoing{{Role: state.RoleAssistant, Content: "old", MessageID: &id}}
	messages := []model.Message{{ID: id, Reasoning: "stored reasoning"}}
	files, err := h.service.files()
	if err != nil {
		t.Fatal(err)
	}
	call, err := h.service.prepareChat(h.session, outgoing, messages, files, nil)
	if err != nil { t.Fatal(err) }
	if len(call.request.Tools) == 0 || call.request.Messages[0].Reasoning != "stored reasoning" { t.Fatalf("enabled tools should replay reasoning: tools=%v messages=%+v", call.request.Tools, call.request.Messages) }
	h.session.NativeToolsDisabled = []string{"x_search", "web_search", "code_execution"}
	call, err = h.service.prepareChat(h.session, outgoing, messages, files, nil)
	if err != nil { t.Fatal(err) }
	if len(call.request.Tools) != 0 || call.request.Messages[0].Reasoning != "" { t.Fatalf("disabled tools must suppress reasoning replay: tools=%v messages=%+v", call.request.Tools, call.request.Messages) }
}

func TestWireMessagesReplaysClientToolHistory(t *testing.T) {
	id := "m2"
	outgoing := []state.Outgoing{{Role: state.RoleAssistant, Content: "", MessageID: &id, Tools: []model.MessageTool{{
		Source: "client", ToolName: "web_search", ItemID: "call_1", Arguments: `{"query":"x"}`, Result: "result",
	}}}, {Role: state.RoleUser, Content: "next"}}
	got := wireMessages(outgoing, nil, nil)
	if len(got) != 3 {
		t.Fatalf("messages = %+v", got)
	}
	if len(got[0].ToolCalls) == 0 || got[0].ToolCalls[0].ID != "call_1" {
		t.Fatalf("assistant 没带 tool_calls：%+v", got[0])
	}
	if got[1].Role != "tool" || got[1].ToolCallID != "call_1" || got[1].Content != "result" {
		t.Fatalf("tool 结果 = %+v", got[1])
	}
	if got[2].Role != "user" {
		t.Fatalf("后续消息 = %+v", got[2])
	}
}

func TestPreviewAnnotationsFollowEncodedInput(t *testing.T) {
	for _, protocol := range []providers.Protocol{providers.ProtocolChatCompletion, providers.ProtocolOpenAIResponse} {
		t.Run(string(protocol), func(t *testing.T) {
			channels := config.ProvidersConfig{Providers: []config.Provider{{
				ID: "p", Vendor: "custom", BaseURL: "https://example.invalid/v1", Protocol: string(protocol),
			}}}
			h := newHarness(t, channels, "p", "fixture")
			outgoing := []state.Outgoing{
				{Type: "prompt", Role: state.RoleSystem, Content: "预设", PromptID: "preset"},
				{Role: state.RoleAssistant, Content: "查询前的正文", Tools: []model.MessageTool{{
					Source: "client", ToolName: "web_search", ItemID: "call_1", Result: "查询结果",
				}}},
				{Type: "injection", Role: state.RoleSystem, Content: "尾部注入", PromptID: "tail", Depth: new(0), Order: new(20)},
			}
			field, toolIndex, injectionIndex := "messages", 2, 3
			if protocol == providers.ProtocolOpenAIResponse {
				field, toolIndex, injectionIndex = "input", 3, 4
			}
			files, err := h.service.files()
			if err != nil {
				t.Fatal(err)
			}
			preview, err := h.service.buildWire(h.session, outgoing, nil, files)
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal(preview.Body, &body); err != nil {
				t.Fatal(err)
			}
			var input []json.RawMessage
			if err := json.Unmarshal(body[field], &input); err != nil {
				t.Fatal(err)
			}
			if len(input) != injectionIndex+1 || !strings.Contains(string(input[toolIndex]), "查询结果") {
				t.Fatalf("输入项顺序 = %s", body[field])
			}
			if a := preview.Annotations; len(a) != 2 || a[0].Index != 0 || a[0].PromptID != "preset" ||
				a[1].Index != injectionIndex || a[1].PromptID != "tail" || a[1].Depth == nil || *a[1].Depth != 0 ||
				a[1].Order == nil || *a[1].Order != 20 || !strings.Contains(string(input[a[1].Index]), "尾部注入") {
				t.Fatalf("来源注释 = %+v，输入 = %s", a, body[field])
			}

			h.session.RequestOverrides = map[string]json.RawMessage{field: json.RawMessage(`[{"role":"user","content":"覆盖"}]`)}
			preview, err = h.service.buildWire(h.session, outgoing, nil, files)
			if err != nil {
				t.Fatal(err)
			}
			if len(preview.Annotations) != 0 || !strings.Contains(string(preview.Body), "覆盖") || strings.Contains(string(preview.Body), "尾部注入") {
				t.Fatalf("覆盖应替换输入并移除注释：%s %+v", preview.Body, preview.Annotations)
			}
		})
	}
}

func TestServerMessageToolsKeepsTextOffsets(t *testing.T) {
	p := roundProgress{turns: turn.NewRegistry()}
	p.hostedTool(providers.ToolEvent{ItemID: "ws_1", Kind: "web_search", Queries: []string{"a"}})
	p.text.WriteString("abcdefghijkl")
	p.hostedTool(providers.ToolEvent{ItemID: "ws_2", Kind: "web_search", Queries: []string{"b"}})
	got := p.tools
	if len(got) != 2 || got[0].TextOffset == nil || *got[0].TextOffset != 0 ||
		got[1].TextOffset == nil || *got[1].TextOffset != 12 {
		t.Fatalf("offsets = %+v", got)
	}
}

func TestHostedToolsDoNotMoveToTheEndOnCompletion(t *testing.T) {
	p := roundProgress{turns: turn.NewRegistry()}
	p.text.WriteString("开头。")
	p.hostedTool(providers.ToolEvent{ItemID: "ws_1", Kind: "web_search", State: "in_progress"})
	p.text.WriteString("结论。")
	body := p.text.String()
	p.finish(providers.Result{Text: body, ServerTools: []providers.ToolEvent{
		{ItemID: "ws_1", Kind: "web_search", State: "completed"},
		{ItemID: "late", Kind: "web_search", State: "completed"},
	}, Exchange: &model.Exchange{Protocol: "openai-response", Items: []model.OutputItem{
		{Type: "message", Text: body}, {Type: "web_search_call", ID: "ws_1"},
	}}})
	if got := p.tools[0]; got.BodyOffset == nil || *got.BodyOffset != len("开头。") || got.Status != "done" {
		t.Fatalf("已见搜索应该留在原位并更新终态：%+v", got)
	}
	if got := p.tools[1]; got.BodyOffset != nil || got.TextOffset != nil {
		t.Fatalf("只有终帧、又没有有序项的搜索不应猜位置：%+v", got)
	}
}

func TestLocalToolCallsCarryTextOffset(t *testing.T) {
	progress := roundProgress{turns: turn.NewRegistry()}
	result := providers.Result{ToolCalls: []providers.ToolCall{{ID: "c"}},
		Exchange: &model.Exchange{Protocol: "openai-response", Items: []model.OutputItem{
			{Type: "message", Text: "查一下。"}, {Type: "function_call", CallID: "c"}, {Type: "message", Text: "仍在检索。"},
		}}}
	progress.finish(result)
	if got := result.ToolCalls[0].TextOffset; got == nil || *got != 4 {
		t.Fatalf("调用偏移 = %v", got)
	}
}
