package config

import (
	"fmt"
	"regexp"
	"strings"
)

const SecurityFile = "security.json"

type SecuritySettings struct {
	Enabled      bool   `json:"enabled"`
	Entrance     string `json:"entrance"`
	Unauthorized string `json:"unauthorized"`
}

type SecurityConfig struct {
	SecuritySettings
	CookieKey string `json:"cookie_key"`
}

var entrancePattern = regexp.MustCompile(`^(/[A-Za-z0-9_-]+)+$`)

func (s SecuritySettings) Validate() error {
	first, _, _ := strings.Cut(strings.TrimPrefix(s.Entrance, "/"), "/")
	if len(s.Entrance) > 256 || !entrancePattern.MatchString(s.Entrance) ||
		first == "api" || first == "assets" || first == "fonts" || first == "model-icons" {
		return fmt.Errorf("安全入口须为独立的绝对路径，例如 /login；路径段只允许字母、数字、下划线和连字符")
	}
	switch s.Unauthorized {
	case "404", "403", "blackhole":
		return nil
	default:
		return fmt.Errorf("未授权访问响应须为 404、403 或黑洞")
	}
}

func LoadSecurity(paths Paths) (SecurityConfig, error) {
	cfg := SecurityConfig{SecuritySettings: SecuritySettings{Enabled: true, Entrance: "/login", Unauthorized: "blackhole"}}
	if err := loadJSON(paths.Config(SecurityFile), &cfg); err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}
