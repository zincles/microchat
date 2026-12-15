package tavern

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// CharacterCard 是角色卡解析后的最小可导入形状。
//
// 解析**只读**：不改写上传的原始字节，也不落库。真正的 Agent 创建仍走
// `POST /api/v1/agents`，这里只把 ST 的字段整理成人能看懂、能编辑的几格。
type CharacterCard struct {
	Name               string   `json:"name"`
	Description        string   `json:"description,omitempty"`
	SystemPrompt       string   `json:"system_prompt"`
	FirstMessage       string   `json:"first_message,omitempty"`
	AlternateGreetings []string `json:"alternate_greetings,omitempty"`
	AvatarDataURL      string   `json:"avatar_data_url,omitempty"`
	SourceFormat       string   `json:"source_format"`
	Spec               string   `json:"spec,omitempty"`
	Warnings           []string `json:"warnings,omitempty"`
}

const maxCharacterCardBytes = 32 << 20 // 与原始预设同一上限；PNG 卡常带图，给足空间

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// ParseCharacterCard 支持两类 SillyTavern 常见导出：
//   - PNG：读取 tEXt / zTXt / iTXt 里的 chara / ccv3 元数据；PNG 本身就是头像；
//   - JSON：V1 根字段或 V2/V3 的 data 字段。
//
// V2 `data` 优先，V1 根字段兜底。备用开场白、角色书等首版不导入的字段
// 会写进 Warnings —— 不静默吞掉。
func ParseCharacterCard(raw []byte) (CharacterCard, error) {
	if len(raw) == 0 {
		return CharacterCard{}, errors.New("角色卡内容为空")
	}
	if len(raw) > maxCharacterCardBytes {
		return CharacterCard{}, fmt.Errorf("角色卡文件太大（上限 %dMB）", maxCharacterCardBytes>>20)
	}
	if bytes.HasPrefix(raw, pngSignature) {
		return parsePNGCharacter(raw)
	}
	body := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if !json.Valid(body) {
		return CharacterCard{}, errors.New("不是 PNG 或 JSON 角色卡")
	}
	return parseJSONCharacter(body, "json")
}

func parsePNGCharacter(raw []byte) (CharacterCard, error) {
	chunks, err := pngTextChunks(raw)
	if err != nil {
		return CharacterCard{}, err
	}
	var payload []byte
	var metadataKey string
	for _, key := range []string{"ccv3", "chara", "card"} {
		if value, ok := chunks[key]; ok && len(bytes.TrimSpace(value)) > 0 {
			payload = value
			metadataKey = key
			break
		}
	}
	if payload == nil {
		return CharacterCard{}, errors.New("PNG 中没有 chara 或 ccv3 角色卡元数据")
	}
	decoded, err := decodeCardPayload(payload)
	if err != nil {
		return CharacterCard{}, fmt.Errorf("PNG %s 元数据解码失败：%w", metadataKey, err)
	}
	card, err := parseJSONCharacter(decoded, "png")
	if err != nil {
		return CharacterCard{}, fmt.Errorf("PNG %s 元数据不是有效角色卡：%w", metadataKey, err)
	}
	card.AvatarDataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	return card, nil
}

func decodeCardPayload(payload []byte) ([]byte, error) {
	text := strings.TrimSpace(string(payload))
	if strings.HasPrefix(text, "{") {
		return []byte(text), nil
	}
	// 有些导出工具会在 base64 里折行；空白不属于数据。
	text = strings.Join(strings.Fields(text), "")
	for _, encoding := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if decoded, err := encoding.DecodeString(text); err == nil && len(decoded) > 0 {
			return decoded, nil
		}
	}
	return nil, errors.New("元数据不是 base64 或 JSON")
}

