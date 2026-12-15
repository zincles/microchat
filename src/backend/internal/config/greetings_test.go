package config

import "testing"

func TestGreetingsOfPrimaryThenAlternates(t *testing.T) {
	cfg := AgentsConfig{Agents: []Agent{
		{ID: "a", Name: "甲", FirstMessage: "  主开场 ", AlternateGreetings: []string{"", " 备用一 ", "   ", "备用二"}},
		{ID: "b", Name: "乙", AlternateGreetings: []string{"只有备用"}},
	}}
	got := cfg.GreetingsOf("a")
	want := []string{"主开场", "备用一", "备用二"}
	if len(got) != len(want) {
		t.Fatalf("GreetingsOf(a) = %q，想要 %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("GreetingsOf(a)[%d] = %q，想要 %q", i, got[i], want[i])
		}
	}
	if got := cfg.GreetingsOf("b"); len(got) != 1 || got[0] != "只有备用" {
		t.Fatalf("没有首段时应从备用开始：%q", got)
	}
	if got := cfg.GreetingsOf("missing"); len(got) != 0 {
		t.Fatalf("不存在的 agent 应返回空：%q", got)
	}
}
