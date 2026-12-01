// Package imagegen 管理独立于聊天的生图任务及其结果。
package imagegen

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"microchat/internal/logx"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/store"
	"microchat/internal/task"
)

var ErrBusy = errors.New("已有生图任务正在运行")

const pageSize = 24

const (
	running  = "running"
	done     = "done"
	failed   = "failed"
	canceled = "canceled"
)

type Request struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	Prompt        string `json:"prompt"`
	SourceImageID string `json:"source_image_id"`
	model.ImageOptions
}

type Job struct {
	model.GeneratedImage
	Status string `json:"status"`
	TaskID string `json:"task_id,omitempty"`
	Error  string `json:"error,omitempty"`
}

type Page struct {
	Entries    []Job  `json:"entries"`
	NextBefore string `json:"next_before,omitempty"`
}

type Service struct {
	store *store.Store
	tasks *task.Registry

	mu      sync.Mutex
	current Job // 在跑的任务或最近一次未能落库的结果。
}

func New(st *store.Store, tasks *task.Registry) *Service {
	return &Service{store: st, tasks: tasks}
}

func (s *Service) Start(ctx context.Context, p providers.Provider, req Request) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current.Status == running {
		return Job{}, ErrBusy
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Job{}, err
	}
	groupID := id.String()
	if source := req.SourceImageID; source != "" {
		if s.current.ID == source {
			groupID = s.current.GroupID
		} else {
			groupID, err = s.store.GeneratedImageGroup(ctx, source)
			if err != nil {
				return Job{}, err
			}
		}
	}
	started := time.Now()
	jobCtx, cancel := context.WithCancel(context.Background())
	guard := s.tasks.Begin(task.KindImage, nil, req.Model)
	guard.Cancellable(cancel)
	job := Job{GeneratedImage: model.GeneratedImage{
		ID: id.String(), GroupID: groupID, Provider: p.ID, Model: req.Model, Prompt: req.Prompt,
		ImageOptions: req.ImageOptions, CreatedAt: started.UnixMilli(),
	}, Status: running, TaskID: guard.ID()}
	s.current = job
	go s.generate(jobCtx, cancel, guard, p, job, started)
	return job, nil
}

func (s *Service) generate(ctx context.Context, cancel context.CancelFunc, guard *task.Guard, p providers.Provider, job Job, started time.Time) {
	defer guard.Interrupted()
	defer cancel()
	data, contentType, err := providers.NewClient(p).GenerateImage(ctx, p, job.ID, job.Model, job.Prompt, job.ImageOptions)
	job.DurationMS = time.Since(started).Milliseconds()
	job.TaskID = ""

	// 与列表读取同步交接，完成的任务从进程内移到归档时不会突然消失。
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		err = s.store.SaveGeneratedImage(ctx, job.GeneratedImage, contentType, data)
		if err == nil {
			guard.Succeed()
			s.current = Job{}
			return
		}
		if ctx.Err() == nil {
			logx.Warnf("保存图片 %s 失败：%v", job.ID, err)
			err = errors.New("无法保存生成的图片")
		}
	}
	if ctx.Err() != nil {
		job.Status = canceled
		guard.Cancel()
	} else {
		job.Status, job.Error = failed, err.Error()
		guard.Fail(job.Error)
	}
	s.current = job
}

func (s *Service) List(ctx context.Context, before, groupID string) (Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	images, err := s.store.ListGeneratedImages(ctx, before, groupID, pageSize+1)
	if err != nil {
		return Page{}, err
	}
	page := Page{Entries: make([]Job, 0, min(len(images), pageSize)+1)}
	if before == "" && s.current.ID != "" && (groupID == "" || s.current.GroupID == groupID) {
		page.Entries = append(page.Entries, s.current)
	}
	if len(images) > pageSize {
		page.NextBefore = images[pageSize-1].ID
		images = images[:pageSize]
	}
	for _, image := range images {
		page.Entries = append(page.Entries, Job{GeneratedImage: image, Status: done})
	}
	return page, nil
}
