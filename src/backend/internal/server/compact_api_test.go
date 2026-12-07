package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/store"
	"microchat/internal/turn"
)

// ── 压缩：`POST /sessions/{session_id}/compact` ────────────────────────────

// seedTurn：往这条会话里直接落一轮（用户 + 助手）—— 顺序就是 id。
//
// 不走 `POST /messages`：那条路要等 dummy 的"一个字一个字吐"（验收用得上，测试里纯属等）。
func (b *dummySandbox) seedTurn(t *testing.T, text string) {
	t.Helper()
	ids, err := store.MintOrderedIDs(2)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []model.Message{
		{ID: ids[0], SessionID: b.sessionID, Role: model.RoleUser, Content: text},
		{ID: ids[1], SessionID: b.sessionID, Role: model.RoleAssistant, Content: "收到：" + text},
	} {
		if _, err := b.store.InsertMessage(message); err != nil {
			t.Fatal(err)
		}
	}
}

// compactStatus：`GET .../status` 里那一档压缩状态（**只有这一处**说了算）。
func (b *dummySandbox) compactStatus(t *testing.T) *turn.CompactStatus {
	t.Helper()
	recorder := call(b.server, "GET", b.path+"/status", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("读状态该 200，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	var status struct {
		Compact *turn.CompactStatus `json:"compact"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	return status.Compact
}

// waitCompact：等压缩跑完（后台那一半程）—— 失败就报出原因。
func (b *dummySandbox) waitCompact(t *testing.T) turn.CompactStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		status := b.compactStatus(t)
		if status != nil && status.State != "running" {
			if status.State != "done" {
				t.Fatalf("压缩该成功：%+v", status)
			}
			return *status
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等不到压缩跑完")
	return turn.CompactStatus{}
}

// 走完整条路：三块 → `{"blocks":2}` ⇒ **202** + running ⇒ 跑完 ⇒ 装配里那一段变成一条摘要。
func TestCompactRouteAcceptsAndMarksTheSpan(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "第一句")
	box.seedTurn(t, "第二句")
	box.seedTurn(t, "第三句")

	recorder := call(box.server, "POST", box.path+"/compact", `{"blocks":2}`)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("受理该 202，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	var accepted turn.CompactStatus
	if err := json.Unmarshal(recorder.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.State != "running" || accepted.Blocks != 2 {
		t.Fatalf("202 那一份 = %+v", accepted)
	}
	done := box.waitCompact(t)
	if done.SummaryID == nil || done.Compacted != 2 {
		t.Fatalf("跑完那一份 = %+v", done)
	}

	// 装配：被压的那一段在库里挂到同一份摘要下（查库，不调已删的 GET 形状）
	rows, err := box.store.ListSummaries(box.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("该正好一份摘要：%+v", rows)
	}
	if rows[0].ID != *done.SummaryID || rows[0].Blocks != 2 {
		t.Fatalf("摘要那条 = %+v", rows[0])
	}

	// 那一段消息的指针指过去；最后那块（开着的）没被动
	messages := box.messages(t)
	for index := range 4 {
		if messages[index].SummaryID == nil || *messages[index].SummaryID != *done.SummaryID {
			t.Fatalf("第 %d 条该被这一份摘要盖住：%+v", index, messages[index].SummaryID)
		}
	}
	if messages[4].SummaryID != nil || messages[5].SummaryID != nil {
		t.Fatal("最后那块（开着的）永不压")
	}

	// 区间自洽：再压同一段 ⇒ 400（不许覆盖已压缩的区间）
	recorder = call(box.server, "POST", box.path+"/compact", `{"begin_idx":1,"end_idx":4}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("覆盖已压缩的区间该 400，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
}

// 预览：`POST .../compact/preview {"blocks":2}` —— 只算不动（库里不落行），回压哪段+人话。
func TestCompactPreviewComputesWithoutWriting(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "第一句")
	box.seedTurn(t, "第二句")
	box.seedTurn(t, "第三句")
	recorder := call(box.server, "POST", box.path+"/compact/preview", `{"blocks":2}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("预览该 200，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	var preview struct {
		FromIdx int    `json:"from_idx"`
		ToIdx   int    `json:"to_idx"`
		Merged  bool   `json:"merged"`
		Blocks  int    `json:"blocks"`
		Action  string `json:"action"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.FromIdx != 1 || preview.ToIdx != 4 || preview.Merged || preview.Blocks != 2 || preview.Action == "" {
		t.Fatalf("预览 = %+v", preview)
	}
	// 更改默认压缩块数后，省略 blocks 的预览当场生效。
	for _, test := range []struct {
		body   string
		blocks int
	}{
		{`{"compact_blocks":1}`, 1},
		{`{"compact_blocks":2}`, 2},
	} {
		recorder = call(box.server, "PUT", "/api/v1/config/chat", test.body)
		if recorder.Code != http.StatusOK {
			t.Fatalf("更新压缩默认块数失败：%d %s", recorder.Code, recorder.Body.String())
		}
		recorder = call(box.server, "POST", box.path+"/compact/preview", `{}`)
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &preview) != nil {
			t.Fatalf("默认块数预览失败：%d %s", recorder.Code, recorder.Body.String())
		}
		if preview.Blocks != test.blocks || preview.FromIdx != 1 || preview.ToIdx != test.blocks*2 {
			t.Fatalf("默认 %d 块，预览 = %+v", test.blocks, preview)
		}
	}
	// 只算不动：摘要一行都没落
	rows, err := box.store.ListSummaries(box.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("预览不许落库：%d 行", len(rows))
	}
	// 区间入口不走预览
	recorder = call(box.server, "POST", box.path+"/compact/preview", `{"begin_idx":1,"end_idx":2}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("区间入口该 400，得到 %d", recorder.Code)
	}
}

// 请求体的规矩：两种给法只能给一种、区间要两端都给；会话不存在 ⇒ 404。
func TestCompactRouteValidatesItsBody(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "第一句")
	box.seedTurn(t, "第二句")

	for name, body := range map[string]string{
		"两种给法都给了": `{"blocks":1,"begin_idx":1,"end_idx":2}`,
		"区间只给首端":  `{"begin_idx":1}`,
		"区间只给尾端":  `{"end_idx":2}`,
	} {
		if recorder := call(box.server, "POST", box.path+"/compact", body); recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s 该 400，得到 %d：%s", name, recorder.Code, recorder.Body.String())
		}
	}
	if recorder := call(box.server, "POST", box.path+"/compact", `{"blocks":1}`); recorder.Code != http.StatusAccepted {
		t.Fatalf("正常的一发该 202：%d %s", recorder.Code, recorder.Body.String())
	}
	box.waitCompact(t)

	// 会话不存在 ⇒ 404（不猜、也不回 202）
	recorder := call(box.server, "POST", "/api/v1/sessions/查无此会话/compact", `{}`)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("会话不存在该 404，得到 %d", recorder.Code)
	}
}

// 能力开关（`agents.json` 上每个 agent 的 `abilities`）：
//   - 未知的能力 id ⇒ 400（写了不生效比报错更坏）；
//   - 关掉 `compact` ⇒ 压缩**明确拒绝**（不是静默成功、也不是降级）。
func TestCompactRouteRefusesDisabledAbility(t *testing.T) {
	box := newDummySandbox(t)
	box.seedTurn(t, "第一句")
	box.seedTurn(t, "第二句")
	box.seedTurn(t, "第三句")

	if recorder := call(box.server, "POST", "/api/v1/agents",
		`{"name":"打错的","abilities":{"compactt":{"enabled":true}}}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("未知的能力 id 该 400，得到 %d：%s", recorder.Code, recorder.Body.String())
	}

	recorder := call(box.server, "POST", "/api/v1/agents",
		`{"name":"闭嘴的","system_prompt":"x","abilities":{"compact":{"enabled":false}}}`)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("建 agent 该 201，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	var agent config.Agent
	if err := json.Unmarshal(recorder.Body.Bytes(), &agent); err != nil {
		t.Fatal(err)
	}
	if recorder := call(box.server, "PATCH", "/api/v1/sessions/"+box.sessionID,
		`{"agent_id":"`+agent.ID+`"}`); recorder.Code != http.StatusOK {
		t.Fatalf("把会话切到这个 agent 该 200，得到 %d：%s", recorder.Code, recorder.Body.String())
	}

	recorder = call(box.server, "POST", box.path+"/compact", `{"blocks":2}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("关掉能力该明确拒绝（400），得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "abilities.compact.enabled") {
		t.Fatalf("错误里要说清是哪一格关的：%s", recorder.Body.String())
	}
	if summaries, err := box.store.ListSummaries(box.sessionID); err != nil || len(summaries) != 0 {
		t.Fatalf("拒绝就是拒绝：一个字节都不许落（%v / %+v）", err, summaries)
	}
}

// 同一个会话同时只许一次压缩：在跑 ⇒ **409**（不排队）。
func TestCompactRouteConflictsWhileRunning(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release // 卡住这一发，让"压缩中"真的看得见
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"慢摘要"}}]}`))
	}))
	defer stub.Close()
	defer letGo()

	box := newDummySandbox(t)
	box.seedTurn(t, "第一句")
	box.seedTurn(t, "第二句")
	box.seedTurn(t, "第三句")
	if recorder := call(box.server, "POST", "/api/v1/providers",
		`{"id":"slow","vendor":"custom","base_url":"`+stub.URL+`"}`); recorder.Code != http.StatusCreated {
		t.Fatalf("建渠道该 201：%d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := call(box.server, "PATCH", "/api/v1/sessions/"+box.sessionID,
		`{"provider":"slow","model":"m"}`); recorder.Code != http.StatusOK {
		t.Fatalf("切渠道该 200：%d %s", recorder.Code, recorder.Body.String())
	}

	if recorder := call(box.server, "POST", box.path+"/compact", `{"blocks":2}`); recorder.Code != http.StatusAccepted {
		t.Fatalf("受理该 202，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	recorder := call(box.server, "POST", box.path+"/compact", `{"blocks":1}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("在跑的时候该 409，得到 %d：%s", recorder.Code, recorder.Body.String())
	}
	letGo()
	if done := box.waitCompact(t); done.SummaryID == nil {
		t.Fatalf("跑完那一份 = %+v", done)
	}
}
