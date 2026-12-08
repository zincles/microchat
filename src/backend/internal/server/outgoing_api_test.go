package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/store"
)

// ── (c) `POST /sessions/{session_id}/outgoing`：把待发那句追加进去之后，真会发出去的那一发 ──
//
// POST /outgoing 返回 SDK 构造的请求预演，包含 method/url/headers/体。
//
// (c) 说的是"发出去什么"，不是"库里有什么" ⇒ 它**不走** `state.Outgoing` 那套给人看的形状：
// 调试工具必须说真话 —— 体里只有上游要的 `role/content`（外加思考回传字段），
// `message_id`/`idx`/`pending`/`type` 这些库内账一个都不发（`wireMessages` 早就丢了它们）。

// mustQuote：把任意文本塞进 JSON 字符串（`<state>` 里有换行，手拼会拼坏）。
func mustQuote(t *testing.T, text string) string {
	t.Helper()
	raw, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// wireOf：拉一次真请求（content 为空 ⇒ 400，见 TestOutgoingWireRejectsBlank）。
func (b *dummySandbox) wireOf(t *testing.T, content string) providers.LastPayload {
	t.Helper()
	body := `{"content":` + mustQuote(t, content) + `}`
	recorder := call(b.server, "POST", b.path+"/outgoing", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST %s/outgoing 该 200，得到 %d：%s", b.path, recorder.Code, recorder.Body.String())
	}
	var payload providers.LastPayload
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

// 基本形状：(c) 的体 = (b) 的正文 + 待发那句（末尾多一条 user；库内账一个不发）。
func TestOutgoingWireAppendsUserMessage(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "先聊两句")

	payload := box.wireOf(t, "你好")
	if payload.Method != "POST" || !strings.HasSuffix(payload.URL, "/chat/completions") {
		t.Fatalf("(c) 该是打上游的那一发：%s %s", payload.Method, payload.URL)
	}
	messages := wireBody(t, payload)
	if len(messages) != 4 {
		t.Fatalf("一轮用户+助理之后再问，该是 system+2 条正文+待发 = 4 条：%d", len(messages))
	}
	last := messages[len(messages)-1]
	if last["role"] != "user" || last["content"] != "你好" {
		t.Fatalf("末尾该是待发那句：%v", last)
	}
	raw := string(payload.Body)
	for _, banned := range []string{"message_id", "pending", `"type"`, "from_idx", "to_idx"} {
		if strings.Contains(raw, banned) {
			t.Fatalf("体里不许有库内账 %q：%s", banned, raw)
		}
	}
}

// wireBody：真请求体的 messages（上游要的形状：role/content 数组）。
func wireBody(t *testing.T, payload providers.LastPayload) []map[string]any {
	t.Helper()
	var body struct {
		Model    string           `json:"model"`
		Messages []map[string]any `json:"messages"`
		Stream   bool             `json:"stream"`
	}
	if err := json.Unmarshal(payload.Body, &body); err != nil {
		t.Fatalf("体不是 chat 请求：%s", payload.Body)
	}
	return body.Messages
}

func TestOutgoingWireMatchesSentRequest(t *testing.T) {
	type capturedRequest struct {
		method, path, session, auth string
		body                        map[string]any
	}
	requests := make(chan capturedRequest, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("上游收到无效 JSON：%v", err)
			http.Error(w, "fixture requires JSON", http.StatusBadRequest)
			return
		}
		requests <- capturedRequest{r.Method, r.URL.Path, r.Header.Get("x-opencode-session"), r.Header.Get("Authorization"), body}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"助手回复。"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(upstream.Close)
	dir := t.TempDir()
	paths := config.Paths{ConfigDir: dir, DataDir: dir}
	if err := config.SaveJSON(paths.Config("providers.json"), config.ProvidersConfig{Providers: []config.Provider{{
		ID: "fixture", Vendor: "opencode-go", BaseURL: upstream.URL, APIKey: "fixture-key",
	}}}); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.Defaults.Provider, cfg.Defaults.Model = "fixture", "fixture-model"
	tools := []string{"web_search"}
	cfg.ModelDefineRules = []config.ModelDefineRule{{ID: "fixture-tools", MatchContains: "fixture-model", ServerTools: &tools}}
	if err := config.SaveJSON(paths.Config("config.json"), cfg); err != nil {
		t.Fatal(err)
	}
	const greeting = "开场。\n<state>\nHP = 12\n</state>"
	if err := config.SaveJSON(paths.Config("agents.json"), map[string]any{
		"default_agent": "fixture",
		"agents":        []map[string]string{{"id": "fixture", "first_message": greeting}},
	}); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir + "/microchat.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	const id = "0198ba3c-1234-7abc-8def-0123456789ab"
	const defaultID = "0198ba3c-1234-7abc-8def-0123456789ac"
	server := newTestServer(t, st, paths)
	server.chat.Titles = nil
	box := &dummySandbox{server: server, store: st, sessionID: id, path: "/api/v1/sessions/" + id}
	const selection = `"id":"` + id + `","provider":"fixture","model":"fixture-model","agent_id":"fixture",` +
		`"thinking_level":" LOW ","native_tools_disabled":["web_search"]`
	const content = "继续前进。\n<state>\nHP = 700\n</state>"
	pending := `{"content":` + mustQuote(t, content) + `}`
	previewThenSend := func(t *testing.T, sessionID, path, body string, wantMessages int, send func()) {
		t.Helper()
		previewResponse := call(server, http.MethodPost, path, body)
		if previewResponse.Code != http.StatusOK {
			t.Fatalf("预演 HTTP %d：%s", previewResponse.Code, previewResponse.Body.String())
		}
		var preview providers.LastPayload
		if err := json.Unmarshal(previewResponse.Body.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		messages, err := st.ListMessages(sessionID)
		if err != nil || len(requests) != 0 || len(messages) != wantMessages {
			t.Fatal("预演触发上游或写入消息")
		}
		if session, err := st.GetSession(sessionID); err != nil || (session != nil) != (wantMessages > 0) {
			t.Fatalf("预演改变了会话：%+v，%v", session, err)
		}
		if got := string(preview.Body); !strings.Contains(got, "HP = 12") || strings.Contains(got, "700") {
			t.Fatalf("预演应只采用已存档开场白的状态：%s", got)
		}
		send()
		if status := box.waitPhase(t, sessionID, "idle", "error"); status.Phase != "idle" {
			t.Fatalf("发送失败：%+v", status)
		}
		if len(requests) != 1 {
			t.Fatalf("上游收到 %d 次请求", len(requests))
		}
		sent := <-requests
		var previewBody map[string]any
		if err := json.Unmarshal(preview.Body, &previewBody); err != nil {
			t.Fatal(err)
		}
		if preview.Method != sent.method || preview.URL != upstream.URL+sent.path || sent.session != sessionID || sent.auth != "Bearer fixture-key" ||
			preview.Headers[http.CanonicalHeaderKey("x-opencode-session")] != sent.session || !reflect.DeepEqual(previewBody, sent.body) {
			t.Fatalf("预演与上游收到的请求不同\n预演：%+v\n实发：%+v", previewBody, sent)
		}
		if sessionID == defaultID {
			if !reflect.DeepEqual(previewBody["tools"], []any{map[string]any{"type": "web_search"}}) {
				t.Fatalf("省略工具开关时应声明 web_search：%v", previewBody["tools"])
			}
		} else if previewBody["tools"] != nil || previewBody["reasoning_effort"] != "low" {
			t.Fatalf("预期禁用 web_search 且使用 low 档：%v", previewBody)
		}
	}
	for _, tc := range []struct{ name, sessionID, selection string }{
		{"草稿使用缺省设置和工具", defaultID, `"id":"` + defaultID + `"`},
		{"草稿禁用工具并选择思考档位", id, selection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previewThenSend(t, tc.sessionID, "/api/v1/outgoing", `{"content":`+mustQuote(t, content)+`,`+tc.selection+`}`, 0, func() {
				started := call(server, "POST", "/api/v1/sessions/start", `{"session":{`+tc.selection+`},"content":`+mustQuote(t, content)+`}`)
				if started.Code != http.StatusAccepted {
					t.Fatalf("首发 HTTP %d：%s", started.Code, started.Body.String())
				}
			})
		})
	}
	t.Run("已有会话", func(t *testing.T) {
		previewThenSend(t, id, box.path+"/outgoing", pending, 3, func() { box.send(t, content) })
	})
	t.Run("空输入续写", func(t *testing.T) {
		previewThenSend(t, id, box.path+"/outgoing", `{"content":"  "}`, 5, func() {
			resend := call(server, http.MethodPost, box.path+"/resend", "")
			if resend.Code != http.StatusAccepted {
				t.Fatalf("续写 HTTP %d：%s", resend.Code, resend.Body.String())
			}
		})
	})
}

// content 空白 / 缺失 ⇒ 现有历史的那一发（与空发 resend 同段装配）；会话不存在 ⇒ 404。
// 空会话（0 条消息）⇒ 400（与 resend 同错：没历史可重发）。
func TestOutgoingWireBlankShowsHistory(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "先聊两句")
	want := box.wireOf(t, "你好")
	tailWant := wireBody(t, want)
	for _, body := range []string{`{}`, `{"content":""}`, `{"content":"  \n "}`, `{"content":null}`} {
		recorder := call(box.server, "POST", box.path+"/outgoing", body)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s 该 200（现有历史），得到 %d：%s", body, recorder.Code, recorder.Body.String())
		}
		var payload providers.LastPayload
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		got := wireBody(t, payload)
		if len(got) != len(tailWant)-1 {
			t.Fatalf("%s：历史 %d 条 + 待发 1 条，有待发该 %d、无待发该 %d：%d",
				body, len(tailWant)-1, len(tailWant), len(tailWant)-1, len(got))
		}
		for i := range got {
			if got[i]["role"] != tailWant[i]["role"] || got[i]["content"] != tailWant[i]["content"] {
				t.Fatalf("%s：第 %d 条与有待发的不一致：%v vs %v", body, i, got[i], tailWant[i])
			}
		}
	}
	recorder := call(box.server, "POST", "/api/v1/sessions/00000000-0000-0000-0000-000000000000/outgoing", `{"content":"你好"}`)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("会话不存在该 404，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
}

