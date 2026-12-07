package state

import (
	"strings"

	"microchat/internal/config"
	"microchat/internal/macro"
)

// MacroValues 从同一次操作的配置快照解析只读宏。调用方明确给出实际使用的模型。
func MacroValues(prefs config.Prefs, agents config.AgentsConfig, agentID, modelID string) map[string]string {
	name := ""
	if agent, ok := agents.Get(agentID); ok {
		name = agent.Name
		if strings.TrimSpace(name) == "" {
			name = agent.ID
		}
	}
	return macro.Values(prefs.UserName, name, modelID)
}
