package registry

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"microchat/internal/config"
	"microchat/internal/providers"
	"microchat/internal/store"
	"microchat/internal/task"
)

// ── 刷新模型列表（拉上游 `/models` ⇒ **只写发现列**）────────────────────────
//
// 这一份是**唯一**的刷新实现，三处共用：HTTP 的 `POST /providers/{id}/refresh`、
// **启动时的自动刷新**、`-debug refresh-models`。别在客户端里再造第二份 ——
// 第二份几乎必然漏掉"不动用户列"或"这次没见到的删行"里的某一条，而那两条漏了都是**静默**的
// （列表看着正常，数据已经错了）。
//
// 三条口径：
//  1. **发现列与用户列分列**（不变量）：落库只走 `store.RefreshDiscovered` ——
//     `display_name` / `params` / `context_override` / `tokenizer` 一个字不动；
//  2. **这次没见到的删行**（列表 = 上游当前那份），也由那个函数管；
//  3. **跳过谁、失败怎么办**由 `Skip` / `RefreshAll` 定 —— 一个渠道失败**不影响**别的。

// Outcome：一个渠道这一趟的结果（启动那条路与 `-debug refresh-models` 打的就是它）。
type Outcome struct {
	Provider string `json:"provider"`
	// Skipped：**跳过**的原因（空 = 真去刷了）。文案是给人看的，直接打给用户。
	Skipped string `json:"skipped,omitempty"`
	// Models：这次**导入**了几个（已过筛选器；跳过 / 失败时是 0）。
	Models int `json:"models"`
	// Filtered：被模型筛选器挡掉、没导入的个数（0 = 没筛）。有它才说得出"470 个里筛剩 12 个"。
	Filtered int `json:"filtered,omitempty"`
	// Removed：这次没见到、被删掉的旧行（"没见到就删行"那条不变量的可见面）。
	Removed int `json:"removed"`
	// Error：失败原因（空 = 没失败）。**一个渠道失败不影响别的**（各自挂号、各自收尾）。
	Error string `json:"error,omitempty"`
}

var ErrProviderDisabled = errors.New("渠道已停用")

// RefreshOne：**一次刷新的全程**（拉 `/models` → 落库发现列）。唯一的实体实现。
//
// 失败就照实回错（`Outcome` 里不带原因，由调用方填 —— 调用方还要决定挂号那个 Task 记成什么）。
func RefreshOne(provider config.Provider, st *store.Store) (Outcome, error) {
	return refreshOne(provider, st, nil)
}

type discoveryKey struct{ dir, id string }

// 仅保存仍在途的发现，状态由 config.ProviderWrites 保护。
var discoveries = make(map[discoveryKey]*int)

// InvalidateDiscovery 丢弃停用、删除或改名前的发现结果。调用方持有 config.ProviderWrites。
func InvalidateDiscovery(paths config.Paths, id string) {
	delete(discoveries, discoveryKey{paths.ConfigDir, id})
}

func beginDiscovery(paths config.Paths, id string) (config.Provider, func() error, func(), error) {
	current := func() (config.Provider, error) {
		list, err := config.LoadProviders(paths)
		if err != nil {
			return config.Provider{}, err
		}
		p, ok := list.Get(id)
		if !ok {
			return config.Provider{}, store.ErrNotFound
		}
		if p.Disabled {
			return config.Provider{}, ErrProviderDisabled
		}
		return p, nil
	}
	config.ProviderWrites.Lock()
	defer config.ProviderWrites.Unlock()
	p, err := current()
	if err != nil {
		return config.Provider{}, nil, nil, err
	}
	key := discoveryKey{paths.ConfigDir, id}
	count := discoveries[key]
	if count == nil {
		count = new(int)
		discoveries[key] = count
	}
	(*count)++
	check := func() error {
		if discoveries[key] != count {
			return ErrProviderDisabled
		}
		_, err := current()
		return err
	}
	done := func() {
		config.ProviderWrites.Lock()
		defer config.ProviderWrites.Unlock()
		(*count)--
		if *count == 0 && discoveries[key] == count {
			delete(discoveries, key)
		}
	}
	return p, check, done, nil
}

