package reroll

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/task"
)

func TestMessageRerollToolRoundsAndReplay(t *testing.T) {
	for _, protocol := range []providers.Protocol{providers.ProtocolChatCompletion, providers.ProtocolOpenAIResponse} {
		t.Run(string(protocol), func(t *testing.T) {
			h := newHarness(t)
			h.turn(t, "查资料")
			before := h.tail(t)
			var rounds, executed atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/tools/search" {
					if r.Header.Get("Authorization") != "Bearer tool-key" {
						t.Error("工具请求使用了错误的凭据")
					}
					if executed.Add(1) == 2 {
						http.Error(w, "fixture tool failure", http.StatusServiceUnavailable)
						return
					}
					fmt.Fprint(w, `{"results":[{"url":"https://example.org","title":"资料"}]}`)
					return
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("请求 JSON：%v", err)
					return
				}
				if r.Header.Get("X-Fixture-Session") != h.sessionID || r.Header.Get("Authorization") != "Bearer model-key" || body["temperature"] != 0.25 || body["model"] != h.session.Model {
					t.Errorf("路由、会话或覆盖错误：%s %+v", r.URL.Path, body)
				}
				var historyKey string
				if protocol == providers.ProtocolOpenAIResponse {
					historyKey = "input"
					if reasoning, ok := body["reasoning"].(map[string]any); !ok || reasoning["effort"] != "high" || r.URL.Path != "/v1/responses" {
						t.Errorf("Responses 档位或路由错误：%+v", body)
					}
				} else {
					historyKey = "messages"
					if body["reasoning_effort"] != "high" || r.URL.Path != "/v1/chat/completions" {
						t.Errorf("Chat 档位或路由错误：%+v", body)
					}
				}
				history, _ := json.Marshal(body[historyKey])
				if strings.Contains(string(history), "原文：") || body["tools"] == nil {
					t.Errorf("请求没有摘除原尾条或没有声明工具：%s", history)
				}
				round := rounds.Add(1)
				if round == 2 && !strings.Contains(string(history), "example.org") || round == 3 && !strings.Contains(string(history), "fixture tool failure") {
					t.Errorf("第 %d 轮没有回填工具结果：%s", round, history)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if protocol == providers.ProtocolOpenAIResponse {
					response := `{"id":"fixture-%d","status":"completed","usage":{"input_tokens":%d,"output_tokens":2},"output":[%s]}`
					output := fmt.Sprintf(`{"type":"reasoning","encrypted_content":"opaque-%d","summary":[{"type":"summary_text","text":"想%d"}]},`+`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"步骤%d。"}]}`, round, round, round)
					if round < 3 {
						output += fmt.Sprintf(`,{"type":"function_call","status":"completed","id":"item-%d","call_id":"reused-call","name":"web_search","arguments":"{\"query\":\"step%d\"}"}`, round, round)
					}
					fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":"+response+"}\n\n", round, 10*round, output)
					return
				}
				delta := fmt.Sprintf(`"content":"步骤%d。","reasoning_content":"想%d"`, round, round)
				finish := "stop"
				if round < 3 {
					finish = "tool_calls"
					delta += fmt.Sprintf(`,"tool_calls":[{"index":0,"id":"reused-call","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"step%d\"}"}}]`, round)
				}
				fmt.Fprintf(w, "data: "+`{"id":"fixture-%d","choices":[{"index":0,"delta":{%s},"finish_reason":%q}],"usage":{"prompt_tokens":%d,"completion_tokens":2}}`+"\n\ndata: [DONE]\n\n", round, delta, finish, 10*round)
			}))
			t.Cleanup(upstream.Close)
			local := []string{"web_search"}
			channels := config.ProvidersConfig{Providers: []config.Provider{
				{ID: "fake", Vendor: "custom", Protocol: string(protocol), BaseURL: upstream.URL + "/v1", APIKey: "model-key", SessionHeader: new("X-Fixture-Session"), ReasoningField: new("reasoning_content"), LocalToolProvider: "search",
					ModelDefineRules: []config.ModelDefineRule{{ID: "tools", MatchContains: "fake", LocalTools: &local, ReplayReasoning: new(true)}}},
				{ID: "search", Vendor: "deepseek", BaseURL: upstream.URL, APIKey: "tool-key"},
			}}
			if err := config.SaveJSON(h.paths.Config("providers.json"), channels); err != nil {
				t.Fatal(err)
			}
			h.session.ThinkingLevel = "high"
			h.session.RequestOverrides = map[string]json.RawMessage{"temperature": json.RawMessage(`0.25`)}
			if state := h.roll(t); state.Count != 2 || rounds.Load() != 3 || executed.Load() != 2 {
				t.Fatalf("重摇：%+v，模型请求 %d，工具执行 %d，任务 %+v", state, rounds.Load(), executed.Load(), h.tasks.Board())
			}
			if messages, err := h.store.ListMessages(h.sessionID); err != nil || len(messages) != 2 || messages[1].Content != before.Content {
				t.Fatalf("重摇期间写入历史：%+v，%v", messages, err)
			}
			if _, err := h.service.Switch(h.sessionID, TargetMessage, 2); err != nil {
				t.Fatal(err)
			}
			after := h.tail(t)
			if after.ID != before.ID || after.Content != "步骤1。步骤2。步骤3。" || after.Reasoning != "想1想2想3" ||
				len(after.Exchanges) != 3 || len(after.Tools) != 2 || after.Tools[0].Status != "done" || after.Tools[1].Status != "failed" ||
				after.Status != model.MessageStatusDone || after.Kind != model.MessageKindToolRun || len(after.ToolsSnapshot) != 1 || after.ToolsSnapshot[0] != "web_search" {
				t.Fatalf("候选落档不完整：%+v", after)
			}
			var usage providers.Usage
			if err := json.Unmarshal(after.Usage, &usage); err != nil || usage.PromptTokens != 60 || usage.CompletionTokens != 6 || len(after.Exchanges[0].Usage) == 0 {
				t.Fatalf("候选丢失用量：%s，%v", after.Usage, err)
			}
			preview, err := h.chat.PreviewWire(h.session, "接着说")
			if err != nil {
				t.Fatal(err)
			}
			wire := string(preview.Body)
			if !strings.Contains(wire, "example.org") || !strings.Contains(wire, "fixture tool failure") || strings.Count(wire, `"reused-call"`) != 4 || executed.Load() != 2 {
				t.Fatalf("回放没有按原轮次配对两个同名 call_id：%s", wire)
			}
			if protocol == providers.ProtocolOpenAIResponse && !strings.Contains(wire, "opaque-2") || protocol == providers.ProtocolChatCompletion && !strings.Contains(wire, "想2") {
				t.Fatalf("回放丢失分轮思考：%s", wire)
			}
		})
	}
}

