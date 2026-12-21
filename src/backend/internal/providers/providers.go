// Package providers 管理上游渠道和协议适配。
// 渠道身份、路由头、超时及并发限制在此统一处理。
package providers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"microchat/internal/logx"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"microchat/internal/config"
	"microchat/internal/model"
)

// Vendor：渠道背后是**找谁**（哪家上游）。它决定 base_url、必需头、以及几家特有的兼容开关。
type Vendor string

// VendorName：这个 vendor 的中文名（认不出来就回 id 本身 —— 界面永远有字可显示）。
func (v Vendor) VendorName() string {
	if name, ok := presetNames[v]; ok {
		return name
	}
	return string(v)
}

const (
	VendorDummy      Vendor = "dummy"       // 不联网：请求照拼（调试页看得到），但不发
	VendorOpenAI     Vendor = "openai"      // 官方 OpenAI（api.openai.com）
	VendorAnthropic  Vendor = "anthropic"
	VendorGoogle     Vendor = "google"
	VendorOpenRouter Vendor = "openrouter"  // OpenRouter
	VendorDeepseek   Vendor = "deepseek"    // DeepSeek 官方（api.deepseek.com，OpenAI 兼容）
	VendorXAI        Vendor = "xai"         // xAI（api.x.ai/v1，OpenAI 兼容）
	VendorOpenCodeGo Vendor = "opencode-go" // OpenCode Go（网关按客户端身份放行）
	VendorOpenCode   Vendor = "opencode"    // OpenCode（同上，非 Go 套餐）
	VendorStrategy   Vendor = "strategy"    // 策略组：把调用按顺序转给多个真实渠道
	VendorOllama     Vendor = "ollama"      // 本地
	VendorLMStudio   Vendor = "lmstudio"    // 本地
	VendorTypesafe   Vendor = "typesafe"    // Typesafe（SystemOne 协议）
	VendorCustom     Vendor = "custom"      // 自定义端点：端点全靠配置给，按 OpenAI 兼容对待
)

// Protocol：渠道**说什么话**（线协议）。与 Vendor 正交，由 Validate 做兼容矩阵检查。
type Protocol string

const (
	// ProtocolChatCompletion：OpenAI Chat Completion（`/chat/completions`）—— 缺省。
	ProtocolChatCompletion Protocol = "openai-chat-completion"
	// ProtocolOpenAIResponse：OpenAI Response（`/responses`）—— opencode 系/openrouter/custom 可走。
	ProtocolOpenAIResponse Protocol = "openai-response"
	ProtocolAnthropic Protocol = "anthropic-messages"
	ProtocolGemini    Protocol = "gemini-generate-content"
	// ProtocolSystemOne：JEV SystemOne（BaseURL verbatim 即整条 URL）。
	ProtocolSystemOne Protocol = "systemone"
)

// Identity：以什么身份自报家门。OpenCode 官方要求"用自己的标识，别用库名"（`node-fetch` 就是被拒那类）。
type Identity string

const (
	// IdentityMicrochat：默认。`user-agent: microchat/<版本>`（官方明确允许自报家门）。
	IdentityMicrochat Identity = "microchat"
	// IdentityPi：**逐字照 Pi** —— 有些网关只认已验证的客户端时用这个。
	IdentityPi Identity = "pi"
	// IdentityBare：什么都不装（Go 原生那套）。对 OpenCode 系会失败 —— 那是它的定义。
	IdentityBare Identity = "bare"
)

// CacheRetention：提示词缓存的档位（照 Pi 的 `"none" | "short" | "long"`）。
type CacheRetention string

const (
	// CacheAuto：不指定，按 provider 自动决定（Pi 的默认行为）。
	CacheAuto CacheRetention = "auto"
	// CacheNone：**子调用**（摘要/标题这类 one-off）用它 —— 不写缓存。
	CacheNone CacheRetention = "none"
	// CacheLong：长缓存（能支持才发）。
	CacheLong CacheRetention = "long"
)

// Version：自报版本用。
const Version = "0.1.0"

// Provider：一个渠道（`config/providers.json` 里的一条）。
//
// `Vendor`（找谁）× `Protocol`（说什么话）。
type Provider struct {
	ID       string            `json:"id"`
	Disabled bool              `json:"disabled,omitempty"`
	Name     string            `json:"name"`
	Vendor   Vendor            `json:"vendor"`
	Protocol Protocol          `json:"protocol"`
	BaseURL  string            `json:"base_url"`
	Headers  map[string]string `json:"headers"`
	APIKey   string            `json:"api_key"`
	// Identity：空 = 跟随服务器默认（服务器也没写 ⇒ **pi**）。以什么身份自报家门。
	Identity Identity `json:"identity"`
	// ClientUAOverride：**直接覆写 UA**（默认空）。优先级**高于**身份与服务器默认。
	ClientUAOverride string `json:"client_ua_override"`
	// MaxConcurrency：endpoint 并发上限（0 = 不额外限制，由调用方自己控）。
	MaxConcurrency int `json:"max_concurrency,omitempty"`
	// SessionHeader：会话 id 透传成哪个头。nil = 按 kind 默认（opencode 系 = `x-opencode-session`）；
	// "" = 明确不发；其它 = 用这个名字。
	SessionHeader *string `json:"session_header"`
	// ReasoningField：**回传思考**用哪个字段名。nil = 按 kind 默认；"" = 不回传。
	ReasoningField *string `json:"reasoning_field"`
	// AllowTools：**允许 function tool 透传**（默认关）。开了才把客户端 function 工具与原样回程发给上游 ——
	// 不认识的字段有些上游会直接 400，所以默认不发。provider-native 服务端工具（只有 type）不靠这格：
	// 它们由模型规则 + Responses 协议显式声明，属于已知能力。
	AllowTools *bool `json:"allow_tools"`
	// ToolResultName：工具结果消息里带不带函数名（Pi 的 `requiresToolResultName`）。
	ToolResultName *bool     `json:"tool_result_name"`
	Timeouts       *Timeouts `json:"timeouts"`
	Stream         *bool     `json:"stream"`
	StoreReasoning *bool     `json:"store_reasoning"`
	// StrategyConfig：配置里那条策略组定义（只有 vendor=strategy 才有）。
	StrategyConfig *config.ProviderStrategy `json:"-"`
	// Strategy：运行时展开的候选渠道；由 ForModelInGroup 填。它不参与 JSON / 上游请求。
	Strategy *Strategy `json:"-"`
	// Endpoints：protocol → 整条 URL（verbatim，原样 POST）。**预设专用**：配置里写了忽略+log；
	// 缺省 = 老路（base_url + 后缀）。聚合站（opencode 系/openrouter）才带这张表。
	Endpoints map[Protocol]string `json:"endpoints,omitempty"`
}