// RefreshConfigured 在联网前读取最新配置，并拒绝提交失效的发现结果。
func RefreshConfigured(paths config.Paths, cfg config.Config, st *store.Store, id string) (Outcome, error) {
	provider, check, done, err := beginDiscovery(paths, id)
	if err != nil {
		return Outcome{Provider: id}, err
	}
	defer done()
	return refreshOne(cfg.WithIdentity(provider), st, check)
}

func refreshOne(provider config.Provider, st *store.Store, check func() error) (Outcome, error) {
	outcome := Outcome{Provider: provider.ID}
	result, err := Probe(provider)
	if err != nil {
		return outcome, err
	}
	enrichStrategyDiscovery(provider, st, &result)
	if check != nil {
		config.ProviderWrites.Lock()
		defer config.ProviderWrites.Unlock()
		if err := check(); err != nil {
			return outcome, err
		}
	}
	// 落库的是**筛选后**的那份 ⇒ 不匹配的旧行会被"没见到就删行"顺手清掉。
	// 这正是"有且只有符合筛选器的模型会被导入"的落地方式（筛选器改了要再刷一次才生效）。
	_, _, removed, err := st.RefreshDiscovered(provider.ID, result.Models, time.Now().UnixMilli())
	if err != nil {
		return outcome, err
	}
	outcome.Models = len(result.Models)
	outcome.Filtered = result.Filtered
	outcome.Removed = removed
	return outcome, nil
}

// enrichStrategyDiscovery：策略组没有上游模型元数据，用候选模型里**最保守**的上下文/输出上限。
// 候选缺元数据时不猜；用户在虚拟模型上的覆盖仍由 RefreshDiscovered 保留。
func enrichStrategyDiscovery(provider config.Provider, st *store.Store, result *ProbeResult) {
	if providers.Vendor(provider.Vendor) != providers.VendorStrategy || provider.Strategy == nil || len(result.Models) == 0 {
		return
	}
	var minCtx, minMax *int64
	for _, candidate := range provider.Strategy.Candidates {
		row, err := st.GetModel(strings.TrimSpace(candidate.Provider), strings.TrimSpace(candidate.Model))
		if err != nil || row == nil {
			continue
		}
		ctx := row.ContextLength
		if row.ContextOverride != nil {
			ctx = row.ContextOverride
		}
		if ctx != nil && *ctx > 0 && (minCtx == nil || *ctx < *minCtx) {
			value := *ctx
			minCtx = &value
		}
		if row.MaxOutput != nil && *row.MaxOutput >= 0 && (minMax == nil || *row.MaxOutput < *minMax) {
			value := *row.MaxOutput
			minMax = &value
		}
	}
	item := &result.Models[0]
	if minCtx != nil {
		item.ContextLength = minCtx
	}
	if minMax != nil {
		item.MaxOutput = minMax
	}
	if provider.Name != "" && item.UpstreamName == nil {
		item.UpstreamName = new(provider.Name)
	}
}

