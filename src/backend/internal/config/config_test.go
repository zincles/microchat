package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Endpoints 只透传：JSON 能进能出，校验在 providers 侧（这里不断言行为，只钉住"字段还在"）。
func TestProviderEndpointsPassthrough(t *testing.T) {
	raw := `{"id":"go","vendor":"opencode-go","endpoints":{"openai-response":"https://x.invalid/r"}}`
	var provider Provider
	if err := json.Unmarshal([]byte(raw), &provider); err != nil {
		t.Fatal(err)
	}
	if provider.Endpoints["openai-response"] != "https://x.invalid/r" {
		t.Fatalf("%+v", provider.Endpoints)
	}
	out, err := json.Marshal(provider)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	endpoints, _ := back["endpoints"].(map[string]any)
	if endpoints["openai-response"] != "https://x.invalid/r" {
		t.Fatalf("透传丢了：%s", out)
	}
}

// 提示词段（system prompt segment）：段库与引用的一致性 —— 写入与启动读取同一个口径。
func TestValidateSegments(t *testing.T) {
	ok := AgentsConfig{
		Segments: []Segment{{ID: "katex", Text: "数学用 $…$ 写。"}},
		Agents: []Agent{{
			ID:                   "a",
			Segments:             []string{"katex"},
			LatestPromptSegments: []string{"katex"},
			Abilities:            map[string]AbilityToggle{"title": {Segments: []string{"katex"}}},
		}},
	}
	if err := ok.ValidateSegments(); err != nil {
		t.Fatalf("合法的该过：%v", err)
	}
	for _, probe := range []struct {
		name string
		cfg  AgentsConfig
	}{
		{"空 id", AgentsConfig{Segments: []Segment{{ID: "  "}}}},
		{"重复 id", AgentsConfig{Segments: []Segment{{ID: "a"}, {ID: "a"}}}},
		{"引用不存在", AgentsConfig{Agents: []Agent{{ID: "x", Segments: []string{"nope"}}}}},
		{"最新用户消息引用不存在", AgentsConfig{Agents: []Agent{{ID: "x", LatestPromptSegments: []string{"nope"}}}}},
		{"能力引用不存在", AgentsConfig{Agents: []Agent{{ID: "x", Abilities: map[string]AbilityToggle{"title": {Segments: []string{"nope"}}}}}}},
		{"FlowAgent 不接受最新用户消息段", AgentsConfig{Segments: []Segment{{ID: "katex"}}, Agents: []Agent{{ID: "x", Kind: "flow", LatestPromptSegments: []string{"katex"}}}}},
	} {
		if err := probe.cfg.ValidateSegments(); err == nil {
			t.Fatalf("%s 该报错", probe.name)
		}
	}
}

func TestAgentSegmentReferences(t *testing.T) {
	agent := Agent{
		ID:                   "a",
		Segments:             []string{"old"},
		LatestPromptSegments: []string{"old"},
		Abilities: map[string]AbilityToggle{
			"title":   {Segments: []string{"old"}},
			"compact": {Segments: []string{"old"}},
		},
	}
	var positions []string
	for position, refs := range agent.SegmentReferences() {
		positions = append(positions, position)
		refs[0] = "new"
	}
	want := []string{"系统提示词", "最新用户消息", `能力 "compact"`, `能力 "title"`}
	if !slices.Equal(positions, want) {
		t.Fatalf("引用遍历顺序为 %q，期望 %q", positions, want)
	}
	cfg := AgentsConfig{Agents: []Agent{agent}, Segments: []Segment{{ID: "new"}}}
	if err := cfg.ValidateSegments(); err != nil {
		t.Fatalf("没有替换所有引用：%v", err)
	}
}

func TestSegmentUsers(t *testing.T) {
	cfg := AgentsConfig{Agents: []Agent{
		{ID: "a", Name: "名字", Segments: []string{"old"}},
		{ID: "b", LatestPromptSegments: []string{"other"}},
		{ID: "c", Abilities: map[string]AbilityToggle{"title": {Segments: []string{"old"}}}},
		{ID: "d", Name: "名字", LatestPromptSegments: []string{"old"}},
		{ID: "e", Segments: []string{"unrelated"}},
	}}
	if got, want := cfg.SegmentUsers([]string{"old", "other", "old"}), []string{"名字", "b", "c"}; !slices.Equal(got, want) {
		t.Fatalf("提示词段使用者为 %q，期望 %q", got, want)
	}
}