func (p Provider) CheckEnabled() error {
	if p.Disabled {
		return fmt.Errorf("渠道 %q 已停用", p.ID)
	}
	return nil
}

type Timeouts struct {
	ConnectSeconds float64 `json:"connect_seconds"`
	TotalSeconds   float64 `json:"total_seconds"`
}

// ChatMessage 是交给协议适配器的历史。调用 ID 用来配对本地执行结果。
type ChatMessage struct {
	Role       string          `json:"role"`
	Content    string          `json:"content"`
	Reasoning  string          `json:"-"`
	ToolCalls  []ToolCall      `json:"-"`
	ToolCallID string          `json:"-"`
	Name       string          `json:"-"`
	Exchange   *model.Exchange `json:"-"`
}

// Tool：一个工具声明 —— **只进请求体顶层的 `tools` 数组**（不是提示词文本）。
//
// 两种形状共用这一格：
//   - provider-native 服务端工具（`x_search` / `web_search` / `code_execution`）只有 `type`；
//   - 客户端 function tool 是 `{type:"function", function:{…}}`。
//
// `Function` 必须是指针：服务端工具没有 function 字段，零值序列化会多发一个空对象。
type Tool struct {
	Type     string        `json:"type"`
	Function *ToolFunction `json:"function,omitempty"`
	// Local：由我们客户端执行（不是 provider 的服务端工具）。不序列化。
	Local bool `json:"-"`
}

type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	// Strict：**只在工具自己声明了才发**（有些上游见到不认识的字段直接 400）。
	Strict *bool `json:"strict,omitempty"`
}

// Request：一次上游调用。**SessionID 必填**（见包注释）。
type Request struct {
	Model          string
	Messages       []ChatMessage
	SessionID      string
	CacheRetention CacheRetention
	MaxTokens      int
	Temperature    *float64
	// ThinkingLevel：**统一七档**（off/minimal/low/medium/high/xhigh/max；空串 = 跟随模型默认）。
	// 由这里按 vendor/model 映射成各家真正认识的字段；别把厂商字符串带出这一层。
	ThinkingLevel string
	// ToolChoice 可以为 auto / required / none 或已声明的函数名；协议适配器负责编码。
	Tools      []Tool
	ToolChoice string
	// Override：请求体顶层**最后**写入的覆盖（原样 JSON 值；允许覆盖任何 key）。
	Override map[string]json.RawMessage
	Stream   bool
	// 预演可记录消息索引与编码后首个请求项的对应关系。
	previewItem func(messageIndex, itemIndex int)
}

// presets：vendor 的内建定义。**只放端点和兼容开关，不搬模型目录**（模型是发现来的）。
type preset struct {
	baseURL       string
	apiKeyEnvs    []string
	supportsUsage bool // stream_options.include_usage
	supportsStore bool // store: false
	// supportsCost：上游会报**这一发实际扣了多少钱**（OpenRouter 的 usage.cost）。
	// 不支持的渠道即便回了 cost（包括 0）也不该上屏 —— 那不是"免费"，是"这家不报"。
	supportsCost bool
	longCache    bool // prompt_cache_retention: "24h"
	maxTokensOld bool // 用 max_tokens 而不是 max_completion_tokens
	// sessionHeader：会话头（opencode 系必需）
	sessionHeader string
	// reasoningField：**回传思考**时用哪个字段名（"" = 不回传）。
	// 认三种是照 Pi：`reasoning` / `reasoning_content` / `reasoning_text`（各家不同）。
	reasoningField string
	// responsesPath：Response 协议相对 base 的路径（opencode-go/opencode 是 "/responses"；其余空）。
	// ApplyPreset 只在它非空时才填 Endpoints[openai-response]。
	responsesPath string
}

var presets = map[Vendor]preset{
	// 旧名：端点由配置供给（可能是任何 OpenAI 兼容服务），但语义与 custom 一致的那部分照给
	VendorCustom:     {supportsUsage: true, supportsStore: true},
	VendorOpenAI:     {baseURL: "https://api.openai.com/v1", apiKeyEnvs: []string{"OPENAI_API_KEY"}, supportsUsage: true, supportsStore: true, longCache: true},
	VendorAnthropic:  {baseURL: "https://api.anthropic.com", apiKeyEnvs: []string{"ANTHROPIC_API_KEY"}},
	VendorGoogle:     {baseURL: "https://generativelanguage.googleapis.com", apiKeyEnvs: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}},
	VendorOpenRouter: {baseURL: "https://openrouter.ai/api/v1", apiKeyEnvs: []string{"OPENROUTER_API_KEY"}, supportsUsage: true, supportsCost: true},
	// DeepSeek 官方：OpenAI 兼容（`/chat/completions` + `/models` 同形）；思考字段用官方的 `reasoning_content`
	//（接收侧三种全认，发送侧用它 —— 也是 `wireMessages` 里"deepseek vendor 字段必须在"那条规则的落点）。
	VendorDeepseek: {baseURL: "https://api.deepseek.com", apiKeyEnvs: []string{"DEEPSEEK_API_KEY"}, supportsUsage: true, reasoningField: "reasoning_content"},
	// xAI（Grok）：OpenAI 兼容；/models 可发现；思考字段同为 reasoning_content。
	VendorXAI:        {baseURL: "https://api.x.ai/v1", apiKeyEnvs: []string{"XAI_API_KEY"}, supportsUsage: true, reasoningField: "reasoning_content"},
	VendorOpenCodeGo: {baseURL: "https://opencode.ai/zen/go/v1", apiKeyEnvs: []string{"OPENCODE_API_KEY"}, supportsUsage: true, maxTokensOld: true, sessionHeader: "x-opencode-session", reasoningField: "reasoning_content", responsesPath: "/responses"},
	VendorOpenCode:   {baseURL: "https://opencode.ai/zen/v1", apiKeyEnvs: []string{"OPENCODE_API_KEY"}, supportsUsage: true, maxTokensOld: true, sessionHeader: "x-opencode-session", reasoningField: "reasoning_content", responsesPath: "/responses"},
	VendorStrategy:   {},
	VendorOllama:     {baseURL: "http://127.0.0.1:11434/v1", supportsUsage: false},
	VendorLMStudio:   {baseURL: "http://127.0.0.1:1234/v1", supportsUsage: false},
	VendorTypesafe:   {baseURL: "https://api.typesafe.ai/v1/systemone", apiKeyEnvs: []string{"TYPESAFE_API_KEY", "JEV_API_KEY"}},
	VendorDummy:      {},
}

