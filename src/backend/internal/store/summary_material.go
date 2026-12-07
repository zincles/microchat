package store

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"hash/maphash"
	"sort"

	"microchat/internal/model"
)

// SummaryHistory reads the messages and summary tree used for compression in
// one SQLite snapshot. Message indices are already filled by allMessagesFrom.
func (s *Store) SummaryHistory(sessionID string) ([]model.Message, []model.Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	messages, err := s.allMessagesFrom(tx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	summaries, err := querySummaries(tx, sessionID)
	return messages, summaries, err
}

// SummaryHistoryVersion guards a batch's shared history prefix, the message
// closing its last block, and any summaries that selected its repair holes.
// Messages after the closing boundary are outside the job's inputs.
type SummaryHistoryVersion struct {
	endID       string
	followingID string
	toolStartID string
	messages    uint64
	summaries   uint64
	summaryIDs  []string
}

// CaptureSummaryHistory takes the prefix ending at the last chunk's final
// message plus the following user message that closes that block. Tools on
// messages before the first chunk do not contribute to its material.
func CaptureSummaryHistory(messages []model.Message, begin, end int, repairSources []model.Summary) SummaryHistoryVersion {
	version := SummaryHistoryVersion{
		endID: messages[end].ID, followingID: messages[end+1].ID,
		toolStartID: messages[begin].ID,
		messages:    hashSummaryMessages(messages[:end+1], messages[begin].ID),
	}
	if len(repairSources) > 0 {
		var digest materialHash
		digest.SetSeed(summaryMaterialSeed)
		version.summaryIDs = make([]string, 0, len(repairSources))
		for _, source := range repairSources {
			version.summaryIDs = append(version.summaryIDs, source.ID)
			digest.source(source)
		}
		version.summaries = digest.Sum64()
	}
	return version
}

func verifySummaryHistory(q archiveQueryer, sessionID string, version SummaryHistoryVersion) error {
	if version.endID == "" {
		return nil
	}
	prefix, err := readSummaryMessagePrefix(q, sessionID, version.endID, version.toolStartID)
	if err != nil {
		return err
	}
	if hashSummaryMessages(prefix, version.toolStartID) != version.messages {
		return InvalidError("摘要生成期间消息材料已变化：重新取一次")
	}
	var id string
	var role model.Role
	err = q.QueryRow(`SELECT id, role FROM messages WHERE session_id = ?1 AND id > ?2 ORDER BY id LIMIT 1`,
		sessionID, version.endID).Scan(&id, &role)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (id != version.followingID || role != model.RoleUser)) {
		return InvalidError("摘要生成期间对话段边界已变化：重新取一次")
	}
	if err != nil {
		return err
	}
	if len(version.summaryIDs) > 0 {
		var digest materialHash
		digest.SetSeed(summaryMaterialSeed)
		for _, id := range version.summaryIDs {
			source, err := materialSummary(q, sessionID, id)
			if errors.Is(err, ErrNotFound) {
				return InvalidError("摘要生成期间修洞边界摘要已删除：重新取一次")
			}
			if err != nil {
				return err
			}
			digest.source(source)
		}
		if digest.Sum64() != version.summaries {
			return InvalidError("摘要生成期间修洞边界摘要已变化：重新取一次")
		}
	}
	return nil
}

// SummaryMaterialVersion is an in-process token for a summary candidate's
// history inputs. The zero value represents an unknown source version.
type SummaryMaterialVersion struct {
	endID  string
	digest uint64
}

// CaptureSummaryMaterial uses the same messages and direct children that
// supplied a candidate's body and world state. Children are in range order.
func CaptureSummaryMaterial(target model.Summary, messages []model.Message, children []model.Summary) SummaryMaterialVersion {
	endID := materialEndID(target, children)
	end := sort.Search(len(messages), func(index int) bool { return messages[index].ID >= endID })
	if end == len(messages) || messages[end].ID != endID {
		return SummaryMaterialVersion{}
	}
	return summaryMaterialVersion(target, messages[:end+1], children)
}

// SummaryRerollBase captures the original candidate and its material version
// together. Keep the original candidate's Dirty flag when storing the pair.
func (s *Store) SummaryRerollBase(sessionID, summaryID string) (model.Summary, SummaryMaterialVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return model.Summary{}, SummaryMaterialVersion{}, err
	}
	defer tx.Rollback()
	target, err := materialSummary(tx, sessionID, summaryID)
	if err != nil {
		return model.Summary{}, SummaryMaterialVersion{}, err
	}
	if target.ParentSummaryID != nil {
		return model.Summary{}, SummaryMaterialVersion{}, ErrNotFound
	}
	if err := fillSpanIdx(tx, sessionID, &target); err != nil {
		return model.Summary{}, SummaryMaterialVersion{}, err
	}
	version, err := readSummaryMaterial(tx, target)
	return target, version, err
}

// ReplaceSummaryCandidate applies a candidate against its material version in
// the same write transaction. Historical candidates can still be selected,
// but a candidate assembled from changed material must be marked dirty.
func (s *Store) ReplaceSummaryCandidate(updated model.Summary, version SummaryMaterialVersion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !updated.Dirty {
		if version == (SummaryMaterialVersion{}) {
			updated.Dirty = true
		} else {
			target, err := materialSummary(tx, updated.SessionID, updated.ID)
			if err != nil {
				return err
			}
			if target.ParentSummaryID != nil {
				return ErrNotFound
			}
			current, err := readSummaryMaterial(tx, target)
			if err != nil {
				return err
			}
			updated.Dirty = current != version
		}
	}
	if err := replaceSummaryTextLocked(tx, updated); err != nil {
		return err
	}
	return tx.Commit()
}

