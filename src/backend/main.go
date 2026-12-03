// microchat 后端 —— 主体代码（旧版 Rust 已删，现在只有这一份实现）。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"microchat/internal/abilities"
	"microchat/internal/chat"
	"microchat/internal/compact"
	"microchat/internal/config"
	"microchat/internal/flow"
	"microchat/internal/logx"
	"microchat/internal/model"
	"microchat/internal/providers"
	"microchat/internal/queue"
	"microchat/internal/registry"
	"microchat/internal/reroll"
	"microchat/internal/server"
	"microchat/internal/store"
	"microchat/internal/task"
	"microchat/internal/title"
	"microchat/internal/turn"
	"microchat/internal/update"
)

func main() {
	// 与旧版同名：目录可用环境变量覆盖（MICROCHAT_CONFIG_DIR / MICROCHAT_DATA_DIR）
	paths := config.LoadPaths()
	flag.StringVar(&paths.ConfigDir, "config", paths.ConfigDir, "配置目录（含 agents.json 等）")
	flag.StringVar(&paths.DataDir, "data", paths.DataDir, "数据目录（含 microchat.db）")
	addr := flag.String("addr", "", "监听地址（留空 = 用 config.json 的 server.host:port）")
	webAddr := flag.String("web-addr", "127.0.0.1:8788", "网页入口监听地址")
	webDir := flag.String("web-dir", "", "Vite 构建产物目录（留空仅提供 API）")
	// 直操模式：**同进程**调 internal/*（不起服务、不发 HTTP、不开 TUI），打印结果就退出。
	// 用 bool 而不是"`-debug` 吃掉下一个参数"：Go 的 flag 在第一个非 flag 参数处停下，
	// 于是 `-debug new --title X` 里的 `--title X` 会原样落进 flag.Args()，由 debug.go 自己解析。
	debugMode := flag.Bool("debug", false, "直操模式：-debug <op> [参数…]（同进程调 internal/*，不起服务）")
	flag.Parse()

	cfg, err := config.LoadConfig(paths)
	if err != nil {
		fatal("读配置失败: %v", err)
	}
	// `agents.json` 里的能力开关：未知的能力 id **在启动时就报清楚** ——
	// 写了不生效（比如把 `abilities` 拼错、或写了个不存在的 id）是最难查的一类问题。
	// 顺带把 `providers.json` 读进来：**一启动就要对每个渠道问一次模型列表**（见下面那段）。
	_, agents, providerConfig, err := config.Load(paths)
	if err != nil {
		fatal("读 agents.json 失败: %v", err)
	}
	if err := abilities.Validate(agents); err != nil {
		fatal("agents.json 的能力开关不合法: %v", err)
	}
	if err := providers.ValidateConfig(providerConfig); err != nil {
		fatal("providers.json 不合法: %v", err)
	}
	if err := agents.ValidateSegments(); err != nil {
		fatal("agents.json 的提示词段不合法: %v", err)
	}
	if err := agents.ValidatePromptEntries(); err != nil {
		fatal("agents.json 的 prompt_entries 不合法: %v", err)
	}
	for _, agent := range agents.Agents {
		if agent.Kind != "flow" {
			continue
		}
		if agent.Flow == nil {
			fatal("agents.json 的 FlowAgent %q 缺少 flow 图", agent.ID)
		}
		if err := flow.Validate(*agent.Flow); err != nil {
			fatal("agents.json 的 FlowAgent %q 图不合法: %v", agent.ID, err)
		}
	}
	// 给了 -debug 就**只干这一件事**：在监听端口之前就退出（也别进 TUI）。
	if *debugMode {
		os.Exit(runDebug(paths, cfg, flag.Args()))
	}

	// 单实例守卫：**同一个 data 目录只允许一个实例在跑**（TG 长轮询同一个 token 只允许一个
	// 消费者、SQLite 同库两写、端口也只能一个听）。已有活实例 ⇒ 先 SIGTERM 它再接管 ——
	// 见 `acquireInstanceLock`。放在 `-debug` 之后：直操模式本来就允许多开，不拿锁。
	releaseLock, err := acquireInstanceLock(paths.DataDir)
	if err != nil {
		fatal("单实例锁: %v", err)
	}
	defer releaseLock()
	gate, err := server.NewAccessGate(paths)
	if err != nil {
		fatal("读取安全设置失败: %v", err)
	}

	if *addr == "" {
		*addr = fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	}

	// **一个二进制，一副面孔**（用户 2026-09-29 定）：起来就**既对外服务、又在终端里能直接聊**。
	// TUI 与别的客户端走**同一条 HTTP 契约**（回环到自己的端口）⇒ 接口天天被主力界面跑着，不会烂。
	// 唯一自动处理的情形：**没有 TTY**（丢进 tmux 重定向到日志文件那种）⇒ 不进 TUI，只服务。

	st, err := store.Open(paths.DataDir + "/microchat.db")
	if err != nil {
		fatal("打开数据库失败: %v", err)
	}
	defer st.Close()

	version, _ := st.UserVersion()

	// 三份状态各管一段：`task` = 身份与生死，`turn` = 流细节，`chat` = 一轮怎么跑。
	// 都是**进程内**的（不进库）：重启后"没有生成在跑"是诚实的事实。
	turns := turn.NewRegistry()
	tasks := task.NewRegistry()
	chatService := chat.New(st, paths, turns, tasks)
	compactService := compact.New(st, paths, turns, tasks)
	// 队列任务（2026-11-01 用户定）：一串原子任务**串行**跑 —— 一步失败整个队列结束，可随时取消。
	// 队列本身不认识压缩，只知道"有个 Runner 能把一步跑完"（适配器在下面）。
	queueService := queue.New(st, tasks)
	queueService.Runner = compactStepper{store: st, compact: compactService}
	// 重摇：**把"最后那条 assistant 回复"重摇几版、挑一版定下来**（候选只在内存里）。
	// 装配借的就是 `chat`（`RerollMessages`）—— 重摇与一轮对话共用同一份拼装，没有第二份。
	rerollService := reroll.New(st, paths, turns, tasks, chatService)
	// FlowAgent 的消息重摇执行图（不是普通 Prompt 装配）。
	// 摘要重摇借 compact 的"只生成、不落库"半程 —— 摘要不许绕过 compact 自己拼请求。
	// 适配器把 `compact.Generated` 翻成 `reroll.GeneratedSummary`（字段同名逐个搬）。
	rerollService.Summaries = summaryRoller{compact: compactService}
	// 反向也点一下：**新消息一到 ⇒ 候选全清**（候选只属于"当前那条尾巴"）。
	chatService.Candidates = rerollService
	// 起标题挂在一轮生成上（拿到回复之后自动一次）—— 与压缩同一条口径：能力的事归能力
	chatService.Titles = title.New(st, paths, tasks)
	// 自动压缩也挂在一轮生成上（翻 idle 之后自己挂号跑）—— 同一条"消费方定义接口"的路。
	chatService.Compactor = autoCompactor{svc: compactService}

	// **先真听上端口再报告启动成功**：端口被占这类启动失败必须留在终端上看得见。
	// 所有运行日志统一写 stderr；debug 模式的机器输出仍只写 stdout。
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fatal("监听 %s 失败: %v（已经有一个在跑？用 -addr 换个端口，或先把它停了）", *addr, err)
	}
	logx.Infof("microchat 起在 http://%s（数据 %s，配置 %s，user_version=%d）",
		*addr, paths.DataDir, paths.ConfigDir, version)
	webServer := server.New(st, cfg, paths, chatService, compactService, rerollService, tasks, queueService)
	api := webServer.Handler()
	apiEntry := &http.Server{Handler: server.WithAllowedHosts(gate.Handler(api, nil)), DisableGeneralOptionsHandler: true}
	go func() {
		if err := apiEntry.Serve(listener); err != nil {
			fatal("API 服务退出: %v", err)
		}
	}()
	if *webDir != "" {
		webListener, err := net.Listen("tcp", *webAddr)
		if err != nil {
			fatal("监听网页入口 %s 失败: %v", *webAddr, err)
		}
		logx.Infof("网页入口起在 http://%s", webListener.Addr())
		web := http.FileServer(http.Dir(*webDir))
		webEntry := &http.Server{Handler: server.WithAllowedHosts(gate.Handler(api, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// build.json 随网页提供；即使沿用原前端产物，也能认出新的后端进程。
			if r.URL.Path == "/build.json" {
				w.Header().Set("X-Microchat-Started-At", update.ProcessStartedAt())
			}
			web.ServeHTTP(w, r)
		}))), DisableGeneralOptionsHandler: true}
		go func() {
			if err := webEntry.Serve(webListener); err != nil {
				fatal("网页服务退出: %v", err)
			}
		}()
	}

	// **一启动就去问每个渠道有哪些模型**（用户 2026-09-30 定）：会话里绑的是模型的**字符串 id**
	// （`provider` + `upstream_id`，不是 UUID）⇒ 列表随时可以重建，每次打开软件重建一遍最省事。
	// 三条口径：整批放**后台**（绝不阻塞启动与界面）、逐渠道各自挂号 `refresh_models` 的 Task、
	// **失败只 log**（不弹错、不退出）。关掉它：`config.json` 的 `server.refresh_models_on_start`（默认 true）。
	if cfg.RefreshModelsOnStart() {
		go refreshModelsOnStart(st, tasks, cfg, providerConfig.Providers)
	}

	// 2026-11-01：TUI **删了**（用户：「砍掉CLI对话器，只保留服务web前端的功能」）。
	// 于是这里只剩一件事：把服务挂着跑到被杀。
	select {}
}