// ResolveProtocolFor：路由表**有行**时以它为准；**没有行**时用渠道配置的 protocol 兜底。
// 路由表按渠道 ID 和模型 ID 查。
//
// 为什么要有兜底：`providers.json` 的 `protocol` 是用户明确选择（例如 xAI 必须走 Responses），
// 而 `model_route` 是发现数据、可能没刷/没这一行；没有行就把用户的选择丢回 chat，
// 等于让“界面上选的是 response、实际发的是 chat”这种静默错配长期存在。
// 旧网关的发现表只在两套 OpenAI 协议间选路。原生协议由渠道明确配置。
func ResolveProtocolFor(lookup func(providerID, upstreamID string) (string, bool), providerID, model string, fallback Protocol) Protocol {
	if lookup != nil {
		if api, ok := lookup(providerID, model); ok {
			if api == "openai-responses" {
				return ProtocolOpenAIResponse
			}
			return ProtocolChatCompletion
		}
	}
	if fallback != "" {
		return fallback
	}
	return ProtocolChatCompletion
}

// ForModel 在生成和预演的各入口统一解析最终协议。路由表按渠道 ID 查，配置提供缺省协议。
func ForModel(c config.Provider, modelID string, lookup func(string, string) (string, bool)) Provider {
	p := FromConfig(c)
	if p.Vendor != "" && p.Vendor != VendorDummy && !p.EffectiveProtocol().native() {
		p.Protocol = ResolveProtocolFor(lookup, p.ID, modelID, p.Protocol)
	}
	return p
}

// EffectiveVendor：渠道的 vendor；空值不兜底，交给 Validate 报错。
func (p Provider) EffectiveVendor() Vendor { return p.Vendor }

// ReportsCost：这家渠道会不会报"这一发花了多少钱"。
//
// 只有 OpenRouter 报；其余渠道归一化时可能连"免费"和"没报"都分不开 ——
// 所以不支持的渠道**一律不带 cost_usd**（不是显示成 $0，是压根不显示）。
func (p Provider) ReportsCost() bool {
	return presets[p.EffectiveVendor()].supportsCost
}

// EffectiveProtocol 仅为省略协议的渠道应用默认值。
func (p Provider) EffectiveProtocol() Protocol {
	if p.Protocol != "" {
		return p.Protocol
	}
	switch p.EffectiveVendor() {
	case VendorAnthropic:
		return ProtocolAnthropic
	case VendorGoogle:
		return ProtocolGemini
	}
	return ProtocolChatCompletion
}

// Normalize：把空 Vendor / Protocol 收敛成 custom × chat。
func (p Provider) Normalize() Provider {
	p.Vendor = p.EffectiveVendor()
	p.Protocol = p.EffectiveProtocol()
	return p
}

// Validate：vendor×protocol 兼容矩阵（错配 loud error）。
//
//   - chat-completion ← dummy、openai、openrouter、deepseek、opencode-go、
//     opencode、ollama、lmstudio、custom；custom 必须有 base_url（端点全靠配置给）。
//   - openai-response ← openai、opencode-go、opencode、openrouter、custom、xai；custom 必须有 base_url
//     或 Endpoints[openai-response]（端点全靠配置给）；其余 vendor 走它直接错配。
//   - systemone ← typesafe、openrouter、custom；base_url 非空（verbatim 整条 URL）。
func (p Provider) Validate() error {
	vendor := p.EffectiveVendor()
	protocol := p.EffectiveProtocol()
	if vendor == VendorStrategy {
		return validateStrategyConfig(p)
	}
	if p.StrategyConfig != nil {
		return fmt.Errorf("providers: 只有 vendor=strategy 的渠道可以配置 strategy")
	}
	switch protocol {
	case ProtocolAnthropic, ProtocolGemini:
		if vendor != VendorCustom && (vendor != VendorAnthropic || protocol != ProtocolAnthropic) && (vendor != VendorGoogle || protocol != ProtocolGemini) {
			return fmt.Errorf("providers: vendor %q 不支持 protocol %q", vendor, protocol)
		}
		if vendor == VendorCustom && strings.TrimSpace(p.BaseURL) == "" {
			return fmt.Errorf("providers: custom 缺少 %s 的 base_url", protocol)
		}
		return nil
	case ProtocolOpenAIResponse:
		switch vendor {
		case VendorOpenAI, VendorOpenCodeGo, VendorOpenCode, VendorOpenRouter, VendorCustom, VendorXAI:
		default:
			return fmt.Errorf("providers: vendor %q 不支持 protocol %q", vendor, protocol)
		}
		if vendor == VendorCustom && strings.TrimSpace(p.BaseURL) == "" &&
			strings.TrimSpace(p.Endpoints[ProtocolOpenAIResponse]) == "" {
			return fmt.Errorf("providers: custom 缺少 base_url（端点全靠配置给，或配 endpoints[openai-response]）")
		}
		return nil
	case ProtocolSystemOne:
		switch vendor {
		case VendorTypesafe, VendorOpenRouter, VendorCustom:
		default:
			return fmt.Errorf("providers: vendor %q 不支持 protocol %q", vendor, protocol)
		}
		if strings.TrimSpace(p.BaseURL) == "" {
			return fmt.Errorf("providers: systemone 缺少 base_url（verbatim 整条 URL）")
		}
		return nil
	case ProtocolChatCompletion:
		switch vendor {
		case VendorDummy, VendorOpenAI, VendorOpenRouter, VendorDeepseek, VendorXAI,
			VendorOpenCodeGo, VendorOpenCode, VendorOllama, VendorLMStudio, VendorCustom:
		default:
			return fmt.Errorf("providers: vendor %q 不支持 protocol %q", vendor, protocol)
		}
		if vendor == VendorCustom && strings.TrimSpace(p.BaseURL) == "" {
			return fmt.Errorf("providers: custom 缺少 base_url（端点全靠配置给）")
		}
		return nil
	default:
		return fmt.Errorf("providers: 未知 protocol %q", protocol)
	}
}

