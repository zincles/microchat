package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"microchat/internal/config"
)

// Strategy：运行时展开的策略组。候选按优先级排序；第一个能成功的说了算。
type Strategy struct {
	Candidates []StrategyRoute
}

// StrategyRoute：一个真实候选项。Provider 已经过 ForModel（含协议路由表）。
type StrategyRoute struct {
	Provider Provider
	Model    string
}

// validateStrategyConfig：策略组自身的形状校验；跨渠道引用由 ValidateStrategyReferences 负责。
func validateStrategyConfig(p Provider) error {
	s := p.StrategyConfig
	if s == nil {
		return fmt.Errorf("providers: 策略组缺少 strategy")
	}
	s.Model = strings.TrimSpace(s.Model)
	if s.Model == "" {
		return fmt.Errorf("providers: 策略组缺少虚拟模型 id")
	}
	if s.Mode != "" && s.Mode != "priority" {
		return fmt.Errorf("providers: 策略组不支持 mode %q（当前只有 priority）", s.Mode)
	}
	if len(s.Candidates) == 0 {
		return fmt.Errorf("providers: 策略组至少需要一个候选渠道")
	}
	seen := map[string]bool{}
	for i, c := range s.Candidates {
		providerID := strings.TrimSpace(c.Provider)
		modelID := strings.TrimSpace(c.Model)
		if providerID == "" || modelID == "" {
			return fmt.Errorf("providers: 策略组第 %d 个候选缺少 provider/model", i+1)
		}
		if providerID == p.ID {
			return fmt.Errorf("providers: 策略组不能引用自己作为候选")
		}
		key := providerID + "\x00" + modelID
		if seen[key] {
			return fmt.Errorf("providers: 策略组候选重复：%s / %s", providerID, modelID)
		}
		seen[key] = true
	}
	return nil
}

// ValidateStrategyReferences：策略组的跨渠道校验。启动与写入渠道时都调用同一份。
func ValidateStrategyReferences(provider config.Provider, all config.ProvidersConfig) error {
	if Vendor(provider.Vendor) != VendorStrategy {
		return nil
	}
	s := provider.Strategy
	if s == nil {
		return fmt.Errorf("providers.json[%s]：策略组缺少 strategy", provider.ID)
	}
	var protocol Protocol
	for i, candidate := range s.Candidates {
		providerID := strings.TrimSpace(candidate.Provider)
		modelID := strings.TrimSpace(candidate.Model)
		if providerID == "" || modelID == "" {
			return fmt.Errorf("providers.json[%s]：策略组第 %d 个候选缺少 provider/model", provider.ID, i+1)
		}
		found, ok := all.Get(providerID)
		if !ok {
			return fmt.Errorf("providers.json[%s]：策略组候选渠道 %q 不存在", provider.ID, providerID)
		}
		if Vendor(found.Vendor) == VendorStrategy {
			return fmt.Errorf("providers.json[%s]：策略组候选不能是另一个策略组（%q）", provider.ID, providerID)
		}
		if Vendor(found.Vendor) == VendorDummy {
			return fmt.Errorf("providers.json[%s]：策略组候选不能是本地示例（%q）", provider.ID, providerID)
		}
		wire := FromConfig(found).Normalize()
		current := wire.EffectiveProtocol()
		if protocol == "" {
			protocol = current
		} else if current != protocol {
			return fmt.Errorf("providers.json[%s]：策略组候选必须使用同一种协议（%s 是 %s，前一个是 %s）",
				provider.ID, providerID, current, protocol)
		}
	}
	return nil
}

