package server

import (
	"net/http"
	"testing"

	"microchat/internal/config"
	"microchat/internal/model"
)

func TestDefaultAgentHasOneAuthority(t *testing.T) {
	box := newDummySandbox(t)
	made := call(box.server, "POST", "/api/v1/agents", `{"name":"默认测试"}`)
	if made.Code != http.StatusCreated {
		t.Fatalf("创建助手：%d %s", made.Code, made.Body.String())
	}
	agent := decodeBody[config.Agent](t, made)
	assertDefault := func(want string) {
		t.Helper()
		defaults := decodeBody[config.DefaultsConfig](t, call(box.server, "GET", "/api/v1/config/defaults", ""))
		catalog := decodeBody[agentsView](t, call(box.server, "GET", "/api/v1/agents", ""))
		created := call(box.server, "POST", "/api/v1/sessions", "{}")
		if created.Code != http.StatusCreated {
			t.Fatalf("创建会话：%d %s", created.Code, created.Body.String())
		}
		session := decodeBody[model.Session](t, created)
		if defaults.Agent != want || catalog.DefaultAgent != want || session.AgentID != want {
			t.Fatalf("默认值分岔：%q %q %q，应为 %q", defaults.Agent, catalog.DefaultAgent, session.AgentID, want)
		}
	}
	if rec := call(box.server, "PATCH", "/api/v1/agents/"+agent.ID, `{"make_default":true}`); rec.Code != http.StatusOK {
		t.Fatalf("助手编辑器设默认：%d %s", rec.Code, rec.Body.String())
	}
	assertDefault(agent.ID)
	if rec := call(box.server, "PUT", "/api/v1/config/defaults", `{"agent":""}`); rec.Code != http.StatusOK {
		t.Fatalf("清默认：%d %s", rec.Code, rec.Body.String())
	}
	assertDefault(config.DefaultAgentID)
	if rec := call(box.server, "PUT", "/api/v1/config/defaults", `{"agent":"`+agent.ID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("设置页设默认：%d %s", rec.Code, rec.Body.String())
	}
	assertDefault(agent.ID)
	if rec := call(box.server, "PATCH", "/api/v1/agents/"+agent.ID, `{"new_id":"new-default"}`); rec.Code != http.StatusOK {
		t.Fatalf("改默认助手 ID：%d %s", rec.Code, rec.Body.String())
	}
	assertDefault("new-default")
	cfg, err := config.LoadConfig(box.server.paths)
	if err != nil || cfg.Defaults.Agent != "" {
		t.Fatalf("用户配置仍有旧默认值：%+v %v", cfg.Defaults, err)
	}
}