// ApplyPreset：把 vendor 的默认值补进 provider（用户显式填了的不动）。
func ApplyPreset(p Provider) Provider {
	preset := presets[p.EffectiveVendor()]
	if p.BaseURL == "" {
		p.BaseURL = preset.baseURL
	}
	if p.APIKey == "" {
		for _, env := range preset.apiKeyEnvs {
			if value := os.Getenv(env); value != "" {
				p.APIKey = value
				break
			}
		}
	}
	// Endpoints：预设专用 —— 聚合站（opencode 系/openrouter）才带这张表（配置里写了 FromConfig 直接忽略+log，
	// 不断老配置）；用户显式填了的不动。
	switch p.EffectiveVendor() {
	case VendorOpenCodeGo, VendorOpenCode, VendorOpenRouter:
		p.Endpoints = maps.Clone(p.Endpoints)
		if p.Endpoints == nil {
			p.Endpoints = map[Protocol]string{}
		}
		if _, ok := p.Endpoints[ProtocolChatCompletion]; !ok {
			if url := urlForEndpoint(p.BaseURL, "/chat/completions"); url != "" {
				p.Endpoints[ProtocolChatCompletion] = url
			}
		}
		if _, ok := p.Endpoints[ProtocolOpenAIResponse]; !ok && preset.responsesPath != "" {
			if url := urlForEndpoint(p.BaseURL, preset.responsesPath); url != "" {
				p.Endpoints[ProtocolOpenAIResponse] = url
			}
		}
	}
	// identity 不在这里兜底：它可能来自"服务器级默认特征"（见 config 的 server.identity），
	// 所以空值要**留着**给上层填；`userAgent` 最后兜到 **pi**。
	return p
}

// userAgent：**默认就是 Pi 的形状**（用户 2026-09-29 定）；`microchat`/`bare` 也可选。
//
// 覆写优先级：`client_ua_override`（逐字照用）> 本渠道 identity > 服务器默认 > **pi**。
func userAgent(p Provider) string {
	if p.ClientUAOverride != "" {
		return p.ClientUAOverride
	}
	if p.Identity == "" || p.Identity == IdentityPi { // 空 = 默认 = Pi
		// 照 Pi：`pi (<platform> <release>; <arch>)`
		return fmt.Sprintf("pi (%s %s; %s)", runtime.GOOS, kernelRelease(), goArchToNode(runtime.GOARCH))
	}
	if p.Identity == IdentityBare {
		return "" // Go 自己会补 Go-http-client/1.1（那是"什么都不装"的定义）
	}
	return "microchat/" + Version
}

func kernelRelease() string {
	body, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return runtime.GOOS
	}
	return strings.TrimSpace(string(body))
}

func goArchToNode(arch string) string {
	switch arch {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	default:
		return arch
	}
}

// sessionHeaderFor：这个渠道发不发会话头、发成什么名字（nil = 按 vendor 默认；"" = 不发）。
func sessionHeaderFor(p Provider) string {
	if p.SessionHeader != nil {
		return *p.SessionHeader
	}
	return presets[p.EffectiveVendor()].sessionHeader
}

// reasoningFieldForModel：这个渠道回传思考用哪个字段名（nil = 按 vendor 默认；"" = 不回传）。
// custom 保留旧的模型名启发式 ——
// 模型名含 `deepseek` 时按 DeepSeek 官方字段回传（否则那一路上启发式永远落空）。
func reasoningFieldForModel(p Provider, model string) string {
	if p.ReasoningField != nil {
		return *p.ReasoningField
	}
	vendor := p.EffectiveVendor()
	if vendor == VendorCustom && isDeepSeekFamily(model) {
		return "reasoning_content"
	}
	return presets[vendor].reasoningField
}

// toolsAllowed：这个渠道允许 **function tool** 透传吗（默认**关** —— 宁可少发，也别让上游因为不认识的字段 400）。
func toolsAllowed(p Provider) bool { return p.AllowTools != nil && *p.AllowTools }

// toolResultNameFor：工具结果消息带不带函数名（默认不带）。
func toolResultNameFor(p Provider) bool { return p.ToolResultName != nil && *p.ToolResultName }

