package config

import "testing"

func TestAgentAvatarValidation(t *testing.T) {
	valid := []AgentAvatar{
		{Kind: AgentAvatarEmoji, Emoji: "🧮"},
		{Kind: AgentAvatarEmoji, Emoji: "👨‍👩‍👧"},
		{Kind: AgentAvatarEmoji, Emoji: "👍🏽"},
		{Kind: AgentAvatarImage, ImageID: "01a27587-0917-7d09-961c-d0388a3388a8"},
	}
	for _, avatar := range valid {
		if err := avatar.Validate(); err != nil {
			t.Fatalf("合法头像被拒：%+v：%v", avatar, err)
		}
	}
	invalid := []AgentAvatar{
		{},
		{Kind: AgentAvatarEmoji},
		{Kind: AgentAvatarEmoji, Emoji: "ab"},
		{Kind: AgentAvatarEmoji, Emoji: "🧮🔍"},
		{Kind: AgentAvatarEmoji, Emoji: "🧮", ImageID: "01234567"},
		{Kind: AgentAvatarImage},
		{Kind: AgentAvatarImage, ImageID: "../escape"},
		{Kind: AgentAvatarImage, ImageID: "short"},
		{Kind: AgentAvatarImage, ImageID: "01234567", Emoji: "🧮"},
		{Kind: "other", Emoji: "🧮"},
	}
	for _, avatar := range invalid {
		if err := avatar.Validate(); err == nil {
			t.Fatalf("非法头像未报错：%+v", avatar)
		}
	}
}
