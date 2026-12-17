package claw

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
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
	"microchat/internal/providers"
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

// ErrEntryExists：新建或重命名工作区路径时目标已经存在。
var ErrEntryExists = errors.New("claw workspace entry already exists")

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
	Provider        *string
	Model           *string
	ScheduleEnabled *bool
	ScheduleMinutes *int
	WakePrompt      *string
	PromptTemplate  *string
	ResetSchedule   *bool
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

// validateClawTarget：Claw 独立选择渠道与模型，不走普通会话的 Agent。
func (s *Service) validateClawTarget(provider, modelID string, allowDefaults bool) (string, string, error) {
	provider = strings.TrimSpace(provider)
	modelID = strings.TrimSpace(modelID)
	if provider == "" && modelID == "" {
		if !allowDefaults {
			return "", "", store.InvalidError("Claw 必须同时配置渠道和模型")
		}
		cfg, err := config.LoadConfig(s.Paths)
		if err != nil {
			return "", "", fmt.Errorf("读取默认配置失败：%w", err)
		}
		provider = strings.TrimSpace(cfg.Defaults.Provider)
		modelID = strings.TrimSpace(cfg.Defaults.Model)
	}
	if provider == "" || modelID == "" {
		return "", "", store.InvalidError("Claw 渠道和模型必须同时配置")
	}
	providersConfig, err := config.LoadProviders(s.Paths)
	if err != nil {
		return "", "", fmt.Errorf("读取渠道配置失败：%w", err)
	}
	found, ok := providersConfig.Get(provider)
	if !ok {
		return "", "", store.InvalidError(fmt.Sprintf("渠道 %q 不存在", provider))
	}
	if found.Disabled {
		return "", "", store.InvalidError(fmt.Sprintf("渠道 %q 已停用", provider))
	}
	if providers.SelectBackend(provider, modelID, providersConfig).Name == providers.BackendFallback {
		return "", "", store.InvalidError(fmt.Sprintf("模型 %q 在这种渠道下不可用", modelID))
	}
	return provider, modelID, nil
}

