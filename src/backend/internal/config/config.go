// Package config：`config/` 下几个文件的读写。
//
// 三条从 Rust 版继承的规矩：
//  1. 文件都可以**缺失**（缺了用代码里的默认值，缺文件也能跑）；
//  2. 程序**整体重写**这些文件（严格 JSON，没有注释可写）；
//  3. `config/` 与 `data/` 永不入库 —— 密钥写在这里，接口一律只回 `has_key`。
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"microchat/internal/flow"
)

// Paths：两个目录都相对工作目录，可用环境变量覆盖（与 Rust 版同名）。
type Paths struct {
	ConfigDir string
	DataDir   string
}

// LoadPaths：目录布局。**配置住数据目录里**（`data/config/`）——
// 备份 / 搬家只要搬 `data/` 一个目录；`MICROCHAT_CONFIG_DIR` 仍可单独把配置挪走。
func LoadPaths() Paths {
	dataDir := envOr("MICROCHAT_DATA_DIR", "data")
	return Paths{
		DataDir:   dataDir,
		ConfigDir: envOr("MICROCHAT_CONFIG_DIR", filepath.Join(dataDir, "config")),
	}
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func (p Paths) Config(name string) string { return filepath.Join(p.ConfigDir, name) }

// loadJSON：读文件到结构体；文件不存在 ⇒ 保持默认值（**不是错误**）。
func loadJSON(path string, into any) error {
	body, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return fmt.Errorf("%s：配置必须为 JSON 对象", filepath.Base(path))
	}
	return json.Unmarshal(body, into)
}

// Config：`config.json` 整体（文件可以不存在 ⇒ 全用默认值）。
type Config struct {
	Server   ServerConfig   `json:"server"`
	Defaults DefaultsConfig `json:"defaults"`
	Chat     ChatConfig     `json:"chat"`
	// ModelDefineRules：**用户**规则（按模型 raw id 覆写展示/能力画像，2026-11-07）。
	// 模型行会被刷新删掉，规则不会；它不执行代码，也不改 wire 协议。
	// 系统内置规则随版本发布，与用户规则分开存放、按层生效。
	ModelDefineRules []ModelDefineRule `json:"model_define_rules,omitempty"`
	// DisabledBuiltinModelRules：被用户停用的系统内置规则 id（只读规则只能启停）。
	DisabledBuiltinModelRules []string `json:"disabled_builtin_model_rules,omitempty"`
}

type ServerConfig struct {
	Host string `json:"host"`
	Port uint16 `json:"port"`
	// 2026-11-01：`jwt_key` 那格**删了**（鉴权与账号一起砍掉 —— 本机单人使用，只允许 127.0.0.1）。
	// 老配置里若还写着它，读入时被忽略、下次整份重写时消失。
	// Identity：**服务器级默认特征**（以什么身份自报家门）："" = **pi**（默认）/ "microchat" / "bare" = 什么都不装。
	// 单个渠道可以用 `providers.json` 里的 `identity` 覆盖它。
	Identity string `json:"identity"`
	// RefreshModelsOnStart：**一启动就去问每个渠道有哪些模型**（默认开）。nil = 没写 = 开。
	//
	// 为什么是 `*bool`：`bool` 的零值是 `false` ⇒ "文件里没写"会**静默变成关掉**
	// （这个坑在 `abilities.enabled` 上踩过，见 AGENTS.md 的「踩过的坑」）。
	RefreshModelsOnStart *bool `json:"refresh_models_on_start"`
}

// RefreshModelsOnStart：启动时要不要自动刷一遍模型列表（`server.refresh_models_on_start`，**默认 true**）。
func (c Config) RefreshModelsOnStart() bool {
	return c.Server.RefreshModelsOnStart == nil || *c.Server.RefreshModelsOnStart
}

// WithIdentity：**服务器级默认特征**（`server.identity`）—— 渠道自己没写就跟随服务器。
//
// 一处改、所有没写 `identity` 的渠道都跟着变 ⇒ 这条规则只许有一份实现：
// HTTP 视图（`GET /providers` / 刷新那条路）、启动时的自动刷新、直操模式全都走它。
func (c Config) WithIdentity(provider Provider) Provider {
	if provider.Identity == "" {
		provider.Identity = c.Server.Identity
	}
	return provider
}

// DefaultsConfig 保存新会话的渠道与模型。Agent 只用于读取旧配置和接口视图。
type DefaultsConfig struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Agent    string `json:"agent,omitempty"`
}

