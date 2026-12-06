package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// OMP 的 session/list 不公开文件路径。按原生数据目录查找，只接受首部
// 同时匹配已共享工作区和原生会话 ID 的文件；不打开附件或子代理目录。
func findOMPJournal(ctx context.Context, dir, cwd, sessionID string) (*ompJournal, error) {
	root, err := ompSessionsRoot(dir)
	if err != nil {
		return nil, err
	}
	buckets, err := os.ReadDir(root)
	if err != nil {
		return nil, errors.New("无法读取 OMP 会话目录")
	}
	var legacy []string
	for _, bucket := range buckets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !bucket.IsDir() {
			continue
		}
		bucketPath := filepath.Join(root, bucket.Name())
		files, err := os.ReadDir(bucketPath)
		if err != nil {
			continue
		}
		for _, file := range files {
			name := file.Name()
			if !file.Type().IsRegular() || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			path := filepath.Join(bucketPath, name)
			if loc := ompJournalName.FindStringIndex(name); loc != nil {
				if name[loc[1]:len(name)-len(".jsonl")] != sessionID {
					continue
				}
				if journal, err := openOMPJournal(path, cwd, sessionID); err == nil {
					return journal, nil
				}
			} else {
				legacy = append(legacy, path)
			}
		}
	}
	for _, path := range legacy {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if journal, err := openOMPJournal(path, cwd, sessionID); err == nil {
			return journal, nil
		}
	}
	return nil, errors.New("在此工作区找不到原 OMP 会话的本地存档")
}

