package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"microchat/internal/model"
)

func TestFunctionSchemaPreservesJSONNumbers(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer","minimum":1,"maximum":9007199254740993,"enum":[1,3]}}}`)
	for _, protocol := range []Protocol{ProtocolChatCompletion, ProtocolOpenAIResponse} {
		t.Run(string(protocol), func(t *testing.T) {
			req, err := Build(Provider{ID: "p", Vendor: VendorXAI, Protocol: protocol}, Request{
				SessionID: "s", Model: "m", Tools: []Tool{FunctionTool("lookup", "", schema)},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer req.Body.Close()
			var body struct {
				Tools []struct {
					Parameters json.RawMessage
					Function   struct{ Parameters json.RawMessage }
				}
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Tools) != 1 {
				t.Fatalf("tools: %v, %v", body, err)
			}
			raw := body.Tools[0].Parameters
			if protocol == ProtocolChatCompletion {
				raw = body.Tools[0].Function.Parameters
			}
			for _, field := range []string{`"minimum":1`, `"maximum":9007199254740993`, `"enum":[1,3]`} {
				if !bytes.Contains(raw, []byte(field)) {
					t.Errorf("schema 丢失数值 %s: %s", field, raw)
				}
			}
		})
	}
}

func TestBufferedFunctionCalls(t *testing.T) {
	for _, protocol := range []Protocol{ProtocolChatCompletion, ProtocolOpenAIResponse} {
		t.Run(string(protocol), func(t *testing.T) {
			reply := `{"id":"c1","choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"call1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}]}`
			if protocol == ProtocolOpenAIResponse {
				reply = `{"id":"r1","status":"completed","output":[{"type":"function_call","status":"completed","id":"item1","call_id":"call1","name":"lookup","arguments":"{}"}]}`
			}
			stub := newStubUpstream(t, 200, "application/json", reply)
			p := Provider{ID: "model", Vendor: VendorOpenAI, Protocol: protocol, BaseURL: stub.baseURL()}
			r := Request{Model: "test", SessionID: "s", Tools: []Tool{FunctionTool("lookup", "", json.RawMessage(`{"type":"object"}`))}, ToolChoice: "lookup"}
			req, err := Build(p, r)
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				ToolChoice functionDeclaration `json:"tool_choice"`
			}
			if err = json.NewDecoder(req.Body).Decode(&body); err != nil || body.ToolChoice.name(protocol) != "lookup" {
				t.Fatalf("指定函数 %+v, %v", body, err)
			}
			result, err := NewClient(p).Complete(context.Background(), p, r, "")
			if err != nil || result.Text != "" || len(result.ToolCalls) != 1 || result.ToolCalls[0].ID != "call1" || result.Exchange.ResponseID == "" {
				t.Fatalf("非流式纯函数调用 %+v, %v", result, err)
			}
			r.Tools = nil
			if _, err = NewClient(p).Complete(context.Background(), p, r, ""); err == nil {
				t.Fatal("辅助调用没有注册函数，不能静默接受纯工具输出")
			}
		})
	}
}

func TestResponseStreamKeepsIndexedTextAroundHostedTools(t *testing.T) {
	const first = "先查。<state>变量</state>"
	const middle = "再看😀。"
	const last = "结论。"
	const firstItem = `{"id":"msg_0","type":"message","phase":"commentary","content":[{"type":"output_text","text":"` + first + `"}]}`
	const webItem = `{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"第一条"}}`
	const middleItem = `{"id":"msg_2","type":"message","content":[{"type":"output_text","text":"` + middle + `"}]}`
	const xItem = `{"id":"xs_3","type":"x_search_call","status":"completed"}`
	const lastItem = `{"id":"msg_4","type":"message","content":[{"type":"output_text","text":"` + last + `"}]}`
	for _, tc := range []struct{ name, final, wantLast string }{
		{"indexed fallback", `{"id":"r1","status":"completed"}`, last},
		{"authoritative output", `{"id":"r1","status":"completed","output":[` + firstItem + `,` + webItem + `,` + middleItem + `,` + xItem + `,` + strings.Replace(lastItem, last, "最终。", 1) + `]}`, "最终。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := []string{
				`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_0","delta":"` + first + `"}`,
				`data: {"type":"response.output_item.done","output_index":0,"item":` + firstItem + `}`,
				`data: {"type":"response.output_item.done","output_index":1,"item":` + webItem + `}`,
				`data: {"type":"response.output_text.delta","output_index":2,"content_index":0,"item_id":"msg_2","delta":"再"}`,
				`data: {"type":"response.output_text.delta","output_index":2,"content_index":0,"item_id":"msg_2","delta":"看😀。"}`,
				`data: {"type":"response.output_text.done","output_index":2,"content_index":0,"item_id":"msg_2","text":"` + middle + `"}`,
				`data: {"type":"response.x_search_call.completed","output_index":3,"item_id":"xs_3"}`,
				`data: {"type":"response.output_text.delta","output_index":4,"content_index":0,"item_id":"msg_4","delta":"` + last + `"}`,
				`data: {"type":"response.completed","response":` + tc.final + `}`,
			}
			stub := newStubUpstream(t, http.StatusOK, "text/event-stream", strings.Join(frames, "\n\n")+"\n\n")
			p := Provider{ID: "xai", Vendor: VendorXAI, Protocol: ProtocolOpenAIResponse, BaseURL: stub.baseURL(), APIKey: "fixture"}
			var live strings.Builder
			r, err := NewClient(p).Chat(context.Background(), p, Request{Model: "grok-test", SessionID: "s"}, "", func(d Delta) {
				live.WriteString(d.Text)
				if d.Tool != nil {
					live.WriteString("[" + d.Tool.ItemID + "]")
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := live.String(); got != first+"[ws_1]"+middle+"[xs_3]"+last {
				t.Fatalf("实时顺序 = %q", got)
			}
			if r.Text != first+middle+tc.wantLast {
				t.Fatalf("完整正文 = %q", r.Text)
			}
			items := r.Exchange.Items
			if len(items) != 5 || items[0].ID != "msg_0" || items[0].Text != first || items[0].Phase != "commentary" ||
				items[1].Type != "web_search_call" || items[1].ID != "ws_1" || len(items[1].Payload) == 0 ||
				items[2].ID != "msg_2" || items[2].Text != middle || items[3].Type != "x_search_call" || items[3].ID != "xs_3" ||
				items[4].ID != "msg_4" || items[4].Text != tc.wantLast {
				t.Fatalf("归档输出项 = %+v", items)
			}
			if len(r.ServerTools) != 2 || r.ServerTools[0].Query != "第一条" || r.ServerTools[1].State != "completed" {
				t.Fatalf("托管调用 = %+v", r.ServerTools)
			}
			tools := []model.MessageTool{{Source: "server", ItemID: "xs_3"}, {Source: "server", ItemID: "ws_1"}}
			r.Exchange.LocateToolBodies(r.Text, tools)
			if tools[0].BodyOffset == nil || *tools[0].BodyOffset != len(first+middle) || tools[1].BodyOffset == nil || *tools[1].BodyOffset != len(first) {
				t.Fatalf("原始字节位置 = %+v", tools)
			}
		})
	}
}

func TestResponseStreamDoesNotInferUnindexedToolPositions(t *testing.T) {
	frames := []string{
		`data: {"type":"response.output_text.delta","delta":"先查。"}`,
		`data: {"type":"response.output_item.done","output_index":1,"item":{"type":"web_search_call","id":"ws_1","status":"completed"}}`,
		`data: {"type":"response.output_text.delta","delta":"结束。"}`,
		`data: {"type":"response.completed","response":{"status":"completed"}}`,
	}
	r, err := readResponseStream(200, strings.NewReader(strings.Join(frames, "\n\n")+"\n\n"), nil)
	if err != nil || r.Text != "先查。结束。" || len(r.ServerTools) != 1 {
		t.Fatalf("无位置的回退结果 = %+v, %v", r, err)
	}
	r.Exchange.Protocol = string(ProtocolOpenAIResponse)
	legacy := 3
	tools := []model.MessageTool{{Source: "server", ItemID: "ws_1", TextOffset: &legacy}}
	r.Exchange.LocateToolBodies(r.Text, tools)
	if tools[0].BodyOffset != nil || tools[0].TextOffset == nil || *tools[0].TextOffset != legacy {
		t.Fatalf("无顺序证据时应保留旧位置：%+v", tools[0])
	}
}

func TestResponseStreamEmitsFinalTextWithoutDeltas(t *testing.T) {
	frame := `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"完整正文"}]}]}}` + "\n\n"
	var emitted strings.Builder
	r, err := readResponseStream(200, strings.NewReader(frame), func(d Delta) { emitted.WriteString(d.Text) })
	if err != nil || r.Text != "完整正文" || emitted.String() != r.Text {
		t.Fatalf("无正文增量时，终帧正文 = %q，实时 = %q，错误 = %v", r.Text, emitted.String(), err)
	}
}

func TestResponseStreamReportsLastEventWhenTerminalIsMissing(t *testing.T) {
	frames := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_cut"}}`,
		`data: {"type":"response.output_text.delta","output_index":0,"delta":"半截回答"}`,
	}, "\n\n") + "\n\n"
	stub := newStubUpstream(t, http.StatusOK, "text/event-stream", frames)
	p := Provider{ID: "test", Vendor: VendorCustom, Protocol: ProtocolOpenAIResponse, BaseURL: stub.baseURL()}
	var entries []model.CallLog
	client := NewClient(p).WithCallLog("turn", func(entry model.CallLog) { entries = append(entries, entry) })
	_, err := client.Chat(t.Context(), p, Request{SessionID: "s", Model: "test"}, "", nil)
	if err == nil || !strings.Contains(err.Error(), `response.output_text.delta`) || !strings.Contains(err.Error(), `resp_cut`) {
		t.Fatalf("截断错误应指出末事件和 response id：%v", err)
	}
	if len(entries) != 1 || entries[0].Status != "failed" || entries[0].ErrorCode != "missing_terminal" ||
		entries[0].LastEvent != "response.output_text.delta" || entries[0].ResponseID != "resp_cut" {
		t.Fatalf("截断日志缺少诊断字段：%+v", entries)
	}
}

