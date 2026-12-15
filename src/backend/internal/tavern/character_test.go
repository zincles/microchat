package tavern

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestParseCharacterCardJSONV1(t *testing.T) {
	raw := []byte(`{
		"name": "老船长",
		"description": "一位在风暴里航行了三十年的船长。",
		"personality": "沉默、谨慎",
		"scenario": "暴风雨前的港口",
		"first_mes": "上船吧，别站在雨里。",
		"mes_example": "<START>\n{{user}}: 还有多久？\n{{char}}: 等风停。",
		"creatorcomment": "适合慢热航海故事",
		"tags": ["航海", "剧情"]
	}`)
	card, err := ParseCharacterCard(raw)
	if err != nil {
		t.Fatal(err)
	}
	if card.Name != "老船长" || card.FirstMessage != "上船吧，别站在雨里。" {
		t.Fatalf("字段映射不对：%+v", card)
	}
	if card.SourceFormat != "json" || card.AvatarDataURL != "" {
		t.Fatalf("来源 / 头像不对：%+v", card)
	}
	if !strings.Contains(card.SystemPrompt, "你将扮演「老船长」。") ||
		!strings.Contains(card.SystemPrompt, "## 角色设定") ||
		!strings.Contains(card.SystemPrompt, "## 性格") ||
		!strings.Contains(card.SystemPrompt, "## 场景") ||
		!strings.Contains(card.SystemPrompt, "## 对话示例") {
		t.Fatalf("系统提示词没有收齐角色定义：%q", card.SystemPrompt)
	}
	if !strings.Contains(card.Description, "适合慢热航海故事") {
		t.Fatalf("描述应优先用 creator_notes：%q", card.Description)
	}
	if len(card.Warnings) != 0 {
		t.Fatalf("没有忽略项时不该有警告：%v", card.Warnings)
	}
}

func TestParseCharacterCardJSONV2SkipsUnsupportedContent(t *testing.T) {
	raw := []byte(`{
		"spec": "chara_card_v2",
		"spec_version": "2.0",
		"data": {
			"name": "阿狸",
			"description": "酒馆里的狐狸。",
			"first_mes": "欢迎。",
			"creator_notes": "一张测试卡",
			"alternate_greetings": ["另一个开场", "", "第三个开场"],
			"group_only_greetings": ["群聊开场"],
			"character_book": {"entries": [{"keys": ["酒馆"]}]},
			"assets": [{"type": "icon"}]
		}
	}`)
	card, err := ParseCharacterCard(raw)
	if err != nil {
		t.Fatal(err)
	}
	if card.Name != "阿狸" || card.Spec != "chara_card_v2" {
		t.Fatalf("V2 字段不对：%+v", card)
	}
	if len(card.AlternateGreetings) != 2 ||
		card.AlternateGreetings[0] != "另一个开场" ||
		card.AlternateGreetings[1] != "第三个开场" {
		t.Fatalf("备用开场白没有完整保留（空条目应跳过）：%v", card.AlternateGreetings)
	}
	if len(card.Warnings) != 3 {
		t.Fatalf("群聊 / 世界书 / 附加资源应各留一条警告，得到 %v", card.Warnings)
	}
	joined := strings.Join(card.Warnings, "\n")
	if !strings.Contains(joined, "角色世界书") ||
		!strings.Contains(joined, "群聊") || !strings.Contains(joined, "附加资源") {
		t.Fatalf("警告没有说清忽略了什么：%v", card.Warnings)
	}
	if strings.Contains(joined, "备用开场白") {
		t.Fatalf("备用开场白已导入，不该再警告：%v", card.Warnings)
	}
}

func TestParseCharacterCardPNGTakesAvatarAndMetadata(t *testing.T) {
	cardJSON := `{
		"spec": "chara_card_v2",
		"data": {
			"name": "雨宫",
			"description": "在雨中撑伞的人。",
			"first_mes": "你也没带伞？",
			"system_prompt": "保持第二人称叙事。"
		}
	}`
	raw := testPNGCard(t, "chara", base64.StdEncoding.EncodeToString([]byte(cardJSON)))
	card, err := ParseCharacterCard(raw)
	if err != nil {
		t.Fatal(err)
	}
	if card.SourceFormat != "png" || card.Name != "雨宫" {
		t.Fatalf("PNG 角色卡字段不对：%+v", card)
	}
	if !strings.HasPrefix(card.AvatarDataURL, "data:image/png;base64,") {
		t.Fatalf("PNG 角色卡没有带回头像：%q", card.AvatarDataURL)
	}
	avatar, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(card.AvatarDataURL, "data:image/png;base64,"))
	if err != nil || !bytes.Equal(avatar, raw) {
		t.Fatalf("头像不是原始 PNG 字节：%v", err)
	}
	if !strings.Contains(card.SystemPrompt, "保持第二人称叙事。") ||
		!strings.Contains(card.SystemPrompt, "## 角色设定") {
		t.Fatalf("PNG 角色卡提示词不对：%q", card.SystemPrompt)
	}
}

func TestParseCharacterCardRejectsBadInput(t *testing.T) {
	for _, raw := range [][]byte{
		nil,
		[]byte("not a card"),
		[]byte(`{"name":`),
		testPNGWithoutCardText(t),
	} {
		if _, err := ParseCharacterCard(raw); err == nil {
			t.Fatalf("坏输入应报错：%q", raw)
		}
	}
}

func TestParseCharacterCardMissingName(t *testing.T) {
	if _, err := ParseCharacterCard([]byte(`{"description":"没有名字"}`)); err == nil {
		t.Fatal("缺 name 应报错，别让导入生成无名 Agent")
	}
}

// testPNGCard 生成一张合法 PNG，并在 IEND 前插入一个 tEXt 块。
func testPNGCard(t *testing.T, keyword, text string) []byte {
	t.Helper()
	raw := testPNGWithoutCardText(t)
	chunk := testPNGChunk("tEXt", append(append([]byte(keyword), 0), []byte(text)...))
	insertAt := len(raw) - 12 // IEND 固定 12 字节
	out := make([]byte, 0, len(raw)+len(chunk))
	out = append(out, raw[:insertAt]...)
	out = append(out, chunk...)
	out = append(out, raw[insertAt:]...)
	return out
}

func testPNGWithoutCardText(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testPNGChunk(kind string, data []byte) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(data)))
	buf.WriteString(kind)
	buf.Write(data)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte(kind))
	_, _ = crc.Write(data)
	_ = binary.Write(&buf, binary.BigEndian, crc.Sum32())
	return buf.Bytes()
}
