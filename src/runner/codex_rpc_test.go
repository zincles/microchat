package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestCodexHandshakeAndWorkspaceProjection(t *testing.T) {
	const frames = `{"id":1,"result":{"userAgent":"codex"}}
{"method":"notice","params":{"text":"not a result"}}
{"id":2,"result":{"data":[{"id":"first","cwd":"/project","name":"Current","updatedAt":1,"path":"/secret/thread.jsonl","preview":"private prompt"},{"id":"child","cwd":"/project/child","name":"outside"},{"id":"alias","cwd":"/alias"},{"id":"no-cwd"},{"id":" bad-id","cwd":"/project"}],"nextCursor":" a+/="}}
{"id":3,"result":{"data":[{"id":"first","cwd":"/project","name":"duplicate"},{"id":"second","cwd":"/project","name":null,"preview":"not a title","updatedAt":0},{"id":"third","cwd":"/project","name":" bad title","updatedAt":9223372036854775807}],"nextCursor":null}}`
	var outbound bytes.Buffer
	rpc := &stdioRPC{ctx: t.Context(), send: json.NewEncoder(&outbound), frames: bufio.NewScanner(strings.NewReader(frames)), omitVersion: true}
	if err := initializeCodex(rpc); err != nil {
		t.Fatal(err)
	}
	got, err := listCodexThreads(rpc, "/project")
	if err != nil {
		t.Fatal(err)
	}
	want := []catalogSession{
		{ID: "first", Title: "Current", UpdatedAt: "1970-01-01T00:00:01Z"},
		{ID: "second", UpdatedAt: "1970-01-01T00:00:00Z"},
		{ID: "third"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("threads = %+v; want %+v", got, want)
	}
	const requests = `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"microchat-runner","version":"0.1.0"}}}
{"method":"initialized"}
{"id":2,"method":"thread/list","params":{"cwd":"/project","limit":50,"archived":false}}
{"id":3,"method":"thread/list","params":{"cwd":"/project","limit":50,"archived":false,"cursor":" a+/="}}
`
	if got := outbound.String(); got != requests {
		t.Fatalf("unexpected Codex requests:\n%s", got)
	}
}

func TestWorkspaceListingsCapSessions(t *testing.T) {
	for _, tc := range []struct {
		name, array, id string
		list            func(*stdioRPC, string) ([]catalogSession, error)
	}{
		{"OMP", "sessions", "sessionId", listOMPSessions},
		{"Codex", "data", "id", listCodexThreads},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var frames strings.Builder
			fmt.Fprintf(&frames, `{"id":1,"result":{"%s":[`, tc.array)
			for i := 0; i <= workspaceSessionLimit; i++ {
				if i != 0 {
					frames.WriteByte(',')
				}
				fmt.Fprintf(&frames, `{"cwd":"/project","%s":"item%d"}`, tc.id, i)
			}
			frames.WriteString(`],"nextCursor":"more"}}`)
			rpc := &stdioRPC{ctx: t.Context(), send: json.NewEncoder(io.Discard), frames: bufio.NewScanner(strings.NewReader(frames.String()))}
			sessions, err := tc.list(rpc, "/project")
			if err != nil || len(sessions) != workspaceSessionLimit || rpc.nextID != 1 {
				t.Fatalf("listing returned %d sessions after %d requests: %v", len(sessions), rpc.nextID, err)
			}
		})
	}
}
