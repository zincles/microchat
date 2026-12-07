package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"microchat/internal/config"
)

// 提示词段（system prompt segment，用户定 2026-10-11）：CRUD、引用守卫、拼装落到 /prompt。
//
// 一条链走完：建段（重名 409 / 空 id 400）→ 建 agent 挂段（未知引用 400）→ /prompt 拼装 →
// 段改名（引用一起搬）→ 整段替换 → 删除守卫（还被引用 400）→ 摘掉引用后能删。
func TestSegmentsCRUDAndAssembly(t *testing.T) {
	box := newDummySandboxWith(t, true) // true = 服务已启用（root 有口令），否则全被 setup 闸挡住

	// ① 建段
	if got := authCall(box.server, "POST", "/api/v1/segments", `{"id":"katex","text":"数学用 $…$ 写。"}`, testSysToken); got.Code != 201 {
		t.Fatalf("建段 = %d（%s）", got.Code, got.Body.String())
	}
	if got := authCall(box.server, "POST", "/api/v1/segments", `{"id":"katex","text":"x"}`, testSysToken); got.Code != 409 {
		t.Fatalf("重名该 409，得到 %d", got.Code)
	}
	if got := authCall(box.server, "POST", "/api/v1/segments", `{"id":"  ","text":"x"}`, testSysToken); got.Code != 400 {
		t.Fatalf("空 id 该 400，得到 %d", got.Code)
	}
	authCall(box.server, "POST", "/api/v1/segments", `{"id":"mcp","text":"需要联网时调用搜索工具。"}`, testSysToken)

	// ② 段库随 `GET /agents` 一起给：**内置在前（带 builtin 标记）+ 用户段在后**
	agents := decodeBody[struct {
		Segments []struct {
			ID      string `json:"id"`
			Text    string `json:"text"`
			Builtin bool   `json:"builtin"`
		} `json:"segments"`
	}](t, authCall(box.server, "GET", "/api/v1/agents", "", testSysToken))
	// 2026-10-28 起内置是七条（最前三条是能力的模板），用户段仍排在内置之后。
	if len(agents.Segments) != 9 || !agents.Segments[0].Builtin || agents.Segments[0].ID != config.CompactTemplateSegmentID {
		t.Fatalf("段库该是「七条内置 + 两条用户段」：%+v", agents.Segments)
	}
	if agents.Segments[1].ID != config.CompactRPTemplateSegmentID {
		t.Fatalf("内置第二条该是压缩的 RP 版模板：%+v", agents.Segments[:2])
	}
	if agents.Segments[2].ID != config.TitleTemplateSegmentID {
		t.Fatalf("内置第三条该是起标题默认模板：%+v", agents.Segments[:3])
	}
	if agents.Segments[3].ID != "StateLang 语法" {
		t.Fatalf("内置第四条该是 StateLang 语法：%+v", agents.Segments[:4])
	}
	if agents.Segments[7].ID != "katex" || agents.Segments[7].Builtin || agents.Segments[8].ID != "mcp" {
		t.Fatalf("用户段不该带 builtin 标记：%+v", agents.Segments[6:])
	}
	// 内置**只读**：删 / 改都拒、id 保留（要改走"复制为自定义"）
	if got := authCall(box.server, "DELETE", "/api/v1/segments/"+url.PathEscape("StateLang 语法"), "", testSysToken); got.Code != 400 {
		t.Fatalf("删内置段该 400，得到 %d（%s）", got.Code, got.Body.String())
	}
	if got := authCall(box.server, "PATCH", "/api/v1/segments/"+url.PathEscape("StateLang 语法"), `{"text":"x"}`, testSysToken); got.Code != 400 {
		t.Fatalf("改内置段该 400，得到 %d", got.Code)
	}
	if got := authCall(box.server, "POST", "/api/v1/segments", `{"id":"StateLang 语法","text":"x"}`, testSysToken); got.Code != 409 {
		t.Fatalf("与内置撞 id 该 409，得到 %d（%s）", got.Code, got.Body.String())
	}

	// ③ 建 agent：未知引用当场 400；合法引用 201
	if got := authCall(box.server, "POST", "/api/v1/agents", `{"name":"坏","segments":["nope"]}`, testSysToken); got.Code != 400 {
		t.Fatalf("未知引用该 400，得到 %d（%s）", got.Code, got.Body.String())
	}
	if got := authCall(box.server, "POST", "/api/v1/agents", `{"name":"坏段","latest_prompt_segments":["nope"]}`, testSysToken); got.Code != 400 {
		t.Fatalf("未知的最新用户消息段该 400，得到 %d（%s）", got.Code, got.Body.String())
	}
	made := authCall(box.server, "POST", "/api/v1/agents", `{"name":"段测","system_prompt":"你是助手。","segments":["katex","mcp"],"latest_prompt_segments":["katex","mcp"],"abilities":{"title":{"segments":["katex"]},"compact":{"segments":["mcp","katex"]}}}`, testSysToken)
	if made.Code != 201 {
		t.Fatalf("建 agent = %d（%s）", made.Code, made.Body.String())
	}
	agentID := decodeBody[struct {
		ID string `json:"id"`
	}](t, made).ID

	// ④ 拼装落到 /prompt：把会话切到这个 agent
	if got := authCall(box.server, "PATCH", box.path, `{"agent_id":"`+agentID+`"}`, testSysToken); got.Code != 200 {
		t.Fatalf("切 agent = %d（%s）", got.Code, got.Body.String())
	}
	prompt := decodeBody[struct {
		Text string `json:"text"`
		Type string `json:"type"`
	}](t, authCall(box.server, "GET", box.path+"/prompt", "", testSysToken))
	want := "你是助手。\n\n数学用 $…$ 写。\n\n需要联网时调用搜索工具。"
	if prompt.Text != want || prompt.Type != "agent" {
		t.Fatalf("/prompt 拼装 = (%q, %q)，要 (%q, agent)", prompt.Text, prompt.Type, want)
	}

	// ⑤ 段改名：所有 agent 的引用一起搬
	if got := authCall(box.server, "PATCH", "/api/v1/segments/katex", `{"new_id":"`+strings.Repeat("段", 65)+`"}`, testSysToken); got.Code != 400 {
		t.Fatalf("超过 64 字的段 id 该拒绝：%d（%s）", got.Code, got.Body.String())
	}
	if got := authCall(box.server, "PATCH", "/api/v1/segments/katex", `{"new_id":"katex2"}`, testSysToken); got.Code != 200 {
		t.Fatalf("段改名 = %d（%s）", got.Code, got.Body.String())
	}
	after, err := config.LoadAgents(box.server.paths)
	if err != nil {
		t.Fatalf("改名后应能读回 agents.json：%v", err)
	}
	a, ok := after.Get(agentID)
	if !ok || !slices.Equal(a.Segments, []string{"katex2", "mcp"}) ||
		!slices.Equal(a.LatestPromptSegments, []string{"katex2", "mcp"}) ||
		!slices.Equal(a.Abilities["title"].Segments, []string{"katex2"}) ||
		!slices.Equal(a.Abilities["compact"].Segments, []string{"mcp", "katex2"}) {
		t.Fatalf("改名应同步系统提示词、最新用户消息、标题及压缩的引用并保留顺序：%+v", a)
	}

	// ⑥ 整段替换（`[]` = 清空也是整段替换的一种）
	if got := authCall(box.server, "PATCH", "/api/v1/agents/"+agentID, `{"segments":["mcp"],"latest_prompt_segments":["mcp"]}`, testSysToken); got.Code != 200 {
		t.Fatalf("整段替换 = %d（%s）", got.Code, got.Body.String())
	}
	prompt = decodeBody[struct {
		Text string `json:"text"`
		Type string `json:"type"`
	}](t, authCall(box.server, "GET", box.path+"/prompt", "", testSysToken))
	if want := "你是助手。\n\n需要联网时调用搜索工具。"; prompt.Text != want {
		t.Fatalf("替换后的拼装 = %q，要 %q", prompt.Text, want)
	}

	// ⑦ 内置段可以被 agent 引用，且拼进 /prompt
	if got := authCall(box.server, "PATCH", "/api/v1/agents/"+agentID, `{"segments":["StateLang 语法"]}`, testSysToken); got.Code != 200 {
		t.Fatalf("引用内置段该 200：%d（%s）", got.Code, got.Body.String())
	}
	prompt = decodeBody[struct {
		Text string `json:"text"`
		Type string `json:"type"`
	}](t, authCall(box.server, "GET", box.path+"/prompt", "", testSysToken))
	if !strings.Contains(prompt.Text, "StateLang 语法规范") || prompt.Type != "agent" {
		t.Fatalf("内置段该拼进 /prompt：%q", prompt.Text)
	}
	if got := authCall(box.server, "PATCH", "/api/v1/agents/"+agentID, `{"segments":["mcp"]}`, testSysToken); got.Code != 200 {
		t.Fatalf("切回用户段 = %d", got.Code)
	}

	// katex2 此时只被能力引用，仍须拒绝删除。
	if got := authCall(box.server, "DELETE", "/api/v1/segments/katex2", "", testSysToken); got.Code != 400 || !strings.Contains(got.Body.String(), "段测") {
		t.Fatalf("仅能力引用也应阻止删段：%d（%s）", got.Code, got.Body.String())
	}
	if got := authCall(box.server, "PATCH", "/api/v1/agents/"+agentID, `{"abilities":{}}`, testSysToken); got.Code != 200 {
		t.Fatalf("清空能力覆盖 = %d（%s）", got.Code, got.Body.String())
	}

	// ⑧ 删除守卫：katex2 已无人引用 ⇒ 能删；mcp 还被引用 ⇒ 400 且点名
	if got := authCall(box.server, "DELETE", "/api/v1/segments/katex2", "", testSysToken); got.Code != 204 {
		t.Fatalf("无引用的段该能删：%d（%s）", got.Code, got.Body.String())
	}
	del := authCall(box.server, "DELETE", "/api/v1/segments/mcp", "", testSysToken)
	if del.Code != 400 || !strings.Contains(del.Body.String(), "段测") {
		t.Fatalf("被引用的段该 400 且点名引用者：%d（%s）", del.Code, del.Body.String())
	}
	if got := authCall(box.server, "PATCH", "/api/v1/agents/"+agentID, `{"segments":[],"latest_prompt_segments":[]}`, testSysToken); got.Code != 200 {
		t.Fatalf("清空引用 = %d（%s）", got.Code, got.Body.String())
	}
	if got := authCall(box.server, "DELETE", "/api/v1/segments/mcp", "", testSysToken); got.Code != 204 {
		t.Fatalf("摘掉引用后该能删：%d（%s）", got.Code, got.Body.String())
	}
}

