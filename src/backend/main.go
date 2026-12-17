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
	"syscall"

	"microchat/internal/abilities"
	"microchat/internal/application"
	"microchat/internal/config"
	"microchat/internal/logx"
	"microchat/internal/providers"
	"microchat/internal/registry"
	"microchat/internal/server"
	"microchat/internal/store"
	"microchat/internal/task"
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
	if *debugMode {
		switch flag.Arg(0) {
		case "set-owner-password", "add-user":
			os.Exit(runAuthCommand(paths, flag.Args()))
		}
	}

	cfg, err := config.LoadConfig(paths)
	if err != nil {
		fatal("读配置失败: %v", err)
	}
	providerConfig, err := config.LoadProviders(paths)
	if err != nil {
		fatal("读 providers.json 失败: %v", err)
	}
	if err := providers.ValidateConfig(providerConfig); err != nil {
		fatal("providers.json 不合法: %v", err)
	}
	// 给了 -debug 就**只干这一件事**：在监听端口之前就退出（也别进 TUI）。
	if *debugMode {
		os.Exit(runDebug(paths, cfg, flag.Args()))
	}

	// 同一数据目录只允许一个服务实例。直操模式在上面就已分流，不拿服务锁。
	releaseLock, err := acquireInstanceLock(paths.DataDir)
	if err != nil {
		fatal("单实例锁: %v", err)
	}
	defer releaseLock()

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
	gate, err := server.NewAccessGate(paths, st)
	if err != nil {
		fatal("读取安全设置失败: %v", err)
	}
	if err := prepareAgentCatalog(paths, st); err != nil {
		fatal("准备智能体目录失败: %v", err)
	}
	if err := config.MigrateDefaultAgent(paths); err != nil {
		fatal("迁移默认智能体失败: %v", err)
	}
	for _, provider := range providerConfig.Providers {
		if provider.Disabled {
			if err := st.DeleteProviderData(provider.ID); err != nil {
				fatal("清理已停用渠道 %s 的模型失败：%v", provider.ID, err)
			}
		}
	}

	version, _ := st.UserVersion()

	services := application.New(st, paths)

	// **先真听上端口再报告启动成功**：端口被占这类启动失败必须留在终端上看得见。
	// 所有运行日志统一写 stderr；debug 模式的机器输出仍只写 stdout。
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fatal("监听 %s 失败: %v（已经有一个在跑？用 -addr 换个端口，或先把它停了）", *addr, err)
	}
	logx.Infof("microchat 起在 http://%s（数据 %s，配置 %s，user_version=%d）",
		*addr, paths.DataDir, paths.ConfigDir, version)
	webServer := server.New(st, paths, services.Chat, services.Compact, services.Reroll, services.Tasks, services.Queue)
	go webServer.RunClawScheduler(context.Background())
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
		go refreshModelsOnStart(paths, st, services.Tasks, cfg, providerConfig.Providers)
	}

	// 2026-11-01：TUI **删了**（用户：「砍掉CLI对话器，只保留服务web前端的功能」）。
	// 于是这里只剩一件事：把服务挂着跑到被杀。
	select {}
}

// refreshModelsOnStart：**启动时的自动刷新**（跑在后台 goroutine 里；见 main 里那段注释）。
//
// 这里只"记账"：每个渠道的结果落一行日志 —— **失败只 log**（不弹错、不退出、不挡界面）。
// 跳过、发现与任务登记由 registry 统一处理。
func refreshModelsOnStart(paths config.Paths, st *store.Store, tasks *task.Registry, cfg config.Config, list []config.Provider) {
	outcomes := registry.RefreshConfiguredModels(paths, cfg, st, tasks, list)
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

func prepareAgentCatalog(paths config.Paths, st *store.Store) error {
	if err := config.MigrateBuiltinAgents(paths, abilities.Validate, st.MigrateBuiltinAgentReferences); err != nil {
		return fmt.Errorf("迁移内置智能体：%w", err)
	}
	agents, err := config.LoadAgents(paths)
	if err != nil {
		return err
	}
	return abilities.Validate(agents)
}

// fatal：启动失败只输出一条规范错误日志到 stderr 后退出。
func fatal(format string, args ...any) {
	logx.Errorf(format, args...)
	os.Exit(1)
}

const instanceLockName = "microchat.lock"

// acquireInstanceLock 由内核在文件关闭或进程退出时释放，锁文件留在原处。
// 旧版 microchat.pid 可能记录已经被复用的 PID。新版忽略其内容，升级时先停旧服务。
func acquireInstanceLock(dataDir string) (func(), error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("建数据目录 %s 失败: %w", dataDir, err)
	}
	path := filepath.Join(dataDir, instanceLockName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开锁文件 %s 失败: %w", path, err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("数据目录 %s 已有 MicroChat 服务实例: %w", dataDir, err)
		}
		return nil, fmt.Errorf("锁定 %s 失败: %w", path, err)
	}
	return func() { _ = file.Close() }, nil
}