// 内置段（2026-10-11 用户定）：正文住 `segments/*.md`（go:embed 进二进制）；id 保留、只读；
// 引用内置合法；SegmentByID 找得到。`current_state` 那条已删（用户定）。
func TestBuiltinSegmentsAreReserved(t *testing.T) {
	builtins := BuiltinSegments()
	// 2026-10-28 起是七条：能力的模板排在最前（`压缩提示词` / `RP压缩提示词` / `起标题提示词`），
	// 其后是 10-11 迁移的四条。
	if len(builtins) != 7 {
		t.Fatalf("内置段该七条（10-11 的四条 + 10-28 的压缩模板、RP 压缩模板、起标题模板）：%+v", builtins)
	}
	if _, ok := BuiltinSegmentByID("current_state"); ok {
		t.Fatal("current_state 已删（2026-10-11 用户定）")
	}
	// 首条是压缩的默认模板 —— 它是"默认就会生效"的那一条，用户最可能来找它。
	tmpl := builtins[0]
	if tmpl.ID != CompactTemplateSegmentID || !strings.Contains(tmpl.Text, "你是Compactor") {
		t.Fatalf("首条内置该是压缩默认模板且正文非空：%+v", tmpl)
	}
	// 第二条是压缩的 RP 版模板 —— 紧跟通用版，一眼看出是一族（并排才不会被当成"另一个能力"）
	rp := builtins[1]
	if rp.ID != CompactRPTemplateSegmentID || !strings.Contains(rp.Text, "RP 的 Compactor") {
		t.Fatalf("第二条内置该是压缩的 RP 版模板且正文非空：%+v", rp)
	}
	// 第三条是起标题的模板（同一个理由：默认就会生效）
	title := builtins[2]
	if title.ID != TitleTemplateSegmentID || !strings.Contains(title.Text, "你是一名起标题助手") {
		t.Fatalf("第三条内置该是起标题默认模板且正文非空：%+v", title)
	}
	first := builtins[3]
	if first.ID != "StateLang 语法" || first.Text == "" {
		t.Fatalf("第四条内置该是 StateLang 语法 且正文非空：%+v", first)
	}
	// 正文逐字来自嵌入文件。
	if !strings.Contains(first.Text, "StateLang 语法规范") {
		t.Fatalf("嵌入正文没读到？%q", first.Text[:40])
	}
	// 用户段撞内置 ID 时校验拒绝，查询也优先返回内置段。
	cfg := AgentsConfig{Segments: []Segment{{ID: first.ID, Text: "x"}}}
	if err := cfg.ValidateSegments(); err == nil {
		t.Fatal("撞内置 id 该报错")
	}
	// 引用内置 ⇒ 合法
	if err := (AgentsConfig{Agents: []Agent{{ID: "a", Segments: []string{first.ID}}}}).ValidateSegments(); err != nil {
		t.Fatalf("引用内置该过：%v", err)
	}
	builtins[3] = Segment{ID: first.ID, Text: "副本"}
	if seg, found := cfg.SegmentByID(first.ID); !found || seg != first {
		t.Fatalf("应返回原始内置段，得到 %+v，找到=%t", seg, found)
	}
	if seg := BuiltinSegments()[3]; seg != first {
		t.Fatalf("修改副本后，内置段变成了 %+v", seg)
	}
}

func TestLoadAgentsMissingFileDoesNotWriteDefaults(t *testing.T) {
	paths := Paths{ConfigDir: filepath.Join(t.TempDir(), "config")}
	cfg, err := LoadAgents(paths)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultAgent != "" || len(cfg.Agents) != 0 || len(cfg.Segments) != 0 {
		t.Fatalf("缺文件应返回空配置，得到 %+v", cfg)
	}
	if _, err := os.Stat(paths.ConfigDir); !os.IsNotExist(err) {
		t.Fatalf("读取缺失配置时创建了目录，stat 错误为 %v", err)
	}
}

