package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"microchat/internal/abilities"
	"microchat/internal/config"
	"microchat/internal/flow"
	"microchat/internal/store"
)

// ── agents.json：生效列表 + 增删改；config.json 的 chat 段 ──
//
// id 由**后端生成**（UUIDv7，与会话/消息同一套）：不透明、不可变、不会撞车。
// 手写 id 的老路仍然通 —— 直接写进 `agents.json`，加载器照收（历史数据不受影响）。

type CreateAgentReq struct {
	// 名称是唯一的人类句柄，id 由后端生成。
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// 空 kind = 传统提示词 Agent。
	Kind               string      `json:"kind,omitempty"`
	Flow               *flow.Graph `json:"flow,omitempty"`
	SystemPrompt       string      `json:"system_prompt"`
	FirstMessage       string      `json:"first_message,omitempty"`
	AlternateGreetings []string    `json:"alternate_greetings,omitempty"`
	// Segments 引用的段必须在库里。
	Segments             []string `json:"segments,omitempty"`
	LatestPromptSegments []string `json:"latest_prompt_segments,omitempty"`
	PresetID             string   `json:"preset_id,omitempty"`
	// DefaultModel 是新建会话草稿使用的模型；空 = 保留当前模型。
	DefaultModel *config.AgentModel `json:"default_model,omitempty"`
	// Avatar 是 emoji 或 data URL 图片；空 = 使用名称首字。
	Avatar        *AgentAvatarReq                 `json:"avatar,omitempty"`
	PromptEntries []config.PromptEntry            `json:"prompt_entries,omitempty"`
	Abilities     map[string]config.AbilityToggle `json:"abilities,omitempty"`
	PrependState  *bool                           `json:"prepend_state,omitempty"`
}

type UpdateAgentReq struct {
	Name                 *string                         `json:"name"`
	Description          *string                         `json:"description"`
	Kind                 *string                         `json:"kind,omitempty"`
	Flow                 *flow.Graph                     `json:"flow,omitempty"`
	SystemPrompt         *string                         `json:"system_prompt"`
	FirstMessage         *string                         `json:"first_message"`
	AlternateGreetings   *[]string                       `json:"alternate_greetings"`
	Segments             []string                        `json:"segments,omitempty"`
	LatestPromptSegments []string                        `json:"latest_prompt_segments,omitempty"`
	PresetID             *string                         `json:"preset_id,omitempty"`
	PromptEntries        *[]config.PromptEntry           `json:"prompt_entries,omitempty"`
	Abilities            map[string]config.AbilityToggle `json:"abilities,omitempty"`
	MakeDefault          bool                            `json:"make_default"`
	NewID                *string                         `json:"new_id"`
	// nil = 不动；空对象 = 清除；两格填写 = 更新新会话默认模型。
	DefaultModel *config.AgentModel `json:"default_model,omitempty"`
	// nil = 不动；空对象 = 恢复名称首字。
	Avatar       *AgentAvatarReq `json:"avatar,omitempty"`
	PrependState *bool           `json:"prepend_state,omitempty"`
}

func normalizeAgentDefaultModel(model *config.AgentModel) *config.AgentModel {
	if model == nil {
		return nil
	}
	provider, upstreamID := strings.TrimSpace(model.Provider), strings.TrimSpace(model.Model)
	if provider == "" && upstreamID == "" {
		return nil
	}
	return &config.AgentModel{Provider: provider, Model: upstreamID}
}

// validateAgentCatalog 校验最终目录，包括修改影响到的其他智能体。
func validateAgentCatalog(agents config.AgentsConfig) error {
	if err := agents.Validate(); err != nil {
		return err
	}
	return abilities.Validate(agents)
}

// persistAgents 统一校验并保存完整目录；调用方持有 AgentWrites。
func (s *Server) persistAgents(agents config.AgentsConfig) error {
	if err := validateAgentCatalog(agents); err != nil {
		return store.InvalidError(err.Error())
	}
	return config.SaveJSON(s.paths.Config("agents.json"), agents)
}