// 段的「导入」来源标记：POST 收 `imported`，`GET /agents` 里原样回（界面据此显示「导入」徽标）。
func TestSegmentImportedFlag(t *testing.T) {
	box := newDummySandboxWith(t, true)
	if got := authCall(box.server, "POST", "/api/v1/segments", `{"id":"from-card","text":"x","imported":true}`, testSysToken); got.Code != 201 {
		t.Fatalf("建段 = %d（%s）", got.Code, got.Body.String())
	}
	list := decodeBody[struct {
		Segments []struct {
			ID       string `json:"id"`
			Imported bool   `json:"imported"`
		} `json:"segments"`
	}](t, authCall(box.server, "GET", "/api/v1/agents", "", testSysToken))
	found := false
	for _, s := range list.Segments {
		if s.ID == "from-card" {
			found = true
			if !s.Imported {
				t.Fatal("imported 该原样回")
			}
		}
		if s.ID == "StateLang 语法" && s.Imported {
			t.Fatal("内置段不该带 imported")
		}
	}
	if !found {
		t.Fatal("没找到 from-card")
	}
}

func TestSegmentCopyPreservesSourceMetadata(t *testing.T) {
	box := newDummySandboxWith(t, true)
	preset := authCall(box.server, "POST", "/api/v1/tavern/presets?name=origin.json", `{"a":1}`, testSysToken)
	if preset.Code != 201 {
		t.Fatalf("建来源预设 = %d（%s）", preset.Code, preset.Body.String())
	}
	presetID := decodeBody[struct {
		ID string `json:"id"`
	}](t, preset).ID
	source := authCall(box.server, "POST", "/api/v1/segments", `{"id":"from-st","text":"原始正文","preset_id":"`+presetID+`"}`, testSysToken)
	if source.Code != 201 {
		t.Fatalf("建来源片段 = %d（%s）", source.Code, source.Body.String())
	}
	if got := authCall(box.server, "DELETE", "/api/v1/tavern/presets/"+presetID+"?segments=keep", "", testSysToken); got.Code != 204 {
		t.Fatalf("删除预设并保留片段 = %d（%s）", got.Code, got.Body.String())
	}
	copied := authCall(box.server, "POST", "/api/v1/segments/from-st/copy", `{"id":"from-st-copy"}`, testSysToken)
	if copied.Code != 201 {
		t.Fatalf("复制导入片段 = %d（%s）", copied.Code, copied.Body.String())
	}
	copySegment := decodeBody[config.Segment](t, copied)
	if copySegment.ID != "from-st-copy" || copySegment.Text != "原始正文" || !copySegment.Imported || copySegment.PresetID != presetID || copySegment.PresetName != "origin.json" {
		t.Fatalf("副本必须保留正文和失效来源快照：%+v", copySegment)
	}
	builtin, _ := config.BuiltinSegmentByID("StateLang 语法")
	builtinCopy := authCall(box.server, "POST", "/api/v1/segments/"+url.PathEscape(builtin.ID)+"/copy", `{"id":"state-copy"}`, testSysToken)
	if builtinCopy.Code != 201 {
		t.Fatalf("复制内置片段 = %d（%s）", builtinCopy.Code, builtinCopy.Body.String())
	}
	custom := decodeBody[config.Segment](t, builtinCopy)
	if custom.ID != "state-copy" || custom.Text != builtin.Text || custom.Imported || custom.PresetID != "" || custom.PresetName != "" {
		t.Fatalf("内置副本应成为相同正文的自定义段：%+v", custom)
	}
	persisted, err := config.LoadAgents(box.server.paths)
	if err != nil {
		t.Fatalf("复制后应能读回 agents.json：%v", err)
	}
	if want := []config.Segment{{ID: "from-st", Text: "原始正文", Imported: true, PresetID: presetID, PresetName: "origin.json"}, copySegment, custom}; !slices.Equal(persisted.Segments, want) {
		t.Fatalf("用户段文件应仅包含原始导入段和两个副本：%+v", persisted.Segments)
	}
}
