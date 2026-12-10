package server

import (
	"net/http"

	"microchat/internal/config"
	"microchat/internal/providers"
)

// getModelRules：`config.json` 的 model_define_rules 集合（纯数据，不含任何模型行）。
func (s *Server) getModelRules(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, modelRulesView(cfg))
}

// putModelRules：**整份替换**规则集合（空数组 = 清空）。
//
// 校验、读配置及落盘都在同一把配置写锁内；模型视图每次请求现读配置。
func (s *Server) putModelRules(w http.ResponseWriter, r *http.Request) {
	var req config.ModelRulesConfig
	if !decodeJSON(w, r, &req) {
		return
	}
	config.ConfigWrites.Lock()
	defer config.ConfigWrites.Unlock()
	if req.Rules == nil {
		req.Rules = []config.ModelDefineRule{}
	}
	if err := config.ValidateUserModelDefineRules(req.Rules); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	cfg, err := config.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	// nil = 没给这一格（老客户端）⇒ 保留现有停用列表；显式 [] = 全部启用。
	disabled := cfg.DisabledBuiltinModelRules
	if req.DisabledBuiltinModelRules != nil {
		disabled = req.DisabledBuiltinModelRules
	}
	if err := config.ValidateDisabledBuiltinModelRules(disabled); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	cfg.ModelDefineRules = req.Rules
	cfg.DisabledBuiltinModelRules = disabled
	if err := config.SaveJSON(s.paths.Config("config.json"), cfg); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, modelRulesView(cfg))
}

type modelRulesResponse struct {
	config.ModelRulesView
	ProtocolOptions []providers.ProtocolOption `json:"protocol_options"`
}

func modelRulesView(cfg config.Config) modelRulesResponse {
	options := make([]providers.ProtocolOption, 0, len(config.ModelRuleProtocols))
	for _, protocol := range config.ModelRuleProtocols {
		if option, ok := providers.ProtocolOptionOf(providers.Protocol(protocol)); ok {
			options = append(options, option)
		}
	}
	return modelRulesResponse{cfg.ModelRulesView(), options}
}