func (s *Server) saveAgents(agents config.AgentsConfig) error {
	if err := s.persistAgents(agents); err != nil {
		return err
	}
	s.live.PublishAgentsChanged()
	return nil
}

// renameAgent 在会话引用更新的事务中发布已校验的文件。写文件失败会回滚事务；
// 若数据库提交失败，则恢复旧配置。两个持久化介质之间仍有进程异常退出的窗口。
func (s *Server) renameAgent(oldID, newID string, agents config.AgentsConfig) error {
	path := s.paths.Config("agents.json")
	before, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	missing := errors.Is(err, os.ErrNotExist)
	published := false
	err = s.store.RenameAgentReferences(oldID, newID, func() error {
		if err := config.SaveJSON(path, agents); err != nil {
			return err
		}
		published = true
		return nil
	})
	if err != nil {
		if published {
			var restoreErr error
			if missing {
				restoreErr = os.Remove(path)
			} else {
				restoreErr = config.SaveJSON(path, json.RawMessage(before))
			}
			if restoreErr != nil {
				return errors.Join(err, fmt.Errorf("恢复智能体配置失败：%w", restoreErr))
			}
		}
		return err
	}
	s.live.PublishAgentsChanged()
	return nil
}

// segmentView：段库对外的一条 —— 用户段与**内置段**同列，`builtin` 标出来源（文件里没有它）。
type segmentView struct {
	config.Segment
	Builtin bool `json:"builtin,omitempty"`
}

type agentView struct {
	config.Agent
	Builtin bool `json:"builtin,omitempty"`
	Hidden  bool `json:"hidden,omitempty"`
}

type agentsView struct {
	DefaultAgent string        `json:"default_agent"`
	Agents       []agentView   `json:"agents"`
	Segments     []segmentView `json:"segments,omitempty"`
}

// listAgents 返回内置及自定义智能体，隐藏的内置条目仍供管理与现有会话使用。
func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	agents, ok := s.requireAgents(w)
	if !ok {
		return
	}
	cfg, err := config.LoadConfig(s.paths)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	builtins := config.BuiltinSegments()
	segments := make([]segmentView, 0, len(agents.Segments)+len(builtins))
	for _, segment := range builtins {
		segments = append(segments, segmentView{Segment: segment, Builtin: true})
	}
	for _, segment := range agents.Segments {
		segments = append(segments, segmentView{Segment: segment})
	}
	effective := agents.Effective()
	list := make([]agentView, 0, len(effective))
	for _, agent := range effective {
		list = append(list, agentView{
			Agent: agent, Builtin: config.IsBuiltinAgent(agent.ID), Hidden: agents.IsAgentHidden(agent.ID),
		})
	}
	view := agentsView{
		DefaultAgent: config.EffectiveDefaultAgent(agents, cfg),
		Agents:       list,
		Segments:     segments,
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(view); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	payload := bytes.TrimRight(buffer.Bytes(), "\n")
	digest := sha256.Sum256(payload)
	tag := `"` + hex.EncodeToString(digest[:]) + `"`
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "no-cache, no-store")
	if ifNoneMatch(r.Header.Values("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func ifNoneMatch(headers []string, current string) bool {
	for _, header := range headers {
		for _, item := range strings.Split(header, ",") {
			item = strings.TrimSpace(item)
			if item == "*" {
				return true
			}
			if strings.HasPrefix(item, "W/") {
				item = strings.TrimSpace(strings.TrimPrefix(item, "W/"))
			}
			if item == current {
				return true
			}
		}
	}
	return false
}

func (s *Server) createAgent(w http.ResponseWriter, r *http.Request) {
	var req CreateAgentReq
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		// id 不可见之后，名称就是它唯一的句柄：没名字的 agent 在界面上没法认。
		writeError(w, http.StatusBadRequest, "invalid", "agent 名称不能为空")
		return
	}
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	agents, ok := s.requireAgents(w)
	if !ok {
		return
	}
	avatar, createdAvatarID, err := s.applyAgentAvatar(req.Avatar, nil)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	agent := config.Agent{
		ID:                   uuid.Must(uuid.NewV7()).String(),
		Name:                 name,
		Description:          strings.TrimSpace(req.Description),
		Kind:                 strings.TrimSpace(req.Kind),
		Flow:                 req.Flow,
		SystemPrompt:         req.SystemPrompt,
		FirstMessage:         req.FirstMessage,
		AlternateGreetings:   req.AlternateGreetings,
		Segments:             req.Segments,
		LatestPromptSegments: req.LatestPromptSegments,
		PresetID:             req.PresetID,
		DefaultModel:         normalizeAgentDefaultModel(req.DefaultModel),
		Avatar:               avatar,
		PromptEntries:        req.PromptEntries,
		Abilities:            req.Abilities,
		PrependState:         req.PrependState,
	}
	// 完整目录在 saveAgents 中统一校验。
	agents.Agents = append(agents.Agents, agent)
	if err := s.saveAgents(agents); err != nil {
		if createdAvatarID != "" {
			s.removeAgentAvatarFile(createdAvatarID)
		}
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, agent)
}

