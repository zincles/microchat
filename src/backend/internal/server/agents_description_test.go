package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Description 只是列表里的一句人话：能建、能改、能清空，且不参与提示词。
func TestAgentDescriptionRoundTrip(t *testing.T) {
	box := newDummySandbox(t)
	rec := call(box.server, "POST", "/api/v1/agents", `{"name":"描述测试","description":"负责旁白与 NPC"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("建 agent = %d（%s）", rec.Code, rec.Body.String())
	}
	made := decodeBody[struct {
		ID          string `json:"id"`
		Description string `json:"description"`
	}](t, rec)
	if made.Description != "负责旁白与 NPC" {
		t.Fatalf("description 没落库：%+v", made)
	}
	if rec := call(box.server, "PATCH", "/api/v1/agents/"+made.ID, `{"description":"新的说明"}`); rec.Code != http.StatusOK {
		t.Fatalf("改 description = %d（%s）", rec.Code, rec.Body.String())
	}
	if rec := call(box.server, "PATCH", "/api/v1/agents/"+made.ID, `{"description":""}`); rec.Code != http.StatusOK {
		t.Fatalf("清 description = %d（%s）", rec.Code, rec.Body.String())
	}
	list := decodeBody[struct {
		Agents []struct {
			ID          string `json:"id"`
			Description string `json:"description"`
		} `json:"agents"`
	}](t, call(box.server, "GET", "/api/v1/agents", ""))
	for _, agent := range list.Agents {
		if agent.ID == made.ID {
			if agent.Description != "" {
				t.Fatalf("description 没清掉：%+v", agent)
			}
			return
		}
	}
	t.Fatal("找不到刚建的 agent")
}

// Agent 的新会话默认模型可创建、更新、清除；渠道和模型必须成对。
func TestAgentDefaultModelRoundTrip(t *testing.T) {
	box := newDummySandbox(t)
	rec := call(box.server, "POST", "/api/v1/agents", `{"name":"模型助手","default_model":{"provider":"openai","model":"gpt-6"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建 Agent = %d（%s）", rec.Code, rec.Body.String())
	}
	created := decodeBody[struct {
		ID           string `json:"id"`
		DefaultModel *struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		} `json:"default_model"`
	}](t, rec)
	if created.DefaultModel == nil || created.DefaultModel.Provider != "openai" || created.DefaultModel.Model != "gpt-6" {
		t.Fatalf("创建回执未保留默认模型：%+v", created)
	}
	rec = call(box.server, "PATCH", "/api/v1/agents/"+created.ID, `{"default_model":{"provider":"grok","model":"grok-4"}}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"model":"grok-4"`) {
		t.Fatalf("更新默认模型 = %d（%s）", rec.Code, rec.Body.String())
	}
	rec = call(box.server, "PATCH", "/api/v1/agents/"+created.ID, `{"default_model":{}}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"default_model"`) {
		t.Fatalf("清除默认模型 = %d（%s）", rec.Code, rec.Body.String())
	}
	rec = call(box.server, "PATCH", "/api/v1/agents/"+created.ID, `{"default_model":{"provider":"openai"}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("不完整的默认模型应拒绝，得到 %d（%s）", rec.Code, rec.Body.String())
	}
}

// FlowAgent 的 kind/flow 由编辑器原样搬运；后端暂不解释节点表。
func TestFlowAgentKindAndGraphRoundTrip(t *testing.T) {
	box := newDummySandbox(t)
	body := `{"name":"流程图","kind":"flow","flow":{"version":1,"nodes":[
		{"id":"in","type":"input","position":{"x":1,"y":2},"data":{}},
		{"id":"out","type":"output","position":{"x":3,"y":2},"data":{}}
	],"edges":[{"id":"e","source":"in","sourceHandle":"out","target":"out","targetHandle":"text"}]}}`
	rec := call(box.server, "POST", "/api/v1/agents", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("建 FlowAgent = %d（%s）", rec.Code, rec.Body.String())
	}
	made := decodeBody[struct {
		ID   string          `json:"id"`
		Kind string          `json:"kind"`
		Flow json.RawMessage `json:"flow"`
	}](t, rec)
	if made.Kind != "flow" || len(made.Flow) == 0 {
		t.Fatalf("kind/flow 没落库：%+v", made)
	}
	list := decodeBody[struct {
		Agents []struct {
			ID   string          `json:"id"`
			Kind string          `json:"kind"`
			Flow json.RawMessage `json:"flow"`
		} `json:"agents"`
	}](t, call(box.server, "GET", "/api/v1/agents", ""))
	for _, agent := range list.Agents {
		if agent.ID == made.ID {
			if agent.Kind != "flow" || len(agent.Flow) == 0 {
				t.Fatalf("读回的 kind/flow 不对：%+v", agent)
			}
			return
		}
	}
	t.Fatal("找不到刚建的 FlowAgent")
}

func TestAgentRejectsUnknownKind(t *testing.T) {
	box := newDummySandbox(t)
	rec := call(box.server, "POST", "/api/v1/agents", `{"name":"坏类型","kind":"graph"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("未知 kind 该 400，得到 %d（%s）", rec.Code, rec.Body.String())
	}
}

// FlowAgent 的测试发送：走最小图 input -> agent(default) -> output，返回每步 I/O。
func TestFlowAgentTestSend(t *testing.T) {
	box := newDummySandbox(t)
	flow := `{"version":1,"nodes":[
	  {"id":"in","type":"input","position":{"x":0,"y":0},"data":{}},
	  {"id":"a","type":"llm","position":{"x":1,"y":0},"data":{"prompts":[{"id":"p1","role":"system","content":"你是测试助手"}]}},
	  {"id":"out","type":"output","position":{"x":2,"y":0},"data":{}}
	],"edges":[{"id":"e1","source":"in","sourceHandle":"out","target":"a","targetHandle":"prompt-p1"},{"id":"e2","source":"a","sourceHandle":"text","target":"out","targetHandle":"text"}]}`
	body, _ := json.Marshal(map[string]any{"name": "测试图", "kind": "flow", "flow": json.RawMessage(flow)})
	rec := call(box.server, "POST", "/api/v1/agents", string(body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("建 FlowAgent = %d（%s）", rec.Code, rec.Body.String())
	}
	made := decodeBody[struct {
		ID string `json:"id"`
	}](t, rec)
	rec = call(box.server, "POST", "/api/v1/agents/"+made.ID+"/flow/test", `{"message":"你好"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("测试发送 = %d（%s）", rec.Code, rec.Body.String())
	}
	got := decodeBody[struct {
		Output string `json:"output"`
		Steps  []struct {
			ID     string   `json:"id"`
			Inputs []string `json:"inputs"`
			Output string   `json:"output"`
		} `json:"steps"`
	}](t, rec)
	if len(got.Steps) != 3 || got.Steps[0].Output != "你好" || got.Output != got.Steps[2].Output {
		t.Fatalf("测试步骤不对：%+v", got)
	}
	if len(got.Steps[1].Inputs) != 1 || got.Steps[1].Inputs[0] != "你好" {
		t.Fatalf("agent 输入没接上：%+v", got.Steps[1])
	}
}

// 拼接和复制节点的多个输出口都复制同一段拼接结果。
func TestFlowJoinCopiesToOutputPorts(t *testing.T) {
	box := newDummySandbox(t)
	flow := `{"version":1,"nodes":[
	  {"id":"in","type":"input","position":{"x":0,"y":0},"data":{}},
	  {"id":"j","type":"join","position":{"x":1,"y":0},"data":{"inputs":["in-1"],"outputs":["out-1","out-2"]}},
	  {"id":"out","type":"output","position":{"x":2,"y":0},"data":{}}
	],"edges":[{"id":"e1","source":"in","sourceHandle":"out","target":"j","targetHandle":"in-1"},{"id":"e2","source":"j","sourceHandle":"out-2","target":"out","targetHandle":"text"}]}`
	body, _ := json.Marshal(map[string]any{"name": "拼接复制", "kind": "flow", "flow": json.RawMessage(flow)})
	rec := call(box.server, "POST", "/api/v1/agents", string(body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("建 FlowAgent = %d（%s）", rec.Code, rec.Body.String())
	}
	made := decodeBody[struct {
		ID string `json:"id"`
	}](t, rec)
	rec = call(box.server, "POST", "/api/v1/agents/"+made.ID+"/flow/test", `{"message":"复制我","provider":"dummy","model":"dummy"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("测试复制 = %d（%s）", rec.Code, rec.Body.String())
	}
	got := decodeBody[struct {
		Output string `json:"output"`
	}](t, rec)
	if got.Output != "复制我" {
		t.Fatalf("out-2 没拿到复制值：%q", got.Output)
	}
}

// Flow 图不是裸 JSON：保存前必须过 internal/flow 的唯一 schema。
func TestFlowAgentRejectsUnknownDataField(t *testing.T) {
	box := newDummySandbox(t)
	body := `{"name":"坏图","kind":"flow","flow":{"version":1,"nodes":[
		{"id":"in","type":"input","position":{"x":0,"y":0},"data":{}},
		{"id":"out","type":"output","position":{"x":1,"y":0},"data":{"bogus":true}}
	],"edges":[{"id":"e","source":"in","sourceHandle":"out","target":"out","targetHandle":"text"}]}}`
	rec := call(box.server, "POST", "/api/v1/agents", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("未知节点 data 字段应 400，得到 %d（%s）", rec.Code, rec.Body.String())
	}
}
