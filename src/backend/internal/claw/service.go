package claw

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"microchat/internal/chat"
	"microchat/internal/config"
	"microchat/internal/logx"
	"microchat/internal/model"
	"microchat/internal/state"
	"microchat/internal/store"
)

const (
	DefaultWakePrompt     = "到点了。检查当前工作区与待办，并决定下一步要做什么。"
	DefaultScheduleMinute = 60
	MaxWakePromptRunes    = 4000
	MaxFileBytes          = 256 << 10
)

// ErrUnauthorized：webhook 令牌不匹配。
var ErrUnauthorized = errors.New("claw webhook unauthorized")

// ErrFileExists：新建工作区文件时目标已经存在。
var ErrFileExists = errors.New("claw file already exists")

var fileNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Service：Claw 的持久化操作、工作区文件、调度执行与外部消息入口。
type Service struct {
	Store *store.Store
	Paths config.Paths
	Chat  *chat.Service
}

func New(st *store.Store, paths config.Paths, chatService *chat.Service) *Service {
	return &Service{Store: st, Paths: paths, Chat: chatService}
}

type Update struct {
	Name            *string
	Description     *string
	ScheduleEnabled *bool
	ScheduleMinutes *int
	WakePrompt      *string
}

func (s *Service) List() ([]model.Claw, error) {
	return s.Store.ListClaws()
}

func (s *Service) Get(id string) (*model.Claw, error) {
	claw, err := s.Store.GetClaw(id)
	if err != nil {
		return nil, err
	}
	if claw == nil {
		return nil, store.ErrNotFound
	}
	return claw, nil
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", store.InvalidError("Claw 名称不能为空")
	}
	if len([]rune(name)) > 64 {
		return "", store.InvalidError("Claw 名称最多 64 个字")
	}
	return name, nil
}

func normalizeDescription(description string) (string, error) {
	description = strings.TrimSpace(description)
	if len([]rune(description)) > 500 {
		return "", store.InvalidError("Claw 描述最多 500 个字")
	}
	return description, nil
}

func normalizeWakePrompt(prompt string) (string, error) {
	prompt = strings.TrimSpace(prompt)
	if len([]rune(prompt)) > MaxWakePromptRunes {
		return "", store.InvalidError(fmt.Sprintf("唤醒指令最多 %d 个字", MaxWakePromptRunes))
	}
	return prompt, nil
}

func validateMinutes(minutes int) error {
	if minutes < 1 || minutes > 7*24*60 {
		return store.InvalidError("定时唤醒间隔必须是 1–10080 分钟")
	}
	return nil
}