// Probe：拉一次 `/models`（**不落库**）。网络只有 `providers` 碰得到 —— 这里只要一份列表。
//
// **模型筛选器**在这一步生效（2026-10-22）：回的是"真正要导入的那些"，不是上游原表。
// 放这一层的理由：HTTP / 启动 / `-debug refresh-models` 三条刷新路径**都从这里过**
// （`RefreshOne` 是唯一调用方）⇒ 筛在这儿就不可能漏掉某一条。
func Probe(provider config.Provider) (ProbeResult, error) {
	if provider.Disabled {
		return ProbeResult{}, ErrProviderDisabled
	}
	if providers.Vendor(provider.Vendor) == providers.VendorStrategy {
		if provider.Strategy == nil || strings.TrimSpace(provider.Strategy.Model) == "" {
			return ProbeResult{}, errors.New("策略组缺少虚拟模型 id")
		}
		return ProbeResult{Models: []store.Discovered{{
			UpstreamID: strings.TrimSpace(provider.Strategy.Model),
		}}}, nil
	}
	// 先验筛选器，**再**拉网络：坏筛选器（`*` 那类）必须在动任何数据之前拦下 ——
	// 否则"筛完是空"会顺着 `RefreshDiscovered` 的"没见到就删行"把整个渠道的模型表清空。
	if err := ValidateModelFilter(provider.ModelFilter); err != nil {
		return ProbeResult{}, err
	}
	// `FromConfig` + `ApplyPreset` 是**唯一**的转换处（手搓字面量会漏字段 ⇒ 静默失效）
	wire := providers.ApplyPreset(providers.FromConfig(provider))
	var parsed ModelsResponse
	switch wire.EffectiveProtocol() {
	case providers.ProtocolAnthropic, providers.ProtocolGemini:
		models, err := providers.DiscoverNativeModels(context.Background(), wire)
		if err != nil {
			return ProbeResult{}, err
		}
		parsed.Data = make([]store.Discovered, 0, len(models))
		for _, model := range models {
			item := store.Discovered{UpstreamID: model.ID}
			if model.Name != "" {
				item.UpstreamName = new(model.Name)
			}
			if model.ContextLength > 0 {
				// 原生列表给的是输入限额，存储口径还包含输出预留。
				item.ContextLength = new(model.ContextLength + model.MaxOutput)
			}
			if model.MaxOutput > 0 {
				item.MaxOutput = new(model.MaxOutput)
			}
			parsed.Data = append(parsed.Data, item)
		}
	default:
		if err := providers.NewClient(wire).GetJSON(wire, "/models", &parsed); err != nil {
			return ProbeResult{}, err
		}
	}
	// 筛选在 withZenProtocol **之后**：那个函数只给 opencode 系打标、不改集合，
	// 先筛后标与先标后筛结果相同，但放后面省得它去拉一次用不上的快照。
	kept, dropped := FilterModels(provider.ModelFilter, withZenProtocol(provider, parsed.Data))
	return ProbeResult{Models: kept, Filtered: dropped}, nil
}

// withZenProtocol：给发现到的模型按 models.dev 快照 npm 现算打标（仅 opencode-go/opencode vendor）。
//
// 出生=快照：`ParseModelsDev` .providers 节 npm 现算（`NpmToAPI` 已有）—— Zen 写死表已删，
// 路由唯一真相 = model_route 表，这里只是给发现行留一份出生时的快照标。
// 发现优先：在 `models`（`/models` 刚拉到的）里循环 ⇒ 快照里有这个 id 才打标；
// 快照里没有 ⇒ 自然不出现（删行逻辑不动）。
// 命中且 api=="openai-responses" ⇒ UpstreamParams 并进 `{"zen_protocol":"openai-responses"}`
// 快照取不到（没网/坏）⇒ 不打标、不报错（刷新本身不受影响）。
func withZenProtocol(provider config.Provider, models []store.Discovered) []store.Discovered {
	wire := providers.FromConfig(provider)
	vendor := wire.EffectiveVendor()
	if vendor != providers.VendorOpenCodeGo && vendor != providers.VendorOpenCode {
		return models
	}
	section := modelsDevSectionFor(vendor)
	routes, err := fetchModelsDevSection(section)
	if err != nil || len(routes) == 0 {
		return models
	}
	for index, model := range models {
		// 快照存的是 models.dev 口径（"openai-responses"，复数）—— 别拿单数的 Protocol 比。
		api, ok := routes[model.UpstreamID]
		if !ok || api != "openai-responses" {
			continue
		}
		merged := map[string]any{}
		if len(model.UpstreamParams) > 0 {
			_ = json.Unmarshal(model.UpstreamParams, &merged) // 坏了就丢旧的，只留标
		}
		merged["zen_protocol"] = api
		raw, err := json.Marshal(merged)
		if err != nil {
			continue
		}
		models[index].UpstreamParams = raw
	}
	return models
}

