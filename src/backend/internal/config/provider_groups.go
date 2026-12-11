package config

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// ProviderGroup 只记录渠道在界面上的归属。
type ProviderGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (c ProvidersConfig) ProviderGroup(id string) *ProviderGroup {
	if id != "" {
		for i := range c.Groups {
			if c.Groups[i].ID == id {
				return &c.Groups[i]
			}
		}
	}
	return nil
}

func (c ProvidersConfig) ValidateProviderGroups() error {
	ids := make(map[string]bool, len(c.Groups))
	for i, group := range c.Groups {
		if strings.TrimSpace(group.ID) == "" || ids[group.ID] {
			return fmt.Errorf("渠道组标识为空或重复：%q", group.ID)
		}
		name := strings.TrimSpace(group.Name)
		if name == "" || utf8.RuneCountInString(name) > 64 {
			return fmt.Errorf("渠道组名称须为 1 至 64 个字符")
		}
		for _, previous := range c.Groups[:i] {
			if strings.EqualFold(strings.TrimSpace(previous.Name), name) {
				return fmt.Errorf("已存在同名渠道组 %q", name)
			}
		}
		ids[group.ID] = true
	}
	for _, provider := range c.Providers {
		if provider.GroupID != "" && !ids[provider.GroupID] {
			return fmt.Errorf("渠道 %q 引用的渠道组 %q 不存在", provider.ID, provider.GroupID)
		}
	}
	return nil
}
