package server

import (
	"net/http"
	"strconv"

	"microchat/internal/model"
)

func (s *Server) listCallLogs(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		var err error
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 1 {
			writeError(w, http.StatusBadRequest, "invalid", "before 必须是正整数")
			return
		}
	}
	const pageSize = 50
	entries, err := s.store.ListCallLogs(session.ID, before, pageSize+1)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	page := struct {
		Entries    []model.CallLog `json:"entries"`
		NextBefore int64           `json:"next_before,omitempty"`
	}{Entries: entries}
	if len(entries) > pageSize {
		page.Entries = entries[:pageSize]
		page.NextBefore = entries[pageSize-1].ID
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, page)
}