// modelsDevSectionFor：vendor ⇒ 快照里要看的节（opencode-go 看 "opencode-go"，opencode 看 "opencode"）。
func modelsDevSectionFor(vendor providers.Vendor) string {
	if vendor == providers.VendorOpenCodeGo {
		return "opencode-go"
	}
	return "opencode"
}

// fetchModelsDevSection：拉一次公开快照 ⇒ 只要这一节的 `{modelID: api}`。
// 失败就照实回错（调用方决定：打标这一步失败 ⇒ 不打标、不拦刷新）。
//
// `modelsDevFetch` 可注入（测试把 Transport 劫到本地 httptest；线上默认直连 20s 超时）。
var modelsDevFetch = func() (map[string]map[string]string, error) {
	client := &http.Client{Timeout: 20 * time.Second}
	return FetchModelsDev(context.Background(), client)
}

func fetchModelsDevSection(section string) (map[string]string, error) {
	routes, err := modelsDevFetch()
	if err != nil {
		return nil, err
	}
	return routes[section], nil
}

// Skip：这个渠道**该不该**自动去问模型列表。返回非空 = 跳过（值就是给人看的原因）。
//
// 三条：
//  1. **`dummy` 不联网** ⇒ 问了也没答案；
//  2. **systemone 协议没有统一的 `/models` 口径**（JEV 没有模型可发现）⇒ 直接跳过；
//  3. **要去外网、又没配密钥** ⇒ 刷出来只会是一屏 401（启动时尤其吵）；
//     **本机 / 内网端点不算**：ollama、LM Studio、本地假上游（httptest 那种）本来就可能不要密钥，照刷 ✓。
//
// 用于批量刷新（启动、直操及 HTTP）；单渠道显式刷新不套密钥等跳过规则。
func Skip(provider config.Provider) string {
	if provider.Disabled {
		return ErrProviderDisabled.Error()
	}
	// 密钥可能来自环境变量（`ApplyPreset` 会去 `OPENCODE_API_KEY` 那种地方找）⇒ 判定要在它之后
	wire := providers.ApplyPreset(providers.FromConfig(provider))
	if wire.EffectiveVendor() == providers.VendorDummy {
		return "dummy（不联网）"
	}
	if wire.EffectiveProtocol() == providers.ProtocolSystemOne {
		return "systemone（判断协议，无模型可发现）"
	}
	if wire.APIKey != "" || localEndpoint(wire.BaseURL) {
		return ""
	}
	return "没配 key"
}

// localEndpoint：这个端点是本机 / 内网吗（见 `Skip` 第 2 条；判不出来就算"不是"）。
func localEndpoint(baseURL string) bool {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := parsed.Hostname()
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address := net.ParseIP(host)
	if address == nil { // 域名：不是本机
		return false
	}
	return address.IsLoopback() || address.IsPrivate()
}

// RefreshFunc：**真去刷一个渠道**的那一下（由调用方注入 —— 它还要顺手挂号 Task）。
type RefreshFunc func(config.Provider) Outcome