func randomToken() (string, error) {
	bytes := make([]byte, 24)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// Create 创建 Claw 的隐藏会话、工作区目录和配置记录。
func (s *Service) Create(name, description string) (model.Claw, error) {
	name, err := validName(name)
	if err != nil {
		return model.Claw{}, err
	}
	description, err = normalizeDescription(description)
	if err != nil {
		return model.Claw{}, err
	}
	cfg, err := config.LoadConfig(s.Paths)
	if err != nil {
		return model.Claw{}, fmt.Errorf("读取配置失败：%w", err)
	}
	agents, err := config.LoadAgents(s.Paths)
	if err != nil {
		return model.Claw{}, fmt.Errorf("读取智能体配置失败：%w", err)
	}
	agentID := config.EffectiveDefaultAgent(agents, cfg)
	session, err := s.Store.CreateSessionWithArchive(model.Session{
		Provider: cfg.Defaults.Provider, Model: cfg.Defaults.Model, AgentID: agentID, Title: name,
	}, nil, nil)
	if err != nil {
		return model.Claw{}, err
	}
	id, err := nextID()
	if err != nil {
		_ = s.Store.DeleteSession(session.ID)
		return model.Claw{}, err
	}
	token, err := randomToken()
	if err != nil {
		_ = s.Store.DeleteSession(session.ID)
		return model.Claw{}, err
	}
	now := time.Now().UnixMilli()
	claw := model.Claw{
		ID: id, Name: name, Description: description, SessionID: session.ID,
		Provider: session.Provider, Model: session.Model, AgentID: session.AgentID,
		ScheduleEnabled: false, ScheduleMinutes: DefaultScheduleMinute,
		WakePrompt: DefaultWakePrompt, WebhookToken: token, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.ensureWorkspace(claw); err != nil {
		_ = s.Store.DeleteSession(session.ID)
		return model.Claw{}, err
	}
	if err := s.Store.CreateClaw(claw); err != nil {
		_ = os.RemoveAll(s.workspaceDir(claw.ID))
		_ = s.Store.DeleteSession(session.ID)
		return model.Claw{}, err
	}
	return claw, nil
}

func (s *Service) Update(id string, patch Update) (model.Claw, error) {
	claw, err := s.Get(id)
	if err != nil {
		return model.Claw{}, err
	}
	if patch.Name != nil {
		claw.Name, err = validName(*patch.Name)
		if err != nil {
			return model.Claw{}, err
		}
	}
	if patch.Description != nil {
		claw.Description, err = normalizeDescription(*patch.Description)
		if err != nil {
			return model.Claw{}, err
		}
	}
	if patch.WakePrompt != nil {
		claw.WakePrompt, err = normalizeWakePrompt(*patch.WakePrompt)
		if err != nil {
			return model.Claw{}, err
		}
	}
	now := time.Now().UnixMilli()
	previousEnabled, previousMinutes, previousNext := claw.ScheduleEnabled, claw.ScheduleMinutes, claw.NextWakeAt
	if patch.ScheduleEnabled != nil {
		claw.ScheduleEnabled = *patch.ScheduleEnabled
	}
	if patch.ScheduleMinutes != nil {
		if err := validateMinutes(*patch.ScheduleMinutes); err != nil {
			return model.Claw{}, err
		}
		claw.ScheduleMinutes = *patch.ScheduleMinutes
	}
	var nextWake *int64
	if !claw.ScheduleEnabled {
		claw.NextWakeAt = 0
		nextWake = &claw.NextWakeAt
	} else if !previousEnabled || previousMinutes != claw.ScheduleMinutes || previousNext == 0 {
		claw.NextWakeAt = now + int64(claw.ScheduleMinutes)*60_000
		nextWake = &claw.NextWakeAt
	}
	claw.UpdatedAt = now
	if err := s.Store.UpdateClawSettings(claw.ID, claw.Name, claw.Description, claw.ScheduleEnabled,
		claw.ScheduleMinutes, claw.WakePrompt, nextWake, claw.UpdatedAt); err != nil {
		return model.Claw{}, err
	}
	updated, err := s.Get(id)
	if err != nil {
		return model.Claw{}, err
	}
	if updated == nil {
		return model.Claw{}, store.ErrNotFound
	}
	return *updated, nil
}

func (s *Service) Delete(id string) error {
	claw, err := s.Get(id)
	if err != nil {
		return err
	}
	if _, err := s.Store.DeleteClaw(id); err != nil {
		return err
	}
	if err := os.RemoveAll(s.workspaceDir(claw.ID)); err != nil {
		logx.Warnf("删除 Claw %s 的工作区失败：%v", shortID(claw.ID), err)
	}
	return nil
}

func (s *Service) Messages(id string) ([]model.Message, error) {
	claw, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	return s.Store.ListMessages(claw.SessionID)
}

func (s *Service) Runs(id string) ([]model.ClawRun, error) {
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	return s.Store.ListClawRuns(id, 50)
}

func (s *Service) sessionFor(claw *model.Claw) (*model.Session, error) {
	session, err := s.Store.GetSession(claw.SessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, store.ErrNotFound
	}
	return session, nil
}

// preparedSession：在隐藏会话原有系统提示词后附加工作区里的 AGENTS.md / MEMORY.md。
// 只服务本次调用，不写回 sessions，因而工作区改动下一次唤醒就会生效。
func (s *Service) preparedSession(claw *model.Claw) (*model.Session, error) {
	session, err := s.sessionFor(claw)
	if err != nil {
		return nil, err
	}
	agents, err := config.LoadAgents(s.Paths)
	if err != nil {
		logx.Warnf("Claw %s 读取智能体失败，使用原系统提示词：%v", shortID(claw.ID), err)
		return session, nil
	}
	base, _ := state.ResolveSystemPrompt(*session, agents)
	extra := s.workspaceContext(claw.ID)
	if extra == "" {
		return session, nil
	}
	copySession := *session
	copySession.SystemPrompt = strings.TrimSpace(base) + "\n\n# Claw 工作区\n" + extra
	return &copySession, nil
}

func (s *Service) workspaceContext(id string) string {
	var builder strings.Builder
	for _, name := range []string{"AGENTS.md", "MEMORY.md"} {
		file, err := s.ReadFile(id, name)
		if err != nil {
			continue
		}
		text := strings.TrimSpace(file.Content)
		if text == "" {
			continue
		}
		runes := []rune(text)
		if len(runes) > 12000 {
			text = string(runes[:12000]) + "\n…（已截断）"
		}
		builder.WriteString("\n## ")
		builder.WriteString(name)
		builder.WriteString("\n")
		builder.WriteString(text)
		builder.WriteString("\n")
	}
	return strings.TrimSpace(builder.String())
}

// Send 把 Web 聊天的消息送进 Claw 的隐藏会话。
func (s *Service) Send(ctx context.Context, id, content string) (chat.Accepted, error) {
	if err := ctx.Err(); err != nil {
		return chat.Accepted{}, err
	}
	claw, err := s.Get(id)
	if err != nil {
		return chat.Accepted{}, err
	}
	session, err := s.preparedSession(claw)
	if err != nil {
		return chat.Accepted{}, err
	}
	if strings.TrimSpace(content) == "" {
		return chat.Accepted{}, store.InvalidError("消息不能为空")
	}
	return s.Chat.Accept(*session, content)
}

// Wake 立即触发一次唤醒；prompt 为空时使用 Claw 的唤醒指令或默认指令。
func (s *Service) Wake(ctx context.Context, id, prompt string) (chat.Accepted, error) {
	if err := ctx.Err(); err != nil {
		return chat.Accepted{}, err
	}
	claw, err := s.Get(id)
	if err != nil {
		return chat.Accepted{}, err
	}
	session, err := s.preparedSession(claw)
	if err != nil {
		return chat.Accepted{}, err
	}
	content := strings.TrimSpace(prompt)
	if content == "" {
		content = strings.TrimSpace(claw.WakePrompt)
	}
	if content == "" {
		content = DefaultWakePrompt
	}
	accepted, acceptErr := s.Chat.Accept(*session, content)
	if acceptErr == nil {
		if err := s.Store.TouchClawLastWake(claw.ID, time.Now().UnixMilli()); err != nil {
			logx.Warnf("Claw %s 更新上次唤醒时间失败：%v", shortID(claw.ID), err)
		}
	}
	s.recordRun(claw.ID, "manual", content, accepted, acceptErr)
	return accepted, acceptErr
}

// Webhook 是通用外部消息入口：令牌正确时把消息送进同一个 Claw 会话。
func (s *Service) Webhook(ctx context.Context, id, token, message string) (chat.Accepted, error) {
	if err := ctx.Err(); err != nil {
		return chat.Accepted{}, err
	}
	claw, err := s.Get(id)
	if err != nil {
		return chat.Accepted{}, err
	}
	if len(token) == 0 || subtle.ConstantTimeCompare([]byte(token), []byte(claw.WebhookToken)) != 1 {
		return chat.Accepted{}, ErrUnauthorized
	}
	content := strings.TrimSpace(message)
	if content == "" {
		return chat.Accepted{}, store.InvalidError("message 不能为空")
	}
	if len([]rune(content)) > 16000 {
		return chat.Accepted{}, store.InvalidError("外部消息最多 16000 个字")
	}
	session, err := s.preparedSession(claw)
	if err != nil {
		return chat.Accepted{}, err
	}
	accepted, acceptErr := s.Chat.Accept(*session, content)
	if acceptErr == nil {
		if err := s.Store.TouchClawLastWake(claw.ID, time.Now().UnixMilli()); err != nil {
			logx.Warnf("Claw %s 更新上次唤醒时间失败：%v", shortID(claw.ID), err)
		}
	}
	s.recordRun(claw.ID, "webhook", content, accepted, acceptErr)
	return accepted, acceptErr
}

func (s *Service) recordRun(clawID, source, prompt string, accepted chat.Accepted, acceptErr error) {
	id, err := nextID()
	if err != nil {
		logx.Warnf("Claw %s 记录运行失败：%v", shortID(clawID), err)
		return
	}
	run := model.ClawRun{ID: id, ClawID: clawID, Source: source, Prompt: prompt, Status: "accepted",
		CreatedAt: time.Now().UnixMilli()}
	if acceptErr != nil {
		run.Status = "error"
		run.Error = acceptErr.Error()
	} else if accepted.User != nil {
		run.MessageID = accepted.User.ID
	}
	if err := s.Store.AddClawRun(run); err != nil {
		logx.Warnf("Claw %s 保存运行记录失败：%v", shortID(clawID), err)
	}
}

// Run 启动周期调度器，直到 ctx 被取消。
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.Tick(ctx, now)
		}
	}
}

