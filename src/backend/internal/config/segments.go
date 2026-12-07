package config

import (
	"fmt"
	"iter"
	"slices"
	"strings"
)

const (
	segmentReferenceSystem       = "系统提示词"
	segmentReferenceLatestPrompt = "最新用户消息"
)

// SegmentReferences 按系统提示词、最新用户消息、能力 ID 排序遍历各处引用。
// 切片沿用原来的底层数组，可就地替换其中的段 ID。
func (a Agent) SegmentReferences() iter.Seq2[string, []string] {
	return func(yield func(string, []string) bool) {
		if !yield(segmentReferenceSystem, a.Segments) || !yield(segmentReferenceLatestPrompt, a.LatestPromptSegments) {
			return
		}
		ids := make([]string, 0, len(a.Abilities))
		for id := range a.Abilities {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			if !yield(fmt.Sprintf("能力 %q", id), a.Abilities[id].Segments) {
				return
			}
		}
	}
}

// SegmentByID 按 ID 找段，内置段优先。
func (c AgentsConfig) SegmentByID(id string) (Segment, bool) {
	if segment, ok := BuiltinSegmentByID(id); ok {
		return segment, true
	}
	for i := range c.Segments {
		if c.Segments[i].ID == id {
			return c.Segments[i], true
		}
	}
	return Segment{}, false
}

// ValidateSegments 校验段库及所有引用，写入和读取采用相同规则。
func (c AgentsConfig) ValidateSegments() error {
	seen := make(map[string]bool, len(c.Segments))
	for _, segment := range c.Segments {
		id := strings.TrimSpace(segment.ID)
		if id == "" {
			return fmt.Errorf("提示词段有空 id")
		}
		if id != segment.ID {
			return fmt.Errorf("提示词段 id 首尾不能有空白：%q", segment.ID)
		}
		if _, builtin := BuiltinSegmentByID(id); builtin {
			return fmt.Errorf("提示词段 id 与内置段撞名：%s（内置只读，换个 id）", id)
		}
		if seen[id] {
			return fmt.Errorf("提示词段 id 重复：%s", id)
		}
		seen[id] = true
	}
	for _, agent := range c.Agents {
		for position, refs := range agent.SegmentReferences() {
			if position == segmentReferenceLatestPrompt && agent.Kind == "flow" && len(refs) != 0 {
				return fmt.Errorf("FlowAgent %q 不能配置仅用于最新用户消息的提示词段", agent.ID)
			}
			for _, ref := range refs {
				if seen[ref] {
					continue
				}
				if _, builtin := BuiltinSegmentByID(ref); builtin {
					continue
				}
				switch position {
				case segmentReferenceSystem:
					return fmt.Errorf("agent %q 引用了不存在的提示词段：%s", agent.ID, ref)
				case segmentReferenceLatestPrompt:
					return fmt.Errorf("agent %q 的最新用户消息引用了不存在的提示词段：%s", agent.ID, ref)
				default:
					return fmt.Errorf("agent %q 的%s 引用了不存在的提示词段：%s", agent.ID, position, ref)
				}
			}
		}
	}
	return nil
}

// SegmentUsers 按 Agent 顺序返回引用任一指定段的名称，空名称用 ID，重复名称只保留一次。
func (c AgentsConfig) SegmentUsers(ids []string) []string {
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	users := []string{}
	seen := make(map[string]bool)
	for _, agent := range c.Agents {
		name := agent.Name
		if name == "" {
			name = agent.ID
		}
		if seen[name] {
			continue
		}
		for _, refs := range agent.SegmentReferences() {
			if slices.ContainsFunc(refs, func(ref string) bool { return wanted[ref] }) {
				seen[name] = true
				users = append(users, name)
				break
			}
		}
	}
	return users
}
