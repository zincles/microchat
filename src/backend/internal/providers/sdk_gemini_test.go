package providers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"google.golang.org/genai"

	"microchat/internal/model"
)

func TestGeminiNativeWireAndContinuation(t *testing.T) {
	t.Setenv("GOOGLE_API_KEY", "unrelated-env-key")
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "true")
	t.Setenv("GOOGLE_GENAI_API_VERSION", "v1")
	const modelID = "gemini-3.1-pro-preview"
	const signature = "c2lnbmVk"
	type requestBody struct {
		SystemInstruction *genai.Content `json:"systemInstruction"`
		Contents          []genai.Content
		GenerationConfig  genai.GenerateContentConfig
		ToolConfig        genai.ToolConfig
		Tools             []genai.Tool
	}
	requests := make(chan requestBody, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.Header.Get("x-goog-api-key") != "channel-key" || req.URL.Query().Has("key") {
			t.Errorf("Gemini method or auth: %v %v", req.Method, req.URL)
		}
		var body requestBody
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- body
		switch req.URL.Path {
		case "/proxy/gemini/v1alpha/models/" + modelID + ":streamGenerateContent":
			if req.URL.RawQuery != "alt=sse" {
				t.Errorf("Gemini stream query %q", req.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range []string{
				`{"responseId":"step-1","candidates":[{"content":{"role":"model","parts":[{"text":"thinking","thought":true},{"text":"first "}]}}]}`,
				`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"call-from-google","name":"lookup","args":{"q":"London"}},"thoughtSignature":"` + signature + `"},{"functionCall":{"name":"lookup","args":{"q":"Paris"}}}]}}]}`,
				`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"lookup"}},{"text":"step"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":23,"cachedContentTokenCount":8,"candidatesTokenCount":4,"thoughtsTokenCount":3,"totalTokenCount":30}}`,
			} {
				fmt.Fprintf(w, "data: %s\n\n", event)
			}
		case "/proxy/gemini/v1alpha/models/" + modelID + ":generateContent":
			if req.URL.RawQuery != "" {
				t.Errorf("Gemini complete query %q", req.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"responseId":"step-2","candidates":[{"content":{"role":"model","parts":[{"text":"review","thought":true},{"text":"answer"},{"thoughtSignature":"dGFpbA=="}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":27,"toolUsePromptTokenCount":8,"candidatesTokenCount":9,"thoughtsTokenCount":2,"totalTokenCount":46}}`)
		default:
			t.Errorf("Gemini path %q", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	p := Provider{ID: "gemini", Vendor: VendorGoogle, Protocol: ProtocolGemini, BaseURL: server.URL + "/proxy/gemini/v1alpha/", APIKey: "channel-key"}
	r := Request{Model: "models/" + modelID, SessionID: "s", Stream: true, MaxTokens: 64, Temperature: new(0.25), ThinkingLevel: "medium",
		Messages: []ChatMessage{{Role: "system", Content: "rules"}, {Role: "developer", Content: "style"}, {Role: "user", Content: "question"}},
		Tools: []Tool{FunctionTool("lookup", "Find a place", json.RawMessage(`{"type":"object","properties":{"q":{"$ref":"#/$defs/term"}},"$defs":{"term":{"type":"string"}},"additionalProperties":false}`))},
		ToolChoice: "lookup"}
	var deltas []Delta
	var preview [][2]int
	r.previewItem = func(source, item int) { preview = append(preview, [2]int{source, item}) }
	result, err := invokeSDK(t.Context(), server.Client(), p, r, func(d Delta) { deltas = append(deltas, d) }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	body := <-requests
	if !reflect.DeepEqual(preview, [][2]int{{2, 0}}) || len(body.Contents) != 1 || body.Contents[0].Role != "user" || body.Contents[0].Parts[0].Text != "question" {
		t.Fatalf("Gemini messages: %+v, preview %v", body.Contents, preview)
	}
	if system := body.SystemInstruction; system == nil || len(system.Parts) != 2 || system.Parts[0].Text != "rules" || system.Parts[1].Text != "style" {
		t.Fatalf("Gemini system instruction: %+v", system)
	}
	config := body.GenerationConfig
	if config.MaxOutputTokens != 64 || config.Temperature == nil || *config.Temperature != 0.25 || config.ThinkingConfig == nil ||
		config.ThinkingConfig.ThinkingLevel != genai.ThinkingLevelMedium || !config.ThinkingConfig.IncludeThoughts || config.ThinkingConfig.ThinkingBudget != nil {
		t.Fatalf("Gemini generation configuration: %+v", config)
	}
	if len(body.Tools) != 1 || len(body.Tools[0].FunctionDeclarations) != 1 {
		t.Fatalf("Gemini tool declarations: %+v", body.Tools)
	}
	decl := body.Tools[0].FunctionDeclarations[0]
	var expectedSchema any
	if err := json.Unmarshal(r.Tools[0].Function.Parameters, &expectedSchema); err != nil {
		t.Fatal(err)
	}
	choice := body.ToolConfig.FunctionCallingConfig
	if decl.Name != "lookup" || !reflect.DeepEqual(decl.ParametersJsonSchema, expectedSchema) || choice == nil ||
		choice.Mode != genai.FunctionCallingConfigModeAny || !reflect.DeepEqual(choice.AllowedFunctionNames, []string{"lookup"}) {
		t.Fatalf("Gemini function definition and choice: %+v, %+v", decl, choice)
	}
	if result.Text != "first step" || result.Reasoning != "thinking" || !reflect.DeepEqual(deltas, []Delta{{Reasoning: "thinking"}, {Text: "first "}, {Text: "step"}}) {
		t.Fatalf("Gemini stream text: %q, reasoning: %q, deltas: %+v", result.Text, result.Reasoning, deltas)
	}
	calls := result.ToolCalls
	if len(calls) != 3 || calls[0].ID != "call-from-google" || calls[1].ID == "" || calls[2].ID == "" || calls[1].ID == calls[2].ID || calls[2].Arguments != "{}" {
		t.Fatalf("Gemini tool calls: %+v", calls)
	}
	exchange := result.Exchange
	if exchange.ResponseID != "step-1" || exchange.Protocol != string(ProtocolGemini) || exchange.EndpointHash == "" || len(exchange.Items) != 6 ||
		exchange.Items[0].Type != "reasoning" || exchange.Items[1].Type != "message" || exchange.Items[2].CallID != calls[0].ID ||
		string(exchange.Items[2].Payload) != `"`+signature+`"` || exchange.Items[3].CallID != calls[1].ID || exchange.Items[3].ID != "" {
		t.Fatalf("Gemini stream exchange: %+v", exchange)
	}
	assertGeminiUsage(t, result.Usage, 23, 7, 30, 8, 3)

	preview = nil
	deltas = nil
	r.Stream = false
	r.Model = modelID
	r.ToolChoice = "auto"
	r.Messages = append(r.Messages, ChatMessage{Role: "assistant", Content: "current text", ToolCalls: calls, Exchange: exchange})
	for i, call := range calls {
		r.Messages = append(r.Messages, ChatMessage{Role: "tool", Content: fmt.Sprintf("result %d", i), ToolCallID: call.ID, Name: call.Name})
	}
	result, err = invokeSDK(t.Context(), server.Client(), p, r, func(d Delta) { deltas = append(deltas, d) }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	body = <-requests
	if !reflect.DeepEqual(preview, [][2]int{{2, 0}, {3, 1}, {4, 2}, {5, 2}, {6, 2}}) || len(body.Contents) != 3 ||
		body.Contents[1].Role != "model" || body.Contents[2].Role != "user" {
		t.Fatalf("Gemini continuation contents: %+v, preview %v", body.Contents, preview)
	}
	assistant := body.Contents[1].Parts
	if len(assistant) != 5 || !assistant[0].Thought || assistant[0].Text != "thinking" || assistant[1].Text != "current text" ||
		base64.StdEncoding.EncodeToString(assistant[2].ThoughtSignature) != signature || len(assistant[3].ThoughtSignature) != 0 {
		t.Fatalf("Gemini continuation parts: %s", mustGeminiJSON(t, assistant))
	}
	responses := body.Contents[2].Parts
	if len(responses) != 3 {
		t.Fatalf("Gemini continuation responses: %s", mustGeminiJSON(t, responses))
	}
	for i, part := range responses {
		wantID := ""
		if i == 0 {
			wantID = calls[0].ID
		}
		if c, f := assistant[i+2].FunctionCall, part.FunctionResponse; c == nil || f == nil || c.ID != wantID || f.ID != wantID ||
			f.Name != calls[i].Name || f.Response["output"] != fmt.Sprintf("result %d", i) {
			t.Fatalf("Gemini tool continuation %d: %s, %s", i, mustGeminiJSON(t, assistant[i+2]), mustGeminiJSON(t, part))
		}
	}
	if result.Text != "answer" || result.Reasoning != "review" || len(result.ToolCalls) != 0 || result.Exchange.ResponseID != "step-2" ||
		!reflect.DeepEqual(deltas, []Delta{{Text: "answer", Reasoning: "review"}}) || len(result.Exchange.Items) != 3 ||
		string(result.Exchange.Items[2].Payload) != `"dGFpbA=="` {
		t.Fatalf("Gemini complete result: %+v, exchange: %+v, deltas: %+v", result, result.Exchange, deltas)
	}
	assertGeminiUsage(t, result.Usage, 35, 11, 46, 0, 2)
}

func TestGeminiNativeReplayIsolation(t *testing.T) {
	p := Provider{ID: "p", Vendor: VendorGoogle, Protocol: ProtocolGemini, BaseURL: "https://example.test"}
	const modelID = "gemini-3-flash-preview"
	origin := model.Exchange{Protocol: string(ProtocolGemini), Provider: p.ID, Model: modelID, EndpointHash: nativeEndpointHash(p), Items: []model.OutputItem{
		{Type: "reasoning", Text: "private"}, {Type: "message", Text: "old text", Payload: json.RawMessage(`"b2xk"`)},
		{Type: "function_call", CallID: "fallback", Payload: json.RawMessage(`"c2lnbmVk"`)},
	}}
	m := ChatMessage{Role: "assistant", Reasoning: "private", ToolCalls: []ToolCall{{ID: "fallback", Name: "lookup", Arguments: "{}"}}}
	for _, tt := range []struct {
		name      string
		change    func(*model.Exchange)
		signature string
		wireID    string
		parts     int
	}{
		{"exact-with-removed-text", func(*model.Exchange) {}, "signed", "", 2},
		{"unknown-protocol", func(e *model.Exchange) { e.Protocol = string(ProtocolChatCompletion) }, "skip_thought_signature_validator", "fallback", 1},
		{"different-provider", func(e *model.Exchange) { e.Provider = "foreign" }, "skip_thought_signature_validator", "fallback", 1},
		{"different-model", func(e *model.Exchange) { e.Model = "gemini-2.5-flash" }, "skip_thought_signature_validator", "fallback", 1},
		{"different-endpoint", func(e *model.Exchange) { e.EndpointHash = "changed" }, "skip_thought_signature_validator", "fallback", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			record := origin
			tt.change(&record)
			m.Exchange = &record
			parts, err := geminiAssistant(p, modelID, nativeEndpointHash(p), true, m)
			if err != nil {
				t.Fatal(err)
			}
			if len(parts) != tt.parts || parts[len(parts)-1].FunctionCall == nil || parts[len(parts)-1].FunctionCall.ID != tt.wireID ||
				string(parts[len(parts)-1].ThoughtSignature) != tt.signature || strings.Contains(mustGeminiJSON(t, parts), "old text") {
				t.Fatalf("Gemini isolated replay: %s", mustGeminiJSON(t, parts))
			}
		})
	}
}

func TestGeminiNativeTerminalOutput(t *testing.T) {
	for _, tt := range []struct {
		name       string
		payload    string
		wantErr    error
		wantOutput string
	}{
		{"output limit", `{"candidates":[{"content":{"parts":[{"text":"partial answer"},{"functionCall":{"name":"lookup"}}]},"finishReason":"MAX_TOKENS"}]}`, nil, "partial answer"},
		{"empty", `{"candidates":[{"content":{"parts":[{"text":"thought only","thought":true}]},"finishReason":"STOP"}]}`, ErrEmpty, ""},
		{"interrupted function call", `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup"}}]}}]}`, io.ErrUnexpectedEOF, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: %s\n\n", tt.payload)
			}))
			defer server.Close()
			p := Provider{Vendor: VendorGoogle, Protocol: ProtocolGemini, BaseURL: server.URL, APIKey: "key"}
			r := Request{Model: "gemini-3-flash-preview", SessionID: "s", Stream: true, Messages: []ChatMessage{{Role: "user", Content: "question"}}}
			result, err := invokeSDK(t.Context(), server.Client(), p, r, nil, nil, nil)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Gemini error: %v, want %v", err, tt.wantErr)
				}
				return
			}
			var upstream *UpstreamError
			if !errors.As(err, &upstream) || upstream.Status != http.StatusOK || result.Text != tt.wantOutput || !result.OutputTruncated() ||
				len(result.ToolCalls) != 0 || len(result.Exchange.Items) != 1 {
				t.Fatalf("Gemini truncated reply: %+v, error: %v", result, err)
			}
		})
	}
}

func TestGeminiNativeModelDiscovery(t *testing.T) {
	t.Setenv("GOOGLE_API_KEY", "unrelated-env-key")
	t.Setenv("GEMINI_API_KEY", "")
	var mu sync.Mutex
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/ai/v1beta/models" || req.URL.Query().Has("key") || req.Header.Get("x-goog-api-key") != "" {
			t.Errorf("Gemini model listing request: %s %s, key present %v", req.Method, req.URL, req.Header.Get("x-goog-api-key") != "")
		}
		token := req.URL.Query().Get("pageToken")
		mu.Lock()
		pages = append(pages, token)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if token == "" {
			fmt.Fprint(w, `{"models":[{"name":"models/embed","supportedGenerationMethods":["embedContent"]},{"name":"models/first","displayName":"First","inputTokenLimit":9000,"outputTokenLimit":1000,"supportedGenerationMethods":["generateContent","countTokens"]}],"nextPageToken":"p2"}`)
		} else {
			fmt.Fprint(w, `{"models":[{"name":"models/second","displayName":"Second"}]}`)
		}
	}))
	defer server.Close()
	p := Provider{Vendor: VendorGoogle, Protocol: ProtocolGemini, BaseURL: server.URL + "/ai"}
	found, err := listGeminiModels(t.Context(), nativeHTTPClient(p, Request{}, server.Client(), nil), p)
	if err != nil {
		t.Fatal(err)
	}
	want := []NativeModel{{ID: "first", Name: "First", ContextLength: 9000, MaxOutput: 1000}, {ID: "second", Name: "Second"}}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(pages, []string{"", "p2"}) || !reflect.DeepEqual(found, want) {
		t.Fatalf("Gemini discovery: %+v, pages %v", found, pages)
	}
}

func TestGeminiNativeThinking(t *testing.T) {
	for _, tt := range []struct {
		model, level string
		budget       *int32
		native       genai.ThinkingLevel
		thoughts     bool
	}{
		{"gemini-2.5-flash-lite", "off", new(int32(0)), "", false},
		{"gemini-2.5-pro", "off", new(int32(128)), "", false},
		{"gemini-2.5-pro", "high", new(int32(32768)), "", true},
		{"gemini-3-pro-preview", "minimal", nil, genai.ThinkingLevelLow, true},
		{"gemini-3-pro-preview", "medium", nil, genai.ThinkingLevelHigh, true},
		{"gemini-4-hydrogen", "max", nil, genai.ThinkingLevelXhigh, true},
	} {
		got := geminiThinking(tt.model, tt.level)
		want := &genai.ThinkingConfig{ThinkingBudget: tt.budget, ThinkingLevel: tt.native, IncludeThoughts: tt.thoughts}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s %s: got %+v, want %+v", tt.model, tt.level, got, want)
		}
	}
	if config := geminiThinking("gemini-2.0-flash", "off"); config != nil {
		t.Fatalf("Gemini non-thinking model config: %+v", config)
	}
}

func mustGeminiJSON(t *testing.T, data any) string {
	t.Helper()
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func assertGeminiUsage(t *testing.T, raw json.RawMessage, prompt, completion, total, cached, thoughts int64) {
	t.Helper()
	var usage Usage
	if err := json.Unmarshal(raw, &usage); err != nil {
		t.Fatal(err)
	}
	if usage.PromptTokens != prompt || usage.CompletionTokens != completion || usage.TotalTokens != total || usage.CachedTokens != cached ||
		usage.ReasoningTokens != thoughts || len(usage.Raw) == 0 {
		t.Fatalf("Gemini usage: %+v (%s)", usage, raw)
	}
}