// refreshModelsOnStart：**启动时的自动刷新**（跑在后台 goroutine 里；见 main 里那段注释）。
//
// 这里只"记账"：每个渠道的结果落一行日志 —— **失败只 log**（不弹错、不退出、不挡界面）。
// 真正的编排（跳过谁 / 顺序 / 失败不响）在 `refreshModels` 与 `registry.RefreshAll`。
func refreshModelsOnStart(st *store.Store, tasks *task.Registry, cfg config.Config, list []config.Provider) {
	outcomes := refreshModels(st, tasks, cfg, list)
	if len(outcomes) == 0 {
		return // 一个渠道都没配：什么都不说
	}
	failed := 0
	for _, outcome := range outcomes {
		switch {
		case outcome.Error != "":
			failed++
			logx.Errorf("启动刷新模型：渠道 %s 失败（%s）", outcome.Provider, outcome.Error)
		case outcome.Skipped != "":
			logx.Warnf("启动刷新模型：跳过渠道 %s（%s）", outcome.Provider, outcome.Skipped)
		default:
			// 挂了筛选器就多说一句"筛掉了几个"（2026-10-22）：不然"拉 470 个、导入 12 个"
			// 这件事在日志里看不见，排查"模型怎么少了"要翻配置才知道有筛选器。
			if outcome.Filtered > 0 {
				logx.Infof("启动刷新模型：渠道 %s 导入 %d 个模型（筛选器挡掉 %d 个；没见到的删了 %d 条）",
					outcome.Provider, outcome.Models, outcome.Filtered, outcome.Removed)
				continue
			}
			logx.Infof("启动刷新模型：渠道 %s 拉到 %d 个模型（没见到的删了 %d 条）",
				outcome.Provider, outcome.Models, outcome.Removed)
		}
	}
	if failed > 0 {
		logx.Warnf("启动刷新模型：%d 个渠道，失败 %d 个", len(outcomes), failed)
	} else {
		logx.Infof("启动刷新模型：%d 个渠道，失败 %d 个", len(outcomes), failed)
	}
}