// RefreshAll：**对每个渠道各刷一次**（启动与 `-debug refresh-models` 共用这段编排）。
//
// 四条口径（就是需求的边界）：
//  1. **串行**（并发要克制：别一开软件就把所有上游撞一遍）；
//  2. 该跳过的**不进 `refresh`**（见 `Skip`），原因进 `Outcome.Skipped`；
//  3. **一个失败不影响别的** —— 原因进 `Outcome.Error`，接着刷下一个；
//  4. 返回顺序 = 传入顺序（`-debug` 的输出因此稳定、好比对；两次跑逐行一样）。
//
// 它**不碰网络、不碰库**：真正的动作全在注入进来的 `refresh` 里（于是这条编排能单测）。
func RefreshAll(list []config.Provider, refresh RefreshFunc) []Outcome {
	outcomes := make([]Outcome, 0, len(list))
	for _, provider := range list {
		if reason := Skip(provider); reason != "" {
			outcomes = append(outcomes, Outcome{Provider: provider.ID, Skipped: reason})
			continue
		}
		outcome := refresh(provider)
		outcome.Provider = provider.ID // 牌子以**配置里的 id** 为准（调用方不必自己填）
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

// RefreshConfiguredModels 共用批量发现规则，并为实际刷新登记任务。
func RefreshConfiguredModels(paths config.Paths, cfg config.Config, st *store.Store, tasks *task.Registry, list []config.Provider) []Outcome {
	return RefreshAll(list, func(provider config.Provider) Outcome {
		guard := tasks.Begin(task.KindRefreshModels, nil, "刷新模型 · "+provider.ID)
		defer guard.Interrupted()
		outcome, err := RefreshConfigured(paths, cfg, st, provider.ID)
		switch {
		case errors.Is(err, ErrProviderDisabled):
			outcome.Skipped = err.Error()
			guard.Succeed()
		case err != nil:
			outcome.Error = err.Error()
			guard.Fail(outcome.Error)
		default:
			guard.Succeed()
		}
		return outcome
	})
}

// RoutesOutcome：一家聚合站这一趟路由表的结果（打给 `-debug refresh-routes` 看的）。
type RoutesOutcome struct {
	Provider string `json:"provider"`
	Models   int    `json:"models"`
	Error    string `json:"error,omitempty"`
}

// RefreshRoutes：刷**路由表**（`refresh-models` 只管 `models` 表，两者各管各的）。
//
// 只认聚合站（opencode-go/opencode vendor）：拉 models.dev 快照 → 取本 vendor 那节 →
// 建表（没有才建）→ 整批替换该渠道的行。快照失败 ⇒ 这一家记错、继续下一家
// （路由表旧行留着 —— 宁可用旧表，也别拿空表把路断了）。
// 取数走 `modelsDevFetch`（与打标同一条可注入的钩子，线上默认直连 20s 超时）。
func RefreshRoutes(paths config.Paths, st *store.Store, list []config.Provider) []RoutesOutcome {
	outcomes := make([]RoutesOutcome, 0, len(list))
	for _, provider := range list {
		outcomes = append(outcomes, refreshRoutesOne(paths, st, provider.ID))
	}
	return outcomes
}

func refreshRoutesOne(paths config.Paths, st *store.Store, id string) RoutesOutcome {
	outcome := RoutesOutcome{Provider: id}
	provider, check, done, err := beginDiscovery(paths, id)
	if err != nil {
		outcome.Error = err.Error()
		return outcome
	}
	defer done()
	vendor := providers.FromConfig(provider).EffectiveVendor()
	if vendor != providers.VendorOpenCodeGo && vendor != providers.VendorOpenCode {
		outcome.Error = "不是聚合站（只给 opencode-go/opencode 刷路由表）"
		return outcome
	}
	routes, err := modelsDevFetch()
	if err != nil {
		outcome.Error = err.Error()
		return outcome
	}
	section := modelsDevSectionFor(vendor)
	sectionRoutes := routes[section]
	if len(sectionRoutes) == 0 {
		outcome.Error = "快照里没有 " + section + " 这一节"
		return outcome
	}
	config.ProviderWrites.Lock()
	defer config.ProviderWrites.Unlock()
	if err := check(); err != nil {
		outcome.Error = err.Error()
		return outcome
	}
	if err := st.ReplaceModelRoutes(id, sectionRoutes, time.Now().UnixMilli()); err != nil {
		outcome.Error = err.Error()
		return outcome
	}
	outcome.Models = len(sectionRoutes)
	return outcome
}
