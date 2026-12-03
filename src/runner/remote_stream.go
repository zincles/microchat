package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	remoteStreamBatch    = 32 << 10
	remoteStreamLimit    = 512 << 10
	remoteStreamInterval = 50 * time.Millisecond
)

// 原生 RPC 只写入有界内存，不等 HTTP；预览失败不影响审批或最终存档。
type remoteStream struct {
	mu     sync.Mutex
	text   strings.Builder
	closed bool
	ready  chan struct{}
}

func newRemoteStream(ctx context.Context, client *http.Client, header http.Header, endpoint string) func(string) {
	s := remoteStream{ready: make(chan struct{}, 1)}
	go s.run(ctx, client, header, endpoint)
	return s.add
}

func (s *remoteStream) add(text string) {
	s.mu.Lock()
	if s.closed || text == "" {
		s.mu.Unlock()
		return
	}
	if room := remoteStreamLimit - s.text.Len(); len(text) > room {
		// 截断后不能再追加：预览必须始终是原文的连续前缀。
		text = text[:streamTextEnd(text, room)]
		s.closed = true
	}
	s.text.WriteString(text)
	s.mu.Unlock()
	if text != "" {
		select {
		case s.ready <- struct{}{}:
		default:
		}
	}
}

func (s *remoteStream) run(ctx context.Context, client *http.Client, header http.Header, endpoint string) {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
		s.mu.Lock()
		s.closed = true
		s.text.Reset()
		s.mu.Unlock()
	}()
	for from := 0; ; {
		select {
		case <-ctx.Done():
			return
		case <-s.ready:
		}
		s.mu.Lock()
		// Builder 后续只追加，已取得的字符串前缀保持不变。
		text := s.text.String()
		s.mu.Unlock()
		if from == len(text) {
			continue
		}
		for from < len(text) {
			end := streamTextEnd(text, from+remoteStreamBatch)
			payload, err := json.Marshal(struct {
				From int    `json:"from"`
				Text string `json:"text"`
			}{from, text[from:end]})
			if err != nil || requestHTTP(ctx, client, header, http.MethodPut, endpoint, payload) != nil {
				return
			}
			from = end
		}
		if timer == nil {
			timer = time.NewTimer(remoteStreamInterval)
		} else {
			timer.Reset(remoteStreamInterval)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func streamTextEnd(text string, end int) int {
	if end >= len(text) {
		return len(text)
	}
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return end
}