// 2026-11-01：`telegram` 那一整段**删了**（用户：「砍掉CLI对话器，只保留服务web前端的功能」
// —— TG bot 是另一个前端，一起砍）。老配置里若还写着 `telegram` 块，读入时被忽略、
// 下次整份重写时消失；bot token 也随之作废（不再有任何代码去读它）。

// DefaultConfig：与 Rust 版的 Default 逐字相同（开箱落到 dummy：没有上游，但立刻有回话）。
func DefaultConfig() Config {
	return Config{
		// **默认只听回环**（127.0.0.1，2026-11-01 用户定：「我们只允许来自 127.0.0.1 的访问」）。
		//
		// 为什么不是 0.0.0.0：账号与鉴权都砍了，后端一旦对局域网开放，同网段任何设备
		// 都能直接改数据（删会话、读 API key、花 token）。绑回环是**唯一真能挡住**的办法。
		// 要放开就显式把 config.json 的 server.host 改成 0.0.0.0（那时就没有这道保护了）。
		Server:   ServerConfig{Host: "127.0.0.1", Port: 8787},
		Defaults: DefaultsConfig{Provider: "dummy", Model: DummyModelID},
		Chat:     DefaultChat(),
	}
}

const DummyModelID = "dummy" // chat::DUMMY_MODEL_ID

// LoadConfig：读 `config.json`，缺字段用默认值（`#[serde(default)]` 的等价物）。
func LoadConfig(paths Paths) (Config, error) {
	config := DefaultConfig()
	// ⚠ 先把默认规则清空再解码：encoding/json 解码进**已有 slice** 时不会清零结构体字段，
	// 用户配置里第 N 条规则会悄悄继承默认列表第 N 条的指针字段（2026-11-09 实测：
	// gemini 继承了 xai-grok-4-native 的 match_protocol / server_tools）。
	config.ModelDefineRules = nil
	if err := loadJSON(paths.Config("config.json"), &config); err != nil {
		return config, err
	}
	// 旧配置里可能把系统内置规则也存进了 model_define_rules（升级前它们是普通规则）。
	// 丢掉同 ID 的旧副本，避免重复规则和可编辑的内置规则副本。
	config.ModelDefineRules = dropBuiltinRuleIDs(config.ModelDefineRules)
	config.ApplyDefaults()
	if err := ValidateModelDefineRules(config.ModelDefineRules); err != nil {
		return config, err
	}
	config.DisabledBuiltinModelRules = normalizeDisabledBuiltinModelRules(config.DisabledBuiltinModelRules)
	return config, nil
}

// ApplyDefaults 补齐允许清空的配置值，读取和保存使用同一口径。
func (c *Config) ApplyDefaults() {
	defaults := DefaultConfig()
	if c.Chat.TitleChars == 0 {
		c.Chat.TitleChars = defaults.Chat.TitleChars
	}
	if c.Chat.ModelContextTokens == 0 {
		c.Chat.ModelContextTokens = defaults.Chat.ModelContextTokens
	}
	if c.Chat.CompactBlocks == 0 {
		c.Chat.CompactBlocks = defaults.Chat.CompactBlocks
	}
	if c.Chat.HistoryWindow <= 0 {
		c.Chat.HistoryWindow = defaults.Chat.HistoryWindow
	}
	if c.Defaults.Provider == "" {
		c.Defaults.Provider = defaults.Defaults.Provider
	}
	if c.Defaults.Model == "" {
		c.Defaults.Model = defaults.Defaults.Model
	}
}

// EffectiveDefaultAgent 使用智能体目录的默认值，未迁移的旧文件保留兼容读取。
func EffectiveDefaultAgent(agents AgentsConfig, cfg Config) string {
	if id := strings.TrimSpace(agents.DefaultAgent); id != "" {
		return id
	}
	if id := strings.TrimSpace(cfg.Defaults.Agent); id != "" {
		return id
	}
	return DefaultAgentID
}

// MigrateDefaultAgent 在服务启动持有实例锁后迁移旧 defaults.agent。
// 先保存目录、再删除旧字段；中途中断后重复执行仍以目录为准。
func MigrateDefaultAgent(paths Paths) error {
	AgentWrites.Lock()
	defer AgentWrites.Unlock()
	ConfigWrites.Lock()
	defer ConfigWrites.Unlock()
	cfg, err := LoadConfig(paths)
	if err != nil || cfg.Defaults.Agent == "" {
		return err
	}
	agents, err := LoadAgents(paths)
	if err != nil {
		return err
	}
	if strings.TrimSpace(agents.DefaultAgent) == "" && EffectiveDefaultAgent(agents, cfg) != DefaultAgentID {
		agents.DefaultAgent = EffectiveDefaultAgent(agents, cfg)
		if err := SaveJSON(paths.Config("agents.json"), agents); err != nil {
			return err
		}
	}
	cfg.Defaults.Agent = ""
	return SaveJSON(paths.Config("config.json"), cfg)
}

