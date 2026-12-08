package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestFlowAgentTestsDraftWithoutPersisting(t *testing.T) {
	box := newDummySandbox(t)
	saved := `{"version":1,"nodes":[{"id":"in","type":"input"},{"id":"out","type":"output"}],"edges":[{"id":"e","source":"in","sourceHandle":"out","target":"out","targetHandle":"text"}]}`
	draft := `{"version":1,"nodes":[{"id":"in","type":"input"},{"id":"draft","type":"text","data":{"text":"草稿正文"}},{"id":"out","type":"output"}],"edges":[{"id":"e","source":"draft","sourceHandle":"out","target":"out","targetHandle":"text"}]}`
	rec := call(box.server, "POST", "/api/v1/agents", `{"name":"测试流程","kind":"flow","flow":`+saved+`}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建流程 = %d（%s）", rec.Code, rec.Body.String())
	}
	agent := decodeBody[struct {
		ID string `json:"id"`
	}](t, rec)
	anonymousPath := "/api/v1/agents/flow/test"
	savedPath := "/api/v1/agents/" + agent.ID + "/flow/test"
	beforeAgents := call(box.server, "GET", "/api/v1/agents", "").Body.String()
	beforeSessions := call(box.server, "GET", "/api/v1/sessions", "").Body.String()
	for _, tt := range []struct {
		name, path, body, output string
		status                   int
	}{
		{"existing draft", savedPath, `{"message":"测试消息","flow":` + draft + `}`, "草稿正文", http.StatusOK},
		{"first draft", anonymousPath, `{"message":"测试消息","flow":` + draft + `}`, "草稿正文", http.StatusOK},
		{"saved fallback", savedPath, `{"message":"测试消息"}`, "测试消息", http.StatusOK},
		{"empty message", savedPath, `{"message":" ","flow":` + draft + `}`, "", http.StatusUnprocessableEntity},
		{"wrong questions type", savedPath, `{"message":"测试消息","flow":{"version":1,"nodes":[{"id":"judge","type":"judge","data":{"questions":"{"}}],"edges":[]}}`, "", http.StatusBadRequest},
		{"invalid structure", anonymousPath, `{"message":"测试消息","flow":{"version":1,"nodes":[],"edges":[]}}`, "", http.StatusBadRequest},
		{"null override", savedPath, `{"message":"测试消息","flow":null}`, "", http.StatusBadRequest},
		{"missing draft", anonymousPath, `{"message":"测试消息"}`, "", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := call(box.server, "POST", tt.path, tt.body)
			if rec.Code != tt.status {
				t.Fatalf("测试发送 = %d，期望 %d（%s）", rec.Code, tt.status, rec.Body.String())
			}
			if tt.status == http.StatusOK {
				got := decodeBody[struct {
					Output string            `json:"output"`
					Steps  []json.RawMessage `json:"steps"`
				}](t, rec)
				if got.Output != tt.output || len(got.Steps) == 0 {
					t.Fatalf("测试结果 = %s，期望正文 %q", rec.Body.String(), tt.output)
				}
			}
		})
	}
	if after := call(box.server, "GET", "/api/v1/agents", "").Body.String(); after != beforeAgents {
		t.Fatalf("测试改写了智能体：%s", after)
	}
	if after := call(box.server, "GET", "/api/v1/sessions", "").Body.String(); after != beforeSessions {
		t.Fatalf("测试创建了会话：%s", after)
	}
}