func TestLoadAgentsRejectsInvalidFiles(t *testing.T) {
	for _, probe := range []struct {
		name string
		raw  string
		want string
	}{
		{"空文件", "", "unexpected end of JSON input"},
		{"无效 JSON", "{]", "invalid character"},
		{"空对象值", "null", "配置必须为 JSON 对象"},
		{"片段 ID 首尾空白", `{"segments":[{"id":" x "}],"agents":[{"id":"a","segments":["x"]}]}`, "首尾不能有空白"},
		{"未知 Agent 类型", `{"agents":[{"id":"a","kind":"unknown"}]}`, "类型只能是 prompt 或 flow"},
		{"缺失 Flow 图", `{"agents":[{"id":"a","kind":"flow"}]}`, "缺少 flow 图"},
		{"内置段撞名", `{"segments":[{"id":"压缩提示词"}]}`, "与内置段撞名"},
		{"系统引用不存在", `{"agents":[{"id":"a","segments":["missing"]}]}`, `agent "a" 引用了不存在的提示词段：missing`},
		{"最新用户引用不存在", `{"agents":[{"id":"a","latest_prompt_segments":["missing"]}]}`, `agent "a" 的最新用户消息引用了不存在的提示词段：missing`},
		{"能力引用不存在", `{"agents":[{"id":"a","abilities":{"title":{"segments":["missing"]},"compact":{"segments":["missing"]}}}]}`, `agent "a" 的能力 "compact" 引用了不存在的提示词段：missing`},
		{"Agent 默认模型必须成对", `{"agents":[{"id":"a","default_model":{"provider":"openai"}}]}`, "必须同时包含 provider 和 model"},
	} {
		t.Run(probe.name, func(t *testing.T) {
			paths := Paths{ConfigDir: t.TempDir()}
			path := paths.Config("agents.json")
			if err := os.WriteFile(path, []byte(probe.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadAgents(paths); err == nil || !strings.Contains(err.Error(), probe.want) {
				t.Fatalf("读取错误为 %v，期望包含 %q", err, probe.want)
			}
			body, err := os.ReadFile(path)
			if err != nil || string(body) != probe.raw {
				t.Fatalf("读取后文件变成了 %q，错误为 %v", body, err)
			}
		})
	}
}

func TestSaveAgentsJSONKeepsOnlyUserSegments(t *testing.T) {
	paths := Paths{ConfigDir: t.TempDir()}
	path := paths.Config("agents.json")
	userSegment := Segment{ID: "自定义", Text: "<标签>"}
	cfg := AgentsConfig{
		Segments: []Segment{userSegment},
		Agents:   []Agent{{ID: "a", Segments: []string{userSegment.ID, TitleTemplateSegmentID}}},
	}
	if err := SaveJSON(path, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("配置权限为 %o，期望 0600", mode)
	}
	got, err := LoadAgents(paths)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Segments, cfg.Segments) {
		t.Fatalf("落盘的提示词段为 %+v，期望 %+v", got.Segments, cfg.Segments)
	}
}

func TestSaveJSONCleansTemporaryFileOnRenameFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agents.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveJSON(path, AgentsConfig{}); err == nil {
		t.Fatal("将配置文件改名为已有目录应失败")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "agents.json" || !entries[0].IsDir() {
		t.Fatalf("改名失败后目录内容为 %v", entries)
	}
}

// 全新装（没有 providers.json）：内置缺省必须含 dummy —— 默认会话就是 dummy/dummy，
// 少这条就落 fallback（第一句话回"未配置模型"，2026-10-14 走查实测）。
func TestLoadProvidersDefaultsToDummy(t *testing.T) {
	dir := t.TempDir()
	_, _, providers, err := Load(Paths{ConfigDir: dir, DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := providers.Get("dummy")
	if !ok || p.Vendor != "dummy" {
		t.Fatalf("缺省该含 dummy 渠道：%+v ok=%v", p, ok)
	}
}

// 自动压缩：**缺省 = 关**（未经验证，2026-10-11 用户定）与块数缺省（3）。
func TestAutoCompactDefaults(t *testing.T) {
	if DefaultCompactBlocks != 3 {
		t.Fatalf("缺省块数该是 3：%d", DefaultCompactBlocks)
	}
	if (ChatConfig{}).AutoCompact {
		t.Fatal("缺字段该算关（这套未经验证，默认不开）")
	}
	if !(ChatConfig{AutoCompact: true}).AutoCompact {
		t.Fatal("显式 true 该算开")
	}
}

func TestDefaultChatHistoryWindow(t *testing.T) {
	if got := DefaultChat().HistoryWindow; got != 5 {
		t.Fatalf("DefaultChat().HistoryWindow = %d，想要 5（远程首屏默认只拉 5 段）", got)
	}
}
