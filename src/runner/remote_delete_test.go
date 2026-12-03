package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCatalogDeleteReflectionRequiresKnownAbsence(t *testing.T) {
	refresh := catalogRefresh{action: "delete", agent: "omp", workspace: "project", session: "deleted"}
	workspace := func(id string, sessions ...catalogSession) catalogWorkspace {
		return catalogWorkspace{ID: id, Sessions: sessions}
	}
	for _, tc := range []struct {
		name, status string
		workspaces   []catalogWorkspace
		want         bool
	}{
		{"target listing failed", "ready", []catalogWorkspace{workspace("project")}, false},
		{"target present", "ready", []catalogWorkspace{workspace("project", catalogSession{ID: "deleted"})}, false},
		{"last session", "ready", []catalogWorkspace{{ID: "project", Sessions: []catalogSession{}}}, true},
		{"other workspace failed", "ready", []catalogWorkspace{workspace("other"), workspace("project", catalogSession{ID: "kept"})}, true},
		{"last discovered workspace", "ready", nil, true},
		{"no longer shared", "not_shared", nil, true},
		{"agent failed", "unavailable", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := refresh.reflected([]catalogAgent{{ID: "omp", Status: tc.status, Workspaces: tc.workspaces}}); got != tc.want {
				t.Fatalf("reflected = %t, want %t", got, tc.want)
			}
		})
	}
	if refresh.reflected(nil) {
		t.Fatal("missing agent does not confirm deletion")
	}
}

