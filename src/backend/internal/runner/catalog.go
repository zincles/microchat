package runner

import (
	"slices"
	"time"
)

const (
	CatalogKeyHeader = "X-MicroChat-Runner-Key"
	CatalogLimit     = 4 << 20
)

type Agent struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Status   string    `json:"status"`
	Sessions []Session `json:"sessions,omitzero"`
}

type Session struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// ValidCatalog 校验目录快照，避免把尚未上报与已确认的空目录混在一起。
func ValidCatalog(agents []Agent) bool {
	if agents == nil || len(agents) > 32 {
		return false
	}
	seenAgents := make(map[string]struct{}, len(agents))
	count := 0
	for _, a := range agents {
		if !validLabel(a.ID, 64) || !validLabel(a.Name, 80) {
			return false
		}
		if _, ok := seenAgents[a.ID]; ok {
			return false
		}
		seenAgents[a.ID] = struct{}{}
		switch a.Status {
		case "ready":
			if a.Sessions == nil {
				return false
			}
		case "not_shared", "unavailable":
			if a.Sessions != nil {
				return false
			}
		default:
			return false
		}
		count += len(a.Sessions)
		if count > 1000 {
			return false
		}
		seenSessions := make(map[string]struct{}, len(a.Sessions))
		for _, s := range a.Sessions {
			if !validLabel(s.ID, 128) || (s.Title != "" && !validLabel(s.Title, 512)) {
				return false
			}
			if s.UpdatedAt != "" {
				if _, err := time.Parse(time.RFC3339Nano, s.UpdatedAt); err != nil {
					return false
				}
			}
			if _, ok := seenSessions[s.ID]; ok {
				return false
			}
			seenSessions[s.ID] = struct{}{}
		}
	}
	return true
}

func EqualCatalog(a, b []Agent) bool {
	return (a == nil) == (b == nil) && slices.EqualFunc(a, b, func(a, b Agent) bool {
		return a.ID == b.ID && a.Name == b.Name && a.Status == b.Status && slices.Equal(a.Sessions, b.Sessions)
	})
}