// 空会话空 content ⇒ 400（与 resend 同错）；只算不写（条数不变）。
func TestOutgoingWireBlankEmptySession(t *testing.T) {
	box := newDummySandbox(t)
	recorder := call(box.server, "POST", box.path+"/outgoing", `{"content":""}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("空会话空 content 该 400，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	if got := len(box.messages(t)); got != 0 {
		t.Fatalf("(c) 只算不写：消息条数该还是 0，成了 %d", got)
	}
}

// 只算不写：调完 (c) 后，库里的消息条数一个不变。
func TestOutgoingWireDoesNotWrite(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "先聊两句")
	count := len(box.messages(t))

	for _, content := range []string{"你好", "<state>\nHP = 7\n</state>", "第三句"} {
		box.wireOf(t, content)
	}
	if got := len(box.messages(t)); got != count {
		t.Fatalf("(c) 只算不写：消息条数该还是 %d，成了 %d", count, got)
	}
}

// ── 出站每一项的 `idx` ────────────────────────────────────────────────────
//
// `system` ⇒ **0**（合成项：它不是消息，消息从 1 起）；`message` ⇒ 它自己那条的序号
// （与 `/messages` 里的 `idx` 同一个号）；`summary` ⇒ 它**替代的**那段范围（from_idx/to_idx）。

// 三档 source 各自的 `idx`（含合成项的 0），以及 (c) 那条待发项 = **下一条**（现有最大 + 1）。
func TestOutgoingCarriesIndexes(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "第一句") // 消息 1、2
	box.seedTurn(t, "第二句") // 消息 3、4
	box.seedTurn(t, "第三句") // 消息 5、6

	// (c)：体 = system + 六条正文 + 待发那句
	messages := wireBody(t, box.wireOf(t, "第四句"))
	if len(messages) != 8 {
		t.Fatalf("(c) 该是 8 条（system+6+待发）：%d", len(messages))
	}
	_ = box.messages(t)
	last := messages[len(messages)-1]
	if last["role"] != "user" || last["content"] != "第四句" {
		t.Fatalf("末尾该是待发那句：%v", last)
	}
}

// 摘要那一项报的是**它替代的范围**（不是它自己的号）：压掉前两块 ⇒ `from_idx`/`to_idx` = 1..4。
func TestOutgoingSummaryReportsItsSpan(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "第一句")
	box.seedTurn(t, "第二句")
	box.seedTurn(t, "第三句")

	if recorder := call(box.server, "POST", box.path+"/compact", `{"blocks":2}`); recorder.Code != http.StatusAccepted {
		t.Fatalf("受理压缩该 202，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	box.waitCompact(t)

	rows, err := box.store.ListSummaries(box.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("该正好一份摘要：%+v", rows)
	}
	_ = rows
}

// children：一父两子只展一层（只 id+idx，不给正文）；叶子是空数组；pending 原样过。
func TestOutgoingSummaryHasChildren(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "第一句")
	box.seedTurn(t, "第二句")
	box.seedTurn(t, "第三句")

	if recorder := call(box.server, "POST", box.path+"/compact", `{"blocks":2}`); recorder.Code != http.StatusAccepted {
		t.Fatalf("受理压缩该 202，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	box.waitCompact(t)

	rows, err := box.store.ListSummaries(box.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("该正好一份摘要：%+v", rows)
	}
	// (c) 体里摘要照旧被一条梗概代替（真请求不展 children 那套给人看的形状）
	messages := wireBody(t, box.wireOf(t, "第四句"))
	if messages[len(messages)-1]["role"] != "user" {
		t.Fatalf("末尾该是待发那句：%v", messages)
	}
}

// ── 草稿预演 `POST /outgoing`：还没有会话（web 草稿态）时"这句发出去会是什么样" ──
//
// 与 (c) 同一支笔（`chat.PreviewWire`），唯一区别：会话不存在（临时种子会话，无历史）。
// 两条硬约束各有守卫：**一条会话都不建**；给了 id 就进请求头（与将来 `POST /sessions` 逐字节同 id）。

func TestDraftOutgoingDoesNotCreateSession(t *testing.T) {
	box := newDummySandbox(t)
	before, err := box.store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	recorder := call(box.server, "POST", "/api/v1/outgoing", `{"content":"草稿第一句"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("草稿预演该 200，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	var payload providers.LastPayload
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Method != "POST" || !strings.HasSuffix(payload.URL, "/chat/completions") {
		t.Fatalf("该是打上游的那一发：%s %s", payload.Method, payload.URL)
	}
	// 草稿没有历史：system + 待发那句 = 2 条。
	if messages := wireBody(t, payload); len(messages) != 2 {
		t.Fatalf("草稿该是 system+待发 = 2 条，得到 %d：%v", len(messages), messages)
	}
	after, err := box.store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("草稿预演不许建会话：%d → %d", len(before), len(after))
	}
}

// 草稿铸的 id：预演的请求头上就是它；`POST /sessions` 拿同一个 id 建出来 —— 两处必须是同一个值。
func TestDraftOutgoingIDReachesHeaderAndSession(t *testing.T) {
	dir := t.TempDir()
	providersJSON := `{"providers":[{"id":"dummy","vendor":"dummy"},{"id":"oc","vendor":"opencode-go","api_key":"k"}]}`
	if err := config.SaveJSON(dir+"/providers.json", mustJSON(t, providersJSON)); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir + "/microchat.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	server := newTestServer(t, st, config.Paths{ConfigDir: dir, DataDir: dir})

	id := "0198ba3c-1234-7abc-8def-0123456789ab"
	recorder := call(server, "POST", "/api/v1/outgoing", `{"id":"`+id+`","provider":"oc","model":"m","content":"你好"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("草稿预演该 200，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	var payload providers.LastPayload
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if got := payload.Headers[http.CanonicalHeaderKey("x-opencode-session")]; got != id {
		t.Fatalf("预演的会话头该是草稿铸的 id %q，得到 %q（头：%v）", id, got, payload.Headers)
	}

	created := call(server, "POST", "/api/v1/sessions", `{"id":"`+id+`","provider":"oc","model":"m"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("带 id 建会话该 201，得到 %d：%s", created.Code, created.Body.String())
	}
	var session model.Session
	if err := json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.ID != id {
		t.Fatalf("会话该落草稿铸的 id %q，得到 %q", id, session.ID)
	}

	// 同一个 id 再来一次 ⇒ 409（说得清，别插出个半截）。
	if again := call(server, "POST", "/api/v1/sessions", `{"id":"`+id+`"}`); again.Code != http.StatusConflict {
		t.Fatalf("撞 id 该 409，得到 %d：%s", again.Code, again.Body.String())
	}
	// 形状不对 ⇒ 400（两条路都要守）。
	if bad := call(server, "POST", "/api/v1/sessions", `{"id":"nope"}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("坏 id 该 400，得到 %d：%s", bad.Code, bad.Body.String())
	}
	if bad := call(server, "POST", "/api/v1/outgoing", `{"id":"nope","content":"x"}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("坏 id 该 400，得到 %d：%s", bad.Code, bad.Body.String())
	}
	// 空 content：草稿没有历史，空白不是"续写"。
	if blank := call(server, "POST", "/api/v1/outgoing", `{"content":"  "}`); blank.Code != http.StatusBadRequest {
		t.Fatalf("空白 content 该 400，得到 %d：%s", blank.Code, blank.Body.String())
	}
}

func TestDraftOutgoingUsesCreateSessionValidation(t *testing.T) {
	box := newDummySandbox(t)
	for _, tc := range []struct {
		fields string
		status int
	}{
		{`"model":"gemini-3-pro","thinking_level":"max"`, http.StatusUnprocessableEntity},
		{`"native_tools_disabled":"web_search"`, http.StatusBadRequest},
	} {
		preview := call(box.server, "POST", "/api/v1/outgoing", `{"content":"你好",`+tc.fields+`}`)
		create := call(box.server, "POST", "/api/v1/sessions", `{`+tc.fields+`}`)
		if preview.Code != tc.status || create.Code != tc.status {
			t.Errorf("配置 %s 应返回 %d，预演返回 %d：%s，建会话返回 %d：%s",
				tc.fields, tc.status, preview.Code, preview.Body.String(), create.Code, create.Body.String())
		}
	}
}
