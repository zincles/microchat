package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestOMPRemoteHistory(t *testing.T) {
	var history ompRemoteHistory
	for _, update := range []string{
		`{"sessionUpdate":"user_message_chunk","messageId":"u","content":{"type":"text","text":"hi"}}`,
		`{"sessionUpdate":"agent_thought_chunk","messageId":"a","content":{"type":"text","text":"private"}}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"a","content":{"type":"text","text":"hel"}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"tool","content":[{"type":"content","content":{"type":"text","text":"output"}}]}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"a","content":{"type":"text","text":"lo"}}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"b","content":{"type":"text","text":"next"}}`,
		`{"sessionUpdate":"config_option_update","configOptions":[{"id":"mode","category":"mode","type":"select","currentValue":"default","options":[{"value":"default","name":"Default"}]},{"id":"engine","category":"model","type":"select","currentValue":"local/model","options":[{"value":"local/model","name":"Model"}]}]}`,
	} {
		if err := history.notify("saved", "session/update", json.RawMessage(`{"sessionId":"saved","update":`+update+`}`)); err != nil {
			t.Fatal(err)
		}
	}
	history.flush()
	want := []remoteMessage{{Role: "user", Text: "hi"}, {Role: "assistant", Text: "hello"}, {Role: "assistant", Text: "next"}}
	if !reflect.DeepEqual(history.view.Messages, want) {
		t.Fatalf("messages = %#v, want %#v", history.view.Messages, want)
	}
	if history.modelConfig != "engine" || history.view.Model != "local/model" || !reflect.DeepEqual(history.view.Models, []remoteModel{{ID: "local/model", Name: "Model"}}) {
		t.Fatalf("model config = %q, view = %#v", history.modelConfig, history.view)
	}
	if err := history.notify("saved", "session/update", json.RawMessage(`{"sessionId":"other","update":{"sessionUpdate":"session_info_update"}}`)); err == nil {
		t.Fatal("accepted another session's update")
	}
}

func TestOMPRemotePermission(t *testing.T) {
	params := json.RawMessage(`{"sessionId":"saved","toolCall":{"title":"Read\u001b path\u202e","rawInput":{"credentials":"private"}},"options":[{"optionId":"allow","name":"Allow this action","kind":"allow_once"},{"optionId":"deny","name":"Do not allow","kind":"reject_once"}]}`)
	called := false
	out, err := askOMPPermission("saved", params, func(approval remoteApproval) (string, error) {
		called = true
		if approval.ID == "" || approval.Detail != "Read path" || len(approval.Options) != 2 || approval.Options[1].ID == "deny" {
			t.Fatalf("approval = %#v", approval)
		}
		return approval.Options[1].ID, nil
	})
	if err != nil || !called {
		t.Fatalf("approval callback called=%t, err=%v", called, err)
	}
	data, err := json.Marshal(out)
	if err != nil || !strings.Contains(string(data), `"optionId":"deny"`) {
		t.Fatalf("native reply = %s, err=%v", data, err)
	}
	out, err = askOMPPermission("saved", params, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(out)
	if err != nil || string(data) != `{"outcome":{"outcome":"cancelled"}}` {
		t.Fatalf("native reply = %s, err=%v", data, err)
	}
}
