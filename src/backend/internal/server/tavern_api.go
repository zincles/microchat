package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"microchat/internal/config"
	"microchat/internal/tavern"
)

// 酒馆原始预设：**只存原始字节**，导出时逐字节原样写出；这里绝不 json.Unmarshal 回写。
// 角色卡不落这张表：解析见 previewTavernCharacter，真正的 Agent 由前端调 POST /agents 创建。
const maxTavernPresetBytes = 32 << 20 // 32MB（常见 ST 预设 1.5MB）

func (s *Server) listTavernPresets(w http.ResponseWriter, _ *http.Request) {
	list, err := s.store.ListTavernPresets()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// previewTavernCharacter：角色卡只读解析（PNG / JSON），**不落库、不建 Agent**。
// 真正的导入走现有 `POST /agents`，头像由前端裁成 256px WebP 后随 `avatar.image_data` 提交。
func (s *Server) previewTavernCharacter(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxTavernPresetBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "读上传内容失败："+err.Error())
		return
	}
	if len(body) == 0 {
		writeError(w, http.StatusBadRequest, "invalid", "角色卡内容为空")
		return
	}
	if len(body) > maxTavernPresetBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "invalid", "角色卡文件太大（上限 32MB）")
		return
	}
	card, err := tavern.ParseCharacterCard(body)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, card)
}

func (s *Server) createTavernPreset(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxTavernPresetBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "读上传内容失败："+err.Error())
		return
	}
	if len(body) == 0 {
		writeError(w, http.StatusBadRequest, "invalid", "上传内容为空")
		return
	}
	if len(body) > maxTavernPresetBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "invalid", "预设文件太大（上限 32MB）")
		return
	}
	// 校验 JSON 但不重写：BOM 允许（有些导出工具会加），原始字节照存。
	check := bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF})
	if !json.Valid(check) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "不是合法 JSON；原始字节未保存")
		return
	}
	filename := strings.TrimSpace(r.URL.Query().Get("name"))
	if filename == "" {
		filename = "preset.json"
	}
	// 路径分隔符不进屋（只是显示名）；保留中文/空格/版本号。
	filename = path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if filename == "." || filename == "/" {
		filename = "preset.json"
	}
	if utf8Len := len([]rune(filename)); utf8Len > 200 {
		filename = string([]rune(filename)[:200])
	}
	preset, err := s.store.CreateTavernPreset(filename, body)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, preset)
}

func (s *Server) getTavernPreset(w http.ResponseWriter, r *http.Request) {
	preset, data, err := s.store.GetTavernPreset(r.PathValue("preset_id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if preset == nil {
		writeError(w, http.StatusNotFound, "not_found", "没有这个酒馆预设")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": preset.Filename}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// deleteTavernPreset：删原始预设。
//
// 2026-11-11 用户定：从有效内容导入的提示词片段带 `preset_id` 来源；删预设时**提醒并可选**
// 一并删除它们。`?segments=delete` 才删段，`?segments=keep` 明确保留；不带参数且有导入段
// ⇒ 409（客户端先问用户，别让服务端替人做不可逆决定）。
// 段还被 Agent / 能力引用 ⇒ 拒绝 —— 删预设不该顺手改别人的人格。
func (s *Server) deleteTavernPreset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("preset_id")
	config.AgentWrites.Lock()
	defer config.AgentWrites.Unlock()
	// 先确认预设真的在：不存在的 id 不该因为遗留的 preset_id 引用而顺手删掉别的数据。
	preset, _, err := s.store.GetTavernPreset(id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if preset == nil {
		writeError(w, http.StatusNotFound, "not_found", "没有这个酒馆预设")
		return
	}
	agents, loaded := s.requireAgents(w)
	if !loaded {
		return
	}
	// Agent 绑定的是原始 preset id：删掉会让它静默回落 Agent 提示词 —— 先列出引用者，拒绝。
	for _, agent := range agents.Effective() {
		if agent.PresetID == id {
			writeError(w, http.StatusBadRequest, "invalid", "这个预设还被 Agent 引用："+agent.Name)
			return
		}
	}
	imported := make([]string, 0)
	for _, segment := range agents.Segments {
		if segment.Imported && segment.PresetID == id {
			imported = append(imported, segment.ID)
		}
	}
	mode := strings.TrimSpace(r.URL.Query().Get("segments"))
	var original *config.AgentsConfig
	if len(imported) > 0 {
		switch mode {
		case "":
			writeError(w, http.StatusConflict, "conflict",
				"这个预设导入了 "+strconv.Itoa(len(imported))+" 个提示词片段；用 ?segments=delete 一并删除，或 ?segments=keep 保留")
			return
		case "delete":
			if users := agents.SegmentUsers(imported); len(users) > 0 {
				writeError(w, http.StatusBadRequest, "invalid",
					"导入的提示词片段还被 Agent 引用（"+strings.Join(users, "、")+"）—— 先摘引用再删")
				return
			}
			keep := make([]config.Segment, 0, len(agents.Segments))
			drop := make(map[string]bool, len(imported))
			for _, sid := range imported {
				drop[sid] = true
			}
			for _, segment := range agents.Segments {
				if !drop[segment.ID] {
					keep = append(keep, segment)
				}
			}
			before := agents
			agents.Segments = keep
			if err := s.persistAgents(agents); err != nil {
				writeStoreError(w, err)
				return
			}
			original = &before
		case "keep":
			// 保留片段；PresetID/PresetName 是来源快照，留着仍能说清从哪来。
		default:
			writeError(w, http.StatusBadRequest, "invalid", "segments 只能是 delete 或 keep")
			return
		}
	}
	ok, err := s.store.DeleteTavernPreset(id)
	// 文件和 SQLite 分开提交。数据库删除失败时，在释放写锁前恢复原有的段。
	if (err != nil || !ok) && original != nil {
		if restoreErr := s.persistAgents(*original); restoreErr != nil {
			writeStoreError(w, errors.Join(err, fmt.Errorf("恢复提示词片段失败：%w", restoreErr)))
			return
		}
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "没有这个酒馆预设")
		return
	}
	if original != nil {
		s.live.PublishAgentsChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}
