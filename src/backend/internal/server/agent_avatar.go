package server

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"microchat/internal/config"
	"microchat/internal/store"
)

// AgentAvatarReq：创建 / 修改智能体时携带的头像输入。
// `ImageData` 是前端刚裁好的 data URL；服务端把它写成不可变文件并换成 `ImageID` 返回。
// 更新时 `Avatar == nil` 不动，空对象（kind/emoji/image_id/image_data 全空）表示恢复首字。
type AgentAvatarReq struct {
	Kind      string `json:"kind"`
	Emoji     string `json:"emoji,omitempty"`
	ImageID   string `json:"image_id,omitempty"`
	ImageData string `json:"image_data,omitempty"`
}

const (
	maxAgentAvatarBytes   = 256 << 10
	maxAgentAvatarDataURL = 420 << 10
)

func (s *Server) applyAgentAvatar(input *AgentAvatarReq, current *config.AgentAvatar) (*config.AgentAvatar, string, error) {
	if input == nil {
		return current, "", nil
	}
	kind := strings.TrimSpace(input.Kind)
	emoji := strings.TrimSpace(input.Emoji)
	imageID := strings.TrimSpace(input.ImageID)
	dataURL := strings.TrimSpace(input.ImageData)
	if kind == "" && emoji == "" && imageID == "" && dataURL == "" {
		return nil, "", nil
	}
	switch kind {
	case config.AgentAvatarEmoji:
		if imageID != "" || dataURL != "" {
			return nil, "", store.InvalidError("emoji 头像不能同时带图片")
		}
		avatar := &config.AgentAvatar{Kind: config.AgentAvatarEmoji, Emoji: emoji}
		if err := avatar.Validate(); err != nil {
			return nil, "", store.InvalidError(err.Error())
		}
		return avatar, "", nil
	case config.AgentAvatarImage:
		if emoji != "" {
			return nil, "", store.InvalidError("图片头像不能同时带 emoji")
		}
		if dataURL != "" {
			raw, err := decodeAgentAvatarDataURL(dataURL)
			if err != nil {
				return nil, "", err
			}
			id := uuid.Must(uuid.NewV7()).String()
			if err := writeAgentAvatarFile(s.paths, id, raw); err != nil {
				return nil, "", err
			}
			return &config.AgentAvatar{Kind: config.AgentAvatarImage, ImageID: id}, id, nil
		}
		if !config.ValidAgentAvatarID(imageID) {
			return nil, "", store.InvalidError("图片头像缺少合法的 image_id")
		}
		if _, err := os.Stat(config.AgentAvatarPath(s.paths, imageID)); err != nil {
			return nil, "", store.InvalidError("头像图片不存在")
		}
		return &config.AgentAvatar{Kind: config.AgentAvatarImage, ImageID: imageID}, "", nil
	default:
		return nil, "", store.InvalidError("头像类型只能是 emoji 或 image")
	}
}

func decodeAgentAvatarDataURL(dataURL string) ([]byte, error) {
	if len(dataURL) > maxAgentAvatarDataURL {
		return nil, store.InvalidError("头像图片太大")
	}
	if !strings.HasPrefix(dataURL, "data:") {
		return nil, store.InvalidError("头像图片必须是 data URL")
	}
	comma := strings.IndexByte(dataURL, ',')
	if comma < 0 {
		return nil, store.InvalidError("头像图片 data URL 不完整")
	}
	header := dataURL[len("data:"):comma]
	if !strings.HasSuffix(header, ";base64") {
		return nil, store.InvalidError("头像图片必须是 base64 data URL")
	}
	mime := strings.TrimSuffix(header, ";base64")
	switch mime {
	case "image/png", "image/jpeg", "image/webp":
	default:
		return nil, store.InvalidError("头像图片只支持 PNG、JPEG 或 WebP")
	}
	raw, err := base64.StdEncoding.DecodeString(dataURL[comma+1:])
	if err != nil {
		return nil, store.InvalidError("头像图片 base64 解码失败")
	}
	if len(raw) == 0 || len(raw) > maxAgentAvatarBytes {
		return nil, store.InvalidError("头像图片大小必须在 256KB 以内")
	}
	if got := http.DetectContentType(raw); got != mime {
		return nil, store.InvalidError("头像图片内容与声明的类型不符")
	}
	return raw, nil
}

func writeAgentAvatarFile(paths config.Paths, id string, raw []byte) error {
	path := config.AgentAvatarPath(paths, id)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".avatar-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Server) removeAgentAvatarFile(id string) {
	if !config.ValidAgentAvatarID(id) {
		return
	}
	_ = os.Remove(config.AgentAvatarPath(s.paths, id))
}

func agentAvatarReferenced(agents config.AgentsConfig, imageID string) bool {
	for _, agent := range agents.Agents {
		if agent.Avatar != nil && agent.Avatar.Kind == config.AgentAvatarImage && agent.Avatar.ImageID == imageID {
			return true
		}
	}
	return false
}

// removeUnreferencedAgentAvatar：换头像 / 清除 / 删除智能体后清理旧图。
// 副本可以共用同一个 image_id；只要还有引用就保留文件，最后一个引用删掉时才删。
func (s *Server) removeUnreferencedAgentAvatar(agents config.AgentsConfig, avatar *config.AgentAvatar) {
	if avatar == nil || avatar.Kind != config.AgentAvatarImage || avatar.ImageID == "" {
		return
	}
	if agentAvatarReferenced(agents, avatar.ImageID) {
		return
	}
	s.removeAgentAvatarFile(avatar.ImageID)
}

func (s *Server) getAgentAvatar(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("avatar_id")
	if !config.ValidAgentAvatarID(id) {
		writeError(w, http.StatusNotFound, "not_found", "头像不存在")
		return
	}
	raw, err := os.ReadFile(config.AgentAvatarPath(s.paths, id))
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "not_found", "头像不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	mime := http.DetectContentType(raw)
	switch mime {
	case "image/png", "image/jpeg", "image/webp":
	default:
		writeError(w, http.StatusNotFound, "not_found", "头像文件不是图片")
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+id+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}