// refreshModels：**启动与 `-debug refresh-models` 共用的那一段** —— 逐渠道（**串行**）刷一遍。
//
// 注入给 `registry.RefreshAll` 的就是"挂号 + 刷 + 收尾"这一下：每个渠道**各自一个
// `refresh_models` 的 Task**（后台活都要挂号），失败记在 Task 上、也记进 `Outcome.Error`。
// 编排（跳过谁、顺序、失败不影响别的）只有一份，在 registry 那边（那一份好单测）。
func refreshModels(st *store.Store, tasks *task.Registry, cfg config.Config, list []config.Provider) []registry.Outcome {
	applied := make([]config.Provider, 0, len(list))
	for _, provider := range list {
		applied = append(applied, cfg.WithIdentity(provider)) // 服务器级默认特征（与 HTTP 那条路同一处规则）
	}
	return registry.RefreshAll(applied, func(provider config.Provider) registry.Outcome {
		guard := tasks.Begin(task.KindRefreshModels, nil, "刷新模型 · "+provider.ID)
		defer guard.Interrupted() // Go 没有 Drop：兜底那一行必须在（忘了收就记成"中断"）
		outcome, err := registry.RefreshOne(provider, st)
		if err != nil {
			guard.Fail(err.Error())
			outcome.Error = err.Error()
			return outcome
		}
		guard.Succeed()
		return outcome
	})
}

// fatal：启动失败只输出一条规范错误日志到 stderr 后退出。
func fatal(format string, args ...any) {
	logx.Errorf(format, args...)
	os.Exit(1)
}

// acquireInstanceLock：同 data 目录单实例 —— 已有活实例就 SIGTERM 它（最多等 ~3s），再写自己的 pid。
// 返回 release 函数（defer 调；删除自己的锁 —— 只能删自己的，别删别人的）。
//
// 为什么必须单实例：TG bot 长轮询**同一个 token 只允许一个消费者**（第二个实例会一直
// `conflict: terminated by other getUpdates request` 刷屏）、SQLite 同库两写、端口只能一个听。
// 锁文件 `<dataDir>/microchat.pid`（随手写、不进库），内容就是 pid，不认 pid 之外的格式。
func acquireInstanceLock(dataDir string) (release func(), err error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("建数据目录 %s 失败: %w", dataDir, err)
	}
	path := filepath.Join(dataDir, "microchat.pid")

	// 已有活实例（且不是自己）：请它退场，再等它真退出 —— 它手里的 TG 长轮询 / 端口还没交出来。
	if old, alive := liveInstancePID(path); alive {
		if err := syscall.Kill(old, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return nil, fmt.Errorf("给旧实例（pid %d）发 SIGTERM 失败: %w", old, err)
		}
		if !waitPIDGone(old, 3*time.Second) {
			return nil, fmt.Errorf("旧实例（pid %d）收到 SIGTERM 后 3s 内没退出；"+
				"请先把它停了（kill %d），再起这个", old, old)
		}
	}

	// 陈旧锁 / 没锁：直接覆盖成自己的 pid（pid == 自己也算陈旧，不杀自己）。
	if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return nil, fmt.Errorf("写锁文件 %s 失败: %w", path, err)
	}
	return func() {
		// 只能删自己的：锁可能已被后来的实例接管，删别人的锁 = 替别人解锁。
		if b, readErr := os.ReadFile(path); readErr == nil && strings.TrimSpace(string(b)) == strconv.Itoa(os.Getpid()) {
			_ = os.Remove(path)
		}
	}, nil
}