func parseJSONCharacter(raw []byte, format string) (CharacterCard, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return CharacterCard{}, err
	}
	source := root
	if data, ok := root["data"].(map[string]any); ok {
		source = data
	}
	name := firstStringFrom(source, root, "name", "char_name")
	if name == "" {
		return CharacterCard{}, errors.New("角色卡缺少 name")
	}

	fields := cardFields{
		description:        firstStringFrom(source, root, "description"),
		personality:        firstStringFrom(source, root, "personality"),
		scenario:           firstStringFrom(source, root, "scenario"),
		firstMessage:       firstStringFrom(source, root, "first_mes", "first_message"),
		mesExample:         firstStringFrom(source, root, "mes_example", "example_dialogue"),
		creatorNotes:       firstStringFrom(source, root, "creator_notes", "creatorcomment"),
		systemPrompt:       firstStringFrom(source, root, "system_prompt"),
		postHistory:        firstStringFrom(source, root, "post_history_instructions"),
		creator:            firstStringFrom(source, root, "creator"),
		characterVer:       firstStringFrom(source, root, "character_version"),
		alternateGreetings: firstStringListFrom(source, root, "alternate_greetings"),
		groupOnlyCount:     countNonEmptyStrings(source["group_only_greetings"]),
		hasCharacterBook:   nonEmptyObject(source["character_book"]),
		hasAssets:          nonEmptyObject(source["assets"]),
	}
	description := strings.TrimSpace(fields.creatorNotes)
	if description == "" {
		description = joinTags(source["tags"])
	}
	if description == "" {
		description = "从酒馆角色卡导入"
	}
	if fields.creator != "" || fields.characterVer != "" {
		meta := make([]string, 0, 2)
		if fields.creator != "" {
			meta = append(meta, "作者："+fields.creator)
		}
		if fields.characterVer != "" {
			meta = append(meta, "版本："+fields.characterVer)
		}
		description = strings.TrimSpace(description + " · " + strings.Join(meta, " · "))
	}

	card := CharacterCard{
		Name:               name,
		Description:        description,
		SystemPrompt:       buildCharacterPrompt(name, fields),
		FirstMessage:       fields.firstMessage,
		AlternateGreetings: fields.alternateGreetings,
		SourceFormat:       format,
		Spec:               firstStringFrom(source, root, "spec"),
	}
	if fields.groupOnlyCount > 0 {
		card.Warnings = append(card.Warnings,
			fmt.Sprintf("仅群聊开场白暂不支持，已忽略 %d 条", fields.groupOnlyCount))
	}
	if fields.hasCharacterBook {
		card.Warnings = append(card.Warnings, "角色世界书暂不支持，已忽略")
	}
	if fields.hasAssets {
		card.Warnings = append(card.Warnings, "角色卡附加资源暂不支持，已忽略")
	}
	return card, nil
}

type cardFields struct {
	description        string
	personality        string
	scenario           string
	firstMessage       string
	mesExample         string
	creatorNotes       string
	systemPrompt       string
	postHistory        string
	creator            string
	characterVer       string
	alternateGreetings []string
	groupOnlyCount     int
	hasCharacterBook   bool
	hasAssets          bool
}

// buildCharacterPrompt 把 ST 分散在几个字段里的角色定义收进 Agent 的 base prompt。
// 标题用 Markdown，空字段整段跳过；card.system_prompt 非空时放在最前，保持“覆盖
// 主提示词”的原意。`{{user}}` / `{{char}}` 不在这里展开 —— 后端的只读宏会在出站时处理。
func buildCharacterPrompt(name string, fields cardFields) string {
	parts := make([]string, 0, 7)
	if value := strings.TrimSpace(fields.systemPrompt); value != "" {
		parts = append(parts, value)
	}
	parts = append(parts, fmt.Sprintf("你将扮演「%s」。", name))
	for _, section := range []struct {
		title string
		value string
	}{
		{"角色设定", fields.description},
		{"性格", fields.personality},
		{"场景", fields.scenario},
		{"对话示例", fields.mesExample},
		{"历史后指令", fields.postHistory},
	} {
		if value := strings.TrimSpace(section.value); value != "" {
			parts = append(parts, "## "+section.title+"\n"+value)
		}
	}
	return strings.Join(parts, "\n\n")
}