// ForModelInGroup：策略组展开成虚拟 Provider；普通渠道仍走 ForModel。
func ForModelInGroup(c config.Provider, modelID string, all config.ProvidersConfig, lookup func(string, string) (string, bool)) (Provider, error) {
	if Vendor(c.Vendor) != VendorStrategy {
		return ForModel(c, modelID, lookup), nil
	}
	modelID = strings.TrimSpace(modelID)
	if c.Strategy == nil {
		return Provider{}, fmt.Errorf("providers: 策略组 %q 缺少 strategy", c.ID)
	}
	if modelID != strings.TrimSpace(c.Strategy.Model) {
		return Provider{}, fmt.Errorf("providers: 策略组 %q 只提供模型 %q", c.ID, c.Strategy.Model)
	}
	var routes []StrategyRoute
	var first Protocol
	for _, candidate := range c.Strategy.Candidates {
		providerID := strings.TrimSpace(candidate.Provider)
		candidateModel := strings.TrimSpace(candidate.Model)
		found, ok := all.Get(providerID)
		if !ok {
			return Provider{}, fmt.Errorf("providers: 策略组 %q 的候选渠道 %q 不存在", c.ID, providerID)
		}
		if found.Disabled {
			continue
		}
		wire := ForModel(found, candidateModel, lookup)
		protocol := wire.EffectiveProtocol()
		if first == "" {
			first = protocol
		} else if protocol != first {
			return Provider{}, fmt.Errorf("providers: 策略组 %q 的候选必须使用同一种协议（%s 是 %s，前一个是 %s）",
				c.ID, providerID, protocol, first)
		}
		routes = append(routes, StrategyRoute{Provider: wire, Model: candidateModel})
	}
	if len(routes) == 0 {
		return Provider{}, fmt.Errorf("providers: 策略组 %q 没有可用候选", c.ID)
	}
	virtual := routes[0].Provider
	virtual.ID = c.ID
	virtual.Name = c.Name
	virtual.Disabled = c.Disabled
	virtual.Vendor = VendorStrategy
	virtual.Protocol = first
	virtual.StrategyConfig = c.Strategy
	virtual.Strategy = &Strategy{Candidates: routes}
	return virtual, nil
}

// StrategyError：整个策略组都失败时的汇总；Unwrap 让上游错误仍可被 errors.As 检查。
type StrategyError struct {
	Group    string
	Attempts []StrategyAttempt
}

type StrategyAttempt struct {
	Provider string
	Model    string
	Err      error
}

func (e *StrategyError) Error() string {
	parts := make([]string, 0, len(e.Attempts))
	for _, attempt := range e.Attempts {
		parts = append(parts, fmt.Sprintf("%s / %s：%v", attempt.Provider, attempt.Model, attempt.Err))
	}
	return fmt.Sprintf("策略组 %q 的全部渠道都失败了：%s", e.Group, strings.Join(parts, "；"))
}

func (e *StrategyError) Unwrap() []error {
	errs := make([]error, 0, len(e.Attempts))
	for _, attempt := range e.Attempts {
		if attempt.Err != nil {
			errs = append(errs, attempt.Err)
		}
	}
	return errs
}

func strategyFailure(p Provider, attempts []StrategyAttempt) error {
	if len(attempts) == 1 {
		return attempts[0].Err
	}
	return &StrategyError{Group: p.ID, Attempts: attempts}
}

// strategyFailover：哪些失败值得换下一个渠道。
//
// 用户按停不换；400/422 这类请求本身不合法的错也不换（换一家大概率还是同一条错）。
// 鉴权、限流、服务端、网络与空回复都换。
func strategyFailover(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, ErrEmpty) {
		return true
	}
	var upstream *UpstreamError
	if errors.As(err, &upstream) {
		if upstream.Status == 0 || upstream.Status == 200 || upstream.Status >= 500 {
			return true
		}
		switch upstream.Status {
		case 401, 403, 404, 408, 409, 429:
			return true
		}
		return false
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

// generateStrategy：按候选顺序尝试；一旦已经吐过任何增量，就不再换候选。
func (c *Client) generateStrategy(ctx context.Context, p Provider, r Request, localReply string, emit func(Delta)) (Result, error) {
	if err := p.CheckEnabled(); err != nil {
		return Result{}, err
	}
	if p.Strategy == nil || len(p.Strategy.Candidates) == 0 {
		return Result{}, errors.New("providers: 策略组没有可用候选")
	}
	var attempts []StrategyAttempt
	var last Result
	emitted := false
	for _, route := range p.Strategy.Candidates {
		if ctx.Err() != nil {
			return last, ctx.Err()
		}
		if r.Stream && route.Provider.Stream != nil && !*route.Provider.Stream {
			err := errors.New("providers: 渠道设置了 stream:false，一轮对话需要流式输出")
			attempts = append(attempts, StrategyAttempt{Provider: route.Provider.ID, Model: route.Model, Err: err})
			continue
		}
		attemptEmit := emit
		if emit != nil {
			attemptEmit = func(delta Delta) {
				if delta.Text != "" || delta.Reasoning != "" || delta.Tool != nil {
					emitted = true
				}
				emit(delta)
			}
		}
		request := r
		request.Model = route.Model
		result, err := c.generate(ctx, route.Provider, request, localReply, attemptEmit)
		last = result
		if err == nil {
			return result, nil
		}
		attempts = append(attempts, StrategyAttempt{Provider: route.Provider.ID, Model: route.Model, Err: err})
		if emitted || result.OutputTruncated() || ctx.Err() != nil || !strategyFailover(err) {
			return result, err
		}
	}
	return last, strategyFailure(p, attempts)
}