const truncatedToolResponse = `{"type":"response.incomplete","response":{"id":"resp_limit","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":10,"output_tokens":3},"output":[{"type":"web_search_call","id":"ws_done","status":"completed","action":{"type":"search","query":"terminal hosted search"}},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已收到半句。"}]},{"type":"function_call","id":"fc_no","call_id":"never_execute","name":"web_fetch","status":"completed","arguments":"{\"url\":\"https://example.org\"}"}]}}`

func TestResponsesTruncationArchivesTerminalHostedTool(t *testing.T) {
	for _, kind := range []task.Kind{task.KindTurn, task.KindReroll} {
		t.Run(string(kind), func(t *testing.T) {
			h := newHarness(t)
			h.turn(t, "前一轮")
			original := h.tail(t)
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != "/v1/responses" {
					t.Errorf("截断后执行了本地函数或续传：%s", r.URL.Path)
					http.Error(w, "unexpected call", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: "+truncatedToolResponse+"\n\n")
			}))
			t.Cleanup(upstream.Close)
			local, hosted := []string{"web_fetch"}, []string{"web_search"}
			channels := config.ProvidersConfig{Providers: []config.Provider{
				{ID: "fake", Vendor: "openai", Protocol: string(providers.ProtocolOpenAIResponse), BaseURL: upstream.URL + "/v1", LocalToolProvider: "search",
					ModelDefineRules: []config.ModelDefineRule{{ID: "tools", MatchContains: "fake", LocalTools: &local, ServerTools: &hosted}}},
				{ID: "search", Vendor: "deepseek", BaseURL: upstream.URL},
			}}
			if err := config.SaveJSON(h.paths.Config("providers.json"), channels); err != nil {
				t.Fatal(err)
			}
			if kind == task.KindReroll {
				if state := h.roll(t); state.Count != 2 {
					t.Fatalf("截断的候选丢失：%+v", state)
				}
				if tail := h.tail(t); tail.Content != original.Content || tail.ID != original.ID {
					t.Fatalf("候选在切版前改写了历史：%+v", tail)
				}
				if _, err := h.service.Switch(h.sessionID, TargetMessage, 2); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := h.chat.Accept(h.session, "下一轮"); err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(2 * time.Second)
				for h.chat.Status(h.sessionID).Phase.IsBusy() && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
			}
			tail := h.tail(t)
			if calls.Load() != 1 || tail.Status != model.MessageStatusTruncated || tail.Content != "已收到半句。" || len(tail.Exchanges) != 1 ||
				len(tail.Tools) != 1 || tail.Tools[0].ItemID != "ws_done" || tail.Tools[0].Status != "done" || tail.Exchanges[0].FinishReason != "max_output_tokens" {
				t.Fatalf("截断归档错误：%+v，调用次数 %d", tail, calls.Load())
			}
		})
	}
}