// headersFor：**头的唯一拼装处** —— vendor 预设 → identity → 会话头 → 用户 headers（最后，永远能覆盖）。
func headersFor(p Provider, r Request) map[string]string {
	vendor := p.EffectiveVendor()
	sessionHeader := sessionHeaderFor(p)
	headers := map[string]string{}

	// vendor 的内建头
	switch vendor {
	case VendorOpenAI, VendorOpenRouter:
		// 会话亲和（Pi：openai 发三条，openrouter 只发 x-session-id）
		if sessionHeader == "" && r.SessionID != "" {
			if vendor == VendorOpenRouter {
				headers["x-session-id"] = r.SessionID
			} else {
				headers["session_id"] = r.SessionID
				headers["x-client-request-id"] = r.SessionID
				headers["x-session-affinity"] = r.SessionID
			}
		}
	}
	if vendor == VendorOpenRouter {
		// 归属（Pi 那三样；用户 headers 仍可覆盖）
		headers["HTTP-Referer"] = "https://github.com/zincles/microchat"
		headers["X-OpenRouter-Title"] = "microchat"
		headers["X-OpenRouter-Categories"] = "cli-agent"
	}

	// **必需**的会话头（OpenCode 系；09/05 起缺了就报错）—— 名字可覆写，也可明确关掉
	if sessionHeader != "" {
		headers[sessionHeader] = r.SessionID
	}

	// identity：空 = **pi**（默认；服务器级默认在上层填，这层兜最后一道）
	identity := p.Identity
	if identity == "" {
		identity = IdentityPi
	}
	if ua := userAgent(p); ua != "" {
		headers["User-Agent"] = ua
	}
	if vendor == VendorOpenCodeGo || vendor == VendorOpenCode {
		if identity == IdentityPi {
			headers["x-opencode-client"] = "pi"
		} else if identity == IdentityMicrochat {
			headers["x-opencode-client"] = "microchat"
		}
	}
	// Accept：**流式要 text/event-stream**（SSE 的正确语义；omp 那份日志就是这么发的）。
	// Pi 发的是 application/json（它不讲究这个，网关也不查），但我们要发得像回事。
	if r.Stream {
		headers["Accept"] = "text/event-stream"
	} else {
		headers["Accept"] = "application/json"
	}

	// HTTP 头不分大小写，配置写成 X-Opencode-Session 也能覆盖预设。
	merged := make(map[string]string, len(headers)+len(p.Headers))
	for name, value := range headers {
		merged[http.CanonicalHeaderKey(name)] = value
	}
	for name, value := range p.Headers {
		merged[http.CanonicalHeaderKey(name)] = value
	}
	return merged
}

// thinkingLevelOrder：统一七档，顺序 = UI 从低到高（规范清单住 model，避免 config 再抄一份）。
var thinkingLevelOrder = model.ThinkingLevelOrder

// ThinkingLevels：这个模型**能安全收到**哪些档位（UI 据此裁剪，别把不支持的选项摆出来）。
// 未知模型回全部七档：自定义渠道可能自己认；已知家族按官方模型表裁。
func ThinkingLevels(model string) []string {
	key := normalizeThinkingModel(model)
	switch {
	case strings.Contains(key, "deepseek"):
		return append([]string(nil), thinkingLevelOrder...)
	case strings.Contains(key, "gemini-2-5-pro"):
		return []string{"minimal", "low", "medium", "high"}
	case strings.Contains(key, "gemini-2-5"):
		return []string{"off", "minimal", "low", "medium", "high"}
	case strings.Contains(key, "gemini-3-8"):
		return []string{"low", "medium", "high"}
	case strings.Contains(key, "gemini-3-1-pro"):
		return []string{"low", "medium", "high"}
	case strings.Contains(key, "gemini-3-pro"):
		return []string{"low", "high"}
	case strings.Contains(key, "gemini-3-1-flash-lite-image"):
		return []string{"minimal", "high"}
	case strings.Contains(key, "gemini-4"):
		return []string{"low", "medium", "high"}
	case strings.Contains(key, "gemini-3"):
		return []string{"minimal", "low", "medium", "high"}
	case strings.Contains(key, "claude") && (strings.Contains(key, "4-6") || strings.Contains(key, "4-5")):
		return []string{"low", "medium", "high", "max"}
	case strings.Contains(key, "claude"):
		return []string{"low", "medium", "high", "xhigh", "max"}
	case strings.Contains(key, "glm-5-3"):
		return []string{"low", "high", "max"}
	case strings.Contains(key, "glm-5-2"):
		return append([]string(nil), thinkingLevelOrder...)
	case strings.Contains(key, "gpt-5-5"):
		return []string{"off", "low", "medium", "high", "xhigh"}
	case strings.Contains(key, "gpt-5-6"):
		return []string{"off", "low", "medium", "high", "xhigh", "max"}
	case strings.Contains(key, "gpt-6"):
		return []string{"low", "medium", "high", "xhigh", "max"}
	default:
		return append([]string(nil), thinkingLevelOrder...)
	}
}

// normalizeThinkingModel：模型名的小写归一化（去 `[test]` 前缀、去 `vendor/` 前缀、点号换横线），
// 只服务能力判定；不改真实模型名。
func normalizeThinkingModel(model string) string {
	s := strings.ToLower(strings.TrimSpace(model))
	for strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			break
		}
		s = strings.TrimSpace(s[end+1:])
	}
	if slash := strings.LastIndex(s, "/"); slash >= 0 {
		s = s[slash+1:]
	}
	return strings.ReplaceAll(s, ".", "-")
}

