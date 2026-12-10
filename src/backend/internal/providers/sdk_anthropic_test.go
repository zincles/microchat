package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"microchat/internal/model"
)

func TestAnthropicSDKBase(t *testing.T) {
	for input, want := range map[string]string{
		"":                               "https://api.anthropic.com/",
		"https://v1":                     "https://v1/",
		"https://v1/":                    "https://v1/",
		"https://relay/v1":               "https://relay/",
		"https://relay/v1/nested/":        "https://relay/v1/nested/",
		"https://relay/tenant%2Frelay/v1/": "https://relay/tenant%2Frelay/",
	} {
		if got := anthropicSDKBase(input); got != want {
			t.Errorf("anthropicSDKBase(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestAnthropicLegacyThinkingBudget(t *testing.T) {
	p := Provider{ID: "claude", Vendor: VendorAnthropic}
	temperature := 0.4
	r := Request{
		Model: "claude-haiku-4-5-20251001", SessionID: "s", ThinkingLevel: "high", MaxTokens: 8192, Temperature: &temperature,
		Messages: []ChatMessage{{Role: "user", Content: "开始。"}},
	}
	req, err := Build(p, r)
	if err != nil {
		t.Fatal(err)
	}
	defer req.Body.Close()
	var body struct {
		MaxTokens    int `json:"max_tokens"`
		Temperature  *float64
		OutputConfig json.RawMessage `json:"output_config"`
		Thinking     struct {
			Type   string
			Budget int `json:"budget_tokens"`
		}
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.MaxTokens != 8192 ||
		body.Temperature != nil || len(body.OutputConfig) != 0 || body.Thinking.Type != "enabled" || body.Thinking.Budget != 4096 {
		t.Fatalf("固定思考预算请求：%+v, %v", body, err)
	}
}

func TestAnthropicCompleteAndModels(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "http://localhost:1")
	t.Setenv("ANTHROPIC_API_KEY", "ambient-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "ambient-auth")
	t.Setenv("ANTHROPIC_WORKSPACE_ID", "ambient-workspace")
	var modelMu sync.Mutex
	var modelQueries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "channel-key" || r.Header.Get("Anthropic-Version") == "" ||
			r.Header.Get("Authorization") != "" || r.Header.Get("Anthropic-Workspace-Id") != "" ||
			r.Header.Get("X-Gateway") != "channel" || strings.Contains(r.URL.RawQuery, "channel-key") {
			t.Errorf("请求头：%v", r.Header)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/gateway/claude/v1/messages":
			var body struct {
				Model       string          `json:"model"`
				MaxTokens   int             `json:"max_tokens"`
				Temperature *float64        `json:"temperature"`
				System      json.RawMessage `json:"system"`
				Messages    json.RawMessage `json:"messages"`
				Thinking    json.RawMessage `json:"thinking"`
				ToolChoice  json.RawMessage `json:"tool_choice"`
				Tools       json.RawMessage `json:"tools"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body.Model != "claude-haiku-4-5" || body.MaxTokens != 256 || body.Temperature == nil || *body.Temperature != 0 ||
				string(body.System) != `[{"text":"系统提示","type":"text"}]` || !strings.Contains(string(body.Messages), `"text":"提问"`) ||
				string(body.Thinking) != `{"type":"disabled"}` || !strings.Contains(string(body.ToolChoice), `"type":"tool"`) ||
				!strings.Contains(string(body.ToolChoice), `"name":"lookup"`) || !strings.Contains(string(body.Tools), `"input_schema":{"type":"object","properties":{"n":{"maximum":9007199254740993}}}`) {
				t.Errorf("Claude 请求：%+v\nsystem %s\nmessages %s\nthinking %s\ntool_choice %s\ntools %s", body, body.System, body.Messages, body.Thinking, body.ToolChoice, body.Tools)
			}
			fmt.Fprint(w, `{"id":"msg_complete","type":"message","role":"assistant","model":"claude-haiku-4-5","content":[{"type":"text","text":"答案"}],"stop_reason":"end_turn","usage":{"input_tokens":11,"cache_creation_input_tokens":5,"cache_read_input_tokens":20,"output_tokens":7}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/gateway/claude/v1/models":
			modelMu.Lock()
			modelQueries = append(modelQueries, r.URL.RawQuery)
			modelMu.Unlock()
			if r.URL.Query().Get("after_id") == "" {
				fmt.Fprint(w, `{"data":[{"type":"model","id":"claude-a","display_name":"Claude A","max_input_tokens":200000,"max_tokens":64000}],"has_more":true,"last_id":"claude-a"}`)
				return
			}
			fmt.Fprint(w, `{"data":[{"type":"model","id":"claude-b","display_name":"Claude B"}],"has_more":false,"last_id":"claude-b"}`)
		default:
			t.Errorf("意外请求：%s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	p := Provider{ID: "claude", Vendor: VendorAnthropic, BaseURL: server.URL + "/gateway/claude/v1/", APIKey: "channel-key", Headers: map[string]string{"X-Gateway": "channel"}}
	temperature := 0.0
	r := Request{
		Model: "claude-haiku-4-5", SessionID: "s", MaxTokens: 256, Temperature: &temperature, ThinkingLevel: "off",
		Messages: []ChatMessage{{Role: "system", Content: "系统提示"}, {Role: "user", Content: "提问"}},
		Tools:    []Tool{FunctionTool("lookup", "查询", json.RawMessage(`{"type":"object","properties":{"n":{"maximum":9007199254740993}}}`))},
		ToolChoice: "lookup",
	}
	result, err := NewClient(p).Complete(t.Context(), p, r, "")
	if err != nil || result.Text != "答案" || result.Reasoning != "" || result.Exchange.ResponseID != "msg_complete" ||
		result.Exchange.Provider != p.ID || result.Exchange.Protocol != string(ProtocolAnthropic) || result.Exchange.EndpointHash == "" {
		t.Fatalf("非流式响应：%+v, %v", result, err)
	}
	assertAnthropicUsage(t, result.Usage, 36, 20, 7, 0)

	models, err := DiscoverNativeModels(t.Context(), p)
	want := []NativeModel{{ID: "claude-a", Name: "Claude A", ContextLength: 200000, MaxOutput: 64000}, {ID: "claude-b", Name: "Claude B"}}
	modelMu.Lock()
	defer modelMu.Unlock()
	if err != nil || !reflect.DeepEqual(models, want) || !reflect.DeepEqual(modelQueries, []string{"", "after_id=claude-a"}) {
		t.Fatalf("模型发现：%+v, 请求 %v, %v", models, modelQueries, err)
	}
}

func TestAnthropicStreamingAndToolContinuation(t *testing.T) {
	const first = `event: message_start
 data: {"type":"message_start","message":{"id":"msg_stream","type":"message","role":"assistant","content":[],"usage":{"input_tokens":12,"cache_creation_input_tokens":4,"cache_read_input_tokens":5,"output_tokens":0},"stop_reason":null}}

 event: content_block_start
 data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}

 event: content_block_delta
 data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"先思考"}}

 event: content_block_delta
 data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed-first"}}

 event: content_block_stop
 data: {"type":"content_block_stop","index":0}

 event: content_block_start
 data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}

 event: content_block_delta
 data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"我来查。"}}

 event: content_block_stop
 data: {"type":"content_block_stop","index":1}

 event: content_block_start
 data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"lookup","input":{}}}

 event: content_block_delta
 data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"n\":"}}

 event: content_block_delta
 data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"1}"}}

 event: content_block_stop
 data: {"type":"content_block_stop","index":2}

 event: content_block_start
 data: {"type":"content_block_start","index":3,"content_block":{"type":"redacted_thinking","data":"opaque-second"}}

 event: content_block_stop
 data: {"type":"content_block_stop","index":3}

 event: content_block_start
 data: {"type":"content_block_start","index":4,"content_block":{"type":"tool_use","id":"toolu_2","name":"lookup","input":{}}}

 event: content_block_stop
 data: {"type":"content_block_stop","index":4}

 event: message_delta
 data: {"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"cache_read_input_tokens":6,"output_tokens":9,"output_tokens_details":{"thinking_tokens":4}}}

 event: message_stop
 data: {"type":"message_stop"}

 `
	var requestMu sync.Mutex
	var requestBodies []json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/relay/v1/messages" {
			t.Errorf("期望网关前缀，实际为 %s", r.URL)
		}
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requestMu.Lock()
		requestBodies = append(requestBodies, raw)
		firstRound := len(requestBodies) == 1
		requestMu.Unlock()
		if firstRound {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, strings.ReplaceAll(first, "\n ", "\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"msg_done","content":[{"type":"text","text":"查到了。"}],"stop_reason":"end_turn","usage":{"input_tokens":8,"output_tokens":3}}`)
	}))
	t.Cleanup(server.Close)
	p := Provider{ID: "claude", Vendor: VendorAnthropic, BaseURL: server.URL + "/relay", APIKey: "fixture"}
	r := Request{
		Model: "claude-opus-4-8", SessionID: "s", ThinkingLevel: "xhigh", Stream: true,
		Messages: []ChatMessage{{Role: "user", Content: "查一查。"}},
		Tools:    []Tool{FunctionTool("lookup", "", nil)}, ToolChoice: "auto",
	}
	var text, thinking strings.Builder
	var trace model.CallLog
	result, err := invokeSDK(t.Context(), server.Client(), p, r, func(delta Delta) {
		text.WriteString(delta.Text)
		thinking.WriteString(delta.Reasoning)
	}, nil, &trace)
	if err != nil || result.Text != "我来查。" || result.Reasoning != "先思考" || text.String() != result.Text || thinking.String() != result.Reasoning ||
		trace.ResponseID != "msg_stream" || trace.LastEvent != "message_stop" || result.Exchange.FinishReason != "tool_use" {
		t.Fatalf("流式响应：%+v, 跟踪 %+v, %v", result, trace, err)
	}
	assertAnthropicUsage(t, result.Usage, 22, 6, 9, 4)
	if got := result.ToolCalls; len(got) != 2 || got[0].ID != "toolu_1" || got[0].Arguments != `{"n":1}` || got[1].ID != "toolu_2" || got[1].Arguments != `{}` {
		t.Fatalf("工具调用顺序与参数：%+v", got)
	}
	requestMu.Lock()
	firstBody := string(requestBodies[0])
	requestMu.Unlock()
	if !strings.Contains(firstBody, `"stream":true`) || !strings.Contains(firstBody, `"thinking":{"display":"summarized","type":"adaptive"}`) ||
		!strings.Contains(firstBody, `"output_config":{"effort":"xhigh"}`) || !strings.Contains(firstBody, `"input_schema":{"type":"object"}`) ||
		!strings.Contains(firstBody, `"tool_choice":{"type":"auto"}`) || strings.Contains(firstBody, `fixture`) {
		t.Fatalf("流式请求：%s", firstBody)
	}

	r.Stream = false
	r.Messages = append(r.Messages,
		ChatMessage{Role: "assistant", Content: result.Text, ToolCalls: result.ToolCalls, Exchange: result.Exchange},
		ChatMessage{Role: "tool", ToolCallID: "toolu_1", Name: "lookup", Content: "第一项"},
		ChatMessage{Role: "tool", ToolCallID: "toolu_2", Name: "lookup", Content: "第二项"},
		ChatMessage{Role: "user", Content: "整理一下。"},
	)
	var previews [][2]int
	r.previewItem = func(source, wire int) { previews = append(previews, [2]int{source, wire}) }
	done, err := invokeSDK(t.Context(), server.Client(), p, r, nil, nil, nil)
	if err != nil || done.Text != "查到了。" || !reflect.DeepEqual(previews, [][2]int{{0, 0}, {1, 1}, {2, 2}, {3, 2}, {4, 2}}) {
		t.Fatalf("工具续传：%+v, 消息索引 %v, %v", done, previews, err)
	}
	requestMu.Lock()
	continuationBody := requestBodies[1]
	requestMu.Unlock()
	assertAnthropicContinuation(t, continuationBody, true)

	for _, tc := range []struct {
		name string
		edit func(*Provider, *Request)
	}{
		{"异址", func(p *Provider, _ *Request) { p.BaseURL += "/other" }},
		{"异渠道", func(p *Provider, _ *Request) { p.ID = "other" }},
		{"异模型", func(_ *Provider, r *Request) { r.Model = "claude-opus-4-7" }},
		{"异协议", func(_ *Provider, r *Request) {
			exchange := *r.Messages[1].Exchange
			exchange.Protocol = string(ProtocolOpenAIResponse)
			r.Messages[1].Exchange = &exchange
		}},
		{"编辑正文", func(_ *Provider, r *Request) { r.Messages[1].Content = "编辑后。" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, request := p, r
			request.Messages = append([]ChatMessage(nil), r.Messages...)
			tc.edit(&provider, &request)
			req, err := Build(provider, request)
			if err != nil {
				t.Fatal(err)
			}
			defer req.Body.Close()
			var body json.RawMessage
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			assertAnthropicContinuation(t, body, false)
			if !strings.Contains(string(body), request.Messages[1].Content) {
				t.Fatalf("当前正文丢失：%s", body)
			}
		})
	}
}

func assertAnthropicContinuation(t *testing.T, raw json.RawMessage, signed bool) {
	t.Helper()
	var body struct {
		Messages []struct {
			Role    string
			Content []struct {
				Type      string
				ID        string
				ToolUseID string `json:"tool_use_id"`
				Signature string
				Data      string
			}
		}
	}
	if err := json.Unmarshal(raw, &body); err != nil || len(body.Messages) != 3 || body.Messages[1].Role != "assistant" || body.Messages[2].Role != "user" {
		t.Fatalf("续传消息：%s, %v", raw, err)
	}
	assistant, results := body.Messages[1].Content, body.Messages[2].Content
	if len(results) != 3 || results[0].Type != "tool_result" || results[0].ToolUseID != "toolu_1" ||
		results[1].Type != "tool_result" || results[1].ToolUseID != "toolu_2" || results[2].Type != "text" {
		t.Fatalf("工具结果必须按顺序位于下一条用户消息开头：%s", raw)
	}
	if signed {
		if len(assistant) != 5 || assistant[0].Signature != "signed-first" || assistant[1].Type != "text" ||
			assistant[2].ID != "toolu_1" || assistant[3].Data != "opaque-second" || assistant[4].ID != "toolu_2" {
			t.Fatalf("签名、顺序和工具调用必须原样回传：%s", raw)
		}
	} else if len(assistant) != 3 || assistant[0].Type != "text" || assistant[1].ID != "toolu_1" || assistant[2].ID != "toolu_2" {
		t.Fatalf("通用历史只保留当前正文和工具事实：%s", raw)
	}
}

func assertAnthropicUsage(t *testing.T, raw json.RawMessage, input, cached, output, reasoning int64) {
	t.Helper()
	var usage Usage
	if err := json.Unmarshal(raw, &usage); err != nil || usage.PromptTokens != input || usage.CachedTokens != cached ||
		usage.CompletionTokens != output || usage.TotalTokens != input+output || usage.ReasoningTokens != reasoning || len(usage.Raw) == 0 {
		t.Fatalf("用量：%s, %v", raw, err)
	}
}

func TestAnthropicOutputLimitAndEmpty(t *testing.T) {
	for _, tc := range []struct {
		name          string
		reason, text  string
		wantTruncated bool
	}{
		{"输出上限", "max_tokens", "半句", true},
		{"空响应", "end_turn", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newStubUpstream(t, 200, "application/json", fmt.Sprintf(`{"id":"msg_limit","content":[{"type":"text","text":%q}],"stop_reason":%q}`, tc.text, tc.reason))
			p := Provider{ID: "claude", Vendor: VendorAnthropic, BaseURL: upstream.baseURL()}
			result, err := NewClient(p).Complete(t.Context(), p, Request{Model: "test", SessionID: "s"}, "")
			if tc.wantTruncated {
				if err == nil || !result.OutputTruncated() || result.Text != tc.text || result.Exchange.FinishReason != "max_output_tokens" {
					t.Fatalf("截断正文：%+v, %v", result, err)
				}
			} else if !errors.Is(err, ErrEmpty) {
				t.Fatalf("空响应：%+v, %v", result, err)
			}
		})
	}
}
