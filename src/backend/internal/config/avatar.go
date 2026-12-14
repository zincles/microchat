package config

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// AgentAvatar：智能体头像。缺省（nil）⇒ 界面用名称首字；emoji / image 二选一。
//
// 图片本体不住 agents.json（与背景图同一个理由：BLOB 会让配置文件臃肿、也没法用
// `curl` 看）。`ImageID` 指向 data/agent-avatars/<id>.bin；ID 由服务端生成后不变，
// 所以前端可以把它当不可变资源缓存。
type AgentAvatar struct {
	Kind    string `json:"kind"`
	Emoji   string `json:"emoji,omitempty"`
	ImageID string `json:"image_id,omitempty"`
}

const (
	AgentAvatarEmoji = "emoji"
	AgentAvatarImage = "image"
)

var agentAvatarIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ValidAgentAvatarID：图片头像的 ID 只允许安全字符；路径由它拼出来。
func ValidAgentAvatarID(id string) bool { return agentAvatarIDPattern.MatchString(id) }

// AgentAvatarPath：图片头像的存放路径（读、写、删、服务都走这一处）。
func AgentAvatarPath(paths Paths, id string) string {
	return filepath.Join(paths.DataDir, "agent-avatars", id+".bin")
}

// Validate：头像只能是一种形态，值必须成对出现。
func (a AgentAvatar) Validate() error {
	switch a.Kind {
	case AgentAvatarEmoji:
		if a.ImageID != "" {
			return fmt.Errorf("emoji 头像不能同时带 image_id")
		}
		if !singleAvatarGlyph(a.Emoji) {
			return fmt.Errorf("emoji 头像必须是单个字符或 Emoji")
		}
	case AgentAvatarImage:
		if strings.TrimSpace(a.Emoji) != "" {
			return fmt.Errorf("图片头像不能同时带 emoji")
		}
		if !ValidAgentAvatarID(a.ImageID) {
			return fmt.Errorf("图片头像的 image_id 不合法")
		}
	default:
		return fmt.Errorf("头像类型只能是 emoji 或 image")
	}
	return nil
}

// singleAvatarGlyph：够用的单字素判断 —— 字母、汉字、单个 Emoji 都算，
// 但拒绝两个独立字符。常见 Emoji 序列（肤色、变体选择符、ZWJ 家庭、旗帜）
// 不会被拆成多个。
func singleAvatarGlyph(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	runes := []rune(value)
	if len(runes) == 0 || runes[len(runes)-1] == 0x200D {
		return false
	}
	starters := 0
	prevZWJ := false
	prevRegional := false
	for _, r := range runes {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
		if r == 0x200D {
			prevZWJ = true
			prevRegional = false
			continue
		}
		if avatarContinuation(r) {
			prevZWJ = false
			prevRegional = false
			continue
		}
		if prevZWJ {
			prevZWJ = false
			prevRegional = false
			continue
		}
		if isRegionalIndicator(r) && prevRegional {
			prevRegional = false
			continue
		}
		starters++
		if starters > 1 {
			return false
		}
		prevRegional = isRegionalIndicator(r)
	}
	return starters == 1
}

func avatarContinuation(r rune) bool {
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Mc, r) ||
		isVariationSelector(r) || isEmojiModifier(r) || isTagRune(r) || r == 0x20E3
}

func isVariationSelector(r rune) bool {
	return (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xE0100 && r <= 0xE01EF)
}

func isEmojiModifier(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

func isTagRune(r rune) bool { return r >= 0xE0020 && r <= 0xE007F }