// ChatConfig：`config.json` 的 chat 段（模型上下文 / 摘要触发阈值 / 标题字数 / 默认压几块）。
type ChatConfig struct {
	TitleChars int `json:"title_chars"`
	// TitleProvider / TitleModel：**全局的标题模型**（2026-11-04 用户定）。
	// 两个都空 = **使用当前会话的模型**（默认）；都填 = 起标题固定走这一对。
	// 只填一个不算数（宁可回落会话，也不拼一对跨渠道的 provider/model）。
	// Agent 的 `abilities.title.model_source = "global"` 读这里。
	TitleProvider      string `json:"title_provider,omitempty"`
	TitleModel         string `json:"title_model,omitempty"`
	ModelContextTokens int    `json:"model_context_tokens"`
	// AutoCompact：**自动压缩**开关（2026-10-11 用户定）。**缺省 = 关** —— 这套还没实测验证过，
	// 要用的自己在设置→聊天 里打开。开 ⇒ 一轮翻 idle 之后看占用：到触发线就压，压到退出线以下
	// （口径见 chat/autocompact.go）。默认关 ⇒ 零值（false）就是诚实值，不需要三态指针。
	AutoCompact          bool `json:"auto_compact,omitempty"`
	CompactTriggerTokens *int `json:"compact_trigger_tokens"`
	// CompactBlocks：压缩不给块数时压几个**对话块**（`compact_blocks`）。单位是块，不是 token。
	CompactBlocks int `json:"compact_blocks"`
	// HistoryWindow：消息列首屏 / “加载更多”一页加载多少**消息段**（2026-11-03 用户定：默认 5）。
	// 段 = 一条消息或一张顶层摘要卡；被摘要盖住的原文仍然按需展开，不在这里预取。
	HistoryWindow int `json:"history_window"`
}

// DefaultCompactBlocks：`compact_blocks` 的缺省（2026-10-11 用户定：**3** —— 小步快跑：
// 每坨原话只嚼一次，且"抬头"那条路要凑满 N 条同层相邻顶层摘要，N 太大常常凑不齐直接报无可压缩）。
const DefaultCompactBlocks = 3

// DefaultHistoryWindow：消息窗口默认 5 段（用户 2026-11-03 定：远程部署首屏别一次拉 20 条）。
const DefaultHistoryWindow = 5

func DefaultChat() ChatConfig {
	return ChatConfig{TitleChars: 32, ModelContextTokens: 131072, CompactBlocks: DefaultCompactBlocks, HistoryWindow: DefaultHistoryWindow}
}

// AbilityToggle：**一个能力在这份人格上的开关 + 可选覆盖**（挂 `agents.json` 每个 agent 上）。
//
// 三条口径（见 `AGENTS.md`「后台任务 / 压缩 / 能力」）：
//   - **缺字段 = 默认全开** ⇒ `Enabled` 必须是 `*bool`：`bool` 的零值是 `false`，
//     那样"只写了 provider 没写 enabled"会**静默变成关掉**（这是最容易被写错的一格）；
//   - `provider` / `model` 留空 = 用**会话自己的**（辅助调用本来就要骑同一个会话）；
//   - `prompt` 留空 = 用**代码里的默认模板**（能力只能覆盖，不能新增流程）。
type AbilityToggle struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	Provider *string `json:"provider,omitempty"`
	Model    *string `json:"model,omitempty"`
	// ModelSource：模型从哪儿来。**目前只有 title 用**：
	//   "" / "global" = 跟随全局设置（默认；全局标题模型空 ⇒ 当前会话模型）
	//   "session"     = 强制使用当前会话模型
	//   "agent"       = 用本能力上的 provider/model（两者都填才生效；否则回落全局）
	// 旧配置没有这一格：Provider/Model 非空时按 "agent" 处理，保住既有行为。
	ModelSource string `json:"model_source,omitempty"`
	// Prompt：这个能力的提示词**模板**（流程在代码里，模板可换）。空 = 用代码里的默认。
	Prompt *string `json:"prompt,omitempty"`
	// Segments：追加段（段库里的 id 列表，**顺序 = 追加顺序**）—— 与 agent 的 `segments`
	// 完全同一套：同一个段库、同一条拼装规则（`state.JoinPrompt`）、同样在写入与启动读取时
	// 校验引用是否落地。
	//
	// 为什么能力也要能拼段（2026-10-28 用户定）：压缩的模板是**一段流程说明**，
	// 不同世界观要的补充往往**已经写成了段**（StateLang 语法、Markdown RolePlay…）。
	// 从前只能整份复制进 `prompt` —— 于是同一段文字在库里有两份，改一处忘一处。
	Segments []string `json:"segments,omitempty"`
}