func TestResponseRejectsPartialCalls(t *testing.T) {
	added := `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc1","call_id":"c1","name":"lookup","arguments":""}}` + "\n\n"
	delta := `data: {"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc1","delta":"{}"}` + "\n\n"
	for _, tc := range []struct{ name, tail string }{
		{"断流", ""},
		{"参数尚未结束", `data: {"type":"response.completed","response":{}}`},
		{"其他 item 的参数", `data: {"type":"response.function_call_arguments.done","item_id":"fc2","output_index":0,"arguments":"{}"}`},
		{"截断", `data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`},
		{"失败", `data: {"type":"response.failed","response":{"error":{"message":"fixture error"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := readResponseStream(200, strings.NewReader(added+delta+tc.tail+"\n\n"), nil)
			if err == nil || len(result.ToolCalls) > 0 {
				t.Fatalf("半截工具请求被接受 %+v, %v", result, err)
			}
		})
	}
	for _, raw := range []string{
		`{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"截断"}]}]}`,
		`{"output":[{"type":"function_call","call_id":"x","name":"lookup","arguments":"{"}]}`,
		`{"output":[{"type":"function_call","call_id":"x","name":"lookup","arguments":"{}"},{"type":"function_call","call_id":"x","name":"lookup","arguments":"{}"}]}`,
	} {
		if _, err := completeResponse(200, []byte(raw)); err == nil {
			t.Fatalf("错误非流式结果被接受 %s", raw)
		}
	}
}

func TestResponseTruncationKeepsSafeOutput(t *testing.T) {
	const first = "先查。"
	const last = "已经写出半句"
	const final = `{"id":"resp_cut","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":12,"output_tokens":20},"output":[` +
		`{"type":"reasoning","id":"rs_done","status":"completed","encrypted_content":"opaque","summary":[{"type":"summary_text","text":"核对资料"}]},` +
		`{"type":"message","id":"msg_1","phase":"commentary","content":[{"type":"output_text","text":"` + first + `"}]},` +
		`{"type":"web_search_call","id":"ws_done","status":"completed","action":{"type":"search","query":"公开资料","sources":[{"type":"url","url":"https://example.com/source","title":"出处"}]}},` +
		`{"type":"message","id":"msg_2","status":"incomplete","content":[{"type":"output_text","text":"` + last + `"}]},` +
		`{"type":"web_search_call","id":"ws_open","status":"in_progress","action":{"type":"search","query":"仍在查"}},` +
		`{"type":"reasoning","id":"rs_open","status":"incomplete","encrypted_content":"partial","summary":[{"type":"summary_text","text":"再查"}]},` +
		`{"type":"function_call","id":"fc_open","call_id":"c_open","name":"lookup","status":"incomplete","arguments":"{"},` +
		`{"type":"function_call","id":"fc_done","call_id":"c_done","name":"lookup","status":"completed","arguments":"{}"}]}`
	const delta = `data: {"type":"response.output_text.delta","output_index":1,"item_id":"msg_1","delta":"` + first + `"}` + "\n\n"
	const tail = `data: {"type":"response.output_text.delta","output_index":3,"item_id":"msg_2","delta":"` + last + `"}` + "\n\n"
	for _, tc := range []struct {
		name   string
		deltas string
		stream bool
	}{
		{name: "终帧补齐正文", deltas: delta, stream: true},
		{name: "终帧正文已播出", deltas: delta + tail, stream: true},
		{name: "终帧给出全部内容", stream: true},
		{name: "非流式保留错误"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mediaType, body := "application/json", final
			if tc.stream {
				mediaType = "text/event-stream"
				body = tc.deltas + `data: {"type":"response.incomplete","response":` + final + "}\n\n"
			}
			stub := newStubUpstream(t, http.StatusOK, mediaType, body)
			p := Provider{ID: "test", Vendor: VendorOpenAI, Protocol: ProtocolOpenAIResponse, BaseURL: stub.baseURL()}
			r := Request{Model: "test", SessionID: "s", Tools: []Tool{FunctionTool("lookup", "", json.RawMessage(`{"type":"object"}`))}}
			client := NewClient(p)
			var result Result
			var err error
			if tc.stream {
				var live strings.Builder
				result, err = client.Chat(t.Context(), p, r, "", func(d Delta) { live.WriteString(d.Text) })
				if live.String() != first+last {
					t.Fatalf("流式正文 = %q", live.String())
				}
			} else {
				result, err = client.Complete(t.Context(), p, r, "")
			}
			var upstreamErr *UpstreamError
			if !errors.As(err, &upstreamErr) || !strings.Contains(upstreamErr.Body, "max_output_tokens") || !result.OutputTruncated() {
				t.Fatalf("截断结果 = %+v, %v", result, err)
			}
			if result.Text != first+last || result.Reasoning != "核对资料\n\n再查" || len(result.ToolCalls) != 0 {
				t.Fatalf("截断输出 = %+v", result)
			}
			if len(result.ServerTools) != 1 {
				t.Fatalf("终帧托管工具 = %+v", result.ServerTools)
			}
			tool := result.ServerTools[0]
			if tool.ItemID != "ws_done" || tool.State != "completed" || tool.Query != "公开资料" || len(tool.Sources) != 1 ||
				tool.Sources[0].URL != "https://example.com/source" || tool.Sources[0].Title != "出处" {
				t.Fatalf("托管工具来源 = %+v", tool)
			}
			exchange := result.Exchange
			var usage Usage
			if err := json.Unmarshal(result.Usage, &usage); err != nil || usage.PromptTokens != 12 || usage.CompletionTokens != 20 ||
				!bytes.Equal(exchange.Usage, result.Usage) || exchange.ResponseID != "resp_cut" {
				t.Fatalf("截断用量 = %s, exchange = %+v, %v", result.Usage, exchange, err)
			}
			tools := []model.MessageTool{{Source: "server", ItemID: "ws_done"}}
			exchange.LocateToolBodies(result.Text, tools)
			if tools[0].BodyOffset == nil || *tools[0].BodyOffset != len(first) {
				t.Fatalf("终帧托管工具位置 = %+v", tools[0])
			}
			r.Messages = []ChatMessage{{Role: "assistant", Content: result.Text, Exchange: result.Archive(true)[0]}}
			replay, err := Build(p, r)
			if err != nil {
				t.Fatal(err)
			}
			defer replay.Body.Close()
			var request struct {
				Input []struct {
					Type    string
					ID      string
					Content string
				}
			}
			if err := json.NewDecoder(replay.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			items := request.Input
			if len(items) != 4 || items[0].Type != "reasoning" || items[0].ID != "rs_done" || items[1].Content != first ||
				items[2].Type != "web_search_call" || items[2].ID != "ws_done" || items[3].Content != last {
				t.Fatalf("截断回放项 = %+v", items)
			}
		})
	}
}

func TestResponseTruncationKeepsStreamedOutput(t *testing.T) {
	frames := []string{
		`data: {"type":"response.reasoning_summary_text.delta","output_index":0,"delta":"思考片段"}`,
		`data: {"type":"response.output_text.delta","output_index":1,"item_id":"msg1","delta":"半截正文"}`,
		`data: {"type":"response.output_item.done","output_index":2,"item":{"type":"web_search_call","id":"ws1","status":"completed"}}`,
		`data: {"type":"response.output_item.added","output_index":3,"item":{"type":"function_call","id":"fc1","call_id":"c1","name":"lookup","status":"in_progress"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":3,"item_id":"fc1","delta":"{"}`,
		`data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`,
	}
	var live strings.Builder
	result, err := readResponseStream(http.StatusOK, strings.NewReader(strings.Join(frames, "\n\n")+"\n\n"), func(d Delta) { live.WriteString(d.Text) })
	if err == nil || !result.OutputTruncated() || result.Text != "半截正文" || live.String() != result.Text || result.Reasoning != "思考片段" ||
		len(result.ToolCalls) != 0 || len(result.ServerTools) != 1 || result.ServerTools[0].ItemID != "ws1" {
		t.Fatalf("纯增量截断输出 = %+v, 实时 = %q, 错误 = %v", result, live.String(), err)
	}
	items := result.Exchange.Items
	if len(items) != 2 || items[0].ID != "msg1" || items[0].Text != result.Text || items[1].ID != "ws1" || len(items[1].Payload) == 0 {
		t.Fatalf("纯增量截断回放项 = %+v", items)
	}
}

func TestXAIResponsesHostedCustomSearch(t *testing.T) {
	const search = `{"type":"custom_tool_call","id":"ct_x","call_id":"xs_search1","name":"x_keyword_search","input":"{\"query\":\"公开消息\"}"}`
	const attachment = `{"type":"custom_tool_call","id":"ct_a","call_id":"as_search1","name":"pdf_search","input":"{}"}`
	const final = `{"type":"message","content":[{"type":"output_text","text":"搜索结论"}]}`
	const reply = `{"id":"r1","status":"completed","output":[` + search + `,` + attachment + `,` + final + `]}`
	for _, tc := range []struct {
		name, terminal string
		vendor         Vendor
		stream         bool
	}{
		{"直连非流式", reply, VendorXAI, false},
		{"直连流式终帧", reply, VendorXAI, true},
		{"直连流式逐项终帧", `{"id":"r1","status":"completed"}`, VendorXAI, true},
		{"兼容渠道非流式", reply, VendorCustom, false},
		{"兼容渠道流式终帧", reply, VendorCustom, true},
		{"兼容渠道流式逐项终帧", `{"id":"r1","status":"completed"}`, VendorCustom, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var result Result
			var err error
			p := Provider{ID: "grok", Vendor: tc.vendor, Protocol: ProtocolOpenAIResponse, APIKey: "fixture"}
			r := Request{SessionID: "s", Model: "grok-test", Tools: []Tool{ServerTool("x_search")}}
			if tc.stream {
				sse := strings.Join([]string{
					`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"custom_tool_call","id":"ct_x","call_id":"xs_search1","name":"x_keyword_search","input":""}}`,
					`data: {"type":"response.output_item.done","output_index":0,"item":` + search + `}`,
					`data: {"type":"response.output_item.done","output_index":1,"item":` + attachment + `}`,
					`data: {"type":"response.output_item.done","output_index":2,"item":` + final + `}`,
					`data: {"type":"response.completed","response":` + tc.terminal + `}`,
				}, "\n\n") + "\n\n"
				p.BaseURL = newStubUpstream(t, 200, "text/event-stream", sse).baseURL()
				var events []ToolEvent
				result, err = NewClient(p).Chat(t.Context(), p, r, "", func(d Delta) {
					if d.Tool != nil {
						events = append(events, *d.Tool)
					}
				})
				if len(events) != 3 || events[0].Kind != "x_search" || events[0].State != "in_progress" ||
					events[1].State != "completed" || events[1].Query != "公开消息" || events[2].Kind != "attachment_search" {
					t.Fatalf("实时工具轨迹 = %+v", events)
				}
			} else {
				p.BaseURL = newStubUpstream(t, 200, "application/json", reply).baseURL()
				result, err = NewClient(p).Complete(t.Context(), p, r, "")
			}
			if err != nil || result.Text != "搜索结论" || len(result.ToolCalls) != 0 || len(result.ServerTools) != 2 {
				t.Fatalf("X 搜索应完成且不进入客户端执行器：%+v, %v", result, err)
			}
			if got := result.ServerTools[0]; got.ItemID != "ct_x" || got.Kind != "x_search" || got.Query != "公开消息" || got.State != "completed" {
				t.Fatalf("X 搜索轨迹 = %+v", got)
			}
			items := result.Exchange.Items
			if len(items) != 3 || items[0].ID != "ct_x" || items[0].CallID != "xs_search1" || string(items[0].Payload) != search {
				t.Fatalf("归档项 = %+v", items)
			}
			r.Messages = []ChatMessage{{Role: "assistant", Content: result.Text, Exchange: result.Exchange}, {Role: "user", Content: "继续"}}
			for _, sameChannel := range []bool{true, false} {
				if !sameChannel {
					p.ID = "另一个渠道"
				}
				req, buildErr := Build(p, r)
				if buildErr != nil {
					t.Fatal(buildErr)
				}
				var wire struct{ Input []json.RawMessage }
				decodeErr := json.NewDecoder(req.Body).Decode(&wire)
				_ = req.Body.Close()
				if decodeErr != nil {
					t.Fatal(decodeErr)
				}
				if sameChannel {
					if len(wire.Input) != 4 || string(wire.Input[0]) != search || string(wire.Input[1]) != attachment {
						t.Fatalf("同渠道原序回放托管项，不伪造工具结果：%s", wire.Input)
					}
				} else if len(wire.Input) != 2 || !bytes.Contains(wire.Input[0], []byte(result.Text)) {
					t.Fatalf("换渠道只回放正文和用户输入：%s", wire.Input)
				}
			}
		})
	}
}

func TestResponseRejectsUnregisteredCustomExecution(t *testing.T) {
	for _, tc := range []struct {
		vendor       Vendor
		callID, name string
	}{
		{VendorXAI, "call_local", "unregistered"},
		{VendorOpenAI, "xs_lookalike", "x_keyword_search"},
		{VendorCustom, "xs_lookalike", "unregistered"},
		{VendorCustom, "call_local", "x_keyword_search"},
	} {
		t.Run(string(tc.vendor)+"/"+tc.callID, func(t *testing.T) {
			reply := `{"id":"r1","status":"completed","output":[{"type":"custom_tool_call","id":"ct1","call_id":"` + tc.callID + `","name":"` + tc.name + `","input":"free text"}]}`
			p := Provider{ID: "test", Vendor: tc.vendor, Protocol: ProtocolOpenAIResponse, APIKey: "fixture",
				BaseURL: newStubUpstream(t, 200, "application/json", reply).baseURL()}
			result, err := NewClient(p).Complete(t.Context(), p, Request{SessionID: "s", Model: "test"}, "")
			if err == nil || !strings.Contains(err.Error(), `"custom_tool_call" 需要专用执行器`) || len(result.ToolCalls)+len(result.ServerTools) != 0 {
				t.Fatalf("不认识的自定义工具不能成功：%+v, %v", result, err)
			}
		})
	}
}

func TestReplayUsesAssembledTextAndMatchingProvider(t *testing.T) {
	p := Provider{ID: "old", Vendor: VendorOpenAI, Protocol: ProtocolOpenAIResponse}
	exchange := &model.Exchange{Provider: p.ID, EndpointHash: responseEndpointHash(ApplyPreset(p)), Protocol: string(p.Protocol), Model: "m", Items: []model.OutputItem{
		{Type: "reasoning", Payload: json.RawMessage(`{"type":"reasoning","id":"rs1","encrypted_content":"opaque","summary":[]}`)},
		{Type: "message", Text: "旧正文 <state>HP=1</state>", Phase: "commentary"},
		{Type: "function_call", ID: "fc1", CallID: "c1"},
	}}
	r := Request{SessionID: "session", Model: "m", Messages: []ChatMessage{
		{Role: "assistant", Content: "现行正文", Exchange: exchange, ToolCalls: []ToolCall{{ID: "c1", Name: "lookup", Arguments: "{}"}}},
		{Role: "tool", ToolCallID: "c1", Content: "result"},
	}}
	for _, channel := range []string{"old", "new"} {
		p.ID = channel
		req, err := Build(p, r)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		body := string(raw)
		if strings.Contains(body, "旧正文") || strings.Contains(body, "HP=1") || !strings.Contains(body, "现行正文") || !strings.Contains(body, "function_call_output") {
			t.Fatalf("绕过装配的正文或丢了结果 %s", body)
		}
		if strings.Contains(body, "opaque") != (channel == "old") || strings.Contains(body, "fc1") != (channel == "old") {
			t.Fatalf("专属回放数据发错渠道 %s", body)
		}
	}
	archive := exchange.ForStorage(false)
	if len(archive.Items) != 2 || len(exchange.Items) != 3 {
		t.Fatal("关闭思考留档时改坏了本轮内存续传项")
	}
}

func TestSDKRejectsOrphanResultBeforeSending(t *testing.T) {
	p := Provider{ID: "p", Vendor: VendorOpenAI, Protocol: ProtocolOpenAIResponse}
	_, err := Build(p, Request{SessionID: "s", Messages: []ChatMessage{{Role: "tool", ToolCallID: "missing", Content: "result"}}})
	if err == nil {
		t.Fatal("孤立结果应在发送前报错")
	}
	stub := newStubUpstream(t, http.StatusBadRequest, "text/plain", "tools[0].name is required")
	p.BaseURL = stub.baseURL()
	_, err = NewClient(p).Chat(context.Background(), p, Request{SessionID: "s", Model: "m"}, "", nil)
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || upstream.Status != 400 || !strings.Contains(upstream.Body, "tools[0].name") || stub.hits.Load() != 1 {
		t.Fatalf("400 信息丢失或重试 %v", err)
	}
}

func TestWrongProtocolFunctionOverride(t *testing.T) {
	for _, tc := range []struct {
		protocol   Protocol
		key, wrong string
	}{
		{ProtocolOpenAIResponse, "tools", `[{"type":"function","function":{"name":"lookup"}}]`},
		{ProtocolChatCompletion, "tools", `[{"type":"function","name":"lookup"}]`},
		{ProtocolOpenAIResponse, "tool_choice", `{"type":"function","function":{"name":"lookup"}}`},
	} {
		p := Provider{ID: "p", Vendor: VendorOpenAI, Protocol: tc.protocol}
		_, err := Build(p, Request{SessionID: "s", Model: "m", Override: map[string]json.RawMessage{tc.key: json.RawMessage(tc.wrong)}})
		if err == nil || !strings.Contains(err.Error(), tc.key) {
			t.Fatalf("应指出字段 %s: %v", tc.key, err)
		}
	}
}