// thinkingEffortFor：统一档 → 这一家真正接受的 reasoning_effort。ok=false = 什么都不发。
// 已知家族里"降级映射"是刻意的（官方 API 有别名/上限），未知模型原样透传。
func thinkingEffortFor(p Provider, model, level string) (string, bool) {
	key := normalizeThinkingModel(model)
	vendor := p.EffectiveVendor()
	switch vendor {
	case VendorDeepseek:
		switch level {
		case "off":
			return "none", true
		case "minimal", "low":
			return "low", true
		case "medium", "high", "xhigh":
			return "high", true
		case "max":
			return "max", true
		}
	case VendorDummy:
		return "", false
	}
	switch {
	case strings.Contains(key, "gemini"):
		switch level {
		case "off":
			// 只有 2.5 Flash / Lite 能关；Pro 与 3/4 不能。UI 已裁剪，这里兜底成最低档。
			if strings.Contains(key, "2-5") && !strings.Contains(key, "2-5-pro") {
				return "none", true
			}
			return "minimal", true
		case "minimal":
			if strings.Contains(key, "gemini-4") || strings.Contains(key, "gemini-2-5") {
				return "low", true
			}
			return "minimal", true
		case "low", "medium", "high":
			return level, true
		case "xhigh", "max":
			return "high", true
		}
	case strings.Contains(key, "claude"):
		switch level {
		case "off", "minimal":
			return "low", true // 无原生对应；UI 已裁剪，兜底不静默变成"关"
		case "low", "medium", "high", "xhigh", "max":
			return level, true
		}
	case strings.Contains(key, "glm-5-3"):
		switch level {
		case "off", "minimal":
			return "low", true // 5.3 不能关；UI 已裁剪
		case "low", "high", "max":
			return level, true
		case "medium":
			return "high", true
		case "xhigh":
			return "max", true
		}
	case strings.Contains(key, "glm-5-2"):
		switch level {
		case "off":
			return "none", true
		case "minimal", "low", "medium", "high", "xhigh", "max":
			return level, true
		}
	case strings.Contains(key, "gpt-5-5"):
		switch level {
		case "off":
			return "none", true
		case "minimal":
			return "low", true
		case "low", "medium", "high", "xhigh":
			return level, true
		case "max":
			return "xhigh", true
		}
	case strings.Contains(key, "gpt-5-6"):
		switch level {
		case "off":
			return "none", true
		case "minimal":
			return "low", true
		case "low", "medium", "high", "xhigh", "max":
			return level, true
		}
	case strings.Contains(key, "gpt-6"):
		switch level {
		case "off", "minimal":
			return "low", true // 6.x 不接受 none/minimal；UI 已裁剪
		case "low", "medium", "high", "xhigh", "max":
			return level, true
		}
	}
	if level == "off" {
		return "none", true
	}
	return level, true
}

// hasToolHistory：这段历史里出现过工具调用或结果吗。
//
// Pi 的用法：有历史但这次没给 tools ⇒ 仍然发一个**空的 `tools: []`**
// （对话里出现过 tool_calls/tool_results 时，Anthropic 经 LiteLLM 转发要求这个参数必须在）。
func hasToolHistory(messages []ChatMessage) bool {
	for _, message := range messages {
		if len(message.ToolCalls) > 0 || message.Role == "tool" {
			return true
		}
	}
	return false
}

// isDeepSeekFamily：模型名里含 `deepseek` 就算（Pi 的 `isDeepSeek` 是同一套启发式）。
func isDeepSeekFamily(model string) bool {
	return strings.Contains(strings.ToLower(model), "deepseek")
}

func isOpenAIOfficial(p Provider) bool {
	u, err := url.Parse(p.BaseURL)
	return err == nil && strings.EqualFold(u.Hostname(), "api.openai.com")
}

// clampPromptCacheKey：OpenAI 对 prompt_cache_key 有长度限制，超了会被拒。
func clampPromptCacheKey(key string) string {
	const limit = 64
	if len(key) <= limit {
		return key
	}
	return key[:limit]
}

// urlForEndpoint：预设拼端点表用 —— baseURL 去尾 `/` + path；baseURL 为空 ⇒ 空。
func urlForEndpoint(baseURL, path string) string {
	if strings.TrimSpace(baseURL) == "" {
		return ""
	}
	return strings.TrimRight(baseURL, "/") + path
}

// BuildSystemOne：拼出打 SystemOne（JEV）协议的那一发（**纯函数**，好测）。**不发**。
//
// 与 Build 的区别：URL = BaseURL **原样**（不拼路径 —— 它本身就是整条 URL）；
// 头只有 Content-Type + Accept: application/json + Authorization（有 key 才发），用户 headers 最后覆盖；
// 体只有 `{"model","state","questions"}`；SessionID 不进头（state 自带上下文）。
func BuildSystemOne(p Provider, model string, state any, questions map[string]any) (*http.Request, error) {
	if err := p.CheckEnabled(); err != nil {
		return nil, err
	}
	p = ApplyPreset(p.Normalize())
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if p.EffectiveProtocol() != ProtocolSystemOne {
		return nil, fmt.Errorf("providers: protocol %q 不走 BuildSystemOne（systemone 才走这里）", p.Protocol)
	}
	if strings.TrimSpace(p.BaseURL) == "" {
		return nil, fmt.Errorf("providers: %s 缺少 base_url（verbatim 整条 URL）", p.ID)
	}
	body, err := json.Marshal(map[string]any{
		"model":     model,
		"state":     state,
		"questions": questions,
	})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequest(http.MethodPost, p.BaseURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if p.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	// 用户显式配置最后合并 ⇒ 永远是最后一句话
	for name, value := range p.Headers {
		request.Header.Set(name, value)
	}
	return request, nil
}

// LastPayload 是预演请求的快照，包含脱敏后的请求头。
type LastPayload struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
	At      int64             `json:"at"`
	// Annotations 标记 messages 或 input 中的预设提示词与注入项。
	Annotations []MessageAnnotation `json:"annotations,omitempty"`
}

// MessageAnnotation 的 Index 是最终请求体中 messages 或 input 数组的下标。
type MessageAnnotation struct {
	Index    int    `json:"index"`
	Type     string `json:"type"` // prompt / injection
	PromptID string `json:"prompt_id,omitempty"`
	Depth    *int   `json:"depth,omitempty"`
	Order    *int   `json:"order,omitempty"`
}

// Snapshot：把一发请求记成可回显的形状（密钥打码）。
func Snapshot(request *http.Request, at time.Time) (LastPayload, error) {
	var body []byte
	if request.Body != nil {
		var err error
		body, err = io.ReadAll(request.Body)
		if err != nil {
			return LastPayload{}, err
		}
		request.Body = io.NopCloser(bytes.NewReader(body))
	}
	headers := map[string]string{}
	for name, values := range request.Header {
		value := strings.Join(values, ", ")
		if value != "" {
			switch strings.ToLower(name) {
			case "authorization":
				value = "Bearer ***"
			case "x-api-key", "x-goog-api-key":
				value = "***"
			}
		}
		headers[name] = value
	}
	return LastPayload{
		Method:  request.Method,
		URL:     request.URL.String(),
		Headers: headers,
		Body:    json.RawMessage(body),
		At:      at.UnixMilli(),
	}, nil
}