// Tick 检查所有到点的 Claw；now 由调用方传入，便于测试。
func (s *Service) Tick(ctx context.Context, now time.Time) {
	claws, err := s.Store.ListClaws()
	if err != nil {
		logx.Warnf("Claw 调度读取列表失败：%v", err)
		return
	}
	nowMS := now.UnixMilli()
	for _, claw := range claws {
		if ctx.Err() != nil {
			return
		}
		if !claw.ScheduleEnabled || claw.NextWakeAt == 0 || claw.NextWakeAt > nowMS {
			continue
		}
		session, err := s.preparedSession(&claw)
		if err != nil {
			logx.Warnf("Claw %s 的会话不可用：%v", shortID(claw.ID), err)
			continue
		}
		if s.Chat.Status(session.ID).Phase.IsBusy() {
			continue
		}
		minutes := claw.ScheduleMinutes
		if minutes < 1 {
			minutes = DefaultScheduleMinute
		}
		interval := int64(minutes) * 60_000
		next := claw.NextWakeAt + interval
		if next <= nowMS {
			next = nowMS + interval
		}
		expectedNext := claw.NextWakeAt
		claw.NextWakeAt = next
		claw.LastWakeAt = nowMS
		claw.UpdatedAt = nowMS
		advanced, err := s.Store.AdvanceClawWake(claw.ID, expectedNext, next, nowMS, minutes)
		if err != nil {
			logx.Warnf("Claw %s 推进下次唤醒时间失败：%v", shortID(claw.ID), err)
			continue
		}
		if !advanced {
			continue
		}
		prompt := strings.TrimSpace(claw.WakePrompt)
		if prompt == "" {
			prompt = DefaultWakePrompt
		}
		accepted, acceptErr := s.Chat.Accept(*session, prompt)
		s.recordRun(claw.ID, "schedule", prompt, accepted, acceptErr)
		if acceptErr != nil {
			logx.Warnf("Claw %s 定时唤醒失败：%v", shortID(claw.ID), acceptErr)
		}
	}
}

