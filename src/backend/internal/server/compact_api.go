package server

import (
	"errors"
	"microchat/internal/compact"
	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/store"
	"net/http"
)

// ── 压缩：`POST /sessions/{session_id}/compact` ─────────────────────────────
//
// **受理与生成分开**（与一轮生成同一条脾气）：校验与挂号同步做完（错就当场回），
// 真调上游 + 落库在后台 ⇒ 成功回 **202** + 这一份状态；同一个会话同时只允许一次（在跑 ⇒ 409）。
// 跑完的结局落在 `GET /sessions/{session_id}/status` 的 `compact` 那一档里（同一份状态对象）。

// CompactReq：一次压缩要压哪儿 —— **两种给法二选一**（`blocks` 与 `begin_idx/end_idx` 不许同时给）。
//
// `begin_idx`/`end_idx` 是 **1-based 的消息序号**（与 `/messages?from_idx=&to_idx=` 同一套词）；
// 按区间来的话两端都得给。都不给 ⇒ 用 `config.json` 的 `chat.compact_blocks` 默认值。
type CompactReq struct {
	Blocks   *int `json:"blocks"`
	BeginIdx *int `json:"begin_idx"`
	EndIdx   *int `json:"end_idx"`
}

// compactSession：受理一次压缩（202 + `CompactStatus`）。
func (s *Server) compactSession(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req CompactReq
	if !decodeJSON(w, r, &req) {
		return
	}
	// 两种给法同时出现 ⇒ 说不清要压哪儿（**不猜**：猜错了压的是另一段，还不好发现）
	if req.Blocks != nil && (req.BeginIdx != nil || req.EndIdx != nil) {
		writeError(w, http.StatusBadRequest, "invalid", "blocks 与 begin_idx/end_idx 只能给一种")
		return
	}
	request := compact.Request{}
	switch {
	case req.BeginIdx != nil || req.EndIdx != nil:
		if req.BeginIdx == nil || req.EndIdx == nil {
			writeError(w, http.StatusBadRequest, "invalid", "按区间压要两端都给：begin_idx + end_idx")
			return
		}
		request.BeginIdx, request.EndIdx = *req.BeginIdx, *req.EndIdx
	case req.Blocks != nil:
		request.Blocks = *req.Blocks
	}
	status, err := s.compact.Start(*session, request)
	if err != nil {
		writeCompactError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

// EditSummaryReq：改一条摘要的正文 —— `text` **必填**（缺了 ⇒ 422；空 ⇒ 400，不许落空摘要）。
type EditSummaryReq struct {
	Text *string `json:"text"`
}

// editSummary：手改**任意**一条摘要的正文 = 就地换 text（id / 区间 / 指针不动；祖先标脏）。
func (s *Server) editSummary(w http.ResponseWriter, r *http.Request) {
	var req EditSummaryReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Text == nil {
		missingField(w, "text")
		return
	}
	summary, err := s.store.UpdateSummaryText(r.PathValue("session_id"), r.PathValue("summary_id"),
		store.SummaryEdit{Text: req.Text})
	if err != nil {
		var invalid store.InvalidError
		if errors.As(err, &invalid) {
			writeError(w, http.StatusBadRequest, "invalid", invalid.Error())
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "这条会话里没有这条摘要")
			return
		}
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
	s.live.PublishSessionChanged(r.PathValue("session_id"))
}

// listSummaries：`GET /sessions/{session_id}/summaries` —— 这条会话的摘要列表（/editsum 的 picker 用）。
//
// 只读整段（按 id 序）；会话不存在 ⇒ requireSession 已经 404。空会话 ⇒ 空数组（不是 404）。
func (s *Server) listSummaries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireSession(w, r); !ok {
		return
	}
	summaries, revision, err := s.store.ListSummariesWithRevision(r.PathValue("session_id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if summaries == nil {
		summaries = []model.Summary{}
	}
	annotateUndo(summaries)
	w.Header().Set("X-Microchat-History-Revision", revision)
	writeJSON(w, http.StatusOK, summaries)
}

// annotateUndo：把**派生**的两格填进摘要（`level` / `undoable`），只在这里填。
//
// 为什么是"服务端填"而不是"前端自己算"：判定要的是**整条会话的摘要**（"每层最新的那一个"
// 得看全貌），而前端在多个地方各拿一部分数据（树拿全量、消息卡只知道自己那条）——
// 各算各的必然分岔。一份纯函数 `compact.PlanUndo` 在这儿跑，界面只负责画。
func annotateUndo(summaries []model.Summary) {
	plan := compact.PlanUndo(summaries)
	for index := range summaries {
		summaries[index].Level = plan.Levels[summaries[index].ID]
		summaries[index].Undoable = plan.Undoable[summaries[index].ID]
	}
}

// undoSummary：`DELETE /sessions/{session_id}/summaries/{summary_id}` —— **撤销一次压缩**。
//
// 用户 2026-11-01 定：只能撤**合法**的那些 —— 顶层、且是所在层最近的**那一次**压缩。
// 判定只有一份（`compact.UndoBlocker`），界面亮不亮按钮用的也是它。
//
// 状态码的取舍：
//
//	404 —— 这条会话里没这条摘要（"没有"就是"没有"）。
//	409 —— 请求本身没问题，是**现在这个状态**不允许撤（被上层盖着 / 不是该层最近那次）。
//	       与"压缩在跑 ⇒ 409"同一个口径：这不是坏请求，是"此刻不行"。
//	204 —— 撤掉了。**不回体**：撤销之后该看的是新的摘要列表，不是这一条的残骸。
func (s *Server) undoSummary(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	summaryID := r.PathValue("summary_id")
	summaries, err := s.store.ListSummaries(session.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	found := false
	for index := range summaries {
		if summaries[index].ID == summaryID {
			found = true
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "这条会话里没有这条摘要")
		return
	}
	if blocker := compact.UndoBlocker(summaries, summaryID); blocker != "" {
		writeError(w, http.StatusConflict, "conflict", blocker)
		return
	}
	plan := compact.PlanUndo(summaries)
	ids := plan.Cascade[summaryID]
	if len(ids) == 0 {
		ids = []string{summaryID}
	}
	if _, err := s.store.UndoSummaries(session.ID, ids); err != nil {
		switch {
		case errors.Is(err, store.ErrSummaryNotTopLevel):
			writeError(w, http.StatusConflict, "conflict", "它已经被上层摘要盖住了：先撤上面那层")
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "这条会话里没有这条摘要")
		default:
			writeStoreError(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
	s.live.PublishSessionChanged(session.ID)
}

// UndoItem / UndoPreview：撤销前的警告用 —— 告诉界面"撤这一条会连带删哪些"。
type UndoItem struct {
	ID      string `json:"id"`
	FromIdx int    `json:"from_idx"`
	ToIdx   int    `json:"to_idx"`
	Level   int    `json:"level"`
}
type UndoPreview struct {
	SummaryID string     `json:"summary_id"`
	Level     int        `json:"level"`
	Count     int        `json:"count"`
	Items     []UndoItem `json:"items"`
}

func (s *Server) previewUndoSummary(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	summaryID := r.PathValue("summary_id")
	summaries, err := s.store.ListSummaries(session.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	byID := make(map[string]model.Summary, len(summaries))
	for _, summary := range summaries {
		byID[summary.ID] = summary
	}
	target, found := byID[summaryID]
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "这条会话里没有这条摘要")
		return
	}
	if blocker := compact.UndoBlocker(summaries, summaryID); blocker != "" {
		writeError(w, http.StatusConflict, "conflict", blocker)
		return
	}
	plan := compact.PlanUndo(summaries)
	ids := plan.Cascade[summaryID]
	if len(ids) == 0 {
		ids = []string{summaryID}
	}
	out := UndoPreview{SummaryID: summaryID, Level: plan.Levels[summaryID], Count: len(ids), Items: make([]UndoItem, 0, len(ids))}
	for _, id := range ids {
		summary := byID[id]
		item := UndoItem{ID: id, Level: plan.Levels[id]}
		if summary.BeginIdx != nil {
			item.FromIdx = *summary.BeginIdx
		}
		if summary.EndIdx != nil {
			item.ToIdx = *summary.EndIdx
		}
		out.Items = append(out.Items, item)
	}
	_ = target
	writeJSON(w, http.StatusOK, out)
}

// compactPreview：`POST /sessions/{session_id}/compact/preview` —— **只算不动**。
//
// 调同一套 `resolveSpan`（按块数那条路）：回"压哪段（from/to）、怎么压（merged）、
// 吃哪几坨（source_ids）+ 人话一句"。区间入口自己就是答案，不走这里（给了就 400）。
// 落库、调上游、挂号一概不碰 —— 与 deletion-preview 同一条规矩。
func (s *Server) compactPreview(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req CompactReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.BeginIdx != nil || req.EndIdx != nil {
		writeError(w, http.StatusBadRequest, "invalid", "预览只走按块数那条路（区间入口自己就是答案）")
		return
	}
	blocks := 0
	if req.Blocks != nil {
		blocks = *req.Blocks
	}
	defaultBlocks := 0
	if blocks == 0 {
		cfg, err := config.LoadConfig(s.paths)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		defaultBlocks = cfg.Chat.CompactBlocks
	}
	messages, err := s.store.ListMessages(session.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	summaries, err := s.store.ListSummaries(session.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	result, err := compact.Preview(messages, summaries, blocks, defaultBlocks)
	if err != nil {
		writeCompactError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// compactPayload：`POST /sessions/{session_id}/compact/payload` —— **这一发压缩真会发出去什么**。
//
// 与 `.../compact/preview` 的分工：那条答"压哪儿"（纯算区间，不读能力配置、不选渠道）；
// 这条答"**发什么**"（与真压同一段 `prepare` + 同一个 `wireFor` ⇒ 预演到的就是真发的那一发）。
// 回的是完整请求：method / url / 头（密钥打码）/ 体 —— 与 `POST /outgoing` 同一个 `LastPayload` 形状，
// 于是界面里那套"分块视图"直接能画。
//
// 只算不动：不联网、不落库、不挂号（与 deletion-preview / outgoing 同一条规矩）。
// 两种给法都收 —— 它俩都只是"选哪一段"。
func (s *Server) compactPayload(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req CompactReq
	if !decodeJSON(w, r, &req) {
		return
	}
	// 两种给法同时出现 ⇒ 说不清要压哪儿（与 `compactSession` 同一口径，连文案都一样）
	if req.Blocks != nil && (req.BeginIdx != nil || req.EndIdx != nil) {
		writeError(w, http.StatusBadRequest, "invalid", "blocks 与 begin_idx/end_idx 只能给一种")
		return
	}
	request := compact.Request{}
	switch {
	case req.BeginIdx != nil || req.EndIdx != nil:
		if req.BeginIdx == nil || req.EndIdx == nil {
			writeError(w, http.StatusBadRequest, "invalid", "按区间压要两端都给：begin_idx + end_idx")
			return
		}
		request.BeginIdx, request.EndIdx = *req.BeginIdx, *req.EndIdx
	case req.Blocks != nil:
		request.Blocks = *req.Blocks
	}
	preview, err := s.compact.PreviewPayload(*session, request)
	if err != nil {
		writeCompactError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

// writeCompactError：压缩那一路的失败 → 固定的错误体（客户端按 `code` 分支）。
func writeCompactError(w http.ResponseWriter, err error) {
	var compactError *compact.Error
	var invalid store.InvalidError
	var upstream *providers.UpstreamError
	switch {
	case errors.As(err, &compactError):
		writeError(w, statusForCode(compactError.Code), compactError.Code, compactError.Message)
	case errors.As(err, &upstream):
		writeError(w, http.StatusBadGateway, "upstream", upstream.Error())
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "会话不存在")
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, "invalid", invalid.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

// statusForCode：错误体的 code → HTTP 状态码（与别处的映射同一个口径）。
func statusForCode(code string) int {
	switch code {
	case "invalid":
		return http.StatusBadRequest
	case "not_found":
		return http.StatusNotFound
	case "conflict":
		return http.StatusConflict
	case "upstream":
		return http.StatusBadGateway
	case "unauthorized":
		return http.StatusUnauthorized
	default:
		return http.StatusInternalServerError
	}
}

// ── 高级压缩 / 修洞（2026-11-05）────────────────────────────────────────────
//
// 预览与运行共用一套 compact.AdvancedRequest。`repair:true` 走修洞模式；
// 两者都只产出消息级摘要，并且整批单事务落库（要么全成、要么没做过）。

func (s *Server) advancedCompactPreview(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req compact.AdvancedRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.compact.PreviewAdvanced(*session, req)
	if err != nil {
		writeCompactError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) advancedCompactStart(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req compact.AdvancedRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	job, err := s.compact.StartAdvanced(*session, req)
	if err != nil {
		writeCompactError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) advancedCompactStatus(w http.ResponseWriter, r *http.Request) {
	job, err := s.compact.AdvancedJobStatus(r.PathValue("session_id"), r.PathValue("job_id"))
	if err != nil {
		writeCompactError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) advancedCompactCancel(w http.ResponseWriter, r *http.Request) {
	job, err := s.compact.CancelAdvanced(r.PathValue("session_id"), r.PathValue("job_id"))
	if err != nil {
		writeCompactError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}
