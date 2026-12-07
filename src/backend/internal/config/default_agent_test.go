package config

import (
	"testing"
)

func TestMigrateDefaultAgent(t *testing.T) {
	for _, tc := range []struct{ name, legacy, directory, want string }{
		{"旧设置", "legacy", "", "legacy"},
		{"目录优先", "legacy", "catalog", "catalog"},
		{"缺省", "default", "", "default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths := Paths{ConfigDir: t.TempDir()}
			cfg := DefaultConfig()
			cfg.Defaults.Agent = tc.legacy
			cfg.Chat.CompactBlocks = 9
			if err := SaveJSON(paths.Config("config.json"), cfg); err != nil {
				t.Fatal(err)
			}
			agents := AgentsConfig{DefaultAgent: tc.directory, Agents: []Agent{{ID: "legacy"}, {ID: "catalog"}}}
			if err := SaveJSON(paths.Config("agents.json"), agents); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := MigrateDefaultAgent(paths); err != nil {
					t.Fatal(err)
				}
				cfg, err := LoadConfig(paths)
				if err != nil || cfg.Defaults.Agent != "" || cfg.Chat.CompactBlocks != 9 {
					t.Fatalf("迁移后全局配置：%+v %v", cfg, err)
				}
				agents, err := LoadAgents(paths)
				if err != nil || EffectiveDefaultAgent(agents, cfg) != tc.want || len(agents.Agents) != 2 {
					t.Fatalf("迁移后智能体目录：%+v %v", agents, err)
				}
			}
		})
	}
}
