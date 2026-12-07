package application

import (
	"context"

	"microchat/internal/chat"
	"microchat/internal/compact"
	"microchat/internal/config"
	"microchat/internal/model"
	"microchat/internal/queue"
	"microchat/internal/reroll"
	"microchat/internal/store"
	"microchat/internal/task"
	"microchat/internal/title"
	"microchat/internal/turn"
)

// Services 是普通服务和 HTTP 测试共用的一次进程内组装。
type Services struct {
	Turns   *turn.Registry
	Tasks   *task.Registry
	Chat    *chat.Service
	Compact *compact.Service
	Reroll  *reroll.Service
	Title   *title.Service
	Queue   *queue.Service
}

func New(st *store.Store, paths config.Paths) *Services {
	s := &Services{Turns: turn.NewRegistry(), Tasks: task.NewRegistry()}
	s.Chat = chat.New(st, paths, s.Turns, s.Tasks)
	s.Compact = compact.New(st, paths, s.Turns, s.Tasks)
	s.Title = title.New(st, paths, s.Tasks)
	s.Reroll = reroll.New(st, s.Turns, s.Tasks, s.Chat)
	s.Queue = queue.New(st)
	s.Queue.Runner = compactStepper{store: st, compact: s.Compact}
	s.Reroll.Summaries = summaryRoller{compact: s.Compact}
	s.Chat.Candidates = s.Reroll
	s.Chat.Titles = s.Title
	s.Chat.Compactor = autoCompactor{compact: s.Compact}
	return s
}

type summaryRoller struct{ compact *compact.Service }

func (r summaryRoller) RegenerateSummary(ctx context.Context, session model.Session, summaryID string) (reroll.GeneratedSummary, error) {
	generated, err := r.compact.RegenerateSummary(ctx, session, summaryID)
	if err != nil {
		return reroll.GeneratedSummary{}, err
	}
	return reroll.GeneratedSummary{
		Text: generated.Text, Tokens: generated.Tokens, Provider: generated.Provider,
		Model: generated.Model, PromptVersion: generated.PromptVersion, Usage: generated.Usage,
		MaterialVersion: generated.MaterialVersion, Dirty: generated.Dirty,
	}, nil
}

type autoCompactor struct{ compact *compact.Service }

func (a autoCompactor) Compact(ctx context.Context, session model.Session, blocks int) error {
	_, err := a.compact.Compact(ctx, session, compact.Request{Blocks: blocks})
	return err
}

type compactStepper struct {
	store   *store.Store
	compact *compact.Service
}

func (c compactStepper) RunStep(ctx context.Context, step queue.Step) error {
	session, err := c.store.GetSession(step.SessionID)
	if err != nil {
		return err
	}
	if session == nil {
		return store.ErrNotFound
	}
	return autoCompactor{compact: c.compact}.Compact(ctx, *session, step.Blocks)
}