// FromConfig：**配置 → 线上形状的唯一转换处**。
//
// 为什么必须有它：`config.Provider` 与 `providers.Provider` 字段名一样但类型不同，
// 各处手搓 `providers.Provider{...}` 时**漏掉一个字段就是静默失效** ——
// 已经真发生过（`identity` 声明了却从没被转过去 ⇒ 配置里写 `"identity":"pi"` 被无声忽略）。
func FromConfig(c config.Provider) Provider {
	// Endpoints 是**预设专用**：配置里写了 ⇒ 忽略 + log（不断老配置）。
	// （类型是 map[Protocol]string，config 侧是 map[string]string —— 但**逐项也不搬**：整张忽略。）
	if len(c.Endpoints) > 0 {
		logx.Warnf("providers: 配置 %q 的 endpoints 是预设专用，已忽略（沿用预设端点表）", c.ID)
	}
	return Provider{
		ID: c.ID, Disabled: c.Disabled, Name: c.Name, Vendor: Vendor(c.Vendor),
		StrategyConfig: c.Strategy,
		Protocol: Protocol(c.Protocol), BaseURL: c.BaseURL,
		Headers: c.Headers, APIKey: c.APIKey, Identity: Identity(c.Identity),
		ClientUAOverride: c.ClientUAOverride, MaxConcurrency: c.MaxConcurrency,
		SessionHeader: c.SessionHeader, ReasoningField: c.ReasoningField,
		AllowTools: c.AllowTools, ToolResultName: c.ToolResultName,
		Timeouts:       configTimeouts(c.Timeouts),
		Stream:         c.Stream,
		StoreReasoning: c.StoreReasoning,
	}
}

func configTimeouts(t *config.Timeouts) *Timeouts {
	if t == nil {
		return nil
	}
	return &Timeouts{ConnectSeconds: t.ConnectSeconds, TotalSeconds: t.TotalSeconds}
}

// PresetInfo：一个内建 vendor 的自述（给界面/客户端列出"可选的预设 provider"用）。
type PresetInfo struct {
	Vendor        Vendor     `json:"vendor"`
	Name          string     `json:"name"`
	BaseURL       string     `json:"base_url"`
	NeedsKey      bool       `json:"needs_key"`
	KeyEnv        string     `json:"key_env"`
	SessionHeader string     `json:"session_header,omitempty"`
	Protocols     []Protocol `json:"protocols"`
	// ProtocolOptions：`Protocols` 的**可选项全貌**（界面直接拿去画下拉，别在界面里另抄一张表）。
	// 每个进程只含**这个 vendor 真能用的**协议；不认识的协议不会出现在下拉里。
	ProtocolOptions []ProtocolOption `json:"protocol_options"`
	// Primary：界面上的"主选"三种（Dummy / 标准 OpenAI 兼容 / OpenCode GO）；其余是便利预设。
	Primary    bool     `json:"primary"`
	Identities []string `json:"identities"`
}

// ProtocolOption：一个协议给界面看的样子（id + 中文名 + 一句人话）。
//
// **中文名只住这儿**（后端）—— 界面另抄一份迟早对不上（多一条协议就漏一个翻译，
// 少一条就留个点不动的死选项）。契约测试钉着"界面不许自己写协议名表"。
type ProtocolOption struct {
	Protocol Protocol `json:"protocol"`
	Label    string   `json:"label"`
	Hint     string   `json:"hint"`
}

// protocolNames：协议的中文名与一句人话（**唯一权威**）。
// 每项同时用于渠道设置和预设目录。
var protocolNames = map[Protocol]ProtocolOption{
	ProtocolChatCompletion: {Protocol: ProtocolChatCompletion, Label: "对话补全", Hint: "最常用，绝大多数服务商都支持"},
	ProtocolOpenAIResponse: {Protocol: ProtocolOpenAIResponse, Label: "应答接口", Hint: "另一种接口格式；部分服务商支持"},
	ProtocolAnthropic:      {Protocol: ProtocolAnthropic, Label: "Anthropic Messages", Hint: "Anthropic 的原生对话接口"},
	ProtocolGemini:         {Protocol: ProtocolGemini, Label: "Gemini 原生接口", Hint: "Google Gemini API 的内容生成接口"},
	ProtocolSystemOne:      {Protocol: ProtocolSystemOne, Label: "SystemOne", Hint: "Typesafe 专用的决策接口"},
}

// ProtocolLabel：协议的中文名（认不出来就回 id 本身 —— 界面永远有字可显示）。
func ProtocolLabel(protocol Protocol) string {
	if option, ok := protocolNames[protocol]; ok {
		return option.Label
	}
	return string(protocol)
}

// ProtocolOptionOf 返回协议登记中的标签与说明。
func ProtocolOptionOf(protocol Protocol) (ProtocolOption, bool) {
	option, ok := protocolNames[protocol]
	return option, ok
}

// primaryKinds：**主选**的三种（新建渠道时只该看到这三个 —— 其余是便利预设）。按 vendor。
var primaryKinds = []Vendor{VendorDummy, VendorCustom, VendorOpenCodeGo}

func isPrimary(vendor Vendor) bool {
	for _, candidate := range primaryKinds {
		if candidate == vendor {
			return true
		}
	}
	return false
}