func TestMessageRerollCancellationDropsCompletedToolSteps(t *testing.T) {
	h := newHarness(t)
	h.turn(t, "查资料")
	before := h.tail(t)
	var rounds, tools atomic.Int32
	blocked := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tools/search" {
			tools.Add(1)
			fmt.Fprint(w, `{"results":[{"url":"https://example.org","title":"资料"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if rounds.Add(1) == 1 {
			fmt.Fprint(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"查询中。","tool_calls":[{"index":0,"id":"call","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"资料\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"尚未写完"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		close(blocked)
		<-r.Context().Done()
	}))
	t.Cleanup(upstream.Close)
	if err := config.SaveJSON(h.paths.Config("providers.json"), config.ProvidersConfig{Providers: []config.Provider{{
		ID: "fake", Vendor: "deepseek", BaseURL: upstream.URL + "/v1",
	}}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := h.service.EnterSync(ctx, h.session)
		result <- err
	}()
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal("重摇没有进入工具回填请求")
	}
	if !h.turns.Stop(h.sessionID) {
		t.Fatal("没有按停重摇")
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("取消没有收尾")
	}
	if state := h.service.State(h.sessionID, TargetMessage); state.Active || state.Count != 0 || tools.Load() != 1 {
		t.Fatalf("取消后留下候选：%+v，工具调用次数 %d", state, tools.Load())
	}
	if messages, err := h.store.ListMessages(h.sessionID); err != nil || len(messages) != 2 || messages[1].ID != before.ID || messages[1].Content != before.Content {
		t.Fatalf("取消的重摇改写了正式历史：%+v，%v", messages, err)
	}
	var succeeded, canceled int
	for _, rec := range h.tasks.Board().Tasks {
		if rec.Kind == task.KindReroll && rec.Outcome == task.StateSucceeded {
			succeeded++
		}
		if rec.Kind == task.KindReroll && rec.Outcome == task.StateCanceled {
			canceled++
		}
	}
	if succeeded != 1 || canceled != 1 {
		t.Fatalf("重摇各次请求的任务状态错误：%+v", h.tasks.Board())
	}
}