func readSummaryMaterial(q archiveQueryer, target model.Summary) (SummaryMaterialVersion, error) {
	var children []model.Summary
	if target.Type == model.TypeSummaries {
		children = make([]model.Summary, 0, len(target.SourceIDs))
		for _, id := range target.SourceIDs {
			child, err := materialSummary(q, target.SessionID, id)
			if errors.Is(err, ErrNotFound) {
				return SummaryMaterialVersion{}, nil
			}
			if err != nil {
				return SummaryMaterialVersion{}, err
			}
			children = append(children, child)
		}
		sort.Slice(children, func(i, j int) bool {
			left, right := stringValue(children[i].BeginMessageID), stringValue(children[j].BeginMessageID)
			if left == right {
				return children[i].ID < children[j].ID
			}
			return left < right
		})
	}
	endID := materialEndID(target, children)
	messages, err := readSummaryMessagePrefix(q, target.SessionID, endID, materialToolStartID(target))
	if err != nil {
		return SummaryMaterialVersion{}, err
	}
	if len(messages) == 0 || messages[len(messages)-1].ID != endID {
		return SummaryMaterialVersion{}, nil
	}
	return summaryMaterialVersion(target, messages, children), nil
}

func materialSummary(q archiveQueryer, sessionID, id string) (model.Summary, error) {
	summary, err := scanSummary(q.QueryRow("SELECT "+summaryColumns+" FROM summaries WHERE session_id = ?1 AND id = ?2", sessionID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return model.Summary{}, ErrNotFound
	}
	return summary, err
}

func materialEndID(target model.Summary, children []model.Summary) string {
	endID := stringValue(target.EndMessageID)
	for _, child := range children {
		endID = max(endID, stringValue(child.EndMessageID))
	}
	return endID
}

func materialToolStartID(target model.Summary) string {
	if target.Type == model.TypeSummaries {
		return ""
	}
	return stringValue(target.BeginMessageID)
}

func readSummaryMessagePrefix(q archiveQueryer, sessionID, throughID, toolStartID string) ([]model.Message, error) {
	rows, err := q.Query(`SELECT id, role, content, updated_at FROM messages
		WHERE session_id = ?1 AND id <= ?2 ORDER BY id`, sessionID, throughID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var messages []model.Message
	for rows.Next() {
		var message model.Message
		if err := rows.Scan(&message.ID, &message.Role, &message.Content, &message.UpdatedAt); err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if toolStartID != "" {
		start := sort.Search(len(messages), func(index int) bool { return messages[index].ID >= toolStartID })
		if err := attachToolsFrom(q, sessionID, messages[start:]); err != nil {
			return nil, err
		}
	}
	return messages, nil
}

func summaryMaterialVersion(target model.Summary, messages []model.Message, children []model.Summary) SummaryMaterialVersion {
	var digest materialHash
	digest.SetSeed(summaryMaterialSeed)
	// Switching versions of the target changes its output fields. Only its
	// shape and its children's material contribute to the token.
	digest.text(target.SessionID)
	digest.shape(target)
	for _, child := range children {
		digest.source(child)
	}
	digest.number(hashSummaryMessages(messages, materialToolStartID(target)))
	return SummaryMaterialVersion{endID: messages[len(messages)-1].ID, digest: digest.Sum64()}
}

// Include the raw prefix conservatively. Earlier bodies can add state that was
// absent at capture time, while their IDs fix the absolute indices in headers.
func hashSummaryMessages(messages []model.Message, toolStartID string) uint64 {
	var digest materialHash
	digest.SetSeed(summaryMaterialSeed)
	for _, message := range messages {
		digest.text(message.ID)
		digest.text(string(message.Role))
		digest.text(message.Content)
		digest.number(uint64(message.UpdatedAt))
		if toolStartID == "" || message.ID < toolStartID {
			continue
		}
		digest.number(uint64(len(message.Tools)))
		for _, tool := range message.Tools {
			digest.text(tool.Source)
			digest.text(tool.ToolName)
			digest.text(tool.Result)
			digest.number(uint64(len(tool.Queries)))
			for _, query := range tool.Queries {
				digest.text(query)
			}
			digest.number(uint64(len(tool.Sources)))
			for _, source := range tool.Sources {
				digest.text(source.URL)
			}
		}
	}
	return digest.Sum64()
}

var summaryMaterialSeed = maphash.MakeSeed()

type materialHash struct{ maphash.Hash }

func (h *materialHash) shape(summary model.Summary) {
	h.text(summary.ID)
	h.text(string(summary.Type))
	h.text(stringValue(summary.ParentSummaryID))
	h.text(stringValue(summary.BeginMessageID))
	h.text(stringValue(summary.EndMessageID))
	h.number(uint64(summary.Blocks))
	h.number(uint64(len(summary.SourceIDs)))
	for _, id := range summary.SourceIDs {
		h.text(id)
	}
}

func (h *materialHash) source(summary model.Summary) {
	h.shape(summary)
	h.text(summary.Text)
	if summary.Dirty {
		h.WriteByte(1)
	} else {
		h.WriteByte(0)
	}
}

func (h *materialHash) text(value string) {
	h.number(uint64(len(value)))
	h.WriteString(value)
}

func (h *materialHash) number(value uint64) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], value)
	h.Write(buf[:])
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