func firstStringFrom(primary, fallback map[string]any, keys ...string) string {
	for _, values := range []map[string]any{primary, fallback} {
		for _, key := range keys {
			if value, ok := values[key].(string); ok {
				if trimmed := strings.TrimSpace(value); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func firstStringListFrom(primary, fallback map[string]any, key string) []string {
	for _, values := range []map[string]any{primary, fallback} {
		if list := stringList(values[key]); len(list) > 0 {
			return list
		}
	}
	return nil
}

func stringList(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			if trimmed := strings.TrimSpace(text); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

func countNonEmptyStrings(value any) int {
	items, ok := value.([]any)
	if !ok {
		return 0
	}
	count := 0
	for _, item := range items {
		if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
			count++
		}
	}
	return count
}

func joinTags(value any) string {
	items, ok := value.([]any)
	if !ok {
		return ""
	}
	tags := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			if trimmed := strings.TrimSpace(text); trimmed != "" {
				tags = append(tags, trimmed)
			}
		}
	}
	return strings.Join(tags, "、")
}

func nonEmptyObject(value any) bool {
	switch item := value.(type) {
	case map[string]any:
		return len(item) > 0
	case []any:
		return len(item) > 0
	default:
		return false
	}
}

// pngTextChunks 读取 PNG 的文本块；角色卡常见的是 tEXt[keyword=chara]，
// 也兼容 zTXt / iTXt。CRC 不在这里校验（图片能否显示由浏览器决定），
// 但长度越界会直接报错，避免把截断文件读成合法元数据。
func pngTextChunks(raw []byte) (map[string][]byte, error) {
	if len(raw) < len(pngSignature) || !bytes.Equal(raw[:len(pngSignature)], pngSignature) {
		return nil, errors.New("不是 PNG 文件")
	}
	out := make(map[string][]byte)
	for offset := len(pngSignature); offset+12 <= len(raw); {
		length := int(binary.BigEndian.Uint32(raw[offset : offset+4]))
		if length < 0 || offset+12+length > len(raw) {
			return nil, errors.New("PNG 数据被截断")
		}
		kind := string(raw[offset+4 : offset+8])
		data := raw[offset+8 : offset+8+length]
		switch kind {
		case "tEXt":
			if key, text, ok := bytes.Cut(data, []byte{0}); ok {
				out[string(key)] = append([]byte(nil), text...)
			}
		case "zTXt":
			key, rest, ok := bytes.Cut(data, []byte{0})
			if !ok || len(rest) < 1 || rest[0] != 0 {
				break
			}
			text, err := inflateText(rest[1:])
			if err != nil {
				return nil, fmt.Errorf("PNG zTXt %q 解压失败：%w", key, err)
			}
			out[string(key)] = text
		case "iTXt":
			key, rest, ok := bytes.Cut(data, []byte{0})
			if !ok || len(rest) < 2 {
				break
			}
			flag, method := rest[0], rest[1]
			rest = rest[2:]
			if _, rest, ok = bytes.Cut(rest, []byte{0}); !ok { // language tag
				break
			}
			if _, text, ok := bytes.Cut(rest, []byte{0}); ok { // translated keyword
				if flag == 1 {
					if method != 0 {
						return nil, fmt.Errorf("PNG iTXt %q 使用了不支持的压缩方法 %d", key, method)
					}
					inflated, err := inflateText(text)
					if err != nil {
						return nil, fmt.Errorf("PNG iTXt %q 解压失败：%w", key, err)
					}
					text = inflated
				}
				out[string(key)] = append([]byte(nil), text...)
			}
		}
		offset += 12 + length
		if kind == "IEND" {
			break
		}
	}
	return out, nil
}

func inflateText(data []byte) ([]byte, error) {
	reader, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	// 角色卡元数据通常只有几 KB；给足上限但不接受 zlib 炸弹。
	const maxInflated = 8 << 20
	text, err := io.ReadAll(io.LimitReader(reader, maxInflated+1))
	if err != nil {
		return nil, err
	}
	if len(text) > maxInflated {
		return nil, errors.New("解压后超过 8MB")
	}
	return text, nil
}