var ompJournalName = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d-\d{3}Z_`)

func ompSessionsRoot(dir string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("无法定位 OMP 用户目录")
	}
	configName := os.Getenv("PI_CONFIG_DIR")
	if configName == "" {
		configName = ".omp"
	}
	config := filepath.Join(home, configName)
	profile, ok := os.LookupEnv("OMP_PROFILE")
	if !ok {
		profile = os.Getenv("PI_PROFILE")
	}
	profile = strings.TrimSpace(profile)
	if profile == "default" {
		profile = ""
	}
	if profile != "" && (!filepath.IsLocal(profile) || strings.ContainsAny(profile, `/\`)) {
		return "", errors.New("OMP 配置档名称无效")
	}
	if profile != "" {
		config = filepath.Join(config, "profiles", profile)
	}
	agentDir := filepath.Join(config, "agent")
	if profile == "" {
		if custom := os.Getenv("PI_CODING_AGENT_DIR"); custom != "" {
			if !filepath.IsAbs(custom) {
				custom = filepath.Join(dir, custom)
			}
			if legacy := strings.TrimSpace(os.Getenv("PI_PROFILE")); legacy == "" || filepath.Clean(custom) != filepath.Join(home, configName, "profiles", legacy, "agent") {
				if filepath.Clean(custom) != agentDir {
					return filepath.Join(custom, "sessions"), nil
				}
			}
		}
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" && (runtime.GOOS == "linux" || runtime.GOOS == "darwin") {
		if !filepath.IsAbs(xdg) {
			xdg = filepath.Join(dir, xdg)
		}
		base := filepath.Join(xdg, "omp")
		if profile != "" {
			base = filepath.Join(base, "profiles", profile)
		}
		if info, err := os.Stat(base); err == nil && info.IsDir() {
			return filepath.Join(base, "sessions"), nil
		}
	}
	return filepath.Join(agentDir, "sessions"), nil
}

type ompJournal struct {
	file      *os.File
	info      os.FileInfo
	body      int64
	sessionID string
	title     string
	legacy    bool
}

func openOMPJournal(path, cwd, sessionID string) (*ompJournal, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("不是本地 OMP 会话文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	j := &ompJournal{file: f, info: info, sessionID: sessionID}
	if err := j.readHeader(cwd); err != nil {
		_ = f.Close()
		return nil, err
	}
	return j, nil
}

func (j *ompJournal) readHeader(cwd string) error {
	type journalHeader struct {
		Type    string `json:"type"`
		ID      string `json:"id"`
		CWD     string `json:"cwd"`
		Title   string `json:"title"`
		Origin  string `json:"origin"`
		Version int    `json:"version"`
	}
	var header journalHeader
	reader := bufio.NewReader(io.NewSectionReader(j.file, 0, j.info.Size()))
	read := func() error {
		line, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return err
		}
		j.body += int64(len(line))
		return json.Unmarshal(line, &header)
	}
	if err := read(); err != nil {
		return err
	}
	slot, title := header.Type == "title", header.Title
	if slot {
		header = journalHeader{}
		if err := read(); err != nil {
			return err
		}
	}
	if header.Type != "session" || header.ID != j.sessionID || header.CWD != cwd || header.Origin == "chrome" {
		return errors.New("OMP 存档不属于此工作区的会话")
	}
	if header.Version > 3 {
		return errors.New("不支持此版本的 OMP 会话存档")
	}
	j.legacy = header.Version < 2
	if !slot {
		title = header.Title
	}
	title = strings.TrimSpace(title)
	if validLabel(title, 512) {
		j.title = title
	}
	return j.readableSnapshot()
}

func (j *ompJournal) unchanged() error {
	info, err := j.file.Stat()
	if err == nil && os.SameFile(j.info, info) && j.info.Size() == info.Size() && j.info.ModTime().Equal(info.ModTime()) {
		if current, err := os.Stat(j.file.Name()); err == nil && os.SameFile(j.info, current) {
			return nil
		}
	}
	return errors.New("OMP 存档已变化，请重新打开会话")
}

// 读取固定于打开时的字节范围。原生会话向尾部续写不会使该范围失效。
func (j *ompJournal) readableSnapshot() error {
	info, err := os.Stat(j.file.Name())
	if err == nil && os.SameFile(j.info, info) && (info.Size() > j.info.Size() ||
		info.Size() == j.info.Size() && info.ModTime().Equal(j.info.ModTime())) {
		return nil
	}
	return errors.New("OMP 存档已变化，请重新打开会话")
}

// 按 OMP 文档的持久叶与 parentId 逆序读取，而不是回放压缩后的模型上下文。
// 游标给出已验证分支上的文件位置，因此每页不必重扫较新的历史。
type ompReverseLines struct {
	j       *ompJournal
	lo, hi  int64
	pending int64
	buf     [64 << 10]byte
	long    []byte
}

func (r *ompReverseLines) prefix(end int64) ([]byte, error) {
	if end <= r.lo || end > r.hi {
		r.lo = max(r.j.body, end-int64(len(r.buf)))
		r.hi = end
		if _, err := r.j.file.ReadAt(r.buf[:end-r.lo], r.lo); err != nil {
			return nil, err
		}
	}
	return r.buf[:end-r.lo], nil
}

func (r *ompReverseLines) next() (int64, int64, []byte, error) {
	end := r.pending
	if end <= r.j.body {
		return 0, 0, nil, io.EOF
	}
	prefix, err := r.prefix(end)
	if err != nil {
		return 0, 0, nil, err
	}
	if prefix[len(prefix)-1] == '\n' {
		end--
	}
	start := end
	for start > r.j.body {
		prefix, err := r.prefix(start)
		if err != nil {
			return 0, 0, nil, err
		}
		if i := bytes.LastIndexByte(prefix, '\n'); i >= 0 {
			start = r.lo + int64(i) + 1
			break
		}
		start = r.lo
	}
	r.pending = start - 1
	if start >= r.lo && end <= r.hi {
		return start, end, r.buf[start-r.lo : end-r.lo], nil
	}
	if size := end - start; size > int64(cap(r.long)) {
		r.long = make([]byte, size)
	} else {
		r.long = r.long[:size]
	}
	if _, err := r.j.file.ReadAt(r.long, start); err != nil {
		return 0, 0, nil, err
	}
	return start, end, r.long, nil
}

type ompJournalEntry struct {
	Type       string          `json:"type"`
	ID         string          `json:"id"`
	ParentID   string          `json:"parentId"`
	ActiveLeaf json.RawMessage `json:"activeLeafId"`
	Title      string          `json:"title"`
	Source     string          `json:"source"`
	Message    struct {
		Role string `json:"role"`
	} `json:"message"`
}

func (e ompJournalEntry) selectedLeaf() (string, error) {
	if len(e.ActiveLeaf) == 0 {
		return e.ID, nil
	}
	var leaf string
	if err := json.Unmarshal(e.ActiveLeaf, &leaf); err != nil {
		return "", errors.New("OMP 存档的分支标记无效")
	}
	return leaf, nil
}

func (r *ompReverseLines) entry(ctx context.Context) (ompJournalEntry, int64, []byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return ompJournalEntry{}, 0, nil, err
		}
		start, end, line, err := r.next()
		if err != nil {
			return ompJournalEntry{}, 0, nil, err
		}
		var entry ompJournalEntry
		if json.Unmarshal(line, &entry) != nil || entry.Type == "" || entry.Type == "session" || entry.Type == "title" || (!r.j.legacy && !validLabel(entry.ID, 512)) {
			// OMP 的 JSONL 加载器也跳过损坏的孤立行；缺失的分支父项另行报错。
			continue
		}
		if r.j.legacy {
			entry.ID = strconv.FormatInt(start, 10)
		}
		return entry, end, line, nil
	}
}

func (r *ompReverseLines) activeLeaf(ctx context.Context) (ompJournalEntry, int64, []byte, error) {
	entry, end, line, err := r.entry(ctx)
	if err != nil || r.j.legacy {
		return entry, end, line, err
	}
	leaf, err := entry.selectedLeaf()
	if err != nil || leaf == entry.ID {
		return entry, end, line, err
	}
	if leaf == "" {
		return ompJournalEntry{}, 0, nil, io.EOF
	}
	var fallback int64
	for {
		entry, end, line, err = r.entry(ctx)
		if err == io.EOF && fallback != 0 {
			// OMP 在延后写入的活动叶已被移除时，退到最近自行选叶的记录。
			r.pending = fallback
			return r.entry(ctx)
		}
		if err != nil || entry.ID == leaf {
			return entry, end, line, err
		}
		selected, err := entry.selectedLeaf()
		if err != nil {
			return ompJournalEntry{}, 0, nil, err
		}
		if fallback == 0 && selected == entry.ID {
			fallback = end
		}
	}
}

func (r *ompReverseLines) parent(ctx context.Context, id string) (ompJournalEntry, int64, []byte, error) {
	if id == "" && !r.j.legacy {
		return ompJournalEntry{}, 0, nil, io.EOF
	}
	for {
		entry, end, line, err := r.entry(ctx)
		if err == io.EOF && !r.j.legacy {
			err = errors.New("OMP 存档缺少活动分支的父记录")
		}
		if err != nil || r.j.legacy || entry.ID == id {
			return entry, end, line, err
		}
	}
}

func ompLastUser(ctx context.Context, dir, cwd, sessionID string) (string, error) {
	j, err := findOMPJournal(ctx, dir, cwd, sessionID)
	if err != nil {
		return "", err
	}
	defer j.file.Close()
	r := &ompReverseLines{j: j, pending: j.info.Size()}
	entry, _, _, err := r.activeLeaf(ctx)
	for err == nil {
		if entry.Type == "message" && entry.Message.Role == "user" {
			return entry.ID, j.unchanged()
		}
		entry, _, _, err = r.parent(ctx, entry.ParentID)
	}
	if err == io.EOF {
		return "", j.unchanged()
	}
	return "", err
}

// 按活动分支计数，保留纯附件轮次，也不把分片当作多条用户消息。
func (j *ompJournal) userTurns(ctx context.Context) (int, error) {
	r := &ompReverseLines{j: j, pending: j.info.Size()}
	entry, _, _, err := r.activeLeaf(ctx)
	turns := 0
	for err == nil {
		if entry.Type == "message" && entry.Message.Role == "user" {
			turns++
		}
		entry, _, _, err = r.parent(ctx, entry.ParentID)
	}
	if err != io.EOF {
		return 0, err
	}
	return turns, j.readableSnapshot()
}

var ompCursorKey = sync.OnceValues(func() ([32]byte, error) {
	var key [32]byte
	_, err := rand.Read(key[:])
	return key, err
})

func (j *ompJournal) cursorMAC(position []byte) ([]byte, error) {
	key, err := ompCursorKey()
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key[:])
	fmt.Fprintf(mac, "%s\x00%s\x00", j.sessionID, j.file.Name())
	mac.Write(position)
	return mac.Sum(nil), nil
}

func (j *ompJournal) before(end int64, cutoff int, line []byte) (string, error) {
	var b [16 + 2*sha256.Size]byte
	binary.BigEndian.PutUint64(b[:8], uint64(end))
	binary.BigEndian.PutUint64(b[8:16], uint64(cutoff))
	anchor := sha256.Sum256(line)
	copy(b[16:], anchor[:])
	mac, err := j.cursorMAC(b[:16+sha256.Size])
	if err != nil {
		return "", err
	}
	copy(b[16+sha256.Size:], mac)
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func (j *ompJournal) parseBefore(before string) (int64, int, [sha256.Size]byte, error) {
	invalid := errors.New("OMP 历史游标已失效，请重新打开会话")
	var anchor [sha256.Size]byte
	var b [16 + 2*sha256.Size]byte
	if len(before) != base64.RawURLEncoding.EncodedLen(len(b)) {
		return 0, 0, anchor, invalid
	}
	n, err := base64.RawURLEncoding.Strict().Decode(b[:], []byte(before))
	if err != nil || n != len(b) {
		return 0, 0, anchor, invalid
	}
	end := int64(binary.BigEndian.Uint64(b[:8]))
	if end <= j.body || end > j.info.Size() {
		return 0, 0, anchor, invalid
	}
	mac, err := j.cursorMAC(b[:16+sha256.Size])
	if err != nil {
		return 0, 0, anchor, err
	}
	if !hmac.Equal(mac, b[16+sha256.Size:]) {
		return 0, 0, anchor, invalid
	}
	copy(anchor[:], b[16:])
	return end, int(binary.BigEndian.Uint64(b[8:16])), anchor, nil
}

func (j *ompJournal) page(ctx context.Context, before string) ([]remoteMessage, string, error) {
	r := &ompReverseLines{j: j, pending: j.info.Size()}
	var cutoff int
	var entry ompJournalEntry
	var end int64
	var line []byte
	var err error
	if before == "" {
		entry, end, line, err = r.activeLeaf(ctx)
	} else {
		var anchor [sha256.Size]byte
		if r.pending, cutoff, anchor, err = j.parseBefore(before); err != nil {
			return nil, "", err
		}
		entry, end, line, err = r.entry(ctx)
		if err == io.EOF || err == nil && sha256.Sum256(line) != anchor {
			return nil, "", errors.New("OMP 历史游标已失效，请重新打开会话")
		}
	}
	messages := make([]remoteMessage, 0, remotePageMessages)
	used := 0
	next := ""
page:
	for err == nil {
		if role := entry.Message.Role; entry.Type == "message" && (role == "user" || role == "assistant") {
			text, textErr := ompVisibleText(line)
			if textErr != nil {
				return nil, "", textErr
			}
			if cutoff > len(text) {
				return nil, "", errors.New("OMP 历史游标已失效，请重新打开会话")
			}
			if cutoff == 0 {
				cutoff = len(text)
			}
			for cutoff > 0 {
				start := max(0, cutoff-remotePageBytes)
				for !utf8.RuneStart(text[start]) {
					start++
				}
				if len(messages) == remotePageMessages || used+(cutoff-start) > remotePageBytes {
					next, err = j.before(end, cutoff, line)
					break page
				}
				piece := text[start:cutoff]
				if len(piece) != len(text) {
					// 不让一页的小片段持有整条大消息的后备存储。
					piece = strings.Clone(piece)
				}
				key := sha256.Sum256([]byte(j.sessionID + "\x00" + entry.ID + "\x00" + strconv.Itoa(start)))
				messages = append(messages, remoteMessage{
					ID: base64.RawURLEncoding.EncodeToString(key[:]), Role: role,
					Text: piece,
				})
				used += cutoff - start
				cutoff = start
			}
		}
		entry, end, line, err = r.parent(ctx, entry.ParentID)
	}
	if err != nil && err != io.EOF {
		return nil, "", err
	}
	if err := j.readableSnapshot(); err != nil {
		return nil, "", err
	}
	slices.Reverse(messages)
	return messages, next, nil
}

func ompVisibleText(line []byte) (string, error) {
	var m struct {
		Message struct {
			Content ompTextContent `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return "", errors.New("OMP 存档的消息内容无效")
	}
	return string(m.Message.Content), nil
}

type ompTextContent string

func (c *ompTextContent) UnmarshalJSON(data []byte) error {
	switch data[0] {
	case '"':
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		*c = ompTextContent(text)
	case '[':
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(data, &blocks); err != nil {
			return err
		}
		text := make([]string, 0, len(blocks))
		for _, block := range blocks {
			if block.Type == "text" && block.Text != "" {
				text = append(text, block.Text)
			}
		}
		*c = ompTextContent(strings.Join(text, ""))
	}
	return nil
}