// Agent：会话 Agent（一份命名的人格 + 一组能力开关）。
//
// `Abilities` 的键 = 能力 id（**枚举，写在代码里**，见 `internal/abilities`）；
// 未知的键在写入与启动读取时都**报清楚**（不静默忽略 —— 写了不生效最难查）。
// PromptEntry：ST 预设导入后的**提示词计划条目**（2026-11-10）。
//
// 与 segment 的区别：segment 是纯 system prompt 文本；PromptEntry 还带 role / position /
// depth / order —— relative 按数组顺序进提示词前缀，absolute 按 depth 插进聊天历史。
// 原始 preset 的 identifier/name/system_prompt 原样保留，便于回看来源。
type PromptEntry struct {
	ID           string `json:"id"`
	Name         string `json:"name,omitempty"`
	Content      string `json:"content"`
	Role         string `json:"role"`            // system / user / assistant
	Position     string `json:"position"`        // relative / absolute
	Depth        int    `json:"depth,omitempty"` // absolute：0 = 最后一条之后
	Order        int    `json:"order,omitempty"` // absolute：同 depth 下小的先发
	SystemPrompt bool   `json:"system_prompt,omitempty"`
}

type Agent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Description：给列表/选择器看的一句人话（可选；不参与提示词拼装）。
	Description string `json:"description,omitempty"`
	// Kind：agent 的实现类型。空 / "prompt" = 现有提示词 Agent；"flow" = 由 FlowGraph 驱动。
	Kind string `json:"kind,omitempty"`
	// DefaultModel：新建会话草稿切换到此 Agent 时使用；空 = 保留当前模型。
	DefaultModel *AgentModel `json:"default_model,omitempty"`
	// Avatar：空 = 用名称首字；emoji / image 二选一。
	Avatar *AgentAvatar `json:"avatar,omitempty"`
	// Flow：FlowAgent 的图（editor 存的结构；chat 的 FlowAgent 运行时第一版会解释它）。
	// 用 RawMessage 是为了让节点 schema 先在前端演进，不在 Go 里复制一份节点表。
	Flow         *flow.Graph `json:"flow,omitempty"`
	SystemPrompt string      `json:"system_prompt"`
	// FirstMessage：**首段对话**（2026-10-11 用户定）——以这个 agent 新建会话时，
	// 它作为**第一条 assistant 消息**（idx 1）落库；空 = 不启用。正文原样存档
	// （可带 `<state>` 块 —— 于是"首段设初始状态"天然成立）。
	FirstMessage string `json:"first_message,omitempty"`
	// AlternateGreetings：备用开场白（2026-12-15，角色卡导入）——与 FirstMessage 一起
	// 组成候选开场白；新建会话时可按 greeting_index 选择。空条目在读取时忽略。
	AlternateGreetings []string `json:"alternate_greetings,omitempty"`
	// Segments：追加段（段库里的 id 列表，**顺序 = 追加顺序**）。
	// 拼装 = base（`system_prompt`）+ 逐段 `"\n\n"` 拼接 —— **纯字符串拼接**，
	// 无替换无递归（`state.AssembleSystemPrompt`，唯一实现处）。
	Segments []string `json:"segments,omitempty"`
	// LatestPromptSegments：只在出站时追加到最新一条 user message；不写入 messages，不作为之后的历史。
	LatestPromptSegments []string `json:"latest_prompt_segments,omitempty"`
	// PresetID：这个 Agent 绑定的 ST 原始预设（tavern_presets.id）。空 = 用 PromptEntries/base。
	// 绑定后由 chat 在出站装配时现读原始 JSON → tavern.Parse；不复制条目。
	PresetID string `json:"preset_id,omitempty"`
	// PromptEntries：手工/高级提示词计划（为空 = 老行为：base + segments）。
	PromptEntries []PromptEntry            `json:"prompt_entries,omitempty"`
	Abilities     map[string]AbilityToggle `json:"abilities,omitempty"`
	// PrependState：出站时把当前状态表渲染成 `<current_state>` 块，贴到用户句首。
	// 缺省 = 关（只有 RP 这类 Agent 需要；一般问答用不到）。
	PrependState *bool `json:"prepend_state,omitempty"`
}

