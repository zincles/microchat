package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"microchat/internal/config"
)

func strategyFixture(badCalls, goodCalls *stubUpstream, goodBody string) (config.Provider, config.ProvidersConfig) {
	strategy := config.Provider{
		ID: "pool", Vendor: "strategy",
		Strategy: &config.ProviderStrategy{
			Model: "gpt-6.3",
			Candidates: []config.StrategyCandidate{
				{Provider: "bad", Model: "m1"},
				{Provider: "good", Model: "m2"},
			},
		},
	}
	cfg := config.ProvidersConfig{Providers: []config.Provider{
		{ID: "bad", Vendor: "custom", Protocol: "openai-chat-completion", BaseURL: badCalls.baseURL()},
		{ID: "good", Vendor: "custom", Protocol: "openai-chat-completion", BaseURL: goodCalls.baseURL()},
		strategy,
	}}
	return strategy, cfg
}

func TestStrategyFallsBackBeforeAnyOutput(t *testing.T) {
	bad := newStubUpstream(t, http.StatusInternalServerError, "application/json", `{"error":{"message":"down"}}`)
	good := newStubUpstream(t, http.StatusOK, "text/event-stream",
		"data: {\"choices\":[{\"delta\":{\"content\":\"备用回答\"}}]}\n\ndata: [DONE]\n\n")
	strategy, cfg := strategyFixture(bad, good, "")
	wire, err := ForModelInGroup(strategy, "gpt-6.3", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	result, err := NewClient(wire).Chat(context.Background(), wire, Request{
		Model: "gpt-6.3", SessionID: "s1", Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	}, "", func(delta Delta) { text.WriteString(delta.Text) })
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "备用回答" || text.String() != "备用回答" {
		t.Fatalf("回退结果不对：result=%q stream=%q", result.Text, text.String())
	}
	if result.Exchange == nil || result.Exchange.Provider != "good" {
		t.Fatalf("落库的渠道应是真正成功的候选：%+v", result.Exchange)
	}
	if bad.hits.Load() != 1 || good.hits.Load() != 1 {
		t.Fatalf("尝试次数不对：bad=%d good=%d", bad.hits.Load(), good.hits.Load())
	}
}

func TestStrategyReportsAllCandidatesFailed(t *testing.T) {
	first := newStubUpstream(t, http.StatusUnauthorized, "application/json", `{"error":{"message":"bad key"}}`)
	second := newStubUpstream(t, http.StatusBadGateway, "application/json", `{"error":{"message":"upstream down"}}`)
	strategy := config.Provider{
		ID: "pool", Vendor: "strategy",
		Strategy: &config.ProviderStrategy{
			Model: "virt",
			Candidates: []config.StrategyCandidate{
				{Provider: "first", Model: "a"},
				{Provider: "second", Model: "b"},
			},
		},
	}
	cfg := config.ProvidersConfig{Providers: []config.Provider{
		{ID: "first", Vendor: "custom", Protocol: "openai-chat-completion", BaseURL: first.baseURL()},
		{ID: "second", Vendor: "custom", Protocol: "openai-chat-completion", BaseURL: second.baseURL()},
		strategy,
	}}
	wire, err := ForModelInGroup(strategy, "virt", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewClient(wire).Complete(context.Background(), wire, Request{Model: "virt", SessionID: "s1"}, "")
	if err == nil {
		t.Fatal("全部候选失败时该报错")
	}
	var strategyErr *StrategyError
	if !errors.As(err, &strategyErr) {
		t.Fatalf("该报策略组汇总错误，得到 %T: %v", err, err)
	}
	if len(strategyErr.Attempts) != 2 || !strings.Contains(strategyErr.Error(), "bad key") || !strings.Contains(strategyErr.Error(), "upstream down") {
		t.Fatalf("汇总错误应包含每个候选的失败：%+v", strategyErr)
	}
	if first.hits.Load() != 1 || second.hits.Load() != 1 {
		t.Fatalf("应各尝试一次：first=%d second=%d", first.hits.Load(), second.hits.Load())
	}
}

func TestStrategyDoesNotFailoverAfterOutputStarts(t *testing.T) {
	bad := newStubUpstream(t, http.StatusOK, "text/event-stream",
		"data: {\"choices\":[{\"delta\":{\"content\":\"先说半句\"}}]}\n\n"+
			"data: {\"error\":{\"message\":\"stream broke\"}}\n\n")
	good := newStubUpstream(t, http.StatusOK, "text/event-stream",
		"data: {\"choices\":[{\"delta\":{\"content\":\"不该出现\"}}]}\n\ndata: [DONE]\n\n")
	strategy, cfg := strategyFixture(bad, good, "")
	wire, err := ForModelInGroup(strategy, "gpt-6.3", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	_, err = NewClient(wire).Chat(context.Background(), wire, Request{
		Model: "gpt-6.3", SessionID: "s1", Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	}, "", func(delta Delta) { text.WriteString(delta.Text) })
	if err == nil {
		t.Fatal("已经吐过正文的候选失败时不能静默换渠道")
	}
	if text.String() != "先说半句" || good.hits.Load() != 0 {
		t.Fatalf("不该把半截回答换掉：stream=%q goodCalls=%d", text.String(), good.hits.Load())
	}
}

func TestStrategyPreviewUsesFirstCandidate(t *testing.T) {
	bad := newStubUpstream(t, http.StatusInternalServerError, "application/json", `{}`)
	good := newStubUpstream(t, http.StatusOK, "text/event-stream", "")
	strategy, cfg := strategyFixture(bad, good, "")
	wire, err := ForModelInGroup(strategy, "gpt-6.3", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	request, err := Build(wire, Request{Model: "gpt-6.3", SessionID: "s1", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(request.Body)
	if !strings.Contains(string(body), `"model":"m1"`) {
		t.Fatalf("预演应按第一候选打真实请求：body=%s", body)
	}
}

func TestForModelInGroupValidatesStrategy(t *testing.T) {
	base := config.Provider{ID: "bad", Vendor: "custom", Protocol: "openai-chat-completion", BaseURL: "http://127.0.0.1:1/v1"}
	other := config.Provider{ID: "resp", Vendor: "openai", Protocol: "openai-response"}
	cases := []struct {
		name string
		p    config.Provider
		cfg  config.ProvidersConfig
	}{
		{"候选不存在", config.Provider{ID: "pool", Vendor: "strategy", Strategy: &config.ProviderStrategy{Model: "m", Candidates: []config.StrategyCandidate{{Provider: "missing", Model: "m"}}}}, config.ProvidersConfig{Providers: []config.Provider{base}}},
		{"候选嵌套策略组", config.Provider{ID: "pool", Vendor: "strategy", Strategy: &config.ProviderStrategy{Model: "m", Candidates: []config.StrategyCandidate{{Provider: "nested", Model: "m"}}}}, config.ProvidersConfig{Providers: []config.Provider{base, {ID: "nested", Vendor: "strategy", Strategy: &config.ProviderStrategy{Model: "m", Candidates: []config.StrategyCandidate{{Provider: "bad", Model: "m"}}}}}}},
		{"候选协议不一致", config.Provider{ID: "pool", Vendor: "strategy", Strategy: &config.ProviderStrategy{Model: "m", Candidates: []config.StrategyCandidate{{Provider: "bad", Model: "m"}, {Provider: "resp", Model: "m"}}}}, config.ProvidersConfig{Providers: []config.Provider{base, other}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateStrategyReferences(tc.p, tc.cfg); err == nil {
				t.Fatal("该拒绝")
			}
		})
	}
}