// ── 工作区 ──────────────────────────────────────────────────────────────

func (s *Service) workspaceDir(id string) string {
	return filepath.Join(s.Paths.DataDir, "claws", id)
}

func (s *Service) ensureWorkspace(claw model.Claw) error {
	dir := s.workspaceDir(claw.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	defaults := map[string]string{
		"AGENTS.md": fmt.Sprintf("# %s\n\n在这里记录这个 Claw 的工作说明、约束与长期目标；每次对话时会把内容附给模型。\n", claw.Name),
		"MEMORY.md": "# 记忆\n\n",
	}
	for name, content := range defaults {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func validFileName(name string) error {
	if !fileNamePattern.MatchString(name) {
		return store.InvalidError("工作区文件名只支持字母、数字、点、下划线和短横线，最长 64 个字符")
	}
	return nil
}

func (s *Service) Files(id string) ([]model.ClawFile, error) {
	claw, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	dir := s.workspaceDir(claw.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make([]model.ClawFile, 0, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, model.ClawFile{Name: entry.Name(), Size: info.Size(), UpdatedAt: info.ModTime().UnixMilli()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

type FileContent struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

func (s *Service) ReadFile(id, name string) (FileContent, error) {
	claw, err := s.Get(id)
	if err != nil {
		return FileContent{}, err
	}
	if err := validFileName(name); err != nil {
		return FileContent{}, err
	}
	path := filepath.Join(s.workspaceDir(claw.ID), name)
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return FileContent{}, store.ErrNotFound
		}
		return FileContent{}, err
	}
	if !info.Mode().IsRegular() {
		return FileContent{}, store.InvalidError("工作区文件不是普通文件")
	}
	if info.Size() > MaxFileBytes {
		return FileContent{}, store.InvalidError("工作区文件过大")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return FileContent{}, err
	}
	return FileContent{Name: name, Content: string(data)}, nil
}

// CreateFile 只在目标不存在时新建工作区文件；与编辑用的 WriteFile 分开，避免新建表单覆盖已有内容。
func (s *Service) CreateFile(id, name, content string) (FileContent, error) {
	claw, err := s.Get(id)
	if err != nil {
		return FileContent{}, err
	}
	if err := validFileName(name); err != nil {
		return FileContent{}, err
	}
	if len([]byte(content)) > MaxFileBytes {
		return FileContent{}, store.InvalidError("工作区文件超过 256 KiB")
	}
	dir := s.workspaceDir(claw.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return FileContent{}, err
	}
	path := filepath.Join(dir, name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return FileContent{}, ErrFileExists
		}
		return FileContent{}, err
	}
	if _, err := file.WriteString(content); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return FileContent{}, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return FileContent{}, err
	}
	return FileContent{Name: name, Content: content}, nil
}

func (s *Service) WriteFile(id, name, content string) (FileContent, error) {
	claw, err := s.Get(id)
	if err != nil {
		return FileContent{}, err
	}
	if err := validFileName(name); err != nil {
		return FileContent{}, err
	}
	if len([]byte(content)) > MaxFileBytes {
		return FileContent{}, store.InvalidError("工作区文件超过 256 KiB")
	}
	dir := s.workspaceDir(claw.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return FileContent{}, err
	}
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return FileContent{}, store.InvalidError("工作区文件不是普通文件")
	}
	temp, err := os.CreateTemp(dir, ".claw-file-*")
	if err != nil {
		return FileContent{}, err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return FileContent{}, err
	}
	if _, err := temp.WriteString(content); err != nil {
		_ = temp.Close()
		return FileContent{}, err
	}
	if err := temp.Close(); err != nil {
		return FileContent{}, err
	}
	if err := os.Rename(tempName, path); err != nil {
		return FileContent{}, err
	}
	return FileContent{Name: name, Content: content}, nil
}

func nextID() (string, error) {
	ids, err := store.MintOrderedIDs(1)
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
