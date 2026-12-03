package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRemoteStreamBatchesWithoutWaitingForHTTP(t *testing.T) {
	const endpoint = "/api/v1/runners/runner/conversation/job/stream"
	type batch struct {
		From int    `json:"from"`
		Text string `json:"text"`
	}
	requests := make(chan batch, 20)
	releaseFirst := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got batch
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || r.Method != http.MethodPut || r.URL.Path != endpoint || r.Header.Get("Cookie") != "runner=test" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected stream PUT: %s %s, err = %v", r.Method, r.URL, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- got
		if got.From == 0 {
			select {
			case <-releaseFirst:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	publish := newRemoteStream(ctx, server.Client(), http.Header{"Cookie": {"runner=test"}}, server.URL+endpoint)

	publish("开")
	var received strings.Builder
	read := func() {
		t.Helper()
		select {
		case got := <-requests:
			if got.From != received.Len() || got.Text == "" || len(got.Text) > 32<<10 || !utf8.ValidString(got.Text) {
				t.Fatalf("unexpected batch: from %d (want %d), bytes %d", got.From, received.Len(), len(got.Text))
			}
			received.WriteString(got.Text)
		case <-ctx.Done():
			t.Fatalf("no stream batch at offset %d: %v", received.Len(), ctx.Err())
		}
	}
	read()
	if received.String() != "开" {
		t.Fatalf("first preview = %q", received.String())
	}
	const maxChars = (512<<10)/len("界") - 1
	appended := make(chan struct{})
	go func() {
		publish(strings.Repeat("界", maxChars+10))
		publish("ignored")
		close(appended)
	}()
	select {
	case <-appended:
		close(releaseFirst)
	case <-ctx.Done():
		t.Fatal("native producer waited for the first PUT to complete")
	}
	want := "开" + strings.Repeat("界", maxChars)
	for received.Len() < len(want) {
		read()
	}
	if received.String() != want {
		t.Fatalf("streamed preview differed from the capped UTF-8 prefix (%d bytes)", received.Len())
	}
}

func TestRemoteStreamClosesPreviewForOldEndpoint(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	stream := remoteStream{ready: make(chan struct{}, 1)}
	stream.add("first preview")
	stream.run(ctx, server.Client(), nil, server.URL)
	stream.add("native output after the failure")
	if ctx.Err() != nil || !stream.closed || stream.text.Len() != 0 {
		t.Fatalf("old endpoint did not stop preview immediately: %v", ctx.Err())
	}
}