// vendorProtocols：这个 vendor 支持哪些 protocol（Validate 兼容矩阵的另一面：给界面列"这家能说什么话"用）。
func vendorProtocols(vendor Vendor) []Protocol {
	switch vendor {
	case VendorTypesafe:
		return []Protocol{ProtocolSystemOne}
	case VendorAnthropic:
		return []Protocol{ProtocolAnthropic}
	case VendorGoogle:
		return []Protocol{ProtocolGemini}
	case VendorCustom:
		return []Protocol{ProtocolChatCompletion, ProtocolOpenAIResponse, ProtocolAnthropic, ProtocolGemini, ProtocolSystemOne}
	case VendorStrategy:
		return []Protocol{ProtocolChatCompletion, ProtocolOpenAIResponse}
	case VendorOpenRouter:
		return []Protocol{ProtocolChatCompletion, ProtocolOpenAIResponse, ProtocolSystemOne}
	case VendorOpenAI, VendorOpenCodeGo, VendorOpenCode, VendorXAI:
		return []Protocol{ProtocolChatCompletion, ProtocolOpenAIResponse}
	default:
		return []Protocol{ProtocolChatCompletion}
	}
}

// ProtocolOptionsFor：一个渠道**能换成哪些协议**（带中文名）。
//
// 与 `protocolOptionsFor` 的区别：那个只按 vendor 查表，这个还要把**当前这条渠道自己配的**
// 协议算进来 —— 否则界面会遇到"这条渠道明明跑着 openai-response，下拉里却没有它"（换的时候就
// 把它悄悄改掉了）。当前协议不在已知名单里（手改文件写进来的怪值）也照列，标签回 id。
func ProtocolOptionsFor(p Provider) []ProtocolOption {
	effective := p.EffectiveProtocol()
	list := protocolOptionsFor(p.EffectiveVendor())
	for _, option := range list {
		if option.Protocol == effective {
			return list
		}
	}
	return append(list, ProtocolOption{Protocol: effective, Label: ProtocolLabel(effective), Hint: "当前渠道正在用的协议（不在常规名单里）"})
}

// protocolOptionsFor：这个 vendor 能用的协议**带着中文名**的全貌（顺序 = vendorProtocols）。
// 只放认识的：不认识 = 没有中文名 = 也不该出现在下拉里。
func protocolOptionsFor(vendor Vendor) []ProtocolOption {
	list := make([]ProtocolOption, 0, 3)
	for _, protocol := range vendorProtocols(vendor) {
		if option, ok := protocolNames[protocol]; ok {
			list = append(list, option)
		}
	}
	return list
}

// presetNames：vendor 的中文名（**唯一权威**：`GET /providers/presets` 的 `name` 就打这一份，
// 界面只显示它、不许自己另抄一张翻译表）。
var presetNames = map[Vendor]string{
	VendorCustom:     "自定义",
	VendorDummy:      "本地示例（不联网）",
	VendorOpenAI:     "OpenAI 官方",
	VendorAnthropic:  "Anthropic 官方",
	VendorGoogle:     "Google Gemini 官方",
	VendorOpenRouter: "OpenRouter",
	VendorDeepseek:   "DeepSeek 官方",
	VendorXAI:        "xAI（Grok）",
	VendorOpenCodeGo: "OpenCode Go",
	VendorOpenCode:   "OpenCode (Zen)",
	VendorStrategy:   "策略组",
	VendorOllama:     "Ollama（本地）",
	VendorLMStudio:   "LM Studio（本地）",
	VendorTypesafe:   "Typesafe (SystemOne)",
}

// Presets：全部内建预设（顺序固定 ⇒ 界面上的下拉稳定）。
func Presets() []PresetInfo {
	// 三种主选在前，其余便利预设殿后
	order := []Vendor{VendorDummy, VendorCustom, VendorOpenCodeGo, VendorStrategy, VendorOpenRouter, VendorDeepseek, VendorXAI, VendorOpenCode, VendorOpenAI, VendorAnthropic, VendorGoogle, VendorOllama, VendorLMStudio, VendorTypesafe}
	list := make([]PresetInfo, 0, len(order))
	for _, vendor := range order {
		preset := presets[vendor]
		keyEnv := ""
		if len(preset.apiKeyEnvs) > 0 {
			keyEnv = preset.apiKeyEnvs[0]
		}
		list = append(list, PresetInfo{
			Vendor: vendor, Name: presetNames[vendor], BaseURL: preset.baseURL,
			NeedsKey: len(preset.apiKeyEnvs) > 0 && vendor != VendorDummy, KeyEnv: keyEnv,
			SessionHeader:   preset.sessionHeader,
			Protocols:       vendorProtocols(vendor),
			ProtocolOptions: protocolOptionsFor(vendor),
			Primary:         isPrimary(vendor),
			Identities:      []string{string(IdentityMicrochat), string(IdentityPi), string(IdentityBare)},
		})
	}
	return list
}

// Client：真发。只做一件事：把这个请求发出去并回响应。
type Client struct {
	http         *http.Client
	logOperation string
	recordCall   func(model.CallLog)
}

func NewClient(p Provider) *Client {
	connect, total := 15*time.Second, 300*time.Second // 缺省就像 providers.json 的注释说的：超时必配
	if p.Timeouts != nil {
		if p.Timeouts.ConnectSeconds > 0 {
			connect = time.Duration(p.Timeouts.ConnectSeconds * float64(time.Second))
		}
		if p.Timeouts.TotalSeconds > 0 {
			total = time.Duration(p.Timeouts.TotalSeconds * float64(time.Second))
		}
	}
	return &Client{http: &http.Client{
		Timeout: total,
		Transport: &http.Transport{
			DialContext:         (&net.Dialer{Timeout: connect}).DialContext,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		},
	}}
}

// Do：发出去。**不解析协议**，只把响应交回调用方（流式由上层用成熟 SSE 库处理）。
func (c *Client) Do(request *http.Request) (*http.Response, error) {
	return c.http.Do(request)
}

// GetJSON：GET 一个 JSON 端点（模型发现 `/models` 之类）—— 仍由**这一个**模块碰网络。
func (c *Client) GetJSON(p Provider, path string, out any) error {
	p = ApplyPreset(p)
	url := strings.TrimRight(p.BaseURL, "/") + path
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	// 发现不属于任何会话 ⇒ 不给 SessionID，会话头自然不发（headersFor 只在有值时才加）
	headers := headersFor(p, Request{Model: "*"})
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	if p.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	response, err := c.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("providers: GET %s => %d：%s", path, response.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(response.Body).Decode(out)
}
