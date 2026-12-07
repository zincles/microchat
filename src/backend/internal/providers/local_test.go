package providers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 本地假上游（dummy / fallback）：**不联网**，把这句确定性的话分片吐出来 ——
// 分片与停顿是刻意的（不然 `pending` / `streaming` / 耗时 这些状态根本观察不到）。
func TestLocalDummyStreamsDeterministically(t *testing.T) {
	provider := Provider{ID: "dummy", Vendor: VendorDummy}
	started := time.Now()
	var deltas []Delta
	result, err := NewClient(provider).Chat(context.Background(), provider, Request{
		Model: "dummy", SessionID: "01a0e965-4156-741d-a8bd-5e16f28eb90d",
		Messages: []ChatMessage{{Role: "user", Content: "在吗"}},
	}, "（测试用空模型）", func(delta Delta) { deltas = append(deltas, delta) })
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "（测试用空模型）" {
		t.Fatalf("正文 = %q", result.Text)
	}
	if len(result.Usage) != 0 {
		t.Fatalf("没发给任何上游 ⇒ 没有用量：%s", result.Usage)
	}
	if len(deltas) != len([]rune(result.Text)) {
		t.Fatalf("该一字一片：%d 片 / %d 字", len(deltas), len([]rune(result.Text)))
	}
	for _, delta := range deltas {
		if delta.Reasoning != "" {
			t.Fatalf("dummy 不吐思考：%+v", delta)
		}
	}
	// 真的花了一点时间（不是瞬时返回）—— 这就是 `pending`/`streaming` 能被看见的前提
	if elapsed := time.Since(started); elapsed < localFirstDelay {
		t.Fatalf("本地假上游该先「想」一下再吐（耗时 %s）", elapsed)
	}
}

// 本地假上游同样**可以被按停**：ctx 一取消就退出，不留半句。
func TestLocalDummyStopsOnCancel(t *testing.T) {
	provider := Provider{ID: "dummy", Vendor: VendorDummy}
	ctx, cancel := context.WithCancel(context.Background())
	// 收到第一片就按停（模拟用户按 /stop）
	result, err := NewClient(provider).Chat(ctx, provider, Request{
		Model: "dummy", SessionID: "s1",
	}, "（测试用空模型）", func(Delta) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("该回 context.Canceled：%v", err)
	}
	if result.Text != "" {
		t.Fatalf("被停的那一轮不该有整段正文：%q", result.Text)
	}
}

func TestPreviewMatchesUpstreamRequestAndRedactsKey(t *testing.T) {
	type capturedRequest struct {
		method, uri, auth, session string
		body                       []byte
	}
	requests := make(chan capturedRequest, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("读取上游请求体：%v", err)
			http.Error(w, "bad request body", http.StatusBadRequest)
			return
		}
		requests <- capturedRequest{
			method: r.Method, uri: r.RequestURI, auth: r.Header.Get("Authorization"),
			session: r.Header.Get("X-Opencode-Session"), body: body,
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"好\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(upstream.Close)
	provider := Provider{ID: "stub", Vendor: VendorOpenCodeGo, BaseURL: upstream.URL + "/v1", APIKey: "fixture-key"}
	request := Request{
		Model: "deepseek-v4.1-flash", SessionID: "01a0e965-4156-741d-a8bd-5e16f28eb90d", Stream: true,
		Messages: []ChatMessage{{Role: "user", Content: "在吗"}},
	}
	preview, err := Preview(provider, request, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 0 {
		t.Fatal("预演不应请求上游")
	}
	if preview.Headers["Authorization"] != "Bearer ***" {
		t.Fatalf("预演应脱敏密钥：%q", preview.Headers["Authorization"])
	}
	if !strings.Contains(string(preview.Body), `"stream":true`) {
		t.Fatalf("预演体应为流式：%s", preview.Body)
	}
	if _, err := NewClient(provider).Chat(context.Background(), provider, request, "", nil); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 {
		t.Fatalf("上游收到 %d 次请求，期望 1 次", len(requests))
	}
	sent := <-requests
	if sent.auth != "Bearer fixture-key" || sent.session != request.SessionID {
		t.Fatalf("上游鉴权或会话头不符：%+v", sent)
	}
	if sent.method != http.MethodPost || sent.uri != "/v1/chat/completions" ||
		preview.Method != sent.method || preview.URL != upstream.URL+sent.uri ||
		preview.Headers["X-Opencode-Session"] != sent.session || !bytes.Equal(preview.Body, sent.body) {
		t.Fatalf("预演与实发请求不一致\n预演：%s %s %s\n实发：%s %s %s",
			preview.Method, preview.URL, preview.Body, sent.method, sent.uri, sent.body)
	}
}