type AgentModel struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// Segment：一段可复用的提示词（"system prompt segment"，用户定 2026-10-11）。
//
// 住 `agents.json` 顶层（与"没有 abilities.json"同一条思路：一个文件 = 人格 + 段，
// 卡带导出天然完整）；agent 用 `segments: [id…]` 引用，拼装 = base + 逐段拼接。
type Segment struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Imported：**来源标记**（2026-10-11 用户定）—— true = 这条是从别处导入的
	// （卡带或 ST 预设；界面显示「导入」徽标）。记的是**从哪来**，用户编辑不清标；
	// 删掉就是删掉。
	Imported bool `json:"imported,omitempty"`
	// PresetID / PresetName：从 SillyTavern 预设的「有效内容」逐条导入时记下来源
	// （2026-11-11 用户定：「用于区分自编写和导入的模板」）。卡带导入没有预设，留空。
	// PresetName 是导入当时的文件名快照 —— 预设后来被删掉，也还知道这段从哪来。
	PresetID   string `json:"preset_id,omitempty"`
	PresetName string `json:"preset_name,omitempty"`
}

type AgentsConfig struct {
	DefaultAgent        string    `json:"default_agent"`
	Segments            []Segment `json:"segments,omitempty"`
	Agents              []Agent   `json:"agents"`
	HiddenBuiltinAgents []string  `json:"hidden_builtin_agents,omitempty"`
}

// FirstMessageOf：这个 agent 的首段对话（trim；空 = 没配）。
func (c AgentsConfig) FirstMessageOf(agentID string) string {
	agent, ok := c.Resolve(agentID)
	if !ok {
		return ""
	}
	return strings.TrimSpace(agent.FirstMessage)
}

