package main

import (
	"encoding/json"
	"strings"
)

// turn/start 的响应才确认轮次身份；只暂存响应之前的有限分片。
type codexTurnPreview struct {
	publish     func(string)
	pending     []codexPreviewPart
	pendingText strings.Builder
	truncated   bool
	lastItem    string
	trailingLFs int
}

type codexPreviewPart struct {
	turnID string
	itemID string
	from   int
}

func (p *codexTurnPreview) receive(params json.RawMessage, threadID, turnID string, confirmed bool, completed *codexTurnStatus) {
	if p.truncated {
		return
	}
	var event struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		ItemID   string `json:"itemId"`
		Delta    string `json:"delta"`
	}
	if json.Unmarshal(params, &event) != nil || event.Delta == "" || event.ThreadID != threadID || event.TurnID == "" ||
		(turnID != "" && event.TurnID != turnID) || (completed != nil && completed.ID == event.TurnID) {
		return
	}
	if confirmed {
		p.emit(event.ItemID, event.Delta)
		return
	}
	if room := remoteStreamLimit - p.pendingText.Len(); len(event.Delta) > room {
		p.truncated = true
		event.Delta = event.Delta[:streamTextEnd(event.Delta, room)]
	}
	if event.Delta == "" {
		return
	}
	if n := len(p.pending); n == 0 || p.pending[n-1].turnID != event.TurnID || p.pending[n-1].itemID != event.ItemID {
		if n == 128 {
			p.truncated = true
			return
		}
		p.pending = append(p.pending, codexPreviewPart{event.TurnID, event.ItemID, p.pendingText.Len()})
	}
	p.pendingText.WriteString(event.Delta)
}

func (p *codexTurnPreview) confirm(turnID string) {
	text := p.pendingText.String()
	for i, part := range p.pending {
		if part.turnID != turnID {
			continue
		}
		end := len(text)
		if i+1 < len(p.pending) {
			end = p.pending[i+1].from
		}
		p.emit(part.itemID, text[part.from:end])
	}
	p.pending = nil
	p.pendingText.Reset()
}

func (p *codexTurnPreview) emit(itemID, text string) {
	if itemID != "" && p.lastItem != "" && itemID != p.lastItem {
		leadingLFs := 0
		for leadingLFs < min(2, len(text)) && text[leadingLFs] == '\n' {
			leadingLFs++
		}
		if gap := 2 - p.trailingLFs - leadingLFs; gap > 0 {
			p.publish("\n\n"[:gap])
			p.trailingLFs += gap
		}
	}
	p.publish(text)
	p.lastItem = itemID
	for i := max(0, len(text)-2); i < len(text); i++ {
		if text[i] == '\n' {
			p.trailingLFs = min(2, p.trailingLFs+1)
		} else {
			p.trailingLFs = 0
		}
	}
}
