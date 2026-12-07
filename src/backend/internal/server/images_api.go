package server

import (
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"microchat/internal/config"
	"microchat/internal/imagegen"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/store"
)

func (s *Server) listImages(w http.ResponseWriter, r *http.Request) {
	before, group := r.URL.Query().Get("before"), r.URL.Query().Get("group_id")
	if !validOptionalImageID(before) || !validOptionalImageID(group) {
		writeError(w, http.StatusBadRequest, "invalid", "图片游标或任务 ID 无效")
		return
	}
	page, err := s.images.List(r.Context(), before, group)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, page)
}

func validOptionalImageID(value string) bool {
	if value == "" {
		return true
	}
	id, err := uuid.Parse(value)
	return err == nil && id.Version() == 7 && id.String() == value
}

func (s *Server) createImage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
	var req imagegen.Request
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Provider = strings.TrimSpace(req.Provider)
	req.Model = strings.TrimSpace(req.Model)
	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.Provider == "" || req.Model == "" || req.Prompt == "" {
		missingField(w, "渠道、模型和提示词")
		return
	}
	if len(req.Model) > 256 || utf8.RuneCountInString(req.Prompt) > 32000 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "模型标识最多 256 字节，提示词最多 32000 字符")
		return
	}
	if !validOptionalImageID(req.SourceImageID) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "来源图片 ID 无效")
		return
	}
	if problem := imageOptionsProblem(&req.ImageOptions); problem != "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid", problem)
		return
	}

	cfg, ok, err := s.providerByID(req.Provider)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "渠道不存在")
		return
	}
	current, err := config.LoadConfig(s.paths)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	p := providers.FromConfig(current.WithIdentity(cfg))
	if err := p.CheckEnabled(); err != nil {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if !p.SupportsImageFamily(req.Family) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "所选渠道不支持这个生图模型系列")
		return
	}
	job, err := s.images.Start(r.Context(), p, req)
	if errors.Is(err, imagegen.ErrBusy) {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "来源图片不存在")
		return
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func imageOptionsProblem(opts *model.ImageOptions) string {
	switch opts.Quality {
	case "":
		opts.Quality = "auto"
	case "auto", "low", "medium", "high":
	default:
		return "图片画质无效"
	}
	switch opts.Family {
	case model.ImageFamilyGPT:
		if opts.AspectRatio != "" || opts.Resolution != "" {
			return "GPT Image 使用尺寸设置"
		}
		switch opts.Size {
		case "":
			opts.Size = "auto"
		case "auto", "1024x1024", "1536x1024", "1024x1536":
		default:
			return "GPT Image 尺寸无效"
		}
	case model.ImageFamilyGrok:
		if opts.Size != "" || opts.Quality == "high" {
			return "Grok Image 使用画幅和分辨率，画质可选自动、低或中"
		}
		switch opts.AspectRatio {
		case "":
			opts.AspectRatio = "auto"
		case "auto", "1:1", "3:4", "4:3", "9:16", "16:9", "2:3", "3:2", "9:19.5", "19.5:9", "9:20", "20:9", "1:2", "2:1", "21:9", "5:2":
		default:
			return "Grok Image 画幅无效"
		}
		switch opts.Resolution {
		case "":
			opts.Resolution = "1k"
		case "1k", "2k":
		default:
			return "Grok Image 分辨率无效"
		}
	default:
		return "请选择 GPT Image 或 Grok Image"
	}
	return ""
}

func (s *Server) getImageFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("image_id")
	contentType, file, err := s.store.GeneratedImageFile(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "图片不存在")
		return
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	if r.URL.Query().Get("download") == "1" {
		ext := strings.TrimPrefix(contentType, "image/")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": id + "." + ext}))
	}
	http.ServeContent(w, r, id, time.Time{}, file)
}

func (s *Server) deleteImage(w http.ResponseWriter, r *http.Request) {
	err := s.store.DeleteGeneratedImage(r.Context(), r.PathValue("image_id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "图片不存在")
		return
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
