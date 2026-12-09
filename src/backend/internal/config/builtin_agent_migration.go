package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/google/uuid"
)

type agentsFile struct {
	AgentsConfig
	BuiltinAgentMigration map[string]string `json:"builtin_agent_migration,omitempty"`
}

func readAgentsFile(paths Paths) (agentsFile, error) {
	raw, err := os.ReadFile(paths.Config("agents.json"))
	if errors.Is(err, os.ErrNotExist) {
		return agentsFile{}, nil
	}
	if err != nil {
		return agentsFile{}, err
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return agentsFile{}, fmt.Errorf("agents.json：配置必须为 JSON 对象")
	}
	var file agentsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return agentsFile{}, fmt.Errorf("agents.json：%w", err)
	}
	return file, nil
}

func (f agentsFile) needsBuiltinMigration() bool {
	if len(f.BuiltinAgentMigration) != 0 {
		return true
	}
	for _, agent := range f.Agents {
		if IsBuiltinAgent(agent.ID) {
			return true
		}
	}
	return false
}

// MigrateBuiltinAgents 在服务与直操模式开始处理会话前执行。先持久化新 ID、定义和迁移记录，
// 再用一个 SQLite 事务迁移旧引用，最后清掉迁移记录。每一步中断后都能用同一批 ID 重试。
func MigrateBuiltinAgents(paths Paths, validate func(AgentsConfig) error, rewriteReferences func(map[string]string) error) error {
	// 直操可以与服务共用数据目录。只串行化此迁移，不占用服务的长期实例锁。
	lock, err := os.OpenFile(filepath.Join(paths.DataDir, "builtin-agents.migrate.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			if err != nil {
				return err
			}
			break
		}
	}
	AgentWrites.Lock()
	defer AgentWrites.Unlock()
	file, err := readAgentsFile(paths)
	if err != nil || !file.needsBuiltinMigration() {
		return err
	}

	if len(file.BuiltinAgentMigration) == 0 {
		cfg, err := LoadConfig(paths)
		if err != nil {
			return err
		}
		defaultID := EffectiveDefaultAgent(file.AgentsConfig, cfg)
		file.BuiltinAgentMigration = make(map[string]string)
		for i := range file.Agents {
			agent := &file.Agents[i]
			if !IsBuiltinAgent(agent.ID) {
				continue
			}
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			newID := id.String()
			// 同 ID 有多条旧定义时照样保留每一条。原有引用此前命中第一条。
			if file.BuiltinAgentMigration[agent.ID] == "" {
				file.BuiltinAgentMigration[agent.ID] = newID
			}
			agent.ID = newID
		}
		if migrated := file.BuiltinAgentMigration[defaultID]; migrated != "" {
			file.DefaultAgent = migrated
		}
	}
	if err := file.Validate(); err != nil {
		return err
	}
	if err := validate(file.AgentsConfig); err != nil {
		return err
	}
	for oldID, newID := range file.BuiltinAgentMigration {
		if _, found := file.Get(newID); !IsBuiltinAgent(oldID) || !found {
			return fmt.Errorf("内置智能体迁移记录无效：%q → %q", oldID, newID)
		}
	}
	path := paths.Config("agents.json")
	if err := saveJSON(path, file, true); err != nil {
		return err
	}
	if err := rewriteReferences(file.BuiltinAgentMigration); err != nil {
		return err
	}
	return saveJSON(path, file.AgentsConfig, true)
}