func (s *Server) copyAgent(w http.ResponseWriter, r *http.Request) {
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	agents, ok := s.requireAgents(w)
	if !ok {
		return
	}
	agent, ok := agents.Resolve(r.PathValue("agent_id"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "agent 不存在")
		return
	}
	agent.ID = uuid.Must(uuid.NewV7()).String()
	agent.Name += "（副本）"
	agents.Agents = append(agents.Agents, agent)
	if err := s.saveAgents(agents); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, agent)
}

func (s *Server) setAgentVisibility(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hidden *bool `json:"hidden"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Hidden == nil {
		writeError(w, http.StatusBadRequest, "invalid", "请提供 hidden")
		return
	}
	id := r.PathValue("agent_id")
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	agents, ok := s.requireAgents(w)
	if !ok {
		return
	}
	if !config.IsBuiltinAgent(id) {
		if _, found := agents.Get(id); !found {
			writeError(w, http.StatusNotFound, "not_found", "agent 不存在")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid", "只有内置智能体支持隐藏或启用")
		return
	}
	if *req.Hidden {
		cfg, err := config.LoadConfig(s.paths)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if config.EffectiveDefaultAgent(agents, cfg) == id {
			writeError(w, http.StatusBadRequest, "invalid", "请先在对话设置中更换默认智能体，再隐藏当前默认智能体")
			return
		}
		if !agents.IsAgentHidden(id) {
			agents.HiddenBuiltinAgents = append(agents.HiddenBuiltinAgents, id)
		}
	} else {
		agents.HiddenBuiltinAgents = slices.DeleteFunc(agents.HiddenBuiltinAgents, func(hiddenID string) bool { return hiddenID == id })
	}
	if err := s.saveAgents(agents); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("agent_id")
	var req UpdateAgentReq
	if !decodeJSON(w, r, &req) {
		return
	}
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	agents, ok := s.requireAgents(w)
	if !ok {
		return
	}

	if config.IsBuiltinAgent(id) {
		writeError(w, http.StatusBadRequest, "invalid", "内置智能体只读，请先复制为自定义智能体")
		return
	}
	if _, ok := agents.Get(id); !ok {
		writeError(w, http.StatusNotFound, "not_found", "agent 不存在")
		return
	}

	// 先构造改名后的目录，所有校验都通过后才迁移数据库引用。
	current := id
	if req.NewID != nil {
		newID := strings.TrimSpace(*req.NewID)
		if newID != "" && newID != current {
			if config.IsBuiltinAgent(newID) {
				writeError(w, http.StatusConflict, "conflict", "内置智能体 id 保留："+newID)
				return
			}
			if _, taken := agents.Get(newID); taken {
				writeError(w, http.StatusConflict, "conflict", "已有同名 agent")
				return
			}
			for index := range agents.Agents {
				if agents.Agents[index].ID == current {
					agents.Agents[index].ID = newID
				}
			}
			if agents.DefaultAgent == current {
				agents.DefaultAgent = newID
			}
			current = newID
		}
	}

	index := -1
	for i := range agents.Agents {
		if agents.Agents[i].ID == current {
			index = i
		}
	}
	if index < 0 {
		writeError(w, http.StatusNotFound, "not_found", "agent 不存在")
		return
	}
	oldAvatar := agents.Agents[index].Avatar
	var createdAvatarID string
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			writeError(w, http.StatusBadRequest, "invalid", "agent 名称不能为空")
			return
		}
		agents.Agents[index].Name = name
	}
	if req.Description != nil {
		agents.Agents[index].Description = strings.TrimSpace(*req.Description)
	}
	if req.Kind != nil {
		agents.Agents[index].Kind = strings.TrimSpace(*req.Kind)
	}
	if req.Flow != nil {
		agents.Agents[index].Flow = req.Flow
	}
	if req.SystemPrompt != nil {
		agents.Agents[index].SystemPrompt = *req.SystemPrompt
	}
	if req.FirstMessage != nil {
		agents.Agents[index].FirstMessage = *req.FirstMessage
	}
	if req.AlternateGreetings != nil {
		agents.Agents[index].AlternateGreetings = *req.AlternateGreetings
	}
	if req.Segments != nil {
		agents.Agents[index].Segments = req.Segments
	}
	if req.LatestPromptSegments != nil {
		agents.Agents[index].LatestPromptSegments = req.LatestPromptSegments
	}
	if req.PresetID != nil {
		agents.Agents[index].PresetID = strings.TrimSpace(*req.PresetID)
	}
	if req.DefaultModel != nil {
		agents.Agents[index].DefaultModel = normalizeAgentDefaultModel(req.DefaultModel)
	}
	if req.Avatar != nil {
		avatar, createdID, avatarErr := s.applyAgentAvatar(req.Avatar, oldAvatar)
		if avatarErr != nil {
			writeStoreError(w, avatarErr)
			return
		}
		agents.Agents[index].Avatar = avatar
		createdAvatarID = createdID
	}
	if req.PromptEntries != nil {
		agents.Agents[index].PromptEntries = *req.PromptEntries
	}
	if req.Abilities != nil {
		agents.Agents[index].Abilities = req.Abilities
	}
	if req.PrependState != nil {
		agents.Agents[index].PrependState = req.PrependState
	}
	if req.MakeDefault {
		agents.DefaultAgent = current
	}
	var err error
	if current != id {
		if validationErr := validateAgentCatalog(agents); validationErr != nil {
			writeError(w, http.StatusBadRequest, "invalid", validationErr.Error())
			return
		}
		err = s.renameAgent(id, current, agents)
	} else {
		err = s.saveAgents(agents)
	}
	if err != nil {
		if createdAvatarID != "" {
			s.removeAgentAvatarFile(createdAvatarID)
		}
		writeStoreError(w, err)
		return
	}
	if req.Avatar != nil {
		s.removeUnreferencedAgentAvatar(agents, oldAvatar)
	}
	writeJSON(w, http.StatusOK, agents.Agents[index])
}

func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("agent_id")
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	agents, ok := s.requireAgents(w)
	if !ok {
		return
	}
	if config.IsBuiltinAgent(id) {
		writeError(w, http.StatusBadRequest, "invalid", "内置智能体不能删除，可在智能体设置中隐藏")
		return
	}
	kept := make([]config.Agent, 0, len(agents.Agents))
	var removed *config.Agent
	for _, agent := range agents.Agents {
		if agent.ID == id {
			copied := agent
			removed = &copied
			continue
		}
		kept = append(kept, agent)
	}
	if len(kept) == len(agents.Agents) {
		writeError(w, http.StatusNotFound, "not_found", "agent 不存在")
		return
	}
	defaultID := strings.TrimSpace(agents.DefaultAgent)
	if defaultID == "" {
		cfg, err := config.LoadConfig(s.paths)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		defaultID = config.EffectiveDefaultAgent(agents, cfg)
	}
	if defaultID == id {
		switch {
		case len(kept) > 0:
			agents.DefaultAgent = kept[0].ID
		case !agents.IsAgentHidden(config.DefaultAgentID):
			agents.DefaultAgent = config.DefaultAgentID
		case !agents.IsAgentHidden(config.RolePlayerAgentID):
			agents.DefaultAgent = config.RolePlayerAgentID
		default:
			writeError(w, http.StatusBadRequest, "invalid", "请先启用内置智能体或在对话设置中指定另一默认智能体，再删除当前默认智能体")
			return
		}
	}
	agents.Agents = kept
	if err := s.saveAgents(agents); err != nil {
		writeStoreError(w, err)
		return
	}
	if removed != nil {
		s.removeUnreferencedAgentAvatar(agents, removed.Avatar)
	}
	w.WriteHeader(http.StatusNoContent)
}

// getChatConfig：`config.json` 的 chat 段（不含密钥 —— 密钥在 providers.json 里）。
func (s *Server) getChatConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadConfig(s.paths) // 每次现读：文件缺失 ⇒ 默认值
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg.Chat)
}

// putChatConfig：**整段替换** chat（没给的字段取缺省）；server / defaults 原样保留。
func (s *Server) putChatConfig(w http.ResponseWriter, r *http.Request) {
	var chat config.ChatConfig
	if !decodeJSON(w, r, &chat) {
		return
	}
	config.ConfigWrites.Lock()
	defer config.ConfigWrites.Unlock()
	cfg, err := config.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	cfg.Chat = chat
	cfg.ApplyDefaults()
	if err := config.SaveJSON(s.paths.Config("config.json"), cfg); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg.Chat)
}

// getDefaults：新建会话的缺省三件（provider / model / agent）—— 只读。
func (s *Server) getDefaults(w http.ResponseWriter, r *http.Request) {
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	cfg, err := config.LoadConfig(s.paths) // 每次现读：文件缺失 ⇒ 默认值
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	agents, ok := s.requireAgents(w)
	if !ok {
		return
	}
	cfg.Defaults.Agent = config.EffectiveDefaultAgent(agents, cfg)
	writeJSON(w, http.StatusOK, cfg.Defaults)
}

// putDefaults：改缺省三件 —— 三格各改各的（nil = 不动；"" = 清回内置缺省）。
// 整段替换另有 `PUT /config/chat` 管 chat 段 —— 两段各改各的，别混。
func (s *Server) putDefaults(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider *string `json:"provider"`
		Model    *string `json:"model"`
		Agent    *string `json:"agent"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	config.ConfigWrites.Lock()
	defer config.ConfigWrites.Unlock()
	cfg, err := config.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	agents, ok := s.requireAgents(w)
	if !ok {
		return
	}
	previous := agents
	legacy := cfg.Defaults.Agent != ""
	if req.Provider != nil {
		cfg.Defaults.Provider = *req.Provider
	}
	if req.Model != nil {
		cfg.Defaults.Model = *req.Model
	}
	if req.Agent != nil {
		agentID := strings.TrimSpace(*req.Agent)
		if agentID == "" {
			agentID = config.DefaultAgentID
		}
		if _, found := agents.Resolve(agentID); !found {
			writeError(w, http.StatusBadRequest, "invalid", "默认智能体不存在："+agentID)
			return
		}
		if agents.IsAgentHidden(agentID) {
			writeError(w, http.StatusBadRequest, "invalid", "默认智能体已隐藏，请先在智能体设置中启用")
			return
		}
		agents.DefaultAgent = agentID
		if err := s.persistAgents(agents); err != nil {
			writeStoreError(w, err)
			return
		}
		cfg.Defaults.Agent = ""
	}
	cfg.ApplyDefaults()
	if req.Provider != nil || req.Model != nil || req.Agent != nil && legacy {
		if err := config.SaveJSON(s.paths.Config("config.json"), cfg); err != nil {
			if req.Agent != nil {
				err = errors.Join(err, s.persistAgents(previous))
			}
			writeStoreError(w, err)
			return
		}
	}
	if req.Agent != nil {
		s.live.PublishAgentsChanged()
	}
	cfg.Defaults.Agent = config.EffectiveDefaultAgent(agents, cfg)
	writeJSON(w, http.StatusOK, cfg.Defaults)
}
