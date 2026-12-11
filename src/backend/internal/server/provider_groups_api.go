package server

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"microchat/internal/config"
)

func (s *Server) listProviderGroups(w http.ResponseWriter, _ *http.Request) {
	configs, err := config.LoadProviders(s.paths)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	groups := configs.Groups
	if groups == nil {
		groups = []config.ProviderGroup{}
	}
	writeJSON(w, http.StatusOK, groups)
}

func (s *Server) saveProviderGroup(w http.ResponseWriter, r *http.Request) {
	var req *struct {
		Name        *string   `json:"name"`
		ProviderIDs *[]string `json:"provider_ids"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || req == nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid", "渠道组请求仅接受名称和渠道列表")
		return
	}

	config.ProviderWrites.Lock()
	defer config.ProviderWrites.Unlock()
	configs, err := config.LoadProviders(s.paths)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	id := r.PathValue("group_id")
	status := http.StatusOK
	if id == "" {
		id = uuid.NewString()
		configs.Groups = append(configs.Groups, config.ProviderGroup{ID: id})
		status = http.StatusCreated
	}
	group := configs.ProviderGroup(id)
	if group == nil {
		writeError(w, http.StatusNotFound, "not_found", "渠道组不存在")
		return
	}
	if req.Name != nil {
		group.Name = strings.TrimSpace(*req.Name)
	}
	if req.ProviderIDs != nil {
		pending := make(map[string]struct{}, len(*req.ProviderIDs))
		for _, member := range *req.ProviderIDs {
			if _, duplicate := pending[member]; duplicate {
				writeError(w, http.StatusUnprocessableEntity, "invalid", "渠道重复："+member)
				return
			}
			pending[member] = struct{}{}
		}
		for i := range configs.Providers {
			provider := &configs.Providers[i]
			if _, selected := pending[provider.ID]; selected {
				provider.GroupID = id
				delete(pending, provider.ID)
			} else if provider.GroupID == id {
				provider.GroupID = ""
			}
		}
		for missing := range pending {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "渠道不存在："+missing)
			return
		}
	}
	if err := configs.ValidateProviderGroups(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	if err := s.saveProviders(configs); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, status, group)
}

func (s *Server) deleteProviderGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("group_id")
	config.ProviderWrites.Lock()
	defer config.ProviderWrites.Unlock()
	configs, err := config.LoadProviders(s.paths)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	index := slices.IndexFunc(configs.Groups, func(group config.ProviderGroup) bool { return group.ID == id })
	if index < 0 {
		writeError(w, http.StatusNotFound, "not_found", "渠道组不存在")
		return
	}
	configs.Groups = slices.Delete(configs.Groups, index, index+1)
	for i := range configs.Providers {
		if configs.Providers[i].GroupID == id {
			configs.Providers[i].GroupID = ""
		}
	}
	if err := s.saveProviders(configs); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
