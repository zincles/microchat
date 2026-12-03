package runner

import (
	"slices"
	"time"
)

const (
	CatalogKeyHeader = "X-MicroChat-Runner-Key"
	CatalogLimit     = 4 << 20
)

type Catalog struct {
	Agents              []Agent `json:"agents"`
	WorkspaceManagement bool    `json:"workspace_management,omitempty"`
	RemoteControl       bool    `json:"remote_control,omitempty"`
}

type Agent struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Status     string      `json:"status"`
	Workspaces []Workspace `json:"workspaces,omitzero"`
}

type Workspace struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Sessions []Session `json:"sessions"`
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
			if a.Workspaces == nil {
				return false
			}
		case "not_shared", "unavailable":
			if a.Workspaces != nil {
				return false
			}
		default:
			return false
		}
		seenWorkspaces := make(map[string]struct{}, len(a.Workspaces))
		for _, workspace := range a.Workspaces {
			if !validLabel(workspace.ID, 128) || !validLabel(workspace.Name, 255) || len(workspace.Sessions) > 50 {
				return false
			}
			if _, ok := seenWorkspaces[workspace.ID]; ok {
				return false
			}
			seenWorkspaces[workspace.ID] = struct{}{}
			if !validSessions(workspace.Sessions) {
				return false
			}
		}
	}
	return true
}

func validSessions(sessions []Session) bool {
	seen := make(map[string]struct{}, len(sessions))
	for _, s := range sessions {
		if !validLabel(s.ID, 128) || (s.Title != "" && !validLabel(s.Title, 512)) {
			return false
		}
		if s.UpdatedAt != "" {
			if _, err := time.Parse(time.RFC3339Nano, s.UpdatedAt); err != nil {
				return false
			}
		}
		if _, ok := seen[s.ID]; ok {
			return false
		}
		seen[s.ID] = struct{}{}
	}
	return true
}

func EqualCatalog(a, b []Agent) bool {
	return (a == nil) == (b == nil) && slices.EqualFunc(a, b, func(a, b Agent) bool {
		return a.ID == b.ID && a.Name == b.Name && a.Status == b.Status && slices.EqualFunc(a.Workspaces, b.Workspaces, func(a, b Workspace) bool {
			return a.ID == b.ID && a.Name == b.Name && (a.Sessions == nil) == (b.Sessions == nil) && slices.Equal(a.Sessions, b.Sessions)
		})
	})
}