// Create 创建 Claw 的隐藏会话、工作区目录和配置记录；隐藏会话不绑定任何 Agent。
func (s *Service) Create(name, description, provider, modelID string) (model.Claw, error) {
	name, err := validName(name)
	if err != nil {
		return model.Claw{}, err
	}
	description, err = normalizeDescription(description)
	if err != nil {
		return model.Claw{}, err
	}
	provider, modelID, err = s.validateClawTarget(provider, modelID, true)
	if err != nil {
		return model.Claw{}, err
	}
	session, err := s.Store.CreateSessionWithArchive(model.Session{
		Provider: provider, Model: modelID, Title: name,
	}, nil, nil)
	if err != nil {
		return model.Claw{}, err
	}
	if err := s.Store.SetSessionAgent(session.ID, ""); err != nil {
		_ = s.Store.DeleteSession(session.ID)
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
		Provider: provider, Model: modelID,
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
	targetChanged := false
	if patch.Provider != nil || patch.Model != nil {
		if patch.Provider == nil || patch.Model == nil {
			return model.Claw{}, store.InvalidError("Claw 渠道和模型必须同时配置")
		}
		provider, modelID, err := s.validateClawTarget(*patch.Provider, *patch.Model, false)
		if err != nil {
			return model.Claw{}, err
		}
		targetChanged = provider != claw.Provider || modelID != claw.Model
		claw.Provider = provider
		claw.Model = modelID
	}
	if patch.PromptTemplate != nil {
		template := *patch.PromptTemplate
		if len([]rune(template)) > MaxPromptTemplateRunes {
			return model.Claw{}, store.InvalidError(fmt.Sprintf("Claw 系统提示词模板最多 %d 个字符", MaxPromptTemplateRunes))
		}
		if strings.TrimSpace(template) == "" {
			claw.PromptTemplate = ""
		} else {
			claw.PromptTemplate = template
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
	resetSchedule := patch.ResetSchedule != nil && *patch.ResetSchedule
	var nextWake *int64
	if !claw.ScheduleEnabled {
		claw.NextWakeAt = 0
		nextWake = &claw.NextWakeAt
	} else if resetSchedule || !previousEnabled || previousMinutes != claw.ScheduleMinutes || previousNext == 0 {
		claw.NextWakeAt = now + int64(claw.ScheduleMinutes)*60_000
		nextWake = &claw.NextWakeAt
	}
	claw.UpdatedAt = now
	if err := s.Store.UpdateClawSettings(claw.ID, claw.Name, claw.Description, claw.Provider, claw.Model,
		claw.ScheduleEnabled, claw.ScheduleMinutes, claw.WakePrompt, claw.PromptTemplate, nextWake, claw.UpdatedAt); err != nil {
		return model.Claw{}, err
	}
	if targetChanged {
		if err := s.Store.SetSessionModel(claw.SessionID, claw.Provider, claw.Model); err != nil {
			logx.Warnf("Claw %s 同步隐藏会话模型失败：%v", shortID(claw.ID), err)
		}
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

// preparedSession：按 Claw 自己的模板、渠道和模型构造本次调用；绝不继承任何 Agent 属性。
// 只服务本次调用，不写回 sessions，因而模板、工作区与模型改动下一次唤醒就会生效。
func (s *Service) preparedSession(claw *model.Claw) (*model.Session, error) {
	session, err := s.sessionFor(claw)
	if err != nil {
		return nil, err
	}
	rendered, warnings := s.renderPromptTemplate(claw, claw.PromptTemplate, DefaultClawBasePrompt)
	for _, warning := range warnings {
		logx.Warnf("Claw %s 系统提示词模板：%s", shortID(claw.ID), warning)
	}
	if strings.TrimSpace(rendered) == "" {
		rendered = DefaultClawBasePrompt
	}
	copySession := *session
	copySession.AgentID = ""
	copySession.Provider = claw.Provider
	copySession.Model = claw.Model
	copySession.SystemPrompt = rendered
	return &copySession, nil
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
		return store.InvalidError("工作区路径每段只支持字母、数字、点、下划线和短横线，最长 64 个字符")
	}
	return nil
}

const maxWorkspaceDepth = 8

func cleanWorkspacePath(raw string) (string, []string, error) {
	path := strings.Trim(strings.TrimSpace(raw), "/")
	if path == "" {
		return "", nil, store.InvalidError("工作区路径不能为空")
	}
	parts := strings.Split(path, "/")
	if len(parts) > maxWorkspaceDepth {
		return "", nil, store.InvalidError("工作区路径最多 8 层")
	}
	for _, part := range parts {
		if err := validFileName(part); err != nil {
			return "", nil, err
		}
	}
	clean := strings.Join(parts, "/")
	if len([]rune(clean)) > 512 {
		return "", nil, store.InvalidError("工作区路径过长")
	}
	return clean, parts, nil
}

func (s *Service) workspaceRoot(id string) (string, error) {
	dir := s.workspaceDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", store.InvalidError("工作区目录不可用")
	}
	return dir, nil
}

// resolveWorkspacePath 逐段检查父目录，拒绝经过符号链接或普通文件的路径。
func resolveWorkspacePath(root, raw string, createParents bool) (string, string, []string, error) {
	clean, parts, err := cleanWorkspacePath(raw)
	if err != nil {
		return "", "", nil, err
	}
	current := root
	for _, part := range parts[:len(parts)-1] {
		next := filepath.Join(current, part)
		info, err := os.Lstat(next)
		if os.IsNotExist(err) {
			if !createParents {
				return "", "", nil, store.ErrNotFound
			}
			if err := os.Mkdir(next, 0o700); err != nil && !os.IsExist(err) {
				return "", "", nil, err
			}
			info, err = os.Lstat(next)
			if err != nil {
				return "", "", nil, err
			}
		} else if err != nil {
			return "", "", nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", "", nil, store.InvalidError("工作区路径不是目录")
		}
		current = next
	}
	return filepath.Join(current, parts[len(parts)-1]), clean, parts, nil
}

func baseWorkspaceName(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

func (s *Service) Files(id string) ([]model.ClawFile, error) {
	claw, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	root, err := s.workspaceRoot(claw.ID)
	if err != nil {
		return nil, err
	}
	files := []model.ClawFile{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			files = append(files, model.ClawFile{Path: rel, Name: entry.Name(), Kind: "dir", UpdatedAt: info.ModTime().UnixMilli()})
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		files = append(files, model.ClawFile{Path: rel, Name: entry.Name(), Kind: "file",
			Size: info.Size(), UpdatedAt: info.ModTime().UnixMilli()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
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
	root, err := s.workspaceRoot(claw.ID)
	if err != nil {
		return FileContent{}, err
	}
	path, clean, _, err := resolveWorkspacePath(root, name, false)
	if err != nil {
		return FileContent{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return FileContent{}, store.ErrNotFound
		}
		return FileContent{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return FileContent{}, store.InvalidError("工作区路径不是普通文件")
	}
	if info.Size() > MaxFileBytes {
		return FileContent{}, store.InvalidError("工作区文件过大")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return FileContent{}, err
	}
	return FileContent{Name: clean, Content: string(data)}, nil
}

// CreateFile 只在目标不存在时新建工作区文件；父目录不存在时逐段创建。
func (s *Service) CreateFile(id, path, content string) (FileContent, error) {
	claw, err := s.Get(id)
	if err != nil {
		return FileContent{}, err
	}
	if len([]byte(content)) > MaxFileBytes {
		return FileContent{}, store.InvalidError("工作区文件超过 256 KiB")
	}
	root, err := s.workspaceRoot(claw.ID)
	if err != nil {
		return FileContent{}, err
	}
	full, clean, _, err := resolveWorkspacePath(root, path, true)
	if err != nil {
		return FileContent{}, err
	}
	if _, err := os.Lstat(full); err == nil {
		return FileContent{}, ErrEntryExists
	} else if !os.IsNotExist(err) {
		return FileContent{}, err
	}
	file, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return FileContent{}, ErrEntryExists
		}
		return FileContent{}, err
	}
	if _, err := file.WriteString(content); err != nil {
		_ = file.Close()
		_ = os.Remove(full)
		return FileContent{}, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(full)
		return FileContent{}, err
	}
	return FileContent{Name: clean, Content: content}, nil
}

// CreateDir 新建目录（允许一次创建多级父目录）；已存在返回 ErrEntryExists。
func (s *Service) CreateDir(id, path string) (model.ClawFile, error) {
	claw, err := s.Get(id)
	if err != nil {
		return model.ClawFile{}, err
	}
	root, err := s.workspaceRoot(claw.ID)
	if err != nil {
		return model.ClawFile{}, err
	}
	full, clean, _, err := resolveWorkspacePath(root, path, true)
	if err != nil {
		return model.ClawFile{}, err
	}
	if err := os.Mkdir(full, 0o700); err != nil {
		if os.IsExist(err) {
			return model.ClawFile{}, ErrEntryExists
		}
		return model.ClawFile{}, err
	}
	info, err := os.Lstat(full)
	if err != nil {
		return model.ClawFile{}, err
	}
	return model.ClawFile{Path: clean, Name: baseWorkspaceName(clean), Kind: "dir",
		UpdatedAt: info.ModTime().UnixMilli()}, nil
}

func (s *Service) WriteFile(id, name, content string) (FileContent, error) {
	claw, err := s.Get(id)
	if err != nil {
		return FileContent{}, err
	}
	if len([]byte(content)) > MaxFileBytes {
		return FileContent{}, store.InvalidError("工作区文件超过 256 KiB")
	}
	root, err := s.workspaceRoot(claw.ID)
	if err != nil {
		return FileContent{}, err
	}
	full, clean, _, err := resolveWorkspacePath(root, name, false)
	if err != nil {
		return FileContent{}, err
	}
	if info, err := os.Lstat(full); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return FileContent{}, store.InvalidError("工作区路径不是普通文件")
		}
	} else if !os.IsNotExist(err) {
		return FileContent{}, err
	}
	parent := filepath.Dir(full)
	temp, err := os.CreateTemp(parent, ".claw-file-*")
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
	if err := os.Rename(tempName, full); err != nil {
		return FileContent{}, err
	}
	return FileContent{Name: clean, Content: content}, nil
}

// Rename 重命名或移动文件/目录；目标已存在时拒绝覆盖。
func (s *Service) Rename(id, oldPath, newPath string) (string, error) {
	claw, err := s.Get(id)
	if err != nil {
		return "", err
	}
	root, err := s.workspaceRoot(claw.ID)
	if err != nil {
		return "", err
	}
	oldFull, oldClean, _, err := resolveWorkspacePath(root, oldPath, false)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(oldFull)
	if err != nil {
		if os.IsNotExist(err) {
			return "", store.ErrNotFound
		}
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || (!info.Mode().IsRegular() && !info.IsDir()) {
		return "", store.InvalidError("工作区路径不是普通文件或目录")
	}
	newFull, newClean, _, err := resolveWorkspacePath(root, newPath, false)
	if err != nil {
		return "", err
	}
	if oldClean == newClean {
		return newClean, nil
	}
	if info.IsDir() && strings.HasPrefix(newClean, oldClean+"/") {
		return "", store.InvalidError("不能把目录移动到自身内部")
	}
	if _, err := os.Lstat(newFull); err == nil {
		return "", ErrEntryExists
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Rename(oldFull, newFull); err != nil {
		return "", err
	}
	return newClean, nil
}

// DeletePath 删除工作区文件或目录；目录会连同内部内容一起删除。
func (s *Service) DeletePath(id, path string) error {
	claw, err := s.Get(id)
	if err != nil {
		return err
	}
	root, err := s.workspaceRoot(claw.ID)
	if err != nil {
		return err
	}
	full, _, _, err := resolveWorkspacePath(root, path, false)
	if err != nil {
		return err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return store.ErrNotFound
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return store.InvalidError("不能操作工作区中的符号链接")
	}
	if info.IsDir() {
		return os.RemoveAll(full)
	}
	if !info.Mode().IsRegular() {
		return store.InvalidError("工作区路径不是普通文件或目录")
	}
	return os.Remove(full)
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