func TestRemoteCatalogRefreshRescansAndAwaitsPublish(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix executable fixture")
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	uploads := make(chan string, 2)
	results := make(chan string, 1)
	allowUpload := make(chan struct{})
	var catalogCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/catalog" {
			uploads <- string(body)
			if catalogCalls.Add(1) == 2 {
				select {
				case <-allowUpload:
				case <-r.Context().Done():
					return
				}
			}
		} else {
			results <- string(body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer func() { cancel(); server.Close() }()
	read := func(ch <-chan string) string {
		t.Helper()
		select {
		case s := <-ch:
			return s
		case <-ctx.Done():
			t.Fatal("timed out waiting for Runner request")
			return ""
		}
	}
	var catalog atomic.Pointer[localCatalog]
	registered := make(chan struct{}, 1)
	refresh := make(chan catalogRefresh)
	w := &runnerWorkspaces{namespace: uuid.New()}
	go runCatalog(ctx, server.Client(), nil, server.URL+"/catalog", nil, nil, registered, &catalog, w, refresh)
	signalRegistration(registered)
	if got := read(uploads); got != `{"agents":[]}` {
		t.Fatalf("initial catalog = %s", got)
	}
	const ompAgent = `#!/bin/sh
read -r line || exit 1
printf '%s\n' '{"id":1,"result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"list":{}}}}}'
read -r line || exit 1
printf '%s\n' '{"id":2,"result":{"sessions":[{"cwd":"/project","sessionId":"recent-session"}]}}'
`
	if err := os.WriteFile(filepath.Join(bin, "omp"), []byte(ompAgent), 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	startRefresh := func() {
		go func() {
			done <- handleRemote(ctx, server.Client(), nil, endpoint, catalog.Load(), w, refresh, remoteRequest{ID: uuid.NewString(), Action: "refresh_catalog"})
		}()
	}
	startRefresh()
	if got := read(uploads); !strings.Contains(got, `"id":"recent-session"`) {
		t.Fatalf("refresh did not discover new native session: %s", got)
	}
	select {
	case got := <-results:
		t.Fatalf("result before catalog acknowledgment: %s", got)
	default:
	}
	close(allowUpload)
	if got := read(results); got != `{"result":{}}` {
		t.Fatalf("refresh result = %s", got)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	brokenListing := strings.Replace(ompAgent, `"sessions":[{"cwd":"/project","sessionId":"recent-session"}]`, `"sessions":null`, 1)
	if err := os.WriteFile(filepath.Join(bin, "omp"), []byte(brokenListing), 0o700); err != nil {
		t.Fatal(err)
	}
	startRefresh()
	if got := read(uploads); !strings.Contains(got, `"status":"unavailable"`) {
		t.Fatalf("failed listing was treated as a complete refresh: %s", got)
	}
	if got := read(results); got != `{"result":{"sync_pending":true}}` {
		t.Fatalf("incomplete refresh result = %s", got)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, req := range []remoteRequest{
		{Action: "refresh_catalog", AgentID: "omp"},
		{Action: "delete", AgentID: "omp", WorkspaceID: "project", SessionID: "session", Prompt: "/session delete"},
		{Action: "delete", AgentID: "omp", WorkspaceID: "project"},
	} {
		if _, err := executeRemoteJob(ctx, nil, nil, req, nil, nil); err == nil {
			t.Fatalf("accepted malformed job: %+v", req)
		}
	}
}

func TestOMPDeleteAbsenceRequiresValidCompleteListing(t *testing.T) {
	for _, response := range []string{
		`{"id":1,"result":{"sessions":null}}`,
		`{"id":1,"result":{"sessions":[],"nextCursor":"next"}}`,
		`{"id":1,"result":{"sessions":[]}}`,
	} {
		rpc, _ := fakeRemoteCodex(t, response)
		_, err := findOMPTarget(rpc, "/project", "deleted", nil)
		wantMissing := response == `{"id":1,"result":{"sessions":[]}}`
		if err == nil || errors.Is(err, errOMPTargetMissing) != wantMissing {
			t.Fatalf("listing %s: got %v, want known absence: %t", response, err, wantMissing)
		}
	}
}

func TestRemoteCodexDeleteRejectsUncertainRemoval(t *testing.T) {
	path := fakeCodexRollout(t)
	for _, tc := range []struct {
		status, cwd, reply string
		deleteRequested    bool
	}{
		{"active", "/work", `{"result":{}}`, false},
		{"notLoaded", "/other", `{"result":{}}`, false},
		{"notLoaded", "/work", `{"error":{"code":-32601}}`, true},
		{"notLoaded", "/work", `{"result":{}}`, true},
	} {
		frames := `{"id":1,"result":{}}` + "\n" + `{"id":2,"result":{"thread":{"id":"thread","cwd":"` + tc.cwd + `","path":"` + filepath.ToSlash(path) + `","status":{"type":"` + tc.status + `"}}}}` + "\n"
		frames += `{"id":3,` + strings.TrimPrefix(tc.reply, "{")
		rpc, out := fakeRemoteCodex(t, frames)
		if _, err := readOrSendCodex(rpc, "/work", remoteRequest{Action: "delete", SessionID: "thread"}, nil, nil); err == nil {
			t.Fatal("confirmed removal without a removed rollout")
		}
		if got := strings.Contains(out.String(), `"method":"thread/delete","params":{"threadId":"thread"}`); got != tc.deleteRequested || strings.Contains(out.String(), "thread/archive") {
			t.Fatalf("unexpected native requests: %s", out)
		}
	}
}

func TestRemoteNativeSessionDelete(t *testing.T) {
	for _, agent := range []string{"omp", "codex"} {
		t.Run(agent, func(t *testing.T) {
			binary := os.Getenv("MICROCHAT_TEST_" + strings.ToUpper(agent))
			if binary == "" {
				t.Skip("set MICROCHAT_TEST_" + strings.ToUpper(agent) + " to the local executable")
			}
			root, cwd := t.TempDir(), t.TempDir()
			for key, value := range map[string]string{
				"HOME": root, "PI_CODING_AGENT_DIR": filepath.Join(root, "agent"), "CODEX_HOME": filepath.Join(root, "codex"),
				"XDG_CONFIG_HOME": filepath.Join(root, "config"), "XDG_STATE_HOME": filepath.Join(root, "state"),
				"XDG_CACHE_HOME": filepath.Join(root, "cache"), "XDG_DATA_HOME": filepath.Join(root, "data"),
				"OMP_PROFILE": "", "PI_PROFILE": "", "PI_SESSION_ORIGIN": "", "PI_CONFIG_DIR": ".omp",
				"OPENAI_API_KEY": "unused-native-delete-test-key", "OPENAI_BASE_URL": "http://127.0.0.1:1/v1",
			} {
				t.Setenv(key, value)
			}
			if err := os.Mkdir(os.Getenv("CODEX_HOME"), 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			create := remoteCodex
			if agent == "omp" {
				create = remoteOMP
			}
			created, err := create(ctx, binary, cwd, remoteRequest{Action: "create"}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if agent == "omp" {
				journal, err := findOMPJournal(ctx, t.TempDir(), cwd, created.SessionID)
				if err != nil {
					t.Fatal(err)
				}
				journal.file.Close()
				artifacts := strings.TrimSuffix(journal.file.Name(), ".jsonl")
				if err := os.MkdirAll(artifacts, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(artifacts, "disposable"), []byte("native artifact"), 0o600); err != nil {
					t.Fatal(err)
				}
				err = runOMP(ctx, binary, false, func(acp *stdioRPC, _ string) error {
					if _, err := initializeOMP(acp); err != nil {
						return err
					}
					var held ompRemoteConfig
					ownerCWD := t.TempDir()
					if err := acp.call("session/new", map[string]any{"cwd": ownerCWD, "mcpServers": []struct{}{}}, &held, nil); err != nil {
						return err
					}
					if _, err := remoteOMP(ctx, binary, ownerCWD, remoteRequest{Action: "delete", SessionID: held.SessionID}, nil, nil); !errors.Is(err, errOMPLeaseHeld) {
						t.Fatalf("delete while natively owned: %v", err)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := create(ctx, binary, cwd, remoteRequest{Action: "delete", SessionID: created.SessionID}, nil, nil); err != nil {
				t.Fatal(err)
			}
			listing := workspaceListing{project: cwd}
			read := readCodexWorkspace
			if agent == "omp" {
				read = readOMPWorkspace
			}
			if err := read(ctx, binary, &listing); err != nil {
				t.Fatal(err)
			}
			if sessions := listing.sessions(); len(sessions) != 0 {
				t.Fatalf("fresh catalog lists %d sessions in the deleted session's workspace", len(sessions))
			}
		})
	}
}