// GreetingsOf：这个 agent 的全部可用开场白（首段在前、备用按原顺序）。
// 空串与纯空白条目被跳过 —— greeting_index 只对「真正能显示的开场白」计数。
func (c AgentsConfig) GreetingsOf(agentID string) []string {
	agent, ok := c.Resolve(agentID)
	if !ok {
		return nil
	}
	raw := make([]string, 0, 1+len(agent.AlternateGreetings))
	raw = append(raw, agent.FirstMessage)
	raw = append(raw, agent.AlternateGreetings...)
	out := make([]string, 0, len(raw))
	for _, text := range raw {
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// Validate 校验完整的智能体和片段目录，启动读取与保存使用同一份规则。
func (c AgentsConfig) Validate() error {
	for _, id := range c.HiddenBuiltinAgents {
		if !IsBuiltinAgent(id) {
			return fmt.Errorf("隐藏的内置智能体不存在：%s", id)
		}
	}
	if err := c.ValidateSegments(); err != nil {
		return err
	}
	if err := c.ValidatePromptEntries(); err != nil {
		return err
	}
	for _, agent := range c.Agents {
		if IsBuiltinAgent(agent.ID) {
			return fmt.Errorf("内置智能体 id 保留：%s", agent.ID)
		}
		switch agent.Kind {
		case "", "prompt":
		case "flow":
			if agent.Flow == nil {
				return fmt.Errorf("FlowAgent %q 缺少 flow 图", agent.ID)
			}
			if err := flow.Validate(*agent.Flow); err != nil {
				return fmt.Errorf("FlowAgent %q 图不合法：%w", agent.ID, err)
			}
		default:
			return fmt.Errorf("agent %q 类型只能是 prompt 或 flow", agent.ID)
		}
		if agent.DefaultModel != nil {
			provider, model := strings.TrimSpace(agent.DefaultModel.Provider), strings.TrimSpace(agent.DefaultModel.Model)
			if (provider == "") != (model == "") {
				return fmt.Errorf("agent %q 的 default_model 必须同时包含 provider 和 model", agent.ID)
			}
			if provider != agent.DefaultModel.Provider || model != agent.DefaultModel.Model {
				return fmt.Errorf("agent %q 的 default_model provider/model 不能包含首尾空白", agent.ID)
			}
		}
		if agent.Avatar != nil {
			if err := agent.Avatar.Validate(); err != nil {
				return fmt.Errorf("agent %q 的 avatar：%w", agent.ID, err)
			}
		}
	}
	return nil
}

// ValidatePromptEntries：PromptEntry 的写入/启动校验（与段引用同一条纪律：写了不生效要当场报）。
func (c AgentsConfig) ValidatePromptEntries() error {
	for _, agent := range c.Agents {
		seen := map[string]bool{}
		for index, entry := range agent.PromptEntries {
			id := strings.TrimSpace(entry.ID)
			if id == "" {
				return fmt.Errorf("agent %q 的 prompt_entries[%d] 没有 id", agent.ID, index)
			}
			if seen[id] {
				return fmt.Errorf("agent %q 的 prompt_entries id 重复：%s", agent.ID, id)
			}
			seen[id] = true
			switch strings.TrimSpace(entry.Role) {
			case "system", "user", "assistant":
			default:
				return fmt.Errorf("agent %q 的 prompt_entries[%s] role 不认识：%q（只能是 system / user / assistant）", agent.ID, id, entry.Role)
			}
			position := strings.TrimSpace(entry.Position)
			if position == "" {
				position = "relative"
			}
			switch position {
			case "relative":
			case "absolute":
				if entry.Depth < 0 || entry.Order < 0 {
					return fmt.Errorf("agent %q 的 prompt_entries[%s] depth/order 不能为负", agent.ID, id)
				}
			default:
				return fmt.Errorf("agent %q 的 prompt_entries[%s] position 不认识：%q（只能是 relative / absolute）", agent.ID, id, entry.Position)
			}
			if strings.TrimSpace(entry.Content) == "" {
				return fmt.Errorf("agent %q 的 prompt_entries[%s] 正文为空", agent.ID, id)
			}
		}
	}
	return nil
}

func (c AgentsConfig) Get(id string) (Agent, bool) {
	for _, agent := range c.Agents {
		if agent.ID == id {
			return agent, true
		}
	}
	return Agent{}, false
}

// Effective 返回完整目录，包括隐藏的内置智能体。
func (c AgentsConfig) Effective() []Agent {
	agents := make([]Agent, 0, len(c.Agents)+2)
	agents = append(agents, BuiltinDefaultAgent(), builtinRolePlayerAgent())
	return append(agents, c.Agents...)
}

// Resolve 按 ID 解析已保存的引用，包括隐藏的内置智能体。
func (c AgentsConfig) Resolve(id string) (Agent, bool) {
	switch id {
	case DefaultAgentID:
		return BuiltinDefaultAgent(), true
	case RolePlayerAgentID:
		return builtinRolePlayerAgent(), true
	default:
		return c.Get(id)
	}
}

// ProviderStrategy：把多个真实「渠道 + 模型」映射成一个虚拟模型。
//
// 当前只有优先级模式：candidates 按数组顺序尝试，前一个失败才用下一个。
// provider 字段指向 providers.json 里的真实渠道；不允许再指向另一个策略组。
type ProviderStrategy struct {
	Model      string              `json:"model"`
	Candidates []StrategyCandidate `json:"candidates"`
	// Mode：保留字段；空 / priority = 按顺序回退。
	Mode string `json:"mode,omitempty"`
}

type StrategyCandidate struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// Provider：一个渠道（密钥就写在这一条里；接口只回 has_key）。
//
// `Vendor`（找谁）× `Protocol`（说什么话）。
type Provider struct {
	// LocalToolProvider 指定执行 web_search/web_fetch 的 DeepSeek 渠道。空值只在 DeepSeek 自身启用这两个本地工具。
	LocalToolProvider string `json:"local_tool_provider,omitempty"`
	ID                string `json:"id"`
	GroupID           string `json:"group_id,omitempty"`
	Disabled          bool   `json:"disabled,omitempty"`
	Name              string `json:"name"`
	// Alias：渠道在界面上的**别名**（可选，2026-11-09 用户定）。
	// 空 = 沿用原有的显示回退（name → vendor_name / id）；它**只管显示** ——
	// 会话、模型、路由引用的一直是 `id`，别名不参与任何匹配，也不许拿来当 id。
	Alias    string            `json:"alias,omitempty"`
	Vendor   string            `json:"vendor"`   // 找谁（空 = custom）
	Protocol string            `json:"protocol"` // 说什么话（空 = 缺省 chat）
	BaseURL  string            `json:"base_url"`
	Headers  map[string]string `json:"headers"`
	APIKey   string            `json:"api_key"`
	// ModelFilter：**模型筛选器**（2026-10-22 用户定）—— 发现到的模型里，只有 id 命中**任意一条规则**的
	// 才导入；空（或纯空白）= 不筛，全都要。
	//
	// 聚合站的模型动辄几百条（OpenRouter 实测 470 个），真正常用的就几个 ⇒ 用几条子串把列表切小。
	// 语义**只有一份**：`registry.SplitModelFilter` / `ValidateModelFilter` / `FilterModels`
	// （别在别处再写一遍）：
	//   - **多条规则用半角逗号分隔，命中任意一条就算中**（2026-10-28 用户定）：
	//     `deepseek,mimo` ⇒ `deepseek-v4-flash` 与 `mimo-v2.6-flash` **都**导入 ——
	//     「因为它们分别满足了一个规则」。是 **OR**，不是 AND；
	//   - **每条都是子串**匹配模型 id（`upstream_id`；`openai/` 这类前缀也一起比）：`gpt` 命中
	//     `openai/gpt-5`、`gpt-6`、`openai/gpt-5.6-sol`；
	//   - **不分大小写**（id 里大小写混着：`meta-llama/Llama-3.3-70B`）；
	//   - **不支持通配符 / 布尔**：`*` 会被**拒绝**（它没有"全部"的意思；要全部就留空）；
	//   - 每条首尾空白吃掉、空条丢掉（`gpt,,claude,` ⇒ 两条规则）；分隔符**只有半角逗号**。
	//
	// ⚠ 它与"刷新时没见到的删行"是同一套账：改了筛选器**要再刷一次**才生效 —— 刷完不匹配的旧行会被删掉
	// （模型是可再发现的数据，刷新就回来；但那些行上的用户覆盖（display_name / context_override）也跟着没）。
	ModelFilter string `json:"model_filter"`
	// MaxConcurrency：这家 endpoint 的**最大并发请求数**（0 = 不额外限制）。
	// 高级压缩的作业并发还会再取 min；它保护的是"同一家上游同时最多几个"这个事实。
	MaxConcurrency int `json:"max_concurrency,omitempty"`
	// Identity：空 = 跟随服务器默认（最终默认是 pi）。
	Identity string `json:"identity"`
	// ClientUAOverride：直接覆写 UA 字符串（默认空）。**优先级最高** —— 高过身份与服务器默认。
	ClientUAOverride string `json:"client_ua_override"`
	// SessionHeader：会话 id 透传成哪个头。nil = 按 kind 默认（opencode 系 = `x-opencode-session`）；
	// "" = 明确不发；其它 = 用这个名字。
	SessionHeader *string `json:"session_header"`
	// ReasoningField：回传思考用哪个字段名。nil = 按 kind 默认；"" = 不回传。
	ReasoningField *string `json:"reasoning_field"`
	// AllowTools：允许工具透传（默认关）。开了才把 tools / tool_calls 原样发给上游。
	AllowTools *bool `json:"allow_tools"`
	// ToolResultName：工具结果消息里带不带函数名（对应 Pi 的 requiresToolResultName）。
	ToolResultName *bool     `json:"tool_result_name"`
	Stream         *bool     `json:"stream"`          // 缺省 = 开
	StoreReasoning *bool     `json:"store_reasoning"` // 缺省 = 开
	Timeouts       *Timeouts `json:"timeouts"`
	// Endpoints：预设专用（protocol → 整条 URL 的端点表）；只透传，校验在 providers 侧 ——
	// 配置里写了会被忽略+log（不断老配置）。
	Endpoints map[string]string `json:"endpoints,omitempty"`
	// HiddenInPicker：勾选后这条渠道的所有模型不出现在 `GET /models`（模型选择器）。
	// 设置里的渠道与模型仍在 `GET /providers` 里可见；策略组候选也仍可引用它们。
	HiddenInPicker bool `json:"hidden_in_picker,omitempty"`
	// Strategy：非空 = 这是一条**策略组**（vendor=strategy）。
	// 它不直接发请求，而是按 candidates 的顺序把调用转给真实渠道。
	Strategy *ProviderStrategy `json:"strategy,omitempty"`
	// ModelDefineRules：**这条渠道自己的**模型定义规则（可选）。
	//
	// 应用顺序：全局 config.model_define_rules 先，渠道的这张表后；后者只负责覆盖前者，
	// 所以渠道规则永远优先。`is_final` 只在各自那一层里停止，不会挡住另一层。
	ModelDefineRules []ModelDefineRule `json:"model_define_rules,omitempty"`
}

type Timeouts struct {
	ConnectSeconds float64 `json:"connect_seconds"`
	TotalSeconds   float64 `json:"total_seconds"`
}

type ProvidersConfig struct {
	Providers []Provider      `json:"providers"`
	Groups    []ProviderGroup `json:"groups,omitempty"`
}

// AgentWrites 串行化 agents.json 的完整读改写，由调用方持锁。
var AgentWrites sync.Mutex

// ConfigWrites 串行化 config.json 的完整读改写，由调用方持锁。
var ConfigWrites sync.Mutex

// PrefsWrites 串行化 prefs.json 的完整读改写，由调用方持锁。
var PrefsWrites sync.Mutex

// ProviderWrites 串行化渠道配置修改与发现结果提交，不跨上游请求持锁。
var ProviderWrites sync.Mutex

func (c ProvidersConfig) Get(id string) (Provider, bool) {
	for _, provider := range c.Providers {
		if provider.ID == id {
			return provider, true
		}
	}
	return Provider{}, false
}

// Load 全部读一遍（任何一个文件缺了都照跑）。
func Load(paths Paths) (chat ChatConfig, agents AgentsConfig, providers ProvidersConfig, err error) {
	cfg, err := LoadConfig(paths)
	chat = cfg.Chat
	if err != nil {
		return
	}
	if agents, err = LoadAgents(paths); err != nil {
		return
	}
	if providers, err = LoadProviders(paths); err != nil {
		return
	}
	return
}

// LoadAgents 读取并校验 agents.json。缺文件时使用默认配置。
func LoadAgents(paths Paths) (AgentsConfig, error) {
	file, err := readAgentsFile(paths)
	if err != nil {
		return AgentsConfig{}, err
	}
	if len(file.BuiltinAgentMigration) != 0 {
		return AgentsConfig{}, fmt.Errorf("agents.json：内置智能体迁移尚未完成")
	}
	if err := file.Validate(); err != nil {
		return AgentsConfig{}, fmt.Errorf("agents.json：%w", err)
	}
	return file.AgentsConfig, nil
}

// DefaultProviders：全新装（还没有 providers.json）的内置渠道表（目前只有 dummy 一条）。
// 为什么必须有它：config.Defaults 默认就是 `dummy/dummy`（"开箱立刻有回话"），可全新装没有
// providers.json ⇒ SelectBackend 找不到渠道 ⇒ 落 fallback ⇒ 第一句话回"未配置模型"
// （2026-10-14 走查实测咬到）。**只认"文件缺失"这一种情况** —— 用户真把渠道删光了
// （文件在、列表空）就尊重他，回 fallback 是正确行为。
func DefaultProviders() ProvidersConfig {
	return ProvidersConfig{Providers: []Provider{{ID: "dummy", Vendor: "dummy"}}}
}

// LoadProviders：读 `providers.json` 的唯一入口（`Load` 与 HTTP 层都走它，口径不许分家）。
func LoadProviders(paths Paths) (ProvidersConfig, error) {
	raw, err := os.ReadFile(paths.Config("providers.json"))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultProviders(), nil
	}
	if err != nil {
		return ProvidersConfig{}, err
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return ProvidersConfig{}, fmt.Errorf("providers.json：配置必须为 JSON 对象")
	}
	var providers ProvidersConfig
	if err := json.Unmarshal(raw, &providers); err != nil {
		return ProvidersConfig{}, err
	}
	for i := range providers.Groups {
		providers.Groups[i].Name = strings.TrimSpace(providers.Groups[i].Name)
	}
	if err := providers.ValidateProviderGroups(); err != nil {
		return ProvidersConfig{}, fmt.Errorf("providers.json：%w", err)
	}
	for index := range providers.Providers {
		if err := ValidateModelDefineRules(providers.Providers[index].ModelDefineRules); err != nil {
			return ProvidersConfig{}, fmt.Errorf("providers.json[%s]：%w", providers.Providers[index].ID, err)
		}
	}
	return providers, nil
}

// SaveJSON 使用同目录的独占临时文件整体写回，文件权限为 0600。
func SaveJSON(path string, value any) error {
	return saveJSON(path, value, false)
}

func saveJSON(path string, value any, durable bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	encoder := json.NewEncoder(tmp)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false) // 与 Rust 版的 serde 一致：文件里别出现 \u003c
	encodeErr := encoder.Encode(value)
	if encodeErr == nil && durable {
		encodeErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if encodeErr != nil {
		return encodeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp.Name(), path); err != nil || !durable {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