// liveInstancePID：读锁文件里的 pid 并判活。**pid == 自己**视为陈旧（同进程重启的测试场景），
// 不杀自己；文件缺失 / 内容不是正整数 ⇒ 视为没有实例（陈旧锁由调用方覆盖）。
func liveInstancePID(path string) (int, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return pid, false
	}
	return pid, pidAlive(pid)
}

// pidAlive：`kill(pid, 0)` 探活 —— nil / EPERM 都算活着（EPERM = 进程在，只是不归我们管），
// ESRCH = 死了。
//
// 僵尸（Z）例外：kill 说"在"，但它其实已经死了、只是父进程还没收尸 ⇒ 当死。
// 不认这一档的话，被杀掉的旧实例若暂时成了僵尸，"杀旧实例"会白等 3 秒再报一个
// 说不清的错（`kill <pid>` 对僵尸也无能为力）。
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	if zombie(pid) {
		return false
	}
	return true
}

// zombie：`/proc/<pid>/stat` 的 state 是不是 Z。读不到（非 Linux / 权限）就不当僵尸 ——
// 宁可退回到 kill 的判断，也不要把活实例误判成死的（那会去覆盖它的锁）。
//
// stat 的格式是 `pid (comm) state ...`，而 comm 里可能有空格和括号 ⇒ 取**最后一个 `)`**
// 之后的第一个字段才是 state（按 Fields 数第 3 个字段在进程名带空格时会错位）。
func zombie(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	at := strings.LastIndexByte(string(b), ')')
	if at < 0 || at+1 >= len(b) {
		return false
	}
	fields := strings.Fields(string(b[at+1:]))
	return len(fields) > 0 && fields[0] == "Z"
}

// waitPIDGone：每 100ms 看一眼，等 pid 退出（SIGTERM 到进程真消失有间隔）。
func waitPIDGone(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if !pidAlive(pid) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// summaryRoller：摘要重摇的生成器适配器（`reroll.SummaryGenerator` 的唯一实现）——
// 把 `compact` 的"只生成、不落库"半程接给 reroll。形状刻意不同名：reroll 不认识 compact 的包。
type summaryRoller struct{ compact *compact.Service }

func (r summaryRoller) RegenerateSummary(ctx context.Context, session model.Session, summaryID string) (reroll.GeneratedSummary, error) {
	generated, err := r.compact.RegenerateSummary(ctx, session, summaryID)
	if err != nil {
		return reroll.GeneratedSummary{}, err
	}
	return reroll.GeneratedSummary{
		Text: generated.Text, Tokens: generated.Tokens, Provider: generated.Provider,
		Model: generated.Model, PromptVersion: generated.PromptVersion, Usage: generated.Usage,
	}, nil
}

// autoCompactor：把 `compact.Service` 适配成 `chat.Compactor`（接口在消费方那侧定义 —— 同 reroll 的套路）。
// compactStepper：把**队列的一步**落成一次压缩 —— 阻塞到这一发有结局（队列就靠它串行）。
//
// 与 `autoCompactor` 只差一处：那个是"一轮生成收尾时顺手压"，手上已经有 session；
// 这个只有 id（队列里存的就是 id），所以要自己取一次。**跑法完全一样**（同一支笔）。
type compactStepper struct {
	store   *store.Store
	compact *compact.Service
}

func (c compactStepper) RunStep(ctx context.Context, step queue.Step) error {
	session, err := c.store.GetSession(step.SessionID)
	if err != nil {
		return err
	}
	return autoCompactor{svc: c.compact}.Compact(ctx, *session, step.Blocks)
}

type autoCompactor struct{ svc *compact.Service }

func (a autoCompactor) Compact(ctx context.Context, session model.Session, blocks int) error {
	_, err := a.svc.Compact(ctx, session, compact.Request{Blocks: blocks})
	return err
}
