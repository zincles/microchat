# AGENTS.md — 工程约定

MicroChat 是自托管聊天应用，采用 Go + SQLite 后端和 Vue Web 前端。左栏提供聊天、生图、项目和 Claw 四个功能入口，可在设置的功能列表中开关；Claw 是常驻助手，拥有隐藏会话、独立工作区、定时唤醒和 Webhook 外部入口。登录模式由实例中的账号数决定。部署边界见 [部署与更新](docs/deployment.md)。

## 文档分工

- [README.md](README.md)：产品简介与文档入口；[docs/](docs/index.md)：部署、Runner、开发和专题说明。
- [DEFINE.md](docs/DEFINE.md)：领域术语和持久化语义。
- [TODO.md](docs/TODO.md)：聊天待办、协议验证和延期设计，不记已完成流水。
- [Web 开发说明](docs/frontend.md)：前端开发与交互约束。
- [专题索引](docs/reference/)：工具、压缩、JEV、网关和套餐余量。

`src/backend/internal/config/segments/*.md` 是嵌入二进制的提示词，不是工程文档。已完成工作的过程留在 Git；只把仍约束实现或排障的结论留在本文件。

## 术语速查

| 词 | 本仓含义 |
|---|---|
| 世界状态 | 只从已存消息正文的 `<state>` 现演；提示词示例不参与计算。 |
| Agent | 人格、能力开关与提示词方案；不是独立进程。 |
| 能力 | 代码里的固定模型流程，目前为 `title`、`compact`；Flow 的 `judge` 是节点。 |
| Task | 一次上游模型调用或受登记的非模型作业全程；ID 只在进程内。 |
| 工具 | 模型请求中的结构化动作；服务端执行与本地执行是两类。 |

完整定义见 [DEFINE.md](docs/DEFINE.md)。

## 代码布局

```
src/
  backend/                 Go 服务；main.go 是入口，internal/ 放 HTTP、业务、存储与协议
  frontend/                Vue 3 + Vite Web 应用；src/App.vue 是组装入口
  runner/                  独立 Go 模块；构建单个 agent-runner，直接在工作机运行
script/                    本地启动和图标生成脚本
docs/                      文档入口与专题参考
docker/                    容器入口，保留路径以便旧实例原地更新
bin/                       宿主机构建的可执行文件，不入库
data/                      运行数据，不入库，不随源码迁移
```

## 模块地图：一个模块 = 一份唯一权威 + 一条不变量

**四条"唯一"，就是四条能写成守卫测试的规矩**：

| 模块 | 唯一权威 | 不变量 |
|---|---|---|
| `model` | 纯结构 | 无依赖 |
| `statelang` | `<state>` 语法 | 零依赖纯函数；**解析即验证**；`Cleaned` 里**永不出现标签**（fuzz 守着）；写回（`Format`）**带表名**（丢了就悄悄落回 `global`）|
| `macro` | 只读替换宏 | 零依赖纯函数；**只替换注册表里的简单宏**（别名同值）；未知宏原样；**不递归**；**原文进库，只有后端出站与前端显示时替换**；不碰 `<state>` |
| `store` | **只有它碰 SQL** | 正文/提示词原样存档；变量不落库；会话是**线性**的（顺序在 `id` 上，没有父指针/leaf）；摘要盖的是**一段**（`begin/end`）；生成中不写正式正文，取消时当前消息以 `status=canceled` 落库（已完成中间 tool 消息保留）；消息序号 `idx` **派生**（按 `id` 排第几条，不落库）|
| `config` | `config/` 的配置文件 | 可缺失；整体重写；渠道编辑器可按渠道读取已保存的 API Key |
| `registry` | 模型口径 | 身份 `(provider, upstream_id)`；发现与覆盖分列，刷新不动用户列 |
| `providers` | **上游网络请求的唯一入口** | `SelectBackend` 选渠道，`ForModel` 确定实际协议。Chat Completions 与 Responses 的流式和非流式调用共用官方 Go SDK，渠道保留自己的地址、请求头、凭据和超时。 |
| `state` | **只有它拼出站文本** | 发出去的**正文**剔标签、改注入当前状态（**提示词原样出站**）；提示词拼装（base + 追加段）也在这儿（`AssembleSystemPrompt`）；`BuildOutgoingWithPromptEntries` 把 relative/absolute prompt entries 插成 `prompt`/`injection` 临时项（不落库、不占 idx） |
| `blocks` | 块切分 | 块是推导的、不入库；不许劈开；开着的那块永不压 |
| `compact` | 摘要唯一入口 | 消息级取尚未压缩的闭合块，合并级取同层相邻的顶层摘要。在同一事务写入摘要及覆盖关系，保留消息原文。压缩失败不阻塞对话。 |
| `abilities` | 能力身份（枚举） | 产出不进历史/树/变量；失败不阻塞一轮；**缺条目 = 默认全开** |
| `template` | ST 控制宏求值 | `setvar/getvar`、`trim`、`//` 注释、`lastUserMessage` 按文本顺序执行；变量由调用方作用域持有；未知宏保留；**不递归** |
| `chat` | 一轮生成怎么跑 | 拿到整段才 INSERT；出站装配前按 Agent 的 `preset_id` 现读原始预设（解析成 prompt entries；不复制） |
| `imagegen` | 独立生图任务 | 一次生成一张图，同一时刻一个任务。原图保存在数据目录的 `images/`，SQLite 保存图库参数与索引。 |
| `turn` | 这一轮的流细节 | 增量用于实时显示，游标读不消费。压缩进度在 `Registry.compactions` 按会话单独登记，对外读取快照。 |
| `task` | 作业的身份 + 生死（= 一次上游请求的全程） | `defer` 兜底（**Go 没有 Drop**）；绝不留下僵尸条目；TaskID 是 UUIDv7、不进库；**按停只是「请求停止」**（真停不停由任务自己决定 —— 见「取消 = 没做过」）|
| `reroll` | 重摇的**候选列表**（进程内、会话级） | 候选**只在内存里**（不建表、不写库、Copy 不带走）；两个平行家族：**尾条 assistant**（reroll-message）与**没有父的摘要**（reroll-summary）；切换 = 就地换正文（消息 **UUID 不变** / 摘要 **id 不变**）；与生成**共用同一把闸**；**装配与摘要都不另写一份**（借 chat 的装配、借 compact 的生成半程）；**候选生成走流式**（普通消息族，流进 `turn` 缓冲、摇完清空；摘要族仍整段式走 compact 半程；**FlowAgent 不用消息重摇**：走 `POST .../regenerate`，用当前历史重跑整张图并原地换尾条） |
| `queue` | 队列任务（一串串行的原子任务） | 严格串行，一步失败即整体结束，可随时取消。Runner 由 `application` 接入，实际模型调用由 Runner 登记 Task。 |
| `server` | **只有它碰 HTTP** | 错误体固定；只编排不含业务 |

依赖方向单向：`server → chat/compact/abilities → state（含 statelang）/blocks → registry/providers/config → store → model`。
（`compact` 另要 `abilities` 与 `providers` —— 校验能力开关、借同一套真发；`blocks` 只依赖 `model`。）
`turn`/`task` 是横切（谁都能挂号，不被依赖）。
`queue` 通过 Runner 接口执行步骤；`reroll` 通过 `MessageGenerator` 和 `SummaryGenerator` 复用聊天的生成流程与压缩的生成半程。依赖接口定义在消费方。`application.New` 是服务、直操模式与 HTTP 测试共用的组装入口，负责接入压缩、标题、重摇和队列。
**Go 用编译器强制这张图**。

## 不变量（破坏了会静默出错）

1. **存储是 SQLite**（不选全 JSON：崩溃安全、并发、查询都白拿）：`data/microchat.db`。手写配置只在 `config/`（**严格 JSON**：注释与尾逗号都报错——程序会整体重写）。**配置住数据目录里**（默认 `data/config/`）⇒ 备份 / 搬家只要搬 `data/` 一个目录；
  配置修改按文件串行化完整的读、改、校验、写；只在文件缺失时取默认值，损坏文件返回错误并保留原件。保存用同目录独占临时文件及原子改名，权限 0600。
  两者路径**相对工作目录**，可用 `MICROCHAT_CONFIG_DIR` / `MICROCHAT_DATA_DIR` 覆盖。
  **界面偏好也归 `data/`**（`data/config/prefs.json` + `data/prefs/background.bin`，2026-11-01 起）——
  从前它们在浏览器 localStorage（`mc_theme` 那一串），现在服务器是权威：换设备/清缓存/装 PWA 都不丢。
  ⚠ 只有两样仍住 localStorage，各有硬理由：`mc_api`（"去哪个服务器"，拿到地址之前没法请求）与
  `mc_last_session`（**设备状态**，不是设置）。
  **连接级 pragma 挂在 DSN 上**（`?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)`）：`db.Exec("PRAGMA …")` 只管当时那一条连接，池子后来新开的就漏了（踩过，见「踩过的坑」）。
2. **出站装配保留存档。** 普通 Agent 通过 `state.BuildOutgoingWithPromptEntries` 装配历史，`state.BuildOutgoing` 是无预设条目时的入口。装配会剔除消息正文里的 `<state>` 并注入当前世界状态，保留系统提示词中的语法示例。普通发送入口 `chat.Accept` 在归档前会剔除新输入里的状态块。
3. **世界状态不落库**：世界状态**每次现算**（`state.FromSources`）——**只按会话顺序扫消息正文里的块**，然后 fold。每条操作带 `message_id`，"哪句话带来的状态"追得回来。**没有派生表** ⇒ 编辑/删除消息、Copy 一条会话都不需要"重算"（换个会话看状态就是重拉 `/sessions/{session_id}/state`）。
   **提示词里的块不算数**（说明文；底子层 2026-10-07 已删——`<state>` 示例可以放心写进提示词/段里，见「agents.json」一节）。
   **删除不留痕迹**：`delete(键)` 与空值 `键 =` 就是把这个键从现演里拿掉（无墓碑）。
   生效提示词由**一处**解析（会话覆盖 → agent 的（**base + 追加段拼装**）→ 内置默认），出站 / 界面共用它。
4. **会话是线性的**（2026-09-29 定：树 → 线性 + Copy + 删除级联，方案见 `DEFINE.md`）：
   **一条会话 = 一条线**。顺序**只**由 `messages.id` 定（UUIDv7：受理时铸、就地替换不改 id ⇒ 顺序稳）；
   没有 `parent_message_id`、没有 `sessions.current_leaf`、没有"当前路径"、没有兄弟 —— **别按 rowid 排**。
   "最新一条" = `ORDER BY id DESC LIMIT 1`（白拿 `messages_by_session(session_id, id)` 索引）。
   - **序号 `idx` 是派生的**（2026-09-30 补）：= 这条消息在会话里"按 `id` 排第几条"（1-based），
     **不落库**（没有那一列、也没有迁移）、**永不改变** —— 只删后缀（不留洞 ✓）、不往中间插 ✓、
     编辑/重摇不改 `id` ✓ ⇒ 分配了就变不了。`0` 留给**合成的系统提示词**（它不是消息 ✗）。
     算式**只有一处**（`store.IndexMessages`：`allMessages` 排完就编），别处只读这个号（`/messages` 与 `/outgoing` 共用它）。
   - **分岔靠 Copy**（`POST /sessions/{session_id}/copy`，不叫 fork）：新 session + 消息与摘要一并复制
     （摘要**新 id** 且消息上的 `summary_id`、摘要的 `parent_summary_id`、两端区间都重映射；
     标题/渠道/模型/agent/提示词带着）；**世界状态不复制**（它本来就现演）。Copy 时一批 id 铸完要**排序再发**
     （UUIDv7 只在毫秒上有序 ⇒ 一口气连铸会乱序，而顺序就是 id）。
   - **摘要盖的是一段**：`summaries.begin_message_id` / `end_message_id`（闭区间，可空）。装配**按区间 O(1) 跳**，
     没有"父的孩子一个不缺"那道闸（区间就是覆盖范围本身）；指针悬空 / 区间缺失就逐条走原文（宁可细，不许漏）。
   - **删除 = 删这条及之后全部**（`DELETE /sessions/{session_id}/messages/{message_id}`）：删【目标及其之后的全部消息】
     +【覆盖区间与之相交的全部摘要】+【这些摘要的全部祖先】，再把幸存者里指向死摘要的指针置空
     （消息的 `summary_id`、摘要的 `parent_summary_id`），一个事务里按 **①清指针 ②删摘要 ③删消息** 执行。
     **只删后缀 ⇒ 不留洞 ⇒ 不需要"退 leaf"**。"删这条及之后"判定很便宜：任何 `end_message_id` 落在后缀里的摘要都死。
   - **预览与执行共用一份计算**（`store.DeletionPlan`）：`GET .../deletion-preview` 只算不动；`DELETE` 照它干，
     且请求体带回 `last_deleted_message_id` 核对"末尾没变"，不符 ⇒ **409**（重新预览）。
     **编辑不级联**（就地换正文、id 不变 ⇒ 覆盖范围仍成立 ⇒ 只标 `dirty`、照用）。
   - **生成中不写正式正文**：受理时先把 id 算好发给客户端，等**整段**拿到才 INSERT；
     中途按停则落一条 `status=canceled` 的当前消息（含已收到的半截正文），已完成的中间 tool 消息保留。
5. **模型身份 = `(provider, upstream_id)`**；显示名三级回退（用户覆盖 → 上游名 → prettify）**只在后端**做。
   新建会话的 agent 取 `agents.json` 的 `default_agent`（空串/缺失都算没配 ⇒ 内置默认）。**agent 的 id** 新建时由后端生成；改名走 `PATCH /agents/{agent_id}` 的 `new_id`——一次把 `default_agent` 与所有会话的引用搬过去（软引用无外键，找不到就回落**内置默认那句**而不是回空，所以人设会悄悄换掉 —— 仍必须由这一处维护）。
   智能体改名先校验最终目录，再在会话引用更新的 SQLite 事务中发布配置。文件写入失败回滚引用，数据库提交失败恢复旧文件。两个介质之间仍存在进程异常退出的窗口。
6. **`data/`（含 `data/config/`）永不入库**（端口口令、连接信息、密钥、存档）。默认值全在代码里，文件缺失也能跑。`.gitignore` 只排除构建产物与依赖（`src/frontend/dist`、`node_modules`）。
7. **HTTP API 看下面那节**（**唯一权威是路由表**）。改了接口就跑 `go -C src/backend test ./...`。
   （旧版 Rust 已删 —— 对账工具跟着一起没了 ✓ 现在只有这一份实现 ✓）

## 常用命令

```bash
./script/run_backend.sh                                    # 宿主 Go 服务，默认 127.0.0.1:8787
./script/run_frontend.sh                                   # Vite 开发服务，默认 127.0.0.1:5173
./script/run_runner.sh http://127.0.0.1:8788                # 构建并运行宿主 Runner
docker compose up -d                                       # 单容器部署，网页入口 8788
mkdir -p bin && go -C src/backend build -o ../../bin/microchat .
go -C src/backend test ./...                               # 后端测试
go -C src/runner test ./...                                # Runner 测试
podman compose restart                                    # ← **每次提交之后都跑一次**（2026-10-28 用户定）：
                                                          #   源码是 bind 的、entrypoint 每次启动现编译（约 10 秒），
                                                          #   这是把改动推到 http://<本机>:8788 的唯一一步。
                                                          #   改 Dockerfile / 依赖层才要 `up -d --build`

./bin/microchat -debug <op> [参数…]                        # ← 直操模式：**同进程**调 internal/*，
                                                          #   不起服务 / 不发 HTTP / 不开 TUI，打印就退出
                                                          #   （每行一条 JSON，好接管道；op 一览以 `-debug` 无参数输出为准，不在这里列全）
                                                          #   典型：new → send（同步跑完一整轮）→ outgoing / state / status
                                                          #   set-owner-password 设置或重置 root 口令，add-user <用户名> 创建账号
                                                          #   与 -config / -data / -addr 共存；给了 -debug 就不监听端口

```

**直操模式（`-debug`）**：验收 / 排障时**不隔着 TUI 与 HTTP**看后端的一条路（实现在 `src/backend/debug.go`，
只从 `main.go` 进来）。两条要知道的：

- 它是"一个 op 一个进程" ⇒ `turn` / `task` 登记表当然是空的（**状态是进程内的事实**，这是诚实的事实，不是缺功能）；
  `tasks` 打的就是这一进程的面板。
- 于是"并发再发 ⇒ 409"与"另一个进程里 stop"靠一枚 **per-session 的 pid 锁**（`data/debug-turns/*.lock`）：
  锁活着 ⇒ 后到的那个 409；`stop` 找到活的 pid 就发 SIGTERM，那边的 send 当成本地按停。
  它**只服务直操模式**（server 的权威仍是进程内的登记表，它从不看这个文件）。

## Docker 部署（单容器，2026-10-14 用户定）

**`git clone` → `docker compose up -d` → 开 `http://127.0.0.1:8788`**。新实例自动创建无口令的 `root`，默认直接访问。

- **一个容器、一个 Go 进程**。Go 在 `8788` 同源提供 Vite 产物和 `/api/v1`，在 `8787` 提供本机开发 API。两个端口发布到宿主机的 `127.0.0.1`，共用安全设置和 Cookie 校验。反代指向 `8788`。
- 为 `root` 设置口令后开始要求登录。公网访问由反代提供 TLS。黑洞模式在 Go 端中止请求，反代可能将上游中断转换成 `502`。
- Host 白名单缺省放行。需要收窄时设 `MICROCHAT_ALLOWED_HOSTS=localhost,127.0.0.1,.example.com`，以逗号分隔，前导点涵盖子域。Go 和开发用 Vite 都将 Podman Compose 留下的 `${…}` 占位当成空值。
  ⚠ 名单**不塞 `config.json`**：那个文件后端会整体重写（`SaveJSON` 只写它认识的字段），
  塞进去的自定义键会在下一次改设置时**悄悄消失**。
- **后端地址的唯一权威 = 后端自己的 `data/config/config.json`**（`server.host/port`）：vite 启动时读它算代理目标
  （`0.0.0.0` 当连接地址时换成 `127.0.0.1`）；读不到（首次启动、文件还没生成）⇒ 默认 `127.0.0.1:8787`。
  （2026-11-01：原来还有个「连接门板」让人填地址/口令，**整块删了** —— 没有要填的东西了。）
- **版本全部钉死**（用户定）：`Dockerfile` 两个 base 按 **digest** 锁死（`golang:1.26.9-alpine3.24` +
  `node:24.19.0-alpine3.24` 的 `/usr/local` COPY 进前者 —— 同一个 alpine/musl，二进制互相认）；
  npm 依赖走 `package-lock.json`（entrypoint 按 package.json + lock 的哈希决定要不要 `npm ci`；
  依赖卷跨容器持久，不能只看 `node_modules/vite` 在不在）；Go 依赖走 `go.mod/go.sum`。
- **一切现场编译**（`docker/entrypoint.sh`）：编译 Go，构建 Vite 产物，再用 Go 启动页面与 API。按源码哈希复用产物，按依赖锁哈希决定是否 `npm ci`。
  **为什么前端要拷到 `/build`**：① 别在 bind 底下挂命名卷 —— podman-compose 把 bind 排在卷之后、
  整个盖住嵌套卷（实测踩过）；② 就算挂得住，宿主 glibc / 容器 musl 的 `node_modules` 也不通用
  （rollup 原生包，实测直接崩）⇒ 依赖必须与宿主隔离。`/go` 是命名卷（模块 + 编译缓存，重启不用重编）；
  `./` bind 进 `/app` ⇒ `data/`（库 + 配置）就落在宿主机仓库里，`down` 不丢。
  `/build/web` 同步源码前清除旧副本，只保留 `node_modules` 和 `dist`。否则被删除的 `vite.config.js` 仍会优先于 `.ts` 加载，生成旧 PWA 清单。
- **改了代码怎么生效**：源码是 bind 的 ⇒ `docker compose restart`（podman：`podman compose restart`）即可
  （entrypoint 每次启动都现编译：前端源码先拷进 `/build`、再装/构建）—— 实测 **10 秒**就绪；改 `Dockerfile`/依赖层才要 `up -d --build`。
  **界面里的「更新」**（2026-11-09）走另一条路：后端 `git pull --ff-only` 后写 `data/.restart-request`，
  entrypoint 的看家循环看见标记后停止 Go 服务，`exec` 自己重新构建并启动，容器继续运行。
  （端口发布与卷都不动）。环境变量 `MICROCHAT_RESTART_FILE` 是这条路的开关；compose 已给 `/app/data/.restart-request`，
  宿主二进制没有它 ⇒ 更新页会说明“不会自动重启”。⚠ 拉取需要容器里装 `git`（Dockerfile 已补）；
  `restart` **不会重建镜像**，老 Alpine 镜像第一次要么 `up -d --build`，要么靠 entrypoint 的
  “旧镜像兼容路径”现场 `apk add --no-cache git`（脚本是 bind 的，所以源码更新后 restart 就能补）。
  ⚠ Go 编译必须带 `-buildvcs=false`：容器里 /app 是 bind 的、属主常与容器 root 不同，
  即便装了 git，`go build` 的 VCS stamping 也会因 dubious ownership 回 128（2026-11-09 实踩）。
- **容器源码监听**（可选）：Go 没有内建热重载；常规方式仍是 `podman compose restart` 重新构建并启动。需要容器内自动跟随 bind 源码时，用 `MICROCHAT_WATCH_SOURCE=1 podman compose up -d` 重建容器开启监听；入口每 2 秒比较前后端源码哈希，连续两次稳定后重新构建并启动。依赖或锁文件变化也会按入口现有流程重新安装。关闭时用 `MICROCHAT_WATCH_SOURCE=0 podman compose up -d`；改环境变量需重建容器，单纯 `restart` 不会更新环境。
  前端也可用宿主 `./node_modules/.bin/vite`（:5173）做 HMR；它读同一份后端配置，代理到 `127.0.0.1:8787`，数据仍只由容器写入。容器页面由 Go 提供生产构建产物。
- **podman 机器**（本机就是：没装 docker，用户定"专心 podman"）：就用 **`podman compose up -d`** ——
  rootless 用户态更安全、零 shim，provider 是 podman-compose。想敲 `docker compose` 这个词则
  `sudo apt install podman-docker`（`/usr/bin/docker` = `exec podman "$@"`，扒包看过）—— 非必需。
  compose 文件是 vanilla 规格（无 podman 专属写法），podman-compose **原文实跑过**；docker compose v2 无实机可测（本机没 docker）。
  注意 **卷名带项目前缀**：compose 里的 `microchat-go` 实际叫 `microchat_microchat-go`（`down -v` / `volume rm` 时按实际名）。
- 已知取舍：容器以 root 跑 ⇒ `data/` 里的文件属 root（宿主机上要 `sudo` 删）；PWA 安装仍要 HTTPS（老话题）。

## `<state>` 的语法（记事板，不是脚本）

```
<state 玩家状态>      # 可选的表名（命名空间）；不写就落到 global 表
AA = 123456          # 赋值（值一律字符串）
B = 234; C = 落石     # `;` 当换行（一行一个变量）
delete(AA)           # 删除
</state>
```

- **词汇只有两种** ✓（2026-09-30 定）：**变量**（一格键 → 值）与**表**（命名空间，把变量分组）。
  `<state>…</state>` = 不写表名 ⇒ 落到 **`global` 表**；`<state global>…</state>` 写的就是那张表 ⇒
  **两种写法是同一张表**（同一份 JSON 里不许两义），混着写也照常「后写覆盖先写」。
  解析结果里 `table` **恒非空**（`statelang.DefaultTable = "global"`），空串不再是任何表的键。
- **算完为空的表照旧自动消失**，**`global` 是唯一例外：它恒在** ✓ ——
  一个变量都没有也回 `{"global": {}}`（`statelang.EnsureDefaultTable`；`Fold` 本身不加这条，
  由往外给的那一层补：`POST /statelang` 的 `tables` 与 `GET /state` 的 `tables`）。
  空着的那张 `global` **不渲染**（`state.RenderTable` 跳过空表）⇒ 出站内容不会平白多一句空的"当前变量:"。
- **每种写法只有一种规范形态**：赋值 `键 = 值`（`set` 已砍）· 删除 `delete(键)`（`del …` 全砍）。砍掉的写法各给一条说得清的报错，不做兼容——LLM 写十次要能十次写对。
- **空值就是清掉**：`键 =`（trim 后为空）与 `delete(键)` 同效 ⇒ **存不下空串**。解析照实报 `set`（值是空串），动手的是**计算**。
- 块可在**任意位置**；无运算、无变量作右值；值里可以有 `=`（只在第一个处切）、**不能有空格**（⇒ `A=1 B=2` 报错，而不是静默删空格）。
- 解析是**行式**的（无文法）；坏行进诊断（带行号，整体按行号升序），整块仍从正文剔除。
- 表之间互不影响（同名键分属各自的表）；没有「表级删除」。
- **账本 ≠ 墓碑**：接口里的操作流水仍留删除那一行（「哪句话改了什么」要追得回来），但算当前值时它不留痕迹。
- **写回（`statelang.Format`）带表名** ✓（2026-09-30 补）：把语句序列化回文本时**必须写表名** ——
  命名表 ⇒ `<state 表名>`、`global` ⇒ `<state>`（不写就是 `global` ✓）。**别丢它**：丢了不报错，
  只是整块**悄悄**落回 `global`（不报错、结果不一样，最难查）。表名不同的相邻两段各写一块（表名住标签上，
  一块只装一张表），同一张表的连续语句合一块、超 `StatementsMaxBlock` 就分块 ⇒ `Scan(Format(ss)).Statements`
  与 `ss` 逐字段相同、再 `Format` 一次不变。
- **截至第 N 条的现演**（`GET /state?at_idx=N`）：正文只 fold 到第 N 条（含）——`0` ⇒ 空状态、越界 ⇒ 当作到最后一条。
  口径与实现见 `AGENTS.md` 的 API 表与 `DEFINE.md` 的「世界状态」。

## 只读替换宏（`{{…}}`，2026-11-10）

**和 `<state>` 是两件事**：状态是从历史现演的世界事实；宏只是名字/型号这类**提示词与显示插值**。
没有 setter、没有作用域、没有历史；**原文进库**。

- **存储/接口/导出永远是原文**：消息、Agent 提示词、段、摘要、导出里都保留 `{{user_name}}` 这类字面量；
  编辑器也显示原文。
- **只有后端 → LLM API 的出站请求替换**（聊天、压缩、起标题、预检；`ContextUsage` 也按替换后的长度算）。
  **后端 → 浏览器的 API 不替换**；浏览器 → 后端也不替换。
- **前端显示替换**只做展示：值 + 带背景的 `.macro-chip`，悬停 `title` 显示原始宏；不回写。
  Markdown 里先用占位符替换，再过 marked/KaTeX，最后还原成经过 HTML 转义的 `<span>`（防 XSS）。
- **注册表与别名（第一版）**：
  `{{user_name}}` / `{{user}}` → `prefs.user_name`（空 = “你”）；
  `{{char_name}}` / `{{char}}` / `{{agent_name}}` → 当前 Agent 的 `name`（空 = “助手”）；
  `{{model}}` → 当前会话模型。
- **未知宏原样保留**，不猜、不吞（ST 预设中的 `{{getvar::…}}` 由 `template` 在预设求值时处理）；**不递归**展开。
- **`<state>` 块里不替换、不 chip**；状态计算完全看不到宏。宏值里即使含 `<state>` 也不参与 fold。
- **面板**：上下文环的「已注册宏」tab；`GET /sessions/{id}/macros` 返回可用宏 + 当前值，
  以及**生效系统提示词 + 全部消息正文**里的使用次数（未知宏也保留，标 `known:false`）。

## 配置文件长什么样

**`data/config/`** 里是**严格 JSON**（程序整体重写），都可缺失。文件名一律 `.json`：

- `config.json` — `{ "server": { "host": "127.0.0.1", "port": 8787, "refresh_models_on_start": true }, "defaults": { "provider": "dummy", "model": "dummy", "agent": "default" }, "chat": { "model_context_tokens": 131072, "history_window": 5, "compact_trigger_tokens": null, "compact_blocks": 3, "title_provider": "", "title_model": "" } }`
  （**全局标题模型**：`title_provider` / `title_model` 都空 = **使用当前会话模型**（默认）；都填 = 起标题固定走这一对。只填一个不算数。）
  **`model_define_rules`（2026-11-07；2026-11-23 拆成内置 / 用户）** = 一组**纯数据 override**，按模型 raw `upstream_id` 覆写展示/能力画像：
  `{ "id": "xai", "match_contains": "grok", "match_exact": "", "match_provider": "",
    "match_protocol": "", "is_final": false,
    "thinking_levels": ["low","medium","high","max"], "brand": "xAI", "icon": "grok",
    "server_tools": ["x_search"], "local_tools": ["roll_dice"] }`。
  **`icon` 是封闭集合**：`gpt / gemini / grok / claude / deepseek / mimo / glm / kimi`
  （前端只出这些选项；旧 `openai` / `xai` 只在读存量配置时归一化成 `gpt` / `grok`，
  新写入会被 422 拒绝）。
  规则按数组顺序匹配；命中的字段覆盖前面的，没写的字段继承；`is_final` 应用完就停。
  `thinking_levels` 整组替换（`[]` = 明确没有档位，缺字段 = 不动）；`brand`/`icon` 只影响展示，
  **不改 wire 协议、不执行代码**。`server_tools`（provider 侧执行）与 `local_tools`
  （客户端执行）是**两个独立字段**，都是**追加**语义、各自按规则顺序去重；它们只把候选写进画像，
  真正发请求前还要经过 provider/协议/模型能力闸。
  `match_protocol` 可限定 `openai-chat-completion` / `openai-response`（`chat` / `response` 是写入简写）。
  **系统内置全局规则**定义在 `src/backend/internal/config/builtin_model_rules.go`，随二进制发布。规则只读，可启停。
  `image_family` 取 `gpt-image`、`grok-image` 或空串，分别标记生图系列或清除已有分类。省略时继承。聊天与生图选择器共用后端分类，生图目录还按渠道端点能力筛选。
  **用户规则**才是 `config.json` 的 `model_define_rules`（可编辑/新增/删除/排序）；用户规则 id 不能复用内置 id。
  生效顺序 = **内置（未停用）→ 用户 → 渠道规则**；后两层可覆盖内置字段，`is_final` 只在各自层停止。
  内置规则用 `config.json` 的 **`disabled_builtin_model_rules: ["id", …]`** 启停；写入时未知 / 重复 id ⇒ 422，启动读取只保留仍存在且不重复的 id（内置规则会随版本增删，旧 id 不该阻塞启动）。
  旧配置把内置规则也存进了 `model_define_rules`：`LoadConfig` 会丢掉同 id 的副本（内置是权威），下次保存后文件里只剩用户规则。
  内置规则与用户规则的空匹配/空定义/未知档位/未知图标/未知协议/未知 native tool/重复 id 都以同一套口径校验。
  匹配只认 raw id（大小写不敏感）+ 可选 `match_exact` / `match_provider` / `match_protocol`，不认用户改过的 `display_name`。
  **渠道自己的 `model_define_rules`**（`providers.json` 每条渠道上的同名字段）会在全局规则**之后**
  应用，因此永远优先；`is_final` 只在各自那一层停止，不会挡住另一层。`matched_rules` 用
  `global:` / `provider:` 前缀标出来源。
（`host` **默认 `127.0.0.1`**（2026-11-01 用户定：「我们只允许来自 127.0.0.1 的访问」）——
  免登录的实例依赖本机绑定和部署层的访问控制。改成 `0.0.0.0` 会监听 LAN。`host`/`port` 可通过配置或 `-addr host:port` 调整。
  ⚠ 旧配置里若还写着 `0.0.0.0` 与 `jwt_key`：前者**照旧生效**（程序不替人改主意），后者已经没人读（留着无害））
（`auto_compact` = 普通 Agent 的**自动压缩**开关（默认关，可在设置中开启）·
  `history_window` = 消息列首屏 / “加载更多”一页多少**段**（默认 **5**；段 = 一条消息或一张顶层摘要卡）；`compact_blocks` = 压缩不给块数时压几个**对话块**（**缺省 3**；2026-10-11 从 5 改 3——小步快跑，每坨原话只嚼一次，且抬头那条路要凑满 N 条同层相邻顶层摘要，N 大常凑不齐直接报无可压缩）；`refresh_models_on_start` = 启动时要不要自动去问每个渠道有哪些模型，**默认 true**，类型是 `*bool` ⇒ 没写就是开）
- `providers.json` — `{ "providers": [ { "id": "dummy", "vendor": "dummy" }, { "id": "openrouter", "vendor": "openrouter", "api_key": "sk-…", "model_filter": "gpt" }, { "id": "自建", "vendor": "custom", "base_url": "https://…/v1", "api_key": "sk-…" } ] }`
  （每条渠道可选 `"model_define_rules": [ … ]` = 该渠道自己的覆盖列表，应用在全局之后、优先；
  见上面 `config.json` 的规则口径。`vendor` 是**唯一必填**；`protocol` 缺省 `openai-chat-completion`；`max_concurrency` = 该 endpoint 同时最多几个请求，0/缺 = 不限；
  可选 `"alias"` = **显示别名**（2026-11-09）：渠道列表 / 模型选择器 / 默认值下拉优先显示它，空 = 沿用 `name` → `id` 的旧回退；它**只管显示**，会话 / 模型 / 路由引用的永远是 `id`）
  可选 **`hidden_in_picker`**（2026-12-21）：`true` ⇒ 这条渠道的所有模型默认不出现在 `GET /models`（模型选择器）；`GET /providers` 仍返回渠道与模型，生成时也照常可用。设置里的策略组候选读取 `GET /models?include_hidden=1`，所以隐藏渠道仍能被策略组引用。适合把已收进策略组的重复渠道藏起来。
  可选 `local_tool_provider` 填执行本地搜索的 DeepSeek 渠道 ID。给其他模型接搜索时，同时在模型规则的 `local_tools` 选择 `web_search` 或 `web_fetch`。
  **密钥就写在这一条里**（空串 = 没配）。渠道编辑器单独读取已保存的密钥，默认明文显示，便于复制。渠道列表仍只回 `has_key`，调试快照继续脱敏，配置文件写回权限为 0600。
  **模型筛选器 `model_filter`（2026-10-22 用户定）** = **只有 id 命中任意一条规则的模型才导入**
  （聚合站动辄几百个模型：OpenRouter 实测 470 个，真正常用的就几个）。空 / 纯空白 = **不筛**。
  语义**只有一份**：`registry.SplitModelFilter` + `registry.ValidateModelFilter` + `registry.FilterModels` ——
  **多条规则用半角逗号分隔、命中任意一条就算中**（2026-10-28 用户定：`deepseek,mimo` ⇒
  `deepseek-v4-flash` 与 `mimo-v2.6-flash` **都**导入，「因为它们分别满足了一个规则」；是 **OR** 不是 AND）；
  每条都是**子串**匹配 `upstream_id`（`openai/` 这类前缀**也参与**比较）、**不分大小写**、**不支持通配符**
  （`*` 被拒绝、报错**点名是哪一条**；要全部就留空）；每条首尾空白吃掉、空条丢掉
  （`gpt,,claude,` ⇒ 两条规则；全是逗号 = 没填 = 不筛）、分隔符**只有半角逗号**
  （全角 `，` 是字面字符：多一个分隔符就多一个「id 里正好有它」的可能）。坏写法在**写入时**就 422；
  万一它从手改的文件里钻进来，刷新会**报错且一行都不动**（先验后拉 —— 否则"筛完是空"会顺着
  「没见到的删行」把整张模型表清空）。⚠ 它在**发现那一步**生效 ⇒ **改了要再刷一次模型**；
  刷完不匹配的旧行会被删掉（连同那些行上的用户覆盖：模型是可再发现的数据，覆盖不可）。
  **vendor / protocol 的中文名只有一个来源**（2026-10-28 用户：「vendor 和 protocol……应该用中文化的名字吧」）：
  `providers/presetNames`（vendor → 中文名）与 `providers/protocolNames`（protocol → 中文名 + 一句人话）——
  界面只**显示**它们（`GET /providers/presets` 的 `name` / `protocol_options`，`GET /providers` 的
  `vendor_name` / `protocol_name` / `protocol_options`），**不许自己另抄一张翻译表**（少一条就留个点不动的死选项）。
  列表页打中文名、内部 id 挂在 `title` 上（手改配置文件的人还得能对上号，出错信息里打的也是 id）。
  ⚠ **不认识的协议不出现在下拉里**：`Validate` 一律拒绝，`protocolOptionsFor` 只放认识的那些。从前前端写死一张 `PROTOCOLS`
  表把它们摆进下拉，那是递给人一个按下去必炸的选项。
  **新建渠道的流程**（2026-10-28）：先问「服务商」再问「渠道标识」（标识会跟着服务商变，先填等于白填）——
  换 vendor 时 id 跟着变，**但只在 id 还是自动填的那个时才动**（手填过就不抢方向盘，判据是纯函数
  `providerIdForNextVendor`，住 `src/frontend/src/utils/format.ts`）。新建菜单省略本地示例。带默认地址的托管聊天服务预设只要求配置密钥，优先选择 Responses，其次选择对话补全。编辑已有渠道、自定义和本地渠道保留接口类型及地址。字段旁的问号说明实际地址与填写规则。
  渠道上的 **`max_concurrency`**（2026-11-05）：同一 provider id 的全局信号量，0 = 不限；
  所有真网络 `Chat` / `Complete` 都过它（dummy/本地假上游不占槽）。高级压缩的 `concurrency`
  是作业上限，最终并发 = min(作业值, 该渠道剩余槽位)。
- `prefs.json` — **界面偏好**（2026-11-01 用户定「所有设置均存储在服务器上」）。
  它**由程序写**（不是手写配置，虽然也能手改）：改设置就整份重写，0600。
  形状：`{ "markdown": {"enabled": true, "disabled": ["table", "image"]}, "features": {"disabled": ["project", "claw"]}, "theme": "dark", "theme_style": "md3",
  "brand_name": "MicroChat", "brand_icon": "spark", "welcome_text": "有什么想聊的？",
  "text_scale": "1.1", "font_body": "", "font_mono": "", "user_name": "你", "background": {"kind":"file","version":"…"},
  "send": "enter", "preview": true, "payload_preview": true, "command_menu": false, "chrome_hide": true, … }`。
  `theme` 保留原有颜色模式（`light` / `dark` / `auto`）；`theme_style` 独立选 `md3` / `miuix`。旧文件缺省 `md3`，未知风格写入返回 422，文件里有未知风格则读时点名报错。
  `liquid_glass`（布尔，旧文件缺省/`DefaultPrefs` 为 `false`）：设置 → 外观与输入 → 「启用液态玻璃」；由根节点 `html[data-liquid-glass="true"]` 启用 `assets/liquid-glass.css`。纯 CSS 磨砂半透明层只作用于原生按钮、Vuetify `VBtn` 表面变体和按钮组轨道（不做折射/lensing）；正文、输入区、卡片与面板保持实色。MD3/Miuix 共用现有 `--md-*` 令牌，减少透明/高对比/强制配色媒体查询回退实心。
  品牌文字写入时 trim；空值回默认，名称最多 32 个 Unicode 字符、欢迎语最多 120 个；图标仅 `spark` / `chat` / `bot` / `messagePlus`。
  `mc_prefs` 镜像提供首帧，服务器偏好同步后使用服务器字段及缺省值。普通偏好 250ms 防抖，页面隐藏时把待写批次带 `keepalive` 排入同一队列。品牌保存、背景上传或删除也使用这条队列，读取及写入回执合并排队期间的新改动。
  ⚠ **每一格 `*bool` 的默认值都要独立**（`new(true)` / `new(false)`，Go 1.26）：从前 `DefaultPrefs` 用
  `on := true; off := false` 再 `&on` / `&off`，多格共用同一个变量 ⇒ JSON 解码时互相改写，
  最终值取决于字段顺序；表现是"开关怎么点都存不住"（2026-11-02 实测，见「踩过的坑」）。
  **`markdown.disabled` 是唯一权威的"关掉哪几类"** —— 空/缺失 = **全开**（新加的语法类型自动跟着开）。
  用列表而不是一排布尔，就是为了躲 `bool` 零值那个坑（见 `abilities.enabled` 的教训）。
  未知 id 在**写入与读取时都报错并点名**（写了不生效最难查）；坏文件 GET 直接报错，
  **不悄悄回落全默认**（那等于"用户的开关自己全开了"，而他一点线索都没有）。
  写出的 `disabled` 按类型清单排序 ⇒ 同一个状态永远写同一份文件。
  **`features.disabled`** 控制左栏功能列表（id：`chat` / `image` / `project` / `claw`）：空/缺失 = 四个全开；未知/重复 id 或四项全关在读写时都报错（至少保留一个）；写出的列表按固定顺序排列。前端首帧镜像也用同一份偏好，关闭的功能不再出现在左栏，当前模式被关闭时切到第一个仍开启的功能。
- `agents.json` — `{ "default_agent": "跑团", "agents": [ { "id": "跑团", "name": "跑团主持人", "description": "负责旁白与 NPC", "kind": "prompt", "system_prompt": "你是跑团主持人。", "first_message": "你好！我是跑团主持人。", "alternate_greetings": ["另一条开场白"], "default_model": { "provider": "openai", "model": "gpt-6" }, "avatar": { "kind": "emoji", "emoji": "🧮" }, "preset_id": "" } ] }`
  **内置助手**由 `src/backend/internal/config/builtin_agents.go` 定义。默认助手 (`default`) 和 `RolePlayer` (`roleplayer`) 的定义随程序发布，保留这两个标识。`agents` 只保存自定义定义，`hidden_builtin_agents` 只保存隐藏的内置标识。旧用户配置若占用内置标识，升级会为原定义分配自定义标识并迁移已有会话引用及默认选择。
  内置 RolePlayer 的系统提示词引用「StateLang 语法」与「在RolePlay里使用StateLang」。片段分别说明状态格式与续写时的记录规则，由普通提示词装配路径拼接。
  **存储**：`agents.json` 的 `flow` 原样保存节点表；每个节点有 `position {x,y}` 与 `data`（LLM 的 `data.height` 是用户调的高度；宽度固定，不落库），
  每条边有 `source/target` 与 `sourceHandle/targetHandle`。所以后端本来就能还原完整连接；节点侧栏的「文本」tab 是给人和日志看的可读视图。
  **`kind` / `flow`（2026-11-11）**：`kind` 空 / `prompt` = 传统提示词 Agent；`flow` = FlowAgent
  （逻辑由 `flow` 的节点图驱动）。`flow` 是编辑器产出的
  `{version, nodes:[{id,type,position,data}], edges:[{id,source,target,...}]}`；
  后端目前会**校验并执行**节点表；节点白名单是
  `input / text / history / trim / merge / assemble / join / llm / judge / debug / output`；
  编辑器用 Vue Flow（`@vue-flow/core`）。
  **LLM 节点不绑定 Agent**：它内部是一张手动组装的消息列表，每个 Prompt 条目有
  `role`（system / user / assistant）、手写正文，以及一个自己的左侧输入孔；
  Prompt 列表里还可以插入 **历史条目**（黄色，接 `history` 节点输出的 messages[]），
  位置由用户在列表里的顺序决定；另有 **AI 模型选择框**（空 = 跟随默认模型），
  LLM 节点数据存 `provider` / `model`。右侧有**两个出口**：
  `reasoning`（思考）与 `text`（正文），下游可以分别接线。
  **入口不是一个裸圆点**（2026-11-14）：LLM 每个 Prompt / 历史条目、join / merge 的每路
  输入输出、output 的三个入口、各节点的固定出入，统一用 `FlowPortRow.vue` 渲染
  （Handle + 可读标签 + 类型/role + 可选删除）。标签是 `Prompt 1` / `历史 1` / `输入 1` /
  `正文` 这类**显示序号**，端口身份仍是 `data-port-id` / `Handle id`：Prompt 是
  `prompt-<unit_id>`、历史是 `history-<unit_id>`、join/merge 的单元就是 `<unit_id>`。
  `unit_id` 只在新建时铸一次（UUID），删除后**永不重用**；显示序号可以重排。
  添加一个 Prompt / 历史 / join 输入输出 = 多一个单元、多一条端口行；删除单元时连同
  引用该端口的边一起删。旧图里的 `in-1` / `out-1` / `prompt-p1` 照旧是合法身份。
  ⚠ Prompt 列表是滚动容器：`overflow-y:auto` 会把另一轴也算成 auto，行左侧的 Handle
  会被裁掉（看得见却点不到 / 看不见但能连）⇒ 列表用 `-1.4em` margin + 等量 `padding-left`
  把裁切框扩到节点边缘；Textarea 必须覆盖 `.flow-node .v-field` 的固定单行高为 `auto`，
  否则 Prompt 正文会被裁成一截。节点横向 padding 与 Handle 偏移都取 **1.3em**
  （端点半径 + 描边会吃掉内容边缘几像素，0.75em 时图案会压住标签第一个字）。
  数据类型的颜色是硬约定：**蓝色 = 裸字符串**（输入/拼接和复制/输出与 Prompt 输入），
  **橙色 = messages[]**（history / 裁剪 / 拼接 messages 节点、它们的边与 LLM 的 history 端口）。
  **端口是强类型的，且每个端点只允许一条线**：字符串不能接 messages，LLM 的
  reasoning 与 text 也各自只能接一条；要多路输入请用 `join`（它默认有 `in-1` / `in-2`
  两个输入孔、一个 `out-1` 输出孔，可继续「添加输入」/「添加输出」，也能用每行的 `−` 移除端口；
  **至少留一个输入、一个输出**，移除端口时相连的边一起删。多个输出口都复制同一段
  拼接结果。节点上可编辑**分隔符**（默认空行 `---` 空行；留空 = 直接相连）。类型不符的连接直接拒绝；拖到已被占用的端口时
  旧线被新线替换，不会出现一个端点两条线。
  history 是显式节点而不是隐式上下文：**只输出原始历史上下文的正文（无思考）** ——
  当前用户消息之前的 user / assistant 正文（已剔 `<state>`，不换成摘要）；
  **不包含 System prompt**（System prompt 在各自的 LLM 调用块内编写），
  **也不包含最新用户输入**（最新输入由 `input` 节点负责）—— 节点正文里也写明了这条边界。
  测试接口没有会话上下文，所以 history 节点在测试里输出明确的占位，不伪造历史。
  **`trim`（裁剪 messages）** 是 messages[] → messages[] 的节点：一个 `in` 输入、一个 `out` 输出，
  按**条数**裁剪（不猜 token）。`mode` 四选一：`tail` 保留最近 N 条（默认）、`head` 保留最早 N 条、
  `drop-head` 去掉开头 N 条、`drop-tail` 去掉结尾 N 条；`count` 必须是正整数（缺省 10）。
  `roles` 可选（`system` / `user` / `assistant`）：先按角色过滤，再按条数裁剪；缺失 / 空 = 全部角色。
  它可以接在 history 后面、再接给 LLM 的 history 条目，也可以串联多个裁剪节点。
  **`merge`（拼接 messages）** 是 messages[] 的多输入合并节点：输入端口 `in-1`、`in-2`…（可加、可移除），
  一个 `out`；按端口顺序拼接，不排序、不去重。它只接 messages[]，不是字符串的 `join`。
  **`assemble`（拼装 messages）** 与 LLM 节点共用 Prompt 列表（role / 手写正文 / 每条的字符串输入，
  也可插 history 条目），但它**不调模型**：按列表顺序拼出 messages[] 从 `out` 输出。
  **`debug`（调试打印）** 只有一个 `in` 和一个 `out`；收到什么就原样转发什么，
  并在 Flow trace 的 `debug` 字段留下载荷，前端据此弹 Toast。它的输出类型跟随输入
  （未接输入时为 `any`，前端端口颜色也随上游变化）。
  **`output`（输出）有两个独立输入**：`text`（正文）与 `reasoning`（思考）。图执行时分别映射到
  assistant 消息的 `content` / `reasoning`；**不再从任意 LLM 节点自动回填思考**。老图里 output 的
  单输入 `in` 在载入/执行时**按源端口迁移**：reasoning 源落到 `reasoning`，其它源落到 `text`。
  右侧是**悬浮面板**（absolute，不占画布宽高），tabs = **测试 / 调试 / 节点**：
  测试页放输入与发送，调试页是结构预演，节点页列出每个节点的输入/输出连接并可就地断开/删除。
  节点从顶部「＋ 添加节点」下拉选择后添加；已有输入 / 历史 / 输出时对应项禁用。
  节点右上角也有删除键；删除节点时连同所有相连边一起删。从已连接的口子开始拖 = 重连旧线：
  拖到空白删掉旧线，拖到别的端口则旧线被新线替换（每个端口仍只保留一条线）。
  编辑器支持网页全屏、结构调试与测试。测试发送画布的当前草稿图，按图中的 Prompt 及模型设置真实调用上游。返回每个节点的输入与输出，仅在仍对应当前图时显示。新建流程可在保存前测试，测试不建会话、不修改智能体或历史。JEV 的 Questions JSON 编辑保留原文，格式错误时禁止测试和保存。
  **聊天运行时第一版已接线**：会话可以选 FlowAgent；`Accept` 后执行图，把 `output` 的一段文本落成一条
  assistant 消息（不是流式，也还没有工具）。`history` 节点只取当前用户消息之前的存库**正文（无思考）**
  （已剔 `<state>`），不含 System prompt 与最新用户输入；`input` 节点取本轮用户输入。
  摘要注入 / 状态注入 / 多 LLM 的流式合并还没做。
  `GET .../flow/run` 返回最近一次图执行的节点轨迹（每个 LLM 节点的请求快照、输出、usage、耗时；
  `debug` 节点的 `debug` 字段是它收到的原始载荷，前端用它弹 Toast）；
  **FlowAgent 暂时不套用普通 Agent 的载荷/状态/压缩上下文面板**（旧的「流程」tab 与环里的节点列表也已撤掉），
  新的节点面板另行设计；`/context` 的节点级数据仍保留给新面板用。
  FlowAgent 的顶栏工作区 tab 是 **聊天 / 工作流**；主界面的工作流页是**只读执行视图**：
  显示当前对话的节点状态、输入输出与真实请求体，不写回图、不提供测试。编辑入口是页头的
  「编辑助手流程」——它打开设置里对应 Agent 的流程页（设置视图内占满剩余宽高），只有那里能改图。
  `useFlowTrace` 在当前 Flow 会话于前台时每 700ms 尝试读取 `/flow/run`。工作流画布、输入栏圆环和调试 Toast 共用这份快照，切会话取消原读取。执行器按拓扑序串行运行节点，活跃调用数通常为 0 或 1。
  **Flow 图的结构权威是 `src/backend/internal/flow`（2026-11-13）**：`config.Agent.Flow` 是 **`*flow.Graph`**
  （不是 `json.RawMessage`）；`agents.json`/HTTP 的 JSON 只是它的序列化/入口，`Graph.UnmarshalJSON` 用
  `DisallowUnknownFields` + `Validate` 严格解码。保存 Agent、启动读取、FlowTest、聊天运行都过同一 schema；
  **未通过 schema 的图写不进去、也起不来**。
  - `FlowGraph = {version:1, nodes:[FlowNode], edges:[FlowEdge]}`；未知字段一律拒绝（含节点 `data` 内字段）。
  - `FlowNode = {id,type,position:{x,y},data}`；`type ∈ input|text|history|trim|merge|join|llm|judge|output`。
  - `input/history/output`: `data={}`；`text`: `{text}`；`trim`: `{mode,count,roles}`；`merge`: `{inputs}`；
    `join`: `{inputs,outputs,separator}`；`llm`: `{provider,model,max_retry?,width?,height?,prompts:[{id,kind?,role,content}]}`；
    `judge`: `{provider,model,questions,answer_type,answer_key?,threshold?}`。`width` 是旧数据兼容字段，运行时不用。
  - `FlowEdge = {id,source,sourceHandle,target,targetHandle}`；端口不能为空、每个源/目标端口最多一条线；图必须恰好一个 input/output 且无环。
  - `data.test` / `data.runState` 只活在编辑器，`toGraph()` 保存前删除，schema 不接受。
  - **前端类型由 Go 生成**：`go -C src/backend generate ./internal/flow`（`src/backend/cmd/flowgen`）写 `src/frontend/src/api/flow.generated.ts`；
    `api/types.ts` 只 re-export，节点类型联合与 NodeData 不再手抄一份。
  底部输入栏对 FlowAgent 隐藏「推理等级」与「工具」两个小面板（运行时不用这两个会话选项）。
  **FlowAgent 暂时不启用起标题 / 自动压缩等高级能力**（runFlow 不调 Titles/Compactor；
  Agent 编辑器的能力页签也不显示）。
  **`preset_id`（2026-11-10）**：绑定一份 `tavern_presets` 原始预设（空 = 不绑定）。绑定时
  Agent 的会话在出站装配里**现读原始 JSON → `tavern.Extract`**（执行 setvar/getvar/trim/注释，
  丢掉空结果），用真正的 relative/absolute 有效条目；**Agent 的 base、段与 `prompt_entries` 全部不参与**
  （会话自己的 `system_prompt` 仍最高；模型、能力开关、状态注入不变）。不复制条目 ⇒
  预设是唯一来源。预设被删/读不出时回落 Agent 提示词（并记日志），但删除口会先拒绝仍被引用的预设。
  ⚠ Agent 编辑器里选中预设时显示 `field-warning`：这是**接管整套对话提示词**，不是追加一段；
  底层 base/段/prompt_entries 不会被删除，选「不使用」即恢复。
  每个 agent 可以带 **`prompt_entries`**（2026-11-10，手工/高级提示词计划；空 = 老行为）：
  `[{ "id":"main", "name":"主提示词", "content":"…", "role":"system", "position":"relative",
  "depth":0, "order":0, "system_prompt":true }]` —— `role` 只能是 system/user/assistant；
  `position=relative` 按数组顺序插在系统提示词之后、历史之前；`position=absolute` 按 `depth`
  插进聊天历史（0 = 最后一条之后，1 = 最后一条之前……），同 depth 按 `order` 升序。
  它们都是**临时出站项**（`Type: prompt/injection`），不占消息 idx、不落库、不参与世界状态；
  正文仍走只读宏替换。id 非空且唯一、role/position 封闭、depth/order 非负 —— 写入与启动都报。
  每个传统 Prompt Agent 可配置 `latest_prompt_segments`（段库 id 列表）：出站时按序拼接这些段，只追加到**当前请求里最后一条存档 user message** 的正文末尾；与 `prepend_state` 顺序并存，预设绑定也不关闭它。它只活在请求的 `Outgoing` 中，不写回消息、不进后续历史、不参与世界状态；新用户消息到来后，上一轮的补充自然消失。FlowAgent 不接受该字段。它与 system prompt 的 `segments` 共用段库、校验、复制和改名同步。
  Agent 编辑器的 system / 最新用户消息 / ability 三处片段清单都能直接打开同一段编辑器。改名回执会重映射当前 Agent 草稿中的全部引用；提示词片段目录可将任意段复制成独立的自定义段。
  每个 Agent 可选 **`default_model: {provider, model}`**，在「基本 → 对话行为」选择已发现的渠道模型。新建会话草稿使用此模型；在新对话中切换智能体时，若目标智能体设置了模型且该模型仍在当前清单里就立即切换。留空或模型已失效时保留当前模型；模型恢复后设置重新生效。此设置不回写到已创建的会话，也不影响已有会话里的助手切换。编辑器会保留失效值并标出「不在当前模型中」，不静默清掉。
  每个 Agent 可选 **`avatar`**：`{"kind":"emoji","emoji":"🧮"}` 或 `{"kind":"image","image_id":"…"}`；空 = 使用名称首字（旧数据与未设置时保持现有行为）。图片由编辑器裁成 256px 方形，服务端存到 `data/agent-avatars/<image_id>.bin`，`agents.json` 只记 `image_id`；`GET /api/v1/agent-avatars/{image_id}` 返回不可变图片。换头像、清除或删除 Agent 时，只在没有其他 Agent 引用该 `image_id` 时删文件（副本可共用）。
  每个 agent 可以带 **`first_message`（首段对话，2026-10-11 用户定）** 与 **`alternate_greetings`（备用开场白，2026-12-15）**：
  以它**新建**会话时，按 `greeting_index` 从「first_message + alternate_greetings」的候选列表里选一条（空串跳过，0-based；
  省略 = 第一条），作为**第一条 assistant 消息（idx 1）**落库（正文**原样存档** ⇒ 可带 `<state>` 设初始状态）；空 = 不启用。
  草稿里可以切换开场白，预演（`POST /outgoing`）与真发使用同一个 `greeting_index`；Copy 不重复插、ST 导入不受影响、改 agent 不追溯。
  Agent 编辑器可直接改首条开场白与备用开场白列表；候选口径只有后端 `AgentsConfig.GreetingsOf` 一处。
  每个 agent 上可以带**能力开关** `abilities`（键 = 能力 id：`title` / `compact`；**未知的 id 在写入与启动读取时都报错**，不静默忽略；老文件里残留的 `judge` 只做历史兼容，读入时摘掉）：
  `"abilities": { "compact": { "enabled": false, "provider": "deepseek", "model": "deepseek-chat", "prompt": "…" } }`
  —— **缺字段 = 默认全开** ✓（不带 `abilities` 的 agent 三个能力都是开着的，现有文件一个字都不用改）；
  `provider` / `model` 留空 = 用**会话自己的**；`prompt` 留空 = 用代码里的默认模板；`enabled: false` ⇒ 调用方**明确拒绝**执行那一次（不是静默降级）。
  **能力也能拼段**（2026-10-28 用户定：「我希望"用于Compact的提示词段"也可以被**自由组合**」）：
  `"abilities": { "compact": { "segments": ["StateLang 语法", "在RolePlay里使用StateLang"] } }` ——
  跟 agent 的 `segments` **同一个段库、同一条拼装规则**（`state.JoinPrompt`，顺序 = 追加顺序、段间空行）、
  同一条校验（引用不落地 ⇒ 写入与启动读取都报）。拼装结果 = 模板（`prompt` 覆盖 ?: 代码里的默认）**+ 段**，
  `prompt_version` 从**拼完的模板**算（加一个段也会变）。
  **没有 `abilities.json`** ✗（口子就在 agent 上 —— 于是"能力只能覆盖、不能造"自然成立）。
  **agent 上也没有 `params` / `prompt_order`** ✗（2026-09-30 **删掉**的两个死字段：声明了、没人读、用途未定 ——
  要用再加。老文件里写了它们也**不报错**，只是**下次整份重写时**会没掉：开发阶段可接受 ✓ 记得别依赖它）。
  **提示词段（system prompt segment，2026-10-11 用户定）**：顶层 `segments` 是**可复用文本库**（`{ "id": "katex", "text": "…" }`）；
  从 ST 预设有效内容导入的段带 `imported: true` + `preset_id` + `preset_name`（文件名快照）—— 用来区分自编写与导入，删预设时可据此找出关联段（2026-11-11 用户定）。
  agent 用 `"segments": ["katex", "mcp"]` 引用（**顺序 = 追加顺序**）。拼装 = base（`system_prompt`）+ 逐段
  **纯字符串拼接**（段间空行 `\n\n`；无替换、无递归、无运行时语义 —— 同一形状永远拼出同一结果）。
  段 id 非空且唯一；系统提示词、最新用户消息和能力引用都必须落地。读取与写入共用 `AgentsConfig.Validate`，改名、删除守卫与校验共用 `Agent.SegmentReferences`，仍被引用的段拒绝删除。
  **内置段** 的目录和 ID 定义住 `src/backend/internal/config/builtin_segments.go`，正文由 `go:embed` 从源码树的 `segments/*.md` 编入二进制。内置段只读、ID 保留；用户配置只保存自定义段和引用，`GET /agents` 合并展示目录并标记 `builtin: true`。
  **目前七条**：`压缩提示词` / `RP压缩提示词` / `起标题提示词` / `StateLang 语法` /
  `合理的RolePlay` / `在RolePlay里使用StateLang` / `Markdown RolePlay相关`（后四条 2026-10-11 从用户库迁入，**一字未改**；早期那条 `current_state` 已删）。
  **能力的默认模板一律住段库**（2026-10-28 用户定：「把默认压缩载荷挑出来，制作成单独的内置 segment」，
  起标题那条同一个道理 —— 否则"凭什么这个能力的模板我读不到"就是个没道理的特例）：
  住 `src/backend/internal/config/segments/{compact,compact-rp,title}-prompt.md`，`abilities` 定义表里由
  `Definition.TemplateSegments`（**数组，第一个是默认**）指过去
  （`config.CompactTemplateSegmentID` / `config.CompactRPTemplateSegmentID` / `config.TitleTemplateSegmentID`）——
  于是那段话可读、可「复制为自定义」、可当普通段参与自由组合，**Go 里不再另有一份字符串**（`Definition.Template` 只剩给"模板还不是段"的能力用）。
  **压缩有两个模板：通用版与 RP 版**（2026-10-28 用户：「编写一个适用于 RP Agent 的压缩用提示词」；
  同日用户再提「完善RP部分的提示词…压缩提示词需要修改」后重写）——
  RP 版（1788 字 / 40 行）比通用版（334 字）厚得多，因为它是**按"下一段会写错什么"倒推**出来的，九条：
  停点 / 时空 / 人（称呼、口癖、会被再提的外貌伤与随身物）/ 因果 / 关系与账 / **已经消耗掉的**（用掉的资源、
  受的伤、失去的信任不许在梗概里悄悄恢复）/ 玩家的意思（只写已做的，不写可能做的）/ 悬着的事 / 已立住的设定。
  三条 RP 专有：**用第二人称"你"**（与 `roleplay.md` 的旁白一致，换人称会让接上去的一段文风断裂）、
  **材料有两种形态**（「【要压缩的这段对话】」= 原文 ⇒ 逐句收拢；「【下面是各段已有梗概…】」= 已压过 ⇒
  真正合并，不并列重抄）、**合并级产出不许比最长的源梗概更长**（金字塔往上该更粗）。
  ⚠ 提示词里引用的抬头**字面**来自 `compact/materialHeader` 与 `mergeHeader` —— 两边分岔不会报错，
  只会让模型找不到抬头、把梗概当原文重抄。`compact/compact_test.go` 的
  `TestCompactRPPromptKnowsTheRealMaterialHeaders` 把两者钉在一起；另有一条
  `TestCompactRPPromptCoversRoleplaySpecifics` 钉上面那几条 RP 专有内容（砍掉哪条都会说清"下一段会怎么错"）。
  挑中**任何一条候选**都算"我要这个模板" ⇒ **整份替换**默认，**不是叠加**：两份模板挂在同一条消息上必然互相打架
  （通用版写"不要复述原文"、RP 版写"细节不能丢"），模型只会挑一个执行、或者两头都不到。
  **内置 RolePlayer** 的 `abilities.compact.segments` 引用 `RP压缩提示词`。从内置助手面板复制时，副本带着这份定义；旧的自定义助手沿用自己的压缩设置。
  **能力拼装只有一处**（`abilities.AssemblePrompt`，`title` 与 `compact` 都调它）三条：
  ① base = `prompt` 覆盖 ?: **默认的那条**内置模板段（候选里的第一条）；② **段列表里已经挑了任何一条模板段 ⇒ 不再垫一份**
  （否则同一段说明文读两遍；挑候选的那条同理 —— 挑了 RP 版就不夹通用版）；
  ③ 段按列表顺序追加在 base 后（走 `state.JoinPrompt`，与 agent 提示词同一条规则）。`prompt_version` 从**拼完的**模板算。
  ⚠ 只挑普通段、两条模板都没碰 ⇒ **照旧垫默认**（否则"我加了一条风格段，流程说明却没了"）。
  ⚠ 从前 `title` 用的是裸 `abilities.Template`（**不拼段**）⇒ 编辑器让你给 title 挑段、后端一个字都不读（静默无效）；已修。
  ⚠ 这条规则前端有一份镜像（`utils/prompt.ts` 的 `abilityPrompt`，模板 id 表是
  `utils/format.ts` 的 `ABILITY_TEMPLATE_SEGMENTS`，同样是"第一条 = 默认"）只做预览；这些 id 由契约测试
  对着 `src/backend/internal/config/builtin_segments.go` 的常量和内置段清单核 —— 写错会让预览少一段
  （清单里挂着一条库里没有的 id 更糟：挑它时后端默默跳过，界面照挑不误）。
  `prepend_state`（agent 上的开关，缺省关）= 把当前状态渲染成 `<current_state>` 贴到
  **最后一条用户消息**句首（历史不动；前缀缓存友好）。

**上下文工作区**（2026-10-29 用户定：「每个对话分为俩部分：对话界面 和 上下文工作区 界面」）：
右上方用一个胶囊形 `VTabs`（`.workspace-tabs`）切换「聊天 / 上下文」，Flow 会话切换「聊天 / 工作流」。Miuix 用轨道内的滑动胶囊标记选中项，MD3 用下划线。两种风格都保留键盘操作。
下面用 `VTabsWindow` 装两个 `VTabsWindowItem`（chat / context），**左右滑动动画由 VWindow 负责**。
聊天页里是 `#messages-vue` + `#composer`，上下文页里是 `ContextWorkspace.vue`；不再用 `v-show`。
**结构统一（2026-11-21）**：工作区导航为「请求预览 / 世界状态 / 历史压缩」，内部 tab id 仍是 payload/state/tree，不改按页加载规则。三页共用聊天阅读宽度与 `--chat-inset`，说明、控件、内容分层，保持平铺、不加卡片。请求页用有标签的「启用请求预览」开关 +「分块 / JSON」显示切换，分块序号写「第 N 项」（不是历史消息编号）；关掉时显示空态且不请求 `/outgoing`。
世界状态显示表数与变量数，表内键值用可换行双列。历史压缩保留「压缩结构 / 分段压缩 / 补齐空档」。「预览压缩请求」只读，「开始压缩」调用模型并写摘要。窄屏将消息范围和三个数值参数分成两行。修改分段参数后需重新查看压缩方案，任务运行期间可在当前页查看进度或取消任务。草稿可预览请求，建立会话后可以压缩。分块默认折叠，逐条展开或一次折叠全部。
「压缩结构」可点摘要标题展开，修改对话块数会收起旧的请求预览。块数留空使用默认值，非正整数不能提交。
「日志」在普通会话的上下文页与 Flow 会话的工作流页可用，按结束顺序从新到旧显示已结束的模型调用。打开页签或手动刷新时读取 `GET /sessions/{session_id}/logs`，每页最多 50 条，返回 `{entries, next_before?}`，继续读取时传 `?before=next_before`。日志随会话删除，独立于会话导入、导出与复制。只保存调用元数据与错误分类，正文、思考、请求头及上游原始错误正文仍走各自的展示或存档路径。
Miuix 风格下，上下文、工作流和历史压缩页签各自共用胶囊轨道，单个选中指示器随切换滑动。工作区的胶囊轨道不显示水波纹，减少动态效果时指示器直接定位。MD3 风格使用下划线。
悬浮切换控件在工作区内容之外；切页不会移除入口。选择不落盘，换会话也不重置。
2026-10-29 第二轮（用户：「要不我们把右侧栏那个上下文给挪过来？」）：**右侧载荷栏整块搬进工作区** ——
请求预览、世界状态、压缩和日志由 `ContextWorkspace.vue` 渲染，世界状态、压缩树与预演结果通过 props 传给面板。
**栏本身连同它的一切一起删了**：`#payload-bar`、`[◨]` 开关（`rightHidden` / `toggleRight`）、
`#scrim-right`、≤1100 那段右抽屉规则、`mc_bar_right_hidden` 偏好、`barSide`/`scrimSide` 两个 helper。
⚠ **搬一半最糟**：面板在新地方、开关还在顶栏，点了没反应 —— 契约测试逐文件钉着"一处都不许剩"。
⚠ 判"有没有残留"要**先剥注释**（注释里写一句"`#scrim-right` 已经不存在了"是对的）。
工作区页签选择跨会话保留。上下文按当前会话和可见页签取数，切换时作废原请求；归档变更后刷新环占用和正在查看的页签。
聊天与上下文用同一个实测高度 `--chat-controls-h` 为上方控件留空。窄屏只收横向留白并截断长模型名，不把上方控件拆成两行。

**平铺，不是面板**（2026-10-29 用户定：「不需要面板…我们完全可以平铺，就像聊天界面的模型输出一样，
不需要气泡框起来」）：参照物是聊天里的 `.msg.assistant` —— 它本来就**没有底**（只有 `.msg.user` 才是气泡）。
于是 `.ws-panel` 没有底色/圆角/内边距（只留"纵向 flex + pane 自己滚 + 对齐 `--read-col`"）；
`.pv-msg` 每块从"小卡片"改成**裸文本 + 一条细线**（与 `#state-view .state-row` 同一个手法）；
`.pv-role` 从彩色药丸变回**纯文字**（聊天里那行本来也只是"助手 #3"几个字）；
`.pv-chip` 的元信息去掉边框、靠 `::before` 加分隔点。这些 tab 也从"等分胶囊"改成**下划线导航**。
⚠ 这些都不会报错、只会"悄悄长回去"（想给某块加分组时，最顺手的就是 border + background + radius
三件套一上就又变回面板）⇒ 契约测试正面钉住那几条声明。
**载荷只在用户进入「上下文」面板时拉、分块默认全折叠**（2026-11-04 用户定：远端/恶劣网络省流量）：
`refreshHistoryPreview` 只受**载荷自己的** `payload_preview` 开关影响（不再是输入框的 `previewOn`），
切进上下文 / 换会话才请求；请求页工具栏最左是「启用请求预览」开关，关掉立即清空且不发 `/outgoing`。
分块视图与压缩载荷的分块都默认收起。
**载荷页有「折叠全部」，没有「展开全部」**（2026-10-29 用户定：「我希望有个按钮可以一键折叠全部
（但没有一键展开的）」）。这个**不对称是刻意的**：折叠是**收拾**（最坏只是"再点开一条"），
展开是**倾泻**（这一发里常有整份 system prompt，一键铺开等于灌满面板还要人手动滚回去）——
所以只做单向，看全文就逐条点。实现要点两条：
① `collapseAll` 仍把每一条显式设成 false；现在 `blockOpen/cpOpen` **默认就是 false**（2026-11-04 用户定：
载荷分块默认全折叠），显式写法保留只是为了"这个动作永远是全收"的语义；
② 全收起来时按钮 `:disabled`（并给禁用样式）—— 否则就是个"点了没反应"的死按钮。
⚠ 顺手修了个同类死按钮：压缩页那个「收起」× 从前是 `@click="compactWire = null"`，
而 `compactWire` 是 **computed（只读）** ⇒ 赋值只打一条警告、什么都不发生；要改的是来源 `compactInfo`。
这类 bug 不报错、不误路由、构建和契约测试也看不见 —— 契约测试现在钉着"不许给那个 computed 赋值"。
**压缩页也有「折叠全部」**（2026-10-29 用户：「在"压缩"里，也请准备一键折叠的按钮吧」）。
这一页有两堆能折的东西：**压缩树**（目录节点）与「预览压缩请求」拉回来的**分块列表** ——
一个写着"全部"的按钮只该有一个含义 ⇒ **两堆一起收**，禁用条件也两堆一起算。
为此把树的折叠状态从 `CompactTree` 里**提到了 `PayloadBar`**（`v-model:collapsed`）：
留在子组件里的话，父组件要么摸不进去、要么靠 `defineExpose` 约定，而"全收了吗"会变成跨组件读取、
禁用条件算不出来。⚠ `CompactTree.toggle` 必须**发新 Set**、不改传进来的那份（就地改 prop = 绕过 update 约定）。
⚠ `setTree` 要清空折叠集合：换会话后节点 id 全是外人的，留着只涨不落。
⚠ 两处按钮**共用 `.collapse-all` 一个类**（载荷页的 `.pv-toolbar` 与压缩页的 `.ctree-head`）——
同一个动作该长得一模一样，各写一套必然分岔（SegmentList 那条教训）。
**工作区字号**：主导航不小于正文；`.ws-panel` 与 `#compact-tree` 不再各自缩小一遍字号，主导航为 1em、正文按 MD3 body-medium 渲染。不要靠父子 em 叠乘调密度，否则会出现“声明接近 1，实际比正文小”的隐性缩字。主导航保留不小于正文的字号与触摸内边距约束。
**撤销压缩**（2026-11-01 用户定：「增加一个'删除'图标的按钮，悬停会显示为'撤销'」，并给了金字塔的例子）：
按钮在**两处**（压缩树的摘要行 + 聊天界面的摘要卡，与刷新/编辑并排），图标是垃圾桶、悬停文案「撤销」。
「合法」**判定只有一份**（`src/backend/internal/compact/undo.go` 的 `PlanUndo` / `UndoBlocker`，纯函数）：
① **只算顶层**：被上层盖住的摘要不能单独撤，撤了会在上层的覆盖区间里留一个洞；想撤它先撤上层。
② **同层是一串按位置排的链**：撤更早的压缩，会**连同同层更晚的压缩一起删**（`Cascade`）。
   理由：只撤中间那条会留下"后面还压着、前面空了"的不连续历史；整段退回同一条时间线才说得清。
界面在删之前先调 `GET .../summaries/{id}/undo-preview`；`count > 1` 时弹警告，列出会一起没的区间。
`undoable` = 顶层都可撤（更早的也能，但会级联）；不能撤的按钮**留着但禁用** + 压暗 + 说明。
⚠ 落库是 `UndoSummaries` 一个事务：批量释放孩子 parent → 批量清消息 `summary_id` → 批量删摘要。
反了就是 `FOREIGN KEY constraint failed`（自引用外键在语句末尾才核，与 `ApplyDeletion` 同一个坑）。
⚠ 撤销会让**装配变长**（那段回到原文）⇒ 前端三处都要重算：消息列、状态视图、上下文档（契约测试钉着）。
**压缩树的每行带一段原文预览**（2026-10-29 用户定：「条目不是简单的 `#3 你`，而是
`#3 你 XXXXX…`（原始输入文本的前 n 个字符）」，摘要块同理）。否则翻十条全是"#3 你"，
根本定位不到是哪一条。`utils/tree.ts` 的 `previewOf` 三个讲究，缺一个就没法定位：
① **先剥 `<state>` 块**（RP 消息常以状态块开头，不剥则每行都是 "state …"）；
⚠ 复用 `markdown.js` 的 `splitState` 这个唯一权威，**不许**在 tree.js 里另写一条正则
（两份一分岔，预览和气泡就对不上，而且没人知道该信谁 —— 契约测试钉着）；
② **压平空白**（换行/连续空格并成一个空格，单行预览）；③ 截断 40 字 + `…`。
样式上名字（`#3 你` / `#3–12 摘要×2`）**永不截断**（它是定位的锚），被省略号吃掉的只能是预览那半
⇒ 拆成两个 flex 子项，别让外层一个 `ellipsis` 把名字也吃掉。预览前加个 `·` 分隔
（不然 "你 你推开门…" 会读成两个"你"连在一起）。
草稿态（还没有会话）另说一句 —— 这些 tab 确实全是空的。`prop has-session` 靠 `sessionInfo.id` 判草稿
（⚠ 曾经从真会话切草稿时 `Object.assign` 不清旧键，`id` 会留着上一条的 id —— 现在 `startDraft` 显式写 `id: ""`）。
⚠ `liftOverlays` 里 `if (h <= 0) return`：切到工作区时输入行 `display:none`、量出来是 0，
那不是"输入行 0 高"而是"这一下没在量"；照写会让 `--composer-h` 掉到 0，切回来时消息列底部留白塌一帧。

**取消 = 没做过**（2026-11-01 用户定：「任务菜单里，我希望有办法取消任务。而且要考虑原子性。
如果任务被取消了，那么就相当于没做过。例如，A B C .... E 序列。我们提交了一个压缩任务：AB。
此时如果失败或者被取消，我们再次提交压缩任务，仍然应该压缩 AB 才对」）。

界面上是任务浮板每行一颗「取消」（只画在 **`cancelable` 且还在跑** 的那些行上；
接口是 `POST /tasks/{task_id}/cancel`）。

但真正的要求是**原子性**，而它**不是靠回滚**做到的 —— 是**靠把写库放到最后一步**：

```
prepare（算区间）→ 调上游（慢、可能被掐）→ RecordSummary（一个事务，唯一一次写）
```

取消落在中间那一步 ⇒ 写库那一步根本没走到 ⇒ 库里一个字节都没动 ⇒ 重提交一次算出来的
还是**同一段**（`prepare` 每次从库里现算，没有任何"压到哪儿了"的游标可被污染）。
所以压缩/队列的"取消 = 没做过"是**结构上的**，不是事后收拾出来的 —— 那才是它可靠的原因。

压缩/队列仍是"整段拿到才 INSERT"（停止/失败都不留半条）；`chat` 的当前 assistant
按停时会显式落一条 `status=canceled`（已完成中间 tool 消息不回收）——
`reroll` 的候选只在内存里；`title` 被按停时**不兜底**（兜底会往 `sessions.title` 写一段首句截断，
而 `Auto` 只在标题为空时才跑 ⇒ 一次误按会留下一个**永久的次品名字**）。

三条纪律（加新的可取消任务时照做）：

1. **写库必须是最后一步，并且一个事务**。中途写一半再"取消时清理"是错的 ——
   总有清理不到的时候（进程被杀、panic），而那种半成品最难查。
2. **取消要记成「取消」，不是「失败」**。`task.State` 里早就有这个词（"用户按停 —— 正常操作，不是错误"）。
   ⚠ 判"是不是被按停"要**看 `ctx.Err()`，不要看错误串**：上游库把 `context.Canceled` 包成什么样不该猜，
   而且**超时与按停是两回事**（前者该报失败）。
3. **不能停的活就别登记停止方式**（`cancelable` 为 false）。纯本地的活（`refresh_models`）一口气跑完、
   没有可断的地方 —— 给它画一颗按不动的按钮是最糟的。

**界面那一半同样是"取消 = 没做过"**（2026-11-01 用户报的 bug：「当我取消重摇后（从小面板里），
对话界面还是老样子，在等待」）。三个洞，每个都**不报错、不误路由、构建也过**：

1. **轮询只在"活着"时写回状态**。两条重摇轮询原来写的是
   `if (st.active && ...) rerollState.value = st` —— 状态变成"没了"（取消 / 失败 / 只剩原文一版）时
   **一个字都不写**，于是 `rerollState` 停在旧的 `running:true` 上 ⇒ `rerollTargetLive` 一直为真
   ⇒ 气泡一直是空白 + "正在输出"，直到下一次进会话才恢复。
   **规矩：状态要么写新的、要么显式写"没有"，不许"不写"**（`refreshReroll` 本来就是这条口径，
   两条轮询现在与它一致）。
2. **按停被当成了"摇完"**。`switchReroll(st.count)` 无条件跑 ⇒ 取消时候选列表还在（之前摇过几版就还在）、
   `count` 没变 ⇒ 正文被切到最后**已经存在**的那版上。用户按的是"取消"，界面却换了一版内容。
   改成**先记"摇之前有几版"，只有真的多出一版才切**（摘要族同一个洞同一条改法）。
3. **按停与挂 ctx 之间有个窗口**（`turn.Registry.Attach`）：`Begin` 在受理那一刻，`Attach` 在后台
   goroutine 第一行；两次"按停"都把整条登记摘掉，若正好落在中间，`Attach` 找不到条目 ——
   从前它**什么都不做** ⇒ 那个 ctx 永远没人取消 ⇒ 上游请求白跑到底（结果会被 `IsMine` 丢掉，
   所以不会写错库，但 token 已经烧了，而用户以为自己按住了）。现在 `Attach` 发现"这一趟已经没了"
   就**当场取消**。

⚠ 这类 bug 的共同形状：**"没有变化"被当成了"没消息"**。只要界面上有"我等一个状态变化"的地方，
就要问一句"如果它永远不变（或者直接消失），我怎么退出来？"

⚠ 踩过的坑（写测试时）：**别在 handler 里等 `r.Context().Done()` 来证明"上游被掐断"**。
Go 1.26 + httptest 实测：客户端 ctx 一取消，**客户端立刻**返回 `context canceled`，
但 server 端那个 handler 的 `r.Context()` **并不会及时触发** ⇒ handler 一直挂着，
`httptest.Server.Close()` 又一直等这条 active 连接 ⇒ **整条测试死锁**（真踩了，排查了两轮）。
要证明取消生效，就断言**客户端侧**的后果：任务翻成「取消」+ 库里没东西 + 重提压的是同一段。

**回到前台就对齐**（2026-11-01 用户定：「如果我从别的地方回到这个网页里，能不能刷新一下状态……
我发送了消息，llm 要一分钟才能返回结果。此时我切换到其他网页。然后 2min 后回来。此时，我必须
打开别的对话再回到当前会话才能刷新结果。这尤其常见于安卓浏览器里」）。

根子是**后台标签页的计时器会被节流、甚至整个冻住**（安卓内存紧时直接丢页面）。于是
"我发了一句话然后切走"这件事，回来时本地那个轮询循环要么卡在很久以前那一拍、要么已经因为
一次网络错退出 —— 而**界面还停在"正在输出"**。所以：**唯一可信的是后端，回来就问一句相位**
（`resyncOnForeground`，接 `visibilitychange` / `pageshow` / `focus` 三条）。

三条分寸，缺一条都会帮倒忙：

1. **还在跑就不许重拉消息列**。重拉会把正在流的那个气泡换成库里的，等于把活人从屏幕上抹掉。
   这种情况只把轮询**接回来**。
2. **已经落地就一次性对齐**：消息列、状态视图、上下文占用、重摇、任务、预演 —— 用户回来该看到
   的是"答案就在那儿"，不是"还得再点一下"。
3. **连发事件要合并**（`resyncing || now - lastResyncAt < 300`）：切回来时三条事件常常一串来，
   每条跑一遍就是三倍请求。resync 本身幂等，重复跑不会错，只是浪费。
4. **重拉消息列要保住滚动位置**（2026-11-03 用户报：「出去截个图再回来，滚动条自己退回最新一条」）：
   `reloadWindowKeepingScroll()` 在重拉落屏前量当前位置：距尾部 48px 内继续贴底，否则按稳定消息行恢复读位。轮次落库及前台对齐共用此路径。

⚠ **判"要不要接轮询"必须看"循环在不在"（`liveTurnPoll`），不能看"有没有 stream 气泡"**：
气泡是**循环死掉之后留在列表里**的那个东西，拿它当判据就永远不接 —— 那正是"永远在等待"的形状。

⚠ 同时把轮询本身改韧了：**单拍失败继续下一拍**（连着十拍不行才认栽）。切后台/换网那几拍
请求本来就会失败，从前一抛出去循环就没了，而气泡还留着 —— 这就是那个 bug 的另一半。
`activeTurnPolls` 只允许当前会话视图的一份订阅；迟到帧还要匹配会话世代、消息和模型步骤。
正文与思考各用 UTF-8 字节区间。`mergeStreamSlice` 忽略旧帧，重叠只追加尚未消费的字节，遇到缺口从本地游标补读；不能按文本内容去重。

**markdown 渲染是逐类型可关的**（2026-11-01 用户定：「增加 markdown 渲染开关 …… 所有的会被
Markdown 解析的非 <div> HTML 块，我们为每个类型都加个开关。不然瞎解析不好。」）：
在设置的「消息渲染」打开总开关，或按整段／行内逐类切换；两组共用「全部关闭 / 全部开启」。类型清单来自 `GET /config/prefs` 的 `markdown_types`，前端不另抄。
**Mermaid 是其中一类**（`mermaid`，块级）：`utils/markdown.ts` 先把 ```mermaid 围栏摘成
`.mermaid-figure`（源码可见），`utils/mermaid.ts` 在挂载/收流/主题变化后动态 `import("mermaid")`，
用 `securityLevel:"strict"` + `htmlLabels:false` 把 `.mermaid-diagram` 换成 SVG；失败保留源码并显示错误。
Mermaid chunk 在首次渲染时向已通过 Cookie 校验的网页入口请求。

**关掉的含义 = 原样显示**，不是"渲染成别的"、更不是"吃掉标记"：关掉粗体就看见 `**粗**` 本身。
总开关关掉 ⇒ 整条消息一个字都不解析（但**换行留着** —— `.msg .text` 没有 `white-space: pre-wrap`，
不留换行就挤成一坨）。

实现（`utils/markdown.ts`）：**每次渲染建一个 `new Marked()` 实例**，只给"关掉的那几类"挂
渲染器覆盖（覆盖体 = 把 `token.raw` 转义后原样吐出）；开着的类型一个都不覆盖 ⇒ 走 marked 自己的
默认渲染。这样既不重写渲染器（那必然与上游行为分岔），也不必手搓解析。
⚠ 三处踩过的坑，都写了测试钉着：
① **`String.replace` 的替换串里 `$$` 是转义序列** ⇒ 最早那版把 `$$x^2$$` 悄悄吃成 `$x^2$`
   （不报错，只是内容少一半）。填回数学必须用**函数**替换。
② **关掉数学要保留原始定界符**：`$a+b$` 不许显示成 `\(a+b\)` —— 一个用户写什么就该看到什么。
③ **块级关掉时换行要转 `<br>`**：`.msg .text` 没有 `pre-wrap`，不转的话一个列表会挤成一行
   （那既不是"渲染了"也不是"原样"）。
⚠ **裸 HTML 永远不解析**，且这不是开关能改的：我们**先行转义** `&` 与 `<`（XSS 的门在那儿），
所以 `<div>` 之类根本到不了 marked。用户那句"非 `<div>` HTML 块"说的正是这条边界。

**提示词片段清单共用一个实现**（2026-10-28 用户定）：system prompt、最新 user message 和能力提示词三处都用 `src/frontend/src/components/SegmentList.vue`。
挑段 / 上下移 / 移除 / 缺段警告 / 拼装预览共用组件；「编辑」作为明确事件交给父级打开同一 `SegmentEditor`，避免子组件直接改库或持有页面导航。
重命名后，父级通过事件更新正在编辑的 Agent 草稿；复制片段则在库中建一份独立自定义段。新增装配位置时复用该组件，不复制一套挑选逻辑。

## HTTP API（客户端契约）

**唯一权威是 Go 版的路由表**（`src/backend/internal/server/`）。业务接口挂在 **`/api/v1`** 下。

- 需要登录时，Cookie 校验在静态文件和业务 API 之前，包括 SSE、Runner WebSocket 和 CORS 预检。登录验证通过后发出 HttpOnly、SameSite=Lax 的会话 Cookie 并 `303` 到 `/`。HTTPS 下还设置 Secure，TLS 反代应传递 `X-Forwarded-Proto: https`。
- 未授权时根据设置返回空体 `404`、空体 `403` 或中止 HTTP 请求。默认入口为 `/login`，默认响应为黑洞。
- **改了端口映射要 `podman compose up -d`，不是 `restart`** —— `restart` 只重启容器、**不重新创建**，
  端口绑定还是老的（踩过：改完 `ss` 一看还是 `*:8788`，全网卡都在听，而 `restart` 报"成功"）。
- 错误体固定 `{"error":{"code","message"}}`，`code` ∈ `invalid` / `not_found` / `conflict` / `unauthorized` / `upstream` / `internal`——客户端按 `code` 分支，别匹配文案。
- **405 由框架自己回**（路径在、方法不对），不带上面的体，但带 `allow:` 头。
- **已授权的业务 API 保留 CORS 响应。** 预检到达路由外层后回 `204`。有 `Origin` 时回显并带 `Vary: Origin`，写请求经过同源检查。
- **TLS 不归我们**（用户定）：云上由反代终结（Cloudflare 一类）；本二进制只管 HTTP。

### 故意砍掉的（2026-09-29 定：**先简化，再往深走**）

这一轮把"无用"与"可选"两类路由从契约里**删掉**了（不是没搬 —— 是**不要**）：

- 无用：`GET /debug/state`、`GET /debug/file/{name}`、`DELETE /providers/{provider_id}/models`
  （理由：后端自述会说谎、配置文件原文不该给远程客户端、上游模型列表本就自动清理）
  —— ⚠ `GET /sessions/{session_id}/export` 2026-10-11 **以"对话 JSON 导出"的名义回来了**（2026-10-17 扩成 v2：再带渠道/模型/Agent 三格软引用；**2026-10-28 扩成 v3**：再带整张摘要金字塔 + 每条消息的 `reasoning`；**2026-11-10 扩成 v4**：再带消息 `kind/status/run_id` 与工具轨迹。含模型调用记录的会话从 2026-11-25 起导出 v5，见下表）
- 可选（**待重做**，不做兼容）：`POST /models/probe`、`POST /sessions/{session_id}/archive`、
  `GET/PUT /abilities`
- **`POST /sessions/{session_id}/fork` 已彻底作废** ✗（不是"待重做"）：线性会话里分岔就是 **Copy** ✓（见上表）
- **不要照旧版补回来** ✗ —— 旧版是参照，不是目标；要加先改这张表。
### 访问边界

新数据库自动创建 `root`（ID 与用户名均固定为 `root`）。仅有 root 时为单用户模式，空口令时直接访问，设密后登录只填口令。增加第二个账号前须先给 root 设密，此后登录需填写用户名和口令。`set-owner-password` 和 `add-user <用户名>` 从宿主机终端读取口令。账号登录后共用实例工作区。

`data/config/security.json` 保存入口路径和未授权响应。旧 `enabled` 字段不参与鉴权。只有 root 可以修改这些设置。重置 root 口令会撤销 root 的登录，退出只撤销当前登录。长连接定期核对当前访问权限。

### 跨客户端实时更新

`POST /api/v1/live/heartbeat` 接收 `{client_id}`，回 `{online_clients}`；`GET /api/v1/live/events` 是全局 SSE，发 `session_changed` / `session_deleted`（`{session_id, revision}`）、`presence`（`{online_clients}`）、`agents_changed` / `runners_changed`（`{}`）。客户端以 `localStorage` 的 `mc_client_id` 标识浏览器 profile，同 profile 多标签共用一票。浏览器在线数是最多 90 秒租约、进程内近似计数。失效通知不带消息正文、设备信息、令牌或渠道数据；断线重连后客户端重新核对快照。

### Runner 设备

- `GET /api/v1/runners/connect` 升级为 WebSocket。Runner 发一条 `{id, name, os, arch}`，服务器回登记成功的设备 ID。两端定期通过 WebSocket Ping/Pong 检查连通性。
- WebSocket 连接失败或断开时，Runner 改用 `POST /api/v1/runners/heartbeat`，每 15 秒发送同一设备信息，收到 `204` 即登记或续期。停止时 `DELETE /api/v1/runners/{runner_id}` 释放 HTTP 登记，返回 `204`。最后一次心跳 45 秒后自动移除。只有设备列表变更时才发送 `runners_changed`；全局 SSE 通过 `X-Accel-Buffering: no` 请求 NGINX 逐帧转发。
- `PUT /api/v1/runners/{runner_id}/catalog` 用 `{agents:[...],workspace_management?}` 替换在线设备的目录与能力。目录更新通过 `runners_changed` 失效通知；列表不带本机路径或正文。
- `GET /api/v1/runners` 返回在线设备数组，按设备名、ID 排序。`agents: null` 表示尚未上报，`[]` 表示没有发现支持的 Agent。`status` 为 `not_shared` / `ready` / `unavailable`，仅 `ready` 带 `workspaces`，可为空。工作区给不含路径的 `id`、显示名 `name` 和 `sessions`（最多 50 条；`[]` = 无会话，`null` = 未能读取）。默认遍历 Agent 的原生会话列表，按 `cwd` 分组；若指定 `-omp-project` 或 `-codex-project`，两个 Agent 都只分享各自明确列出的目录。目录随在线登记驻留进程内，不写 SQLite；上报请求体最多 4 MiB。WebSocket 和心跳共享在线列表；已有站点级安全入口仍生效。
- Runner 开发期互信：启动只需服务器地址，没有单独鉴权、启用开关或反代标记。不要对不可信网络开放。`/api/v1/runners/{runner_id}/conversation` 的任务绑定在线登记且仅领取一次；原生 Agent 的工具审批不变。Linux 浏览默认从工作机用户主目录开始，可选 `-browse-root` 改范围；移除关联不删文件或会话。历史每页正文 ≤512 KiB，不向服务器同步全文。
- 网页用 `POST /api/v1/runners/{runner_id}/conversation-requests/{request_id}` 取得本次登记的受理凭证，再将 `request_id` 和 `ticket` 带给 `POST .../conversation`。初始回执丢失时，`PUT .../conversation-requests/{request_id}?ticket=...` 返回同一任务 ID，或在同一锁下关闭尚未受理的请求。凭证失效或登记更换时只能报告无法确认。已受理任务仍走原来的读取、领取和审批接口。

### Claw 常驻助手

| 方法 | 路径 | 请求体 | 响应 | 说明 |
|---|---|---|---|---|
| GET | `/api/v1/claws` | — | `[Claw]` | 列出常驻助手；包含背后隐藏 `session_id`、渠道/模型、调度时间和 `webhook_token`。 |
| POST | `/api/v1/claws` | `{name, description?, provider?, model?}` | `Claw` · 201 | 创建隐藏会话（**不绑定任何 Agent**）与 `data/claws/<id>/` 工作区，默认写入 `AGENTS.md`、`MEMORY.md`。渠道/模型可选，省略时取 `config.json` 的全局 defaults，不读取 Agent 配置；校验渠道存在、未停用且协议可用。名称必填、最多 64 字。 |
| PATCH | `/api/v1/claws/{claw_id}` | `{name?,description?,provider?,model?,schedule_enabled?,schedule_minutes?,wake_prompt?,prompt_template?,reset_schedule?}` | `Claw` | 名称/描述/独立渠道模型/唤醒配置/提示词模板；`provider` 与 `model` 必须同时给出并校验，更新后同步隐藏会话。间隔 1–10080 分钟；开启、改间隔或 `reset_schedule:true` 时重新计算下次唤醒时间；`prompt_template` 空串表示使用默认模板。 |
| DELETE | `/api/v1/claws/{claw_id}` | — | 204 | 同时删除 Claw、隐藏会话（消息与摘要级联）和工作区目录。 |
| GET | `/api/v1/claws/{claw_id}/messages` | — | `[Message]` | 读隐藏会话的完整消息。 |
| POST | `/api/v1/claws/{claw_id}/messages` | `{content}` | `TurnAccepted` · 202 | 从网页入口发消息，复用 `chat.Accept`；运行中 409。 |
| POST | `/api/v1/claws/{claw_id}/wake` | `{prompt?}` | `TurnAccepted` · 202 | 立即唤醒一次；空 prompt 用 Claw 的唤醒指令或默认指令，并记录运行。 |
| GET | `/api/v1/claws/{claw_id}/runs` | — | `[ClawRun]` | 最近 50 条定时/外部入口的派发记录（来源、状态、消息 ID、错误）。 |
| GET | `/api/v1/claws/{claw_id}/workspace` | — | `[ClawFile]` | 递归列出工作区文件与目录（`path`/`name`/`kind`/`size`/`updated_at`），跳过符号链接。 |
| GET/POST/PUT/DELETE | `/api/v1/claws/{claw_id}/workspace/{path...}` | POST/PUT `{content}` | `ClawFileContent` / 204 | 按相对路径读写/删除工作区条目；路径每段仅字母数字与 `._-`，最多 8 层、256 KiB/文件。POST 只新建文件（同名 409，自动创建父目录）；PUT 原子替换；DELETE 会递归删除目录。 |
| POST | `/api/v1/claws/{claw_id}/workspace-dirs/{path...}` | — | `ClawFile` · 201 | 新建目录（可多级），同名返回 409。 |
| POST | `/api/v1/claws/{claw_id}/workspace-rename` | `{path, new_path}` | `{path}` | 重命名或移动文件/目录；目标已存在 409，不覆盖。 |
| POST | `/api/v1/claws/{claw_id}/webhook` | `{message}` | `TurnAccepted` · 202 | 外部渠道入口；请求头 `X-Claw-Token` 必须等于该 Claw 的令牌。开启站点登录时只对这条 POST 路径豁免 Cookie，由 API 自己校验令牌。 |
| GET | `/api/v1/claws/{claw_id}/prompt` | — | `{template,default_template,rendered,warnings,placeholders}` | 按已保存模板渲染系统提示词预览；模板为空时返回默认模板。 |
| POST | `/api/v1/claws/{claw_id}/prompt/preview` | `{template?}` | 同上 | 用传入草稿模板预览，不保存；返回缺失文件/未知占位符告警与可插入占位符清单。 |

- 后台调度器随服务进程启动，每 5 秒检查一次到点的 Claw；会话正在运行则跳过，成功派发会推进 `next_wake_at` 并写 `claw_runs`。派发失败不改历史正文。手动唤醒与 Webhook 受理成功也会更新 `last_wake_at`；设置保存只写配置，调度器用条件更新推进时间，避免互相覆盖。
- **Claw 与普通 Agent 是两条独立工作流**：Claw 不读取、不绑定、不继承 `agents.json` 中的默认或指定 Agent；隐藏会话的 `agent_id` 为空（旧库残留值在 `ensureClaws` 打开库时清理）。每个 Claw 独立保存渠道与模型，`{{base_prompt}}` 使用 `internal/claw` 内置的 Claw 基础提示词，不使用任何 Agent 的系统提示词、段、能力或模型。普通会话/普通智能体没有 Claw 工作区。
- **工作区按 Claw 独立**：每个 Claw 在 `data/claws/<claw_id>/` 有自己的目录，多个 Claw 之间不共享文件。普通会话列表用 `claw.session_id` 排除隐藏会话。删除 Claw 时连同隐藏会话与工作区一起清理。
- **Claw 系统提示词模板**：每个 Claw 保存一份 `prompt_template`（最多 200000 字；空 = 内置默认模板）。每次 `messages` / `wake` / Webhook / 定时唤醒调用前渲染，不写回 `sessions.system_prompt`。默认模板含 `{{base_prompt}}`（Claw 内置基础说明）、`{{AGENTS.md}}`、`{{MEMORY.md}}`；支持 `{{workspace:相对/路径}}`（任意工作区文件）、`{{workspace_tree}}`、`{{claw_name}}`、`{{claw_description}}`、`{{system_time}}` 以及既有的只读身份宏。占位符单遍替换、不递归；工作区文件各最多 12000 字；缺失文件替换为空并在预览里告警；未知占位符原样保留并告警。其他文件不会自动注入，当前模型没有自主读写工作区的工具，文件由用户在界面编辑。

### 会话与消息

| 方法 | 路径 | 请求体 | 响应 | 说明 |
|---|---|---|---|---|
| GET | `/sessions` | — | `[SessionView]` | 每项 = 会话 + `messages`（**这条会话有几条消息** —— 客户端的启动编排据此认定"空会话"，不必逐条会话再拉一次消息）+ `turn`（客户端据此标"生成中"）。会话自身始终含 `favorite`（布尔值）；列表按 `favorite DESC, updated_at DESC, id DESC` 排序。还含 **`thinking_level`**（空 = 跟随模型默认；非空 = `off/minimal/low/medium/high/xhigh/max`）与 **`native_tools_disabled`**（**历史字段名**；语义 = 用户手动关掉的 `server_tools` / 本地工具 id，规则新增的工具默认仍启用）|
| GET | `/sessions/{session_id}/export` | — | `{version,title,provider,model,agent_id,agent_name,messages,summaries}` | 全量导出原文、思考、消息元数据、工具轨迹及整张摘要金字塔。任一消息有 `exchanges` 则导出 v5，携带其有序调用记录；其余会话导出 v4。摘要在文件内用 `key/parent_key` 和 1-based 的 `begin_idx/end_idx` 关联。 |
| POST | `/sessions/import-json` | 会话导出 JSON（v1–v5） | `{session,messages,summaries,agent_missing}` · 201 | 导入先校验角色、非空历史和摘要区间，再铸新 ID、重映射摘要父子并恢复覆盖指针。保留渠道、模型和 Agent 的软引用；缺少 Agent 时回报 `agent_missing`。v4 恢复工具轨迹，v5 还恢复 `exchanges`。版本高于 5 返回 400。 |
| POST | `/sessions/import-st` | JSONL 原文（`?title=` 可选） | `{session, messages, skipped}` · 201 | **不要凭据**（设置面）。**ST 导入**：SillyTavern JSONL（一行一条）→ 建会话 + 按序落库；只认四样（is_user/mes/reasoning/send_date），其余全丢；空文件 ⇒ 400 |
| POST | `/tavern/presets` | 原始 JSON 字节（`?name=文件名`） | `TavernPreset` · 201 | **酒馆原始存档**：只校验 `json.Valid`，**绝不 Unmarshal→Marshal**；BLOB 原样落库，导出逐字节一致；上限 32MB；坏 JSON ⇒ 422（不保存） |
| POST | `/tavern/character-cards/preview` | 角色卡原始字节（PNG 或 JSON） | `TavernCharacterCard` · 200 | **只读解析**（2026-12-15）：PNG 读 `tEXt` / `zTXt` / `iTXt` 里的 `chara` / `ccv3` 元数据，JSON 收 V1 根字段或 V2/V3 `data`；回 `name` / `description` / `system_prompt` / `first_message` / `alternate_greetings` / PNG `avatar_data_url` / `warnings`。**不落库、不建 Agent**；真正导入由前端裁好头像后走现有 `POST /agents`。世界书、群聊开场白、附加资源等首版不导入的字段在 `warnings` 里点名 |
| GET | `/tavern/presets` | — | `[TavernPreset]` | 列表只回元数据（id/filename/size/created_at），**不带正文** |
| GET | `/tavern/presets/{preset_id}` | — | 原始字节 | **逐字节原样**下载；`Content-Disposition: attachment` + 原文件名；不存在 ⇒ 404 |
| GET | `/tavern/presets/{preset_id}/preview` | — | `TavernPreview` | **只读解析预览**（2026-11-10）：按 `prompt_order` 展开，回 relative/absolute 条目、跳过原因、未知宏统计；**不建 Agent、不写库、不执行 setvar/getvar** |
| GET | `/tavern/presets/{preset_id}/effective` | — | `TavernEffective` | **提取有效内容**（2026-11-11）：按 prompt_order 执行 ST 控制宏，丢弃求值为空的条目，回真正留下的 entries + 变量 + 未解析宏；可选 `last_user_message` / `agent_id`。只读 |
| DELETE | `/tavern/presets/{preset_id}` | — | 204 | 删除原始存档；不存在 ⇒ 404；**仍被某个 Agent 的 `preset_id` 引用 ⇒ 400**（先解绑，别静默回落）。`?segments=delete` 一并删从该预设导入的提示词片段（被引用 ⇒ 400 并点名）、`?segments=keep` 明确保留；**两者都不给且有导入段 ⇒ 409**（界面先问人）|
| POST | `/sessions` | `CreateSessionReq` | `Session` · 201 | **配了开场白的 agent ⇒ 按 `greeting_index` 选一条插成第一条 assistant（idx 1）**（省略 = 第一条；越界/负数 ⇒ **422**）。省略字段时取 `config.json` 的 `defaults`；`thinking_level` 可选（空 = 跟随模型默认；非空必须在该模型 `thinking_levels` 里，否则 **422**）；`native_tools_disabled` 可选（[]/省略 = 全按规则启用）；`title` **真生效**（建一条已命名的会话，不必再多发一次 `PATCH`）—— 不给 / `""` ⇒ 标题空着（等首条用户消息自动起名）。**`id`（可选，2026-10-09）**：客户端铸的 UUIDv7 —— 草稿态（web）靠它把"预演的那一发"与"真发的那一发"钉成同一个会话键；给了就用（先校形状 ⇒ 非 v7 **400**、已有 ⇒ **409**），不给 ⇒ 服务端现铸。⚠ **HACK（刻意，全项目唯一允许客户端铸 id 的口子）** —— 动机只有草稿预演那一条，别扩散（消息/摘要的 id 一律服务端铸） |
| POST | `/sessions/start` | `{session: CreateSessionReq, content}` | `{session, accepted}` · **202** | 草稿首句：创建会话（含开场白）、落用户消息并受理生成，一次请求完成。空正文 ⇒ 422；会话 ID 已存在 ⇒ 409，不重复发送。同步装配失败时清理刚创建的会话。 |
| PATCH | `/sessions/{session_id}` | `UpdateSessionReq` | `Session` | 标题 / 模型 / agent / **提示词** / **思考档位** / **`native_tools_disabled`** / **收藏 `favorite`**（`system_prompt` 与 `thinking_level` 都是**指针** ⇒ 没给或 `null` = 不动、`""` = 清掉覆盖/跟随模型默认、非空 = 写入；档位必须在目标模型的 `thinking_levels` 里，否则 **422**；`native_tools_disabled: []` 恢复规则默认，非空 = 关闭这些工具；`favorite` 省略不变、true/false 设置，不改 `updated_at`）|
| DELETE | `/sessions/{session_id}` | — | 204 | 不存在 → 404 |
| POST | `/sessions/{session_id}/copy` | — | `Session` · 201 | **Copy**（线性会话里的"分岔"）：新 id、消息与摘要一并复制、摘要新 id 且指针重映射；**世界状态不复制**。入口在左栏会话的「选项」浮板（2026-11-04 从会话设置面板挪过来）；面板里不再有它 |
| GET | `/sessions/{session_id}/messages` | — | `[Message]` | **按 `id` 升序的整条会话**（线性 ⇒ 没有"当前路径"）。三条查询参数（**都不给 = 全部**，语义不变）：`?from_idx=5&to_idx=10` **闭区间**（含两端；缺一端补默认：起点 1 / 终点末尾）、`?last=20` **取尾**。**参数错 ⇒ 400**（`last` 与区间混用、非正整数、区间反了）；**越界不是错** ⇒ 给现有的那几条（起点在末尾之后 ⇒ 空数组）。响应仍是**数组** ✗（不换成对象）。每条带 `idx`：**0 = 合成的系统提示词；1..N = 真消息** —— 它是**派生的**（= 按 `id` 排第几条）、**不落库**、**永不改变**。响应头 `X-Microchat-History-Revision` 是与消息快照同一 SQLite 事务读取的会话归档版本；消息或摘要新增、修改、删除并提交后会变化。|
| POST | `/sessions/{session_id}/messages/batch` | `{ranges:[[from,to],…]}` | `[Message]` | **2026-11-04**：一次取多个 1-based 闭区间（`to=0` = 到末尾），按整条会话 id 顺序返回并去重；首屏 / 加载更多把摘要切开的几段压成一发，不再一个区间一个 RTT。区间非法 ⇒ 422。响应头 `X-Microchat-History-Revision` 与消息快照同一事务读取。|
| POST | `/sessions/{session_id}/messages` | `SendReq` | `TurnAccepted` · **202** | 落用户消息 + 开工；不含回复正文 |
| POST | `/sessions/{session_id}/resend` | — | `TurnAccepted`（`user` 为空） · **202** | **续写**：不追加用户消息，按现有历史生成下一条回答（尾条是用户消息或助手消息都可；空会话 ⇒ 400；在跑 ⇒ 409）。Web 入口是已有历史时空输入发送，或 `/resend`。 |
| POST | `/sessions/{session_id}/regenerate` | — | `TurnAccepted`（`user` 为空） · **202** | **FlowAgent 的「重新生成」**：尾条必须是 assistant；用**当前**历史（含上一轮 `output.user` 可能已经改写的用户消息）重跑整张图，**原地换回尾条 assistant**（`message_id` 不变），不建候选列表。普通 Agent 不接受 ⇒ 400；在跑/重摇 ⇒ 409。Task 是 `KindTurn`，所以任务环与 `/flow/run` 会照常更新 |
| PATCH | `/sessions/{session_id}/messages/{message_id}` | `EditMessageReq{content?, reasoning?}`（至少给一个 ⇒ 422；nil=不动、`""`=清掉） | `Message` | 改**任意**一条消息的正文 / 思考 = 重写存档（世界状态随之现演；摘要只标 `dirty`、**不级联**）|
| GET | `/sessions/{session_id}/messages/{message_id}/deletion-preview` | — | `DeletionPlan` | **只算不动**（安全 ⇒ GET）：会删掉哪些消息 / 摘要、哪些指针会被置空 |
| DELETE | `/sessions/{session_id}/messages/{message_id}` | `{"last_deleted_message_id"}` | `DeletionPlan` | 删**这条及之后的全部**（级联见 `DEFINE.md`）。核对字段不符 ⇒ **409**（重新预览）；缺字段 ⇒ 422 |
| GET | `/sessions/{session_id}/state` | — | `StateView` | `session` / `effective` / `tables`，**每次现算**（状态只从**正文**来——提示词的块不算数）。`global` 是 **`tables` 里那张表**（不写表名的块落到它，且它**恒在**：空也回 `{}`）。查询参数 `?at_idx=N` ⇒ **截至第 N 条的现演**：正文只 fold 到第 N 条（含）、`0` ⇒ 空状态、越界 ⇒ 当作到最后一条（与 `/messages` 一个口径）、不给 ⇒ 当前状态；负 / 非整数 ⇒ **400** |
| POST | `/sessions/{session_id}/outgoing` | `{"content":"…"}` | `LastPayload`（`method/url/headers/体` + `annotations`） | 预演待发消息的 SDK 请求，清理待发文本中的 `<state>` 块，与正式发送共用装配和请求准备。空输入预演续写使用的现有历史。只读，不联网、不落库。 |
| POST | `/outgoing` | `{"id?","provider?","model?","agent_id?","greeting_index?","thinking_level?","native_tools_disabled?","content"}` | `LastPayload` | **草稿预演**使用与首条发送相同的会话配置和校验，包括思考档位、工具开关、默认智能体和选中的开场白。传入草稿 UUIDv7 时沿用该会话 ID，省略时服务端现铸。空 `content` 返回 **400**。预演模拟智能体的开场白，只读，不联网、不落库。 |
| GET | `/sessions/{session_id}/context` | — | `ContextUsage` | 只有数字：`used_tokens`（估算）/ `budget_tokens` / `trigger_tokens` / `remaining_tokens` / `ctx_len` / `max_output` / `ratio` / `estimated` / `last_prompt_tokens` / `over_budget` |
| GET | `/sessions/{session_id}/prompt` | — | `{"text","type"}` | **生效的系统提示词**（三级解析的**结果**，与出站拼装读同一处）：`type` = `conversation`（会话自己写了 `sessions.system_prompt`）/ `agent`（`agents.json` 里那个 agent 的）/ `builtin`（两级都没有 ⇒ 代码里的内置默认）。**永不给空**：解析全落空（典型：会话的 `agent_id` 软引用**悬空**）也退内置那句、`type` 报 `builtin`。**回拼装后的结果**（base + 追加段，见 agents.json 的 `segments`）|
| GET | `/sessions/{session_id}/macros` | — | `{macros:[{name,aliases,description,value}], usage:[{name,count,known}], total}` | **已注册宏面板**（2026-11-10）：`macros` = 可用宏 + 当前值；`usage` = **生效系统提示词 + 全部消息正文**里每个 `{{…}}` 的出现次数（未知宏保留在统计里，`known:false`）。只读，不改任何东西 |
| GET | `/sessions/{session_id}/flow/run` | — | `FlowRunTrace` | **FlowAgent 最近一次图执行**（进程内、覆盖式）：`status`（running/done/error/canceled）、`active_node_id`（正在执行的节点）、`active_llm_calls`（当前并发 LLM 调用数）、`active_nodes`（节点/渠道/模型/开始时间）、`final`、`duration_ms`、`steps`（每节点 input/output/error；LLM 节点另带 provider/model/usage/elapsed_ms/payload）。普通 Agent / 没跑过 ⇒ 404 |
| GET | `/sessions/{session_id}/status` | — | `TurnStatus` | 当前相位、消息 ID、模型步骤 `step`、耗时、正文与思考长度；`tool` 是当前工具提示，`sources` 是去重来源，`tools` 是当前步骤各次服务端工具的快照（含原始正文位置）。压缩和重摇状态分别在 `compact`、`reroll`。另带 `history_revision` 与 `X-Microchat-History-Revision` 响应头，标识持久归档，不随进程内流式相位变化。|
| GET | `/sessions/{session_id}/turn/text?from=N&think_from=M` | — | `StreamSlice` | 正文与思考各按 UTF-8 字节续读，对应区间 `[from,next)`、`[think_from,think_next)`；不消费缓冲。 |
| GET | `/sessions/{session_id}/turn/poll?from=N&think_from=M` | — | `{status, slice}` | 同一快照返回状态与增量，避免跨工具步骤取到不配对的数据。 |
| GET | `/sessions/{session_id}/turn/events?from=N&think_from=M` | — | SSE `{status, slice}` | 主路径为 SSE，断线由浏览器带 `Last-Event-ID`。ID 绑定消息、步骤与缓冲代际；不匹配则从新缓冲开头读取。工具快照更新即使没有新字节也会发；没有首帧、不能重连或发现缺口时，从本地已消费位置回退到 `/turn/poll`。 |
| POST | `/sessions/{session_id}/stop` | — | `{"stopped": bool}` | **幂等**：会话存在且是自己的、只是没在跑 ⇒ 200（`false`）；**不存在 / 不是自己的 ⇒ 404**（多用户起它不再是例外——不许掐别人的轮子）|
| POST | `/sessions/{session_id}/compact` | `CompactReq` | `CompactStatus` · **202** | **压缩**：`{"blocks": N}` 或 `{"begin_idx": i, "end_idx": j}`（1-based 消息序号，与 `/messages?from_idx=&to_idx=` 同一套词；两种给法互斥、区间两端都得给；都不给 ⇒ 用 `chat.compact_blocks`）。**按块，不按条**（块 = assistant→user 交界，一块 ≥2 条）。按块数 ⇒ 策略（底层凑不够就抬头并摘要）；按区间 ⇒ 全未覆盖走消息级、**同层顶层摘要恰好铺满**走合并（金字塔）、其余 ⇒ 400（混合有洞，不后台跑）。**同一个会话同时只允许一次**（在跑 ⇒ 409）。跑完的结局在 `GET .../status` 的 `compact` 那一档（`running`/`done`/`error` + `from_idx`/`to_idx`/`merged` + 原因）|
| POST | `/sessions/{session_id}/compact/preview` | `{"blocks": N}` | `PreviewResult` · 200 | **压缩预览**：**只算不动**（调同一套策略；区间入口自己就是答案，不走这里 ⇒ 400）。回 `from_idx`/`to_idx` + `merged` + `source_ids` + 人话一句（"压第a–b条（N块）"/"并第a–b条那N坨"）。落库/调上游/挂号一概不碰 |
| POST | `/sessions/{session_id}/compact/payload` | `CompactReq`（两种给法都收） | `PayloadPreview` · 200 | 压缩请求预演返回 `payload`（method / url / 脱敏头 / 体）、区间、层级、块数、消息数、材料字数及两份状态信息。与正式压缩共用准备和 SDK 请求构造。只算不动，不联网、不落库、不挂号。|
| POST | `/sessions/{session_id}/compact/advanced/preview` | `{begin_idx?,end_idx?,step_blocks?,concurrency?,max_attempts?,repair?}` | `AdvancedPreview` · 200 | **高级压缩/修洞计划（只算不动）**：按完整块切 chunk，返回 `chunks`（from/to/blocks/messages/state）、`holes`（同层已封段之间的压缩空洞）、总请求/块/条数。`repair:true` 时空范围 = 扫全部；普通模式必须给区间。不联网、不落库、不挂号 |
| POST | `/sessions/{session_id}/compact/advanced` | 同上 | `AdvancedJob` · 202 | **启动高级作业**：一个父 Task，chunk 并发生成（`concurrency`），每块最多 `max_attempts` 次（只重试 upstream）；全部成功才**一个事务**写 N 条摘要，任何一块最终失败 ⇒ 整批不落库。同一个会话仍与普通压缩共用一把闸（跑着 ⇒ 409） |
| GET | `/sessions/{session_id}/compact/advanced/{job_id}` | — | `AdvancedJob` | 整体状态 `running` / `done` / `failed` / `canceled` + 每块进度与 attempts；进程内状态，重启即失 |
| POST | `/sessions/{session_id}/compact/advanced/{job_id}/cancel` | — | `AdvancedJob` | 取消整个高级作业（所有子请求共用 ctx）；取消 = 没做过，不落库 |
| GET | `/sessions/{session_id}/summaries` | — | `[Summary]` | 摘要列表（picker / 消息列折叠 / 分页切段用；按 id 序；空 ⇒ `[]`）。响应头 `X-Microchat-History-Revision` 与摘要列表同一 SQLite 事务读取。每条带 **`begin_idx` / `end_idx`**（区间两端的**消息序号**，派生 —— 与消息 `idx` 同一把尺；端点悬空/缺 ⇒ 缺省 ⇒ 界面按「不折」处理），以及 2026-11-01 加的两格派生字段 **`level`**（层级：1 = 直接盖消息）与 **`undoable`**（顶层现在都能撤；被上层盖住的为 false）。⚠ 两格都 `omitempty`：**没算的地方不出现**（导出、单条 PATCH 的响应），语义是"这里没算过"而不是"算出来是 false" —— 前端按 `!!s.undoable` 读 |
| PATCH | `/sessions/{session_id}/summaries/{summary_id}` | `{"text":"…"}`（必填；空 ⇒ 400） | `Summary` | 手改**任意**一条摘要的正文 = 就地换 text（id / 区间 / 指针不动；改孩子 ⇒ 祖先标脏；自己变干净）|
| GET | `/sessions/{session_id}/summaries/{summary_id}/undo-preview` | — | `{summary_id,level,count,items:[{id,from_idx,to_idx,level}]}` | **撤销预览**：撤这条会连带删哪些同层更晚的摘要。被上层盖住 ⇒ 409；不存在 ⇒ 404。只算不写 |
| DELETE | `/sessions/{session_id}/summaries/{summary_id}` | — | 204 | **撤销压缩（支持级联）**：顶层都可撤；撤更早的会连同**同层更晚**的一起删。被上层盖住 ⇒ **409**（先撤上层）；没有 ⇒ 404。`UndoSummaries` 一个事务：批量释放孩子 parent → 批量清消息 `summary_id` → 批量删摘要。**不回体** |
| POST | `/sessions/{session_id}/reroll-message` | — | `{target_message_id, task_id, state}` · **202** | **重摇·消息（只服务普通 Prompt Agent）**：进模式并**立刻摇一次**（已在模式里 ⇒ 再摇一版）。候选（`RerolledMessage`）**只在内存里**、**不进历史** —— 选中才 apply 回那条 Message。尾条必须是 assistant（不是 ⇒ 400 说清那是"重发"）；与生成**共用同一把闸**（在跑 ⇒ 409）。**候选生成走流式**：deltas 进 `turn` 缓冲 ⇒ 摇的过程中 `/turn/text` 能读到正文在长。**FlowAgent ⇒ 400**：它用 `POST .../regenerate`，因为 `output.user` 可能已经改过用户输入，没有“同一输入再摇一次”这个概念 |
| GET | `/sessions/{session_id}/reroll-message` | — | `{active, target_kind, target_message_id, count, current_idx, running, elapsed_ms, error, items:[…]}` | 重摇状态（**不吐全文**，预览几十字）。没进模式 ⇒ `active: false`（**不是 404**）|
| POST | `.../reroll-message/switch` | `{"idx": n}` | 同上 | 选中第 `n` 版 ⇒ **就地重建**那条 Message（**UUID 不变**；正文与 usage / 耗时 / 思考一起换；摘要照旧标 `dirty`）|
| DELETE | `.../reroll-message/{idx}` | — | 同上 | 删掉第 `idx` 版（**位次不是身份**）；**删到只剩一条 ⇒ 退出模式 + 清列表**（**不 apply**：message 保留当前这版）|
| DELETE | `.../reroll-message` | — | 204 | **显式退出**（message 保留当前这版）|
| POST | `/sessions/{session_id}/reroll-summary` | `{"idx": N}` | `{target_summary_id, task_id, state}` · **202** | **重摇·摘要**：`N` = 1-based **消息** idx ⇒ 沿 `summary_id → parent_summary_id` 上溯到**根**（同树任意 idx 指向同一个目标）—— 只重摇**没有父**的摘要。材料与当初那次压缩**同源**（走 compact 的"只生成、不落库"半程）；没被摘要盖住 / 越界 ⇒ 400 |
| GET | `/sessions/{session_id}/reroll-summary` | — | 同上形状（多 `target_summary_id`、`from_idx`/`to_idx`） | 摘要模式状态；与消息家族**同一套闸与位次**（一个会话同时只有一个重摇模式）|
| POST | `.../reroll-summary/switch` | `{"idx": n}` | 同上 | 选中第 `n` 版 ⇒ **就地换那条摘要的正文**（`id` 与区间不动；守卫"仍无父"—— 期间被并走 ⇒ 冲突）。`dirty` = 材料新鲜度 |
| DELETE | `.../reroll-summary/{idx}` | — | 同上 | 同消息家族（后方位次 -1；只剩一条 ⇒ 退出）|
| DELETE | `.../reroll-summary` | — | 204 | **显式退出**。通用错误：`idx` 越界 / 没被摘要盖住 ⇒ 400；没进模式 ⇒ 404；切/删在摇的那版 ⇒ 409；目标被并走 ⇒ 状态回 `active:false` |

同一会话在跑时再发 → **409**。`TurnAccepted` = `{user?, backend, turn}`：`turn.message_id` 是**这条回复的 id**（受理时定好，那会儿还没进库）。

**请求预览**：普通会话的 `POST /sessions/{session_id}/outgoing` 与草稿的 `POST /outgoing` 返回 SDK 构造的请求快照。空输入预览现有历史。待发文本与实际受理共用 `<state>` 清理，草稿模拟 Agent 的开场白。预览不联网、不落库；请求体按 Chat Completions 的 `messages` 或 Responses 的 `input` 分块，`LastPayload.annotations` 按最终输入下标标记来源。请求覆盖替换输入时省略原注释。

普通生成与消息重摇共用请求准备和工具循环；普通生成逐步归档，重摇候选保留在内存中，选中后原地替换尾条助手消息。摘要候选切换在 SQLite 写事务中核对材料版本，旧候选仍可选，但来源变化后保持过期标记。

### statelang（给外部工具）

| 方法 | 路径 | 请求体 | 响应 | 说明 |
|---|---|---|---|---|
| POST | `/statelang` | `{"text": "任意文本"}` | `{"tables": {表名: {键: 值}}, "statements": [...], "diagnostics": [...]}` | **解析 + 计算**一段文本里的全部 `<state>` 块：不起对话、不落库。`tables` = 算完的值（删除生效、后写覆盖、空表消失；不写表名的块进 **`global` 表**，而 `global` **恒在** —— 空也回 `{}`）；`statements` = 读出来的操作（按出现顺序，删除未生效）；`diagnostics` 带行号。缺 `text` ⇒ 422 |

### provider / 模型 / agent

渠道的 `disabled` 缺省为 `false`；PATCH 省略不改。停用会删除已导入模型和模型级覆盖，保留渠道配置、密钥与历史引用。停用后跳过发现，进行中的发现也不能重新写回模型。重新启用后可再次导入。

渠道组为单层显示目录。`providers.json` 的 `groups` 保存 `{id,name}`，每条渠道用可选 `group_id` 指向一个组。移动、重命名或解散分组只修改此文件。模型、会话、路由、端点和密钥仍按实际渠道保存。组可以为空，解散后成员回到列表顶层。

**策略组**（2026-12-21）是本地虚拟渠道：`vendor: "strategy"`，`strategy: { model, candidates: [{provider, model}] }`。`model` 是模型选择器里看到的虚拟模型 ID；候选按数组顺序尝试（当前只有优先级模式），候选必须是已存在、未嵌套的**真实渠道**，不能是 `dummy`，且必须使用同一种接口协议。保存时会生成一行虚拟模型；调用它时由后端逐候选转发，只有全部候选失败才向用户报错。流式调用一旦已经吐出正文/思考/工具事件就不再切换候选（不会把半截回答换掉）。预演与上下文估算按第一优先级候选展示。改名真实渠道会同步更新策略组里的候选引用；仍被策略组引用的渠道不能删除（409）。模型选择器、Claw、标题、压缩和 Flow 的 LLM 节点都走同一个 `ForModelInGroup` 解析。

| 方法 | 路径 | 请求体 | 响应 | 说明 |
|---|---|---|---|---|
| GET | `/providers` | — | `[ProviderView]` | `has_key` 表示密钥是否已配置。`base_url` 是生效地址，`alias` 是显示别名。支持生图的渠道返回 `image_families` 和可选的 `image_models`，从发现结果与随版本提供的官方型号派生。|
| GET | `/provider-groups` | — | `[ProviderGroup]` | 返回单层组目录，包含空组。渠道和模型列表上的可选 `group` 使用同一份 `{id,name}`。 |
| POST | `/provider-groups` | `{name,provider_ids?}` | `ProviderGroup` · 201 | 创建组并可同时移入已有渠道，组标识由后端生成。 |
| PATCH | `/provider-groups/{group_id}` | `{name?,provider_ids?}` | `ProviderGroup` | 更新组名或完整成员列表。指定成员从原组移入，移除的成员回到顶层。组不能作为成员。 |
| DELETE | `/provider-groups/{group_id}` | — | 204 | 解散该组，成员渠道及模型保留。 |
| GET | `/providers/presets` | — | `[PresetInfo]` | **内建预设清单**（kind / 端点 / 密钥环境变量 / 会话头 / 可选身份）—— 界面靠它生成"选一个内置 provider"的下拉 |
| GET | `/providers/{provider_id}/api-key` | — | `{"api_key":"…"}` | 编辑器按渠道读取已保存的密钥。浏览器须同源，响应不缓存。未配置时为空串，运行时使用的环境变量不回传，渠道不存在返回 404。 |
| POST | `/providers` | `CreateProviderReq` | `ProviderView` · 201 | `api_key` 写进 `providers.json`。可用 `group_id` 在既有组内创建。渠道标识重名返回 409。`vendor: "strategy"` 时带 `strategy: {model, candidates}`（候选引用的渠道必须已存在）。可选 `hidden_in_picker: true` 隐藏该渠道的全部模型。 |
| PATCH | `/providers/{provider_id}` | `UpdateProviderReq` | `ProviderView` | `api_key`：`None` = 不动，`""` = 清除。`model_filter` 同三态（`""` = 不筛）；**改了要再 `POST …/refresh` 才生效**。`alias` 同三态（`""` = 清别名）且**只改显示、不改 id**。`hidden_in_picker` 同三态：省略 = 不动，true/false 设置。**`new_id` = 改渠道标识**（2026-11-05）：配置与库里的引用（`sessions.provider` / `models` / `model_route` / `provider_state` / `summaries.provider`）**一起搬**；撞已有渠道或在库里有同名数据 ⇒ **409**（**不合并**）；空 / 纯空白 ⇒ 422。先写配置、再搬库，库失败会把配置改回去|
| DELETE | `/providers/{provider_id}` | — | 204 | 密钥随记录一起没。仍被某个策略组作为候选引用 ⇒ **409**（先移除候选；不会留下悬空引用）。 |
| POST | `/providers/{provider_id}/refresh` | — | `ProviderView` | **POST**（会写发现态）：拉 `/models` 并落库 |
| POST | `/providers/refresh` | — | `[{provider,models,removed,skipped?,error?}]` | 逐个刷新已启用、可发现模型的渠道；一个失败不影响其余渠道。|
|POST|`/providers/{provider_id}/test`|可选 `{vendor,protocol,base_url,api_key,model_filter}`|`{ok,models,filtered,discovered?,note?,error?}`|**测试连通性 / 获取模型列表**：只拉一次 `/models`，**不落库、不保存**；请求体可带编辑器里尚未保存的值（api_key 空 = 用已存的）。`discovered` 返回筛选后模型的 id、显示名和归属，供渠道编辑器预览；返回 200 + `ok:false` 表示"连不上"（不是接口 500）；dummy 直接回 ok+note|
| POST | `/providers/{provider_id}/refresh-routes` | — | `{provider, models}` | 只刷路由表：拉 models.dev 快照 ⇒ `model_route` 落库（只认聚合站；**启动时不跑**，一周手跑一次）|
| GET | `/providers/{provider_id}/usage` | — | `ProviderUsageView` | **套餐余量**（只读）：**只对 `vendor = opencode-go` 的渠道有义** ⇒ 别的 vendor **400**（`invalid`）、没配 key 也 **400**；上游错原样传（`upstream`）。形状 = `plan` / `windows[].label/percent/resets_at` + `provider_id`（`-debug usage` 就是它；web 界面还没入口） |
| GET | `/models` | — | `[ModelListItem]` | 跨渠道拍平，身份是 `(provider, upstream_id)`。`owned_by` 是上游归属。品牌、`image_family` 与合法思考档来自后端画像，工具候选在发请求前继续经过能力校验。**默认不返回 `hidden_in_picker` 渠道的模型**；设置侧需要看全量时传 `?include_hidden=1`（策略组候选编辑器用它）。|
| PATCH | `/models` | `{provider, upstream_id, context_override, display_name, params}` | `ModelView` | 设/清模型的用户列（上下文覆盖 `null` = 清；显示名；采样参数）。**刷新永不覆盖用户列**；模型行被刷新删掉时这些覆盖也会没（规则不受影响） |
| GET | `/config/model-rules` | — | `{model_define_rules:[…], builtin_model_rules:[{…,builtin:true,disabled}], disabled_builtin_model_rules:[…]}` | 用户规则 + 系统内置规则（含只读/停用标记） |
| PUT | `/config/model-rules` | `{model_define_rules:[…], disabled_builtin_model_rules?:[…]}` | 同 GET | 用户规则**整份替换**（空数组 = 清空）；停用列表**省略 = 不改**、`[]` = 全部启用。用户规则复用内置 id / 未知停用 id ⇒ 422；先校验后落盘。写成功后 `GET /models` 立刻按新规则派生 |
| GET | `/agents` | — | `{default_agent,agents,segments}` | 智能体与提示词片段目录。内置助手带 `builtin:true`，隐藏时带 `hidden:true`。已有会话仍可解析隐藏助手。返回强 `ETag`，未变化回 `304`。|
| GET | `/agent-avatars/{image_id}` | — | 图片字节 | 智能体上传头像。`image_id` 由服务端生成且不可变，响应带 `Cache-Control: immutable`；不能提供远程客户端任意路径。|
| POST | `/agents` | `CreateAgentReq` | `Agent` · 201 | 收 `name` / `description` / **`kind`（`prompt` / `flow`）** / **`flow`（FlowAgent 图）** / `system_prompt` / `first_message` / `alternate_greetings` / **`segments`（系统提示词追加段 id 列表）** / `latest_prompt_segments`（仅 PromptAgent：最新用户消息的出站补充段，FlowAgent 拒绝）/ **`default_model`（可选 `{provider,model}`）** / **`avatar`（emoji 或 `image_data`）** / `abilities` / `prepend_state`；id 由后端生成。**没有 `display_mode`** ✗（两边气泡 / roleplay 二选一已取消；老键是不认识的键） |
| PATCH | `/agents/{agent_id}` | `UpdateAgentReq` | `Agent` | 修改自定义助手。`first_message` / `alternate_greetings` 省略 = 不动，空串/空数组 = 清除；`new_id` 同步迁移默认选择与会话引用；`default_model` 省略 = 不动，传 `{}` = 清除，传渠道与模型 = 更新新会话草稿默认模型；`avatar` 省略 = 不动，传 `{}` = 恢复名称首字。内置标识保留，内置助手定义不可修改。|
| POST | `/segments` | `{id,text,imported?,preset_id?}` | `Segment` · 201 | 建提示词段（id 非空唯一、≤64 字 ⇒ 重名 409；**与内置撞名 ⇒ 409**）。`preset_id` = 从哪份 ST 预设导入（服务端校验存在，并快照文件名进 `preset_name`；带它就强制 `imported:true`）|
| POST | `/segments/{segment_id}/copy` | `{"id":"new-id"}` | `Segment` · 201 | 复制自定义或内置段；只铸新 id，正文、`imported`、`preset_id` 与 `preset_name` 原样保留，即使来源预设已删除也可复制。空/过长 id ⇒ 400，冲突 ⇒ 409，来源不存在 ⇒ 404。|
| PATCH | `/segments/{segment_id}` | `{new_id?,text?}` | `Segment`| 改内容 / 改名（改名同步系统提示词、最新用户消息与能力的所有 Agent 引用）；**内置段 ⇒ 400（只读）**|
| DELETE | `/segments/{segment_id}` | — | 204 | 删段；**还被 Agent（系统提示词、最新用户消息或能力）引用 ⇒ 400（列出引用者）**、**内置段 ⇒ 400（删不掉）**。读口不另开 —— 段库随 `GET /agents` 一起给（内置带 `builtin` 标记；ST 导入段带 `preset_id` / `preset_name`）|
| DELETE | `/agents/{agent_id}` | — | 204 | 删除自定义助手。内置助手只读。|
| POST | `/agents/{agent_id}/copy` | — | `Agent` · 201 | 从内置助手创建独立的自定义副本，后端分配新标识。|
| PUT | `/agents/{agent_id}/visibility` | `{hidden}` | — | 启用或隐藏内置助手。隐藏当前新会话默认助手前需先更换默认选择。|
| POST | `/agents/{agent_id}/flow/test` | `{message,provider?,model?,flow?}` | `FlowTestResult` · 200 | 提供 `flow` 时测试当前草稿图，省略时执行已保存的 FlowAgent。只读，不建会话。模型缺省沿用全局配置。 |
| POST | `/agents/flow/test` | `{message,provider?,model?,flow}` | `FlowTestResult` · 200 | 测试尚未保存的流程。草稿图使用与保存相同的结构校验。 |
| GET | `/config/prefs` | — | `{prefs, markdown_types, defaults}` | **界面偏好**（2026-11-01 起住服务器）。<br>**`markdown_types` 是语法清单的唯一权威**（`[{id,name,kind,sample}]`）—— 界面据此排开关，**不许前端另抄一张**（少一条就留个点不动的死开关，多一条就是个后端不认识的选项）。<br>`defaults` = 出厂值（界面"恢复默认"与前端缺省都读它）。<br>⚠ 文件坏了（未知类型 / 坏背景）**直接报错**，不悄悄回落全默认 —— 那等于"用户的开关自己全开了"而他一点线索都没有 |
| PUT | `/config/prefs` | `Prefs` | 同上 | **整份替换**。`theme_style` 只接受 `md3` / `miuix`，空或省略为 `md3`；与颜色模式 `theme` 独立。<br>**`background`**：没传 = **不动它**；要清空需显式给 `"background": {}`。<br>未知 `theme_style` 或 `markdown.disabled` id ⇒ **422 并点名**，不写盘。 |
| GET | `/config/prefs/background` | — | 图片字节 | 服务器上那张自定义背景图（`data/prefs/background.bin`）。没有 ⇒ **404**；类型由 `DetectContentType` **现判**；带 `ETag`（= 登记里的 `version`），对上了回 **304**。`Cache-Control: private, max-age=0, must-revalidate` —— 每次回来问一句，换图才不会拿到旧的 |
| PUT | `/config/prefs/background` | 原始图片字节 | `Background` | **上传**（不是 multipart：调用方只有我们自己的前端，多一层编码只多一处出错的地方）。上限 **4MB**（前端已压到长边 1920）；非图片 ⇒ 422；上传成功铸一枚新 `version` 并登记进 `prefs.json` |
| DELETE | `/config/prefs/background` | — | 204 | 删掉那张（**幂等**：没设过也 204 —— "它现在没有图"是事实，不是错）|
| GET | `/config/chat` | — | `ChatConfig` | `config.json` 的 chat 段（不含密钥）|
| PUT | `/config/chat` | `ChatConfig` | `ChatConfig` | **整段替换** chat（其余段原样保留）|
| GET | `/config/defaults` | — | `{provider,model,agent}` | 新建会话的缺省三件（只读；`PUT /config/chat` 不动它）|
| PUT | `/config/defaults` | `{provider?,model?,agent?}` | 同上 | **三格各改各的**（nil = 不动；`""` = 清回内置缺省）；改完**当场**生效（`POST /sessions` 每次现读，不拿启动快照）|

### 运维

| 方法 | 路径 | 响应 | 说明 |
|---|---|---|---|
| GET | `/health` | `{"status","version"}` | 探针。入口启用时需带 Cookie |
| GET | `/system/status` | 服务器资源快照 | Linux `/proc` 提供服务器可见的逻辑 CPU、短窗口 CPU 占用、总 RAM 和可用 RAM，以及进程 RSS。cgroup v2 可用时提供当前运行组的内存总量、匿名内存、文件缓存、峰值和本组上限。缺失指标省略。「设置 → 服务器 → 性能」在前台打开时每 2 秒尝试刷新，上一请求未结束时跳过这次采样。 |
| GET/PUT | `/config/security` | `{enabled,mode,user_id,username,entrance,unauthorized,password_configured}` | `enabled` 表示当前需要登录，`mode` 为 `single` 或 `multi`。PUT 仅 root 可用，只写 `entrance` 和 `unauthorized`。`unauthorized` 可为 `404`、`403`、`blackhole`。入口须为独立绝对路径。 |
| POST | `/auth/logout` | `204` | 撤销当前登录并清除 Cookie。需要有效凭据和同源请求。 |
| GET | `/images?before=&group_id=` | `{entries,next_before?}` | 分页读取生图历史。给出 `group_id` 时只列同一绘图任务的版本。首页附带范围内当前在跑的任务或最近一次未完成的结果。 |
| POST | `/images` | `ImageJob` · 202 | `{provider,family,model,prompt,quality?,source_image_id?}`。省略来源时开启绘图任务，指定来源时生成同组备选。GPT Image 支持 `size`，Grok Image 支持 `aspect_ratio` 和 `resolution`。已有任务在跑返回 409，通过 `/tasks/{task_id}/cancel` 请求取消。 |
| GET | `/images/{image_id}/file` | 图片字节 | 返回已保存的 PNG、JPEG 或 WebP，`?download=1` 作附件下载。 |
| DELETE | `/images/{image_id}` | 204 | 删除已归档的图片及其参数。 |
| GET | `/update` | `UpdateStatus` | **当前提交**：`commit` / `short` / `branch` / `subject` / `dirty` / `changed_files` / `started_at` / `restart_supported`；另外 `remote_commit` / `remote_short` / `remote_subject` / `remote_error` = **origin 目标分支最新提交及标题**（`git ls-remote`，6s 超时；读不到只填 `remote_error`，不拖垮本地面板），`remote_relation` / `ahead` / `behind` = 本地与远端关系（`same` / `ahead` / `behind` / `diverged` / `unknown`；用 `merge-base --is-ancestor` + `rev-list --count`）。前端把 `remote_commit` 与 `commit` 比对，分「已是最新 / 本地领先 N / 远端有新提交 N / 已分叉」|
| POST | `/update/pull` | `UpdatePullResult` · **202** | **拉取最新代码并请求重启**（2026-11-09 用户定）：只走 `git pull --ff-only`（不自动 merge、不 stash；脏工作区/分叉由 git 拒绝并原样回错），成功后写 `data/.restart-request` 让容器 entrypoint 重新编译并重启前后端。**要求同源**（Origin 的 host 必须等于 Host / X-Forwarded-Host；curl 无 Origin 放行）；宿主二进制没有 entrypoint ⇒ **409**，`restart_supported:false` 时界面不假装会自己回来 |
| POST | `/update/rebase` | `UpdatePullResult` · **202** | **分叉时变基并重启**（2026-11-09 用户定）：`git pull --rebase` 把本地未推送提交重放到远端最新提交上；**失败会尽力 `git rebase --abort` 回原状**（半截 rebase 比失败更难收拾），错误里带 git 原文。同 Origin 闸与 409 条件同 `/update/pull`；成功后同样写重启标记。界面只在 `remote_relation = diverged` 时把主按钮切成「变基并重启」 |
| POST | `/tasks/{task_id}/cancel` | — | `{canceled}` | **按停一个任务**（2026-11-01 用户定：「任务菜单里，我希望有办法取消任务」）。<br>按的是 **TaskID** —— 面板上只有那个 id，它够不到任务自己的 ctx，所以这条路是必需的。<br>⚠ `canceled:false` **不是错误**，三种情况都回 **200**：没这个 id（早被 trim 掉了）、已经收尾、或者它压根不能停（`refresh_models` 那种纯本地的活 —— 它的 `cancelable` 是 false，界面据此**不画**按钮）。<br>⚠ 回 `true` 也**不等于它现在已经停了**：ctx 的取消是**请求**，真正停下要等任务自己走到下一个检查点（面板看到它翻成「取消」才算数）|
| GET | `/tasks` | `TaskBoard` | **任务面板**：进程内的事实（`running` + 在跑的在前的 `tasks` + 2026-11-01 加的 `queues`；与 `-debug tasks` 同一份 `Board`，不进库）。轮询用（状态指示器就问它）。重启就没 —— "没有在跑的"是诚实的事实。**没有权限过滤**（2026-11-01 账号砍了；面板就是"这台机器上此刻在跑什么"）。<br>2026-11-01 加两格：每条 `task` 带 **`group`**（`llm` / `plain` —— 界面显示「模型调用」与「其它任务」，由 `task.Kind.Group()` 这一处判定，界面**只读不猜**）；`queues` 是队列任务那一层（见下两条）。2026-11-05 起每条 task 还带 **`parent_id`**：分段压缩父 Job（`kind=compact_job`）下挂多个 `kind=compact` 子 Task；面板按它缩进显示，而不是平铺 |
| POST | `/tasks/queues` | `{kind?,title?,steps?}` 或 `{kind?,title?,session_id,blocks?,times?}` | `Queue` · 201 | **排一个队列任务**（2026-11-01 用户定）：把 N 步排成**一个**串行队列，立刻开跑。**两种给法二选一**（都给 ⇒ 400）：`steps`（显式列表，每步 `{session_id, blocks}`，跨会话也走它）或 `session_id + blocks + times`（同一个会话重复 N 次 —— 用户那句「这条对话连压 100 次」就是它）。`kind` 缺省 `compact`（现在也只有它）；`blocks` 缺省 0 = 用 `chat.compact_blocks`。<br>**三条规矩**：① **严格串行**（上一步收尾才开下一步）；② **一步失败 ⇒ 整个队列结束**（不跳过、不重试、不接着跑剩下的）；③ **可随时取消**（在飞的那一发一起掐断）。校验（会话在不在、步数、times）全在**开跑之前**做完 ⇒ 排错的队列当场被拒，不会跑到第 87 步才发现 id 写错。**不要凭据** |
| POST | `/tasks/queues/{queue_id}/cancel` | — | `Queue` · 200 | **随时取消**（幂等：已结束的再按一次，原样回它现在的样子）。**在飞的那一发会被 ctx 一起掐断** —— 压缩要整段拿到才落库 ⇒ **不会留半条摘要**。没有这个队列 ⇒ 404 |

## 一轮生成（202 + 轮询）

**已实现** ✓（`src/backend/internal/chat` + `server/turn_api.go` + `providers/stream.go`）：

发送不再"一次请求等到整段回复"：**受理与生成分开**——客户端要答"在不在跑""跑了多久""怎么停"，这三个答案都不该绑死在一次请求上。

```text
  idle ──POST /messages 或 /resend──► pending ──（流式才进）──► streaming
    ▲                                   │                         │
    │                                   └──── 成功 ──► idle ◄─────┘
    │                                             失败 ──► error
    └── POST /stop ────────────────────────────────────────────┘
```

- 状态在**进程内**（不进库）：后端一重启就没有生成在跑，回到 `idle` 是诚实的；
- 每次受理：**先算好回复 id → 登记 → spawn**。`begin` 是唯一并发闸门 ⇒ 两个请求挤进来只有一个 202，另一个 409（**不排队**：排队会让"按了发送却什么都没发生"难以解释）；
- `stop` 取消当前轮的上下文并摘掉登记。已完成的中间工具消息保留；普通对话把当前步骤收到的半截正文和工具记录存为 `status=canceled`。每次工具回填后的模型请求各登记一个 `turn` Task。
- 上游明确报告达到输出上限时，普通对话保留已收到的正文，标记「输出已截断」并允许续写。消息重摇将截断正文保存为同样标记的候选。无正文的截断仍报错，未完成的本地工具调用不执行。
- 受理回执、会话列表的 `turn`、`/status` 和 SSE/轮询快照都带可选的 `run_id`：它对应存档消息的同名字段，不是 Task ID，也不一定等于最终回复的 `message_id`。Web 只把相邻且明确同一轮的助手消息组织为一份回答；工具次数按实际调用记录计，不按步骤数猜。中间正文仍按原序显示，展开过程才展示各步的思考、用量、来源与原消息操作。缺失 `run_id` 的旧消息不分组，摘要仍是独立边界。
- Web 的未发送文字和阅读位置是**当前页面内**的会话状态：切回来恢复原输入与阅读锚点，贴底时继续贴底；不进 SQLite、偏好文件或 localStorage。复制回答只取显示用宏替换后的 Markdown 正文，不带思考、工具回填、世界状态块或脚注。
  切换会话时，正文轻微横移并淡入，命中缓存直接显示正文，首次加载保留骨架。系统要求减少动态效果时直接显示正文。
- `useSessionWindow` 在阅读列或视口变高、变矮时仅让贴尾的视口跟随输出。回看时保留读位；若有新回复，「回到最新」同时提示。这个入口只滚动并恢复藏起的输入栏，不发请求、不续写。自然滚回尾部也会清提示。
- 流式事件由 SDK 解码。正文、思考与工具进度先进入本步缓冲，世界状态按落库后的消息正文本身计算。`store_reasoning` 控制思考留档，`chat.replay_reasoning` 控制可见思考文本的历史回传。

- 给前端的是**游标读**（`?from=N&think_from=M`，正文与思考各一条）：多个客户端与断线重连各拿各的，互不偷；`done` 表示这轮结束，结束后仍可补拉尾巴。
- **前端打字机**（2026-11-03 用户定：「后端一块一块到，前端要在 0.5s 里平滑打出来」）：轮询到的整块不直接上屏。
  `vueStream` 仍是后端的完整目标，`streamDisplay` 是打字机当前露出的前缀；每拍 `setStreamTarget` 把新字符按
  `utils/typewriter.ts` 的节奏摊开（`typewriterDuration(gapMs)`：用**上一包到这一包的实测间隔**当这一拍的时长，内容/间隔决定速度；第一包无上一包 ⇒ 默认 300ms，下限 80ms、上限 1200ms；`revealCount` 线性推进）。rAF 每帧推进，但**限到 ~30fps**（每帧重排 markdown 会吃满 CPU；30 与 60 肉眼无差）。
  一轮收尾 `await waitTypewriter()` 再 `reloadWindow`（rAF 在后台被冻住时超时 flush，不无限等）。
  ⚠ 正文与思考各走各的前缀；`bubbleReasoning` **不许回落到 `m.reasoning`** —— 那会让思考整块瞬间冒出。
  重摇候选流也走这套（`pollReroll` 把候选增量 `setStreamTarget`；气泡 live 读 `streamDisplay`，切版前 `waitTypewriter`）—— 两条流共用同一个打字机（同一时刻只可能有一条在跑）。
  流式 Markdown 继续解析当前全文，正文和思考的 HTML 差量更新已有 DOM，保留未变化的链接、复制按钮和文本节点。工具卡出现时保留前段正文的容器。
  末尾的终端光标 `.stream-cursor` 独立挂在 `.msg`，用 Range 量最后一个正文字符的位置。1.05s 硬切闪烁，`prefers-reduced-motion` 下常亮，流式结束就移除。
  「设置 → 外观与输入 → 流式输出效果」保存在 `prefs.json` 的 `stream_effect`。默认 `typewriter`，选择 `fade` 时沿用逐步显字的节奏，每批新字独立渐亮约 640ms。已有节点与选区照常保留。生成中的思考块与工具提示、工具卡在首次出现时淡入展开。系统要求减少动态效果时，这些内容直接显示。聊天 Markdown 的六级标题使用相对正文字号与独立间距。
  思考折叠框以箭头和文字显示，完成后显示思考耗时。发送、等待响应、重摇、思考中和正在执行工具时，提示文字由一条高亮带从左向右扫过（单波峰，不重复波列）。减少动态效果或开启强制配色时使用静态文字。工具调用保留扳手标识。草稿欢迎页显示助手名、渠道显示名和模型显示名；聚焦聊天输入框不改变输入卡描边。

## 后台任务 / 压缩 / 能力

**任务（Task）**：**一次上游请求的全程**（形状、五个状态、署名、落库前验证清单见 `DEFINE.md`「任务（Task）与两族调用」）。
一个登记表 —— 前台一轮生成、一次压缩、一次刷新模型都挂号；**会调模型的 Task 必填会话 id**（`Begin()` 当场断言）；
兜底靠每个任务 goroutine 第一行的 `defer guard.Interrupted()`：**忘了收或 panic 记成"中断"**（Go 没有 Drop）⇒ 绝不留僵尸条目。
三份状态**各管一段、不许互为镜像**：`task` = 身份 + 生死；`turn` = 流细节（几个字、取消）+ 压缩那一档 + **重摇的候选流**（2026-10-10 起 reroll 也往里写）；`compact` = 压缩自己的细节。
（重摇是 Task：`task.KindReroll`，两族共用；看不到流与此无关 —— 当年是 `Complete` 非流式的老选择，已在 web 时代改掉。）

**压缩**由 `internal/compact` 执行。手动请求 `POST /sessions/{session_id}/compact` 受理后返回 202。

- **选区间。** 请求压 N 块时，从最早未覆盖处取至多 N 个已闭合块。消息级无块可取时，尝试合并恰好 N 条首尾相接的同层顶层摘要，合并至少需要两条。也可指定消息区间。两种入口都保留当前开块。
- **准备材料。** 消息级取块内正文，剔除 `<state>`，并附上 `message_tools` 的工具名、查询、结果和来源。结果超过 2000 个字符时截断并标记。合并级取子摘要的正文与区间抬头。两级都用 `state.StateAt` 从原始消息现算段首、段末的世界状态，有值时附给模型。
- **生成和校验。** `compact` 用本会话 ID 非流式调用一次，缓存策略为 `CacheNone`。从返回的摘要剔除 `<state>`，空摘要报错。写入时核对区间归属、顺序与覆盖关系，并记录 `prompt_version`、`usage`。
- **结局带区间** ✓（2026-10-02 落地）：`Result` / `turn.CompactStatus` 都有 `from_idx` / `to_idx`（1-based）+ `merged`（是不是合并级）；
  客户端轮询到 done 就报"压好第 a–b 条（N 块）"/"并好第 a–b 条那 N 坨"，不用再翻 `/outgoing`；`-debug compact` 同样打出来。
- 单次压缩通过 `store.RecordSummary` 提交。高级分段压缩等全部分段成功后通过 `store.RecordSummaryBatch` 一次提交。两者都在事务中写入覆盖关系。
- 谁也**不许**绕过这里自己拼摘要请求。不持锁跨 await：取料在锁里、调用在锁外、落库再进锁。
- **失败不阻塞**：失败就把这一次报失败（带原因），会话一个字节都不动；**重试由调用方决定**，这里绝不重试。
- 普通 Agent 的占用环和自动压缩都按 SDK 最终请求的输入字段估算，计入工具声明、调用结果、协议回放与会话覆盖。压入父摘要的历史整段跳过；精确的上轮输入用量仍看 `last_prompt_tokens`。
- **自动触发已落地** ✓（2026-10-11 用户定，口径全在 `chat/autocompact.go`）：**一轮翻 idle 之后**看占用
  （`ContextUsage` 同一把尺）——到**触发线**（`TriggerTokens`，缺省 = 预算 × 0.8；`compact_trigger_tokens` 可覆盖）
  就开始：**一次压 `compact_blocks` 个块（缺省 3）**，压完再看——仍 ≥ **退出线**（预算 50%）就接着压下一批，
  直到 < 50%、压不动（无可压缩/上游失败）、或这一步没换来任何缩减（防死循环）。后台跑（`go MaybeAutoCompact`），
  每一批自己挂号（`compact` 的 Task ⇒ "后台任务"行里看得见）；**失败不阻塞任何一轮**（停了下一轮再来看）。
  开关为 `chat.auto_compact`（默认关）。启动或停止对话时，正在运行的压缩继续占用该会话的压缩登记，重复压缩返回 409。受理回执和轮询进度均为快照。

**能力**（`internal/abilities`）：身份写死在代码里（`title` / `compact` —— **枚举就是全部**），**开关 + 可选覆盖写在 `agents.json` 每个 agent 的 `abilities` 上**（不另开 `abilities.json`），只能**覆盖**模板/渠道/模型，不能造新的；**未知的 id 在写入与启动读取时都报错**。
- **传统 Agent 的 `judge` 能力已彻底删除**（2026-11-12 用户定：「彻底砍掉传统Agent的JEV模块」）：
  `abilities` 的枚举只剩 `title` / `compact`，没有 `judge.Service`、没有能力开关。
  `config.RetiredAbilityIDs` 已删除；老 `agents.json` 里残留的 `judge` 现在会按未知能力报错。
  JEV 本身没有消失：它改成了 **Flow 的 `judge` 判断节点**（见「决策模型（JEV）」）。
- **标题模型的来源三档**（2026-11-04 用户定）：`abilities.title.model_source` =
  `"global"`（默认：跟随 `config.json` 的 `chat.title_provider/title_model`，全局空 ⇒ 当前会话模型）/
  `"session"`（强制当前会话模型）/ `"agent"`（用本能力的 `provider`/`model`，两个都填才生效，否则回落 global）。
  编辑器在「智能体 → 起标题」；**默认 global**。旧配置没有这一格但填了 provider/model 的，按 **agent** 处理（保住既有覆盖）；
  未知来源在写入与启动读取时都报错。判定只有一处：`abilities.TitleModelSource`。
- `abilities.Resolve(agent, id)` 是**唯一**解析处：缺条目 = **默认全开**；`provider`/`model` 空 = 用会话的；`enabled: false` ⇒ 调用方**明确拒绝**执行那一次（不是静默降级）。
- JEV 的调用面**只剩** Flow 的 `judge` 节点：`internal/judge.Evaluate` 是裸调用，节点负责渠道/模型、Task 挂号与失败处理；产出是材料（JSON answers），**不落库、不进历史、不自动写世界状态**。
- compact 换模型 / 改提示词**不用写代码**（例子：会话的渠道是 dummy，但压缩单独走 deepseek）：
  `"abilities": { "compact": { "provider": "deepseek", "model": "deepseek-chat", "prompt": "…" } }` ——
  `provider`/`model` 留空 = 蹭会话自己的；`prompt` 留空 = 代码里的默认模板（填了就整段替换，`prompt_version` 指纹跟着变）；
  `enabled: false` = 这份人格拒绝压缩（明说不做，不是降级）。
- 与会话 Agent 的三条硬边界：① 产出永不进历史/树/变量（落库由调用方决定，如摘要走 `store.RecordSummary`）；② 提示词永不进会话的系统提示词；③ **失败不阻塞任何一轮**。
- `prompt_version` = `sha256(生效模板)` 十六进制前 8 位（改一个字就变，别手写版本号；列是 INTEGER ⇒ 取 32 位那一截）。
- **能力提示词占位符**（2026-12-16）：系统提示词里可用的白名单按能力固定 —— `title` 只有 `{{system_time}}`；`compact` 还有 `{{state_before}}`、`{{state_after}}`、`{{range}}`、`{{blocks}}`。值：`system_time` 是调用时 RFC3339 时间；状态值是渲染好的 `<current_state>`（无状态为空串）；`range` 是 `第 a–b 条`（1-based 闭区间）；`blocks` 是十进制块数。`abilities.RenderPrompt` 只做一次白名单替换，值里的 `{{…}}` 不再展开，未知宏与会话展示宏（`user_name` 等）照旧；不走酒馆控制宏。`prompt_version` 仍按替换前的生效模板算。
- **Agent 的导出导入（卡带，2026-10-11 用户定）**：卡带 = **agent 自己 + 它引用到的用户段**（id + 原文）——
  结构照旧按 id 引用（**不拼平**）：段随卡带走 ⇒ 零依赖，导进去还能继续组合、编辑。
  形状 `{version: 5, agent:{name, description?, system_prompt(base), segments(id 列表), first_message, alternate_greetings?, default_model?, abilities, prepend_state}, segments:[{id,text}]}`；
  **内置段不带**（每台都有；内置 id 保留也造不出来）；**不带 id**（导入方现铸）、**不带渠道**（软引用）。
  **导入合并规则**：系统里已有同 id 的段（用户段或内置）⇒ **丢弃卡带那份**（用本地的——id 即认同，
  同 id 不同文本时也以本地为准）；没有 ⇒ 建它并打上 **`imported: true`**（来源标记，界面显示「导入」徽标；
  记的是"从哪来"，编辑不清标）。v1 老卡带（提示词已拼平、无 segments 数组）照样能导。
  **不另开路由**：拼/拆在客户端（`utils/cartridge.ts`），落库用现有 `POST /segments` + `POST /agents` ✓。
- ST 控制宏在 `src/backend/internal/template` 求值；能力提示词占位符只在 `abilities.RenderPrompt` 按白名单单次替换，两者不混用。

## 数据模型

新库的基线迁移是 `src/backend/internal/store/migrations/001.sql`。已有版本 1 的库在打开时由 `store.migrate` 幂等补列和补表，包括 `messages.exchanges`。验证升级用现有库的副本，保留已有的消息 ID、工具记录和摘要区间。模型路由表 `model_route` 由路由刷新按需创建。

### `sessions`

`id` · `title`（首句自动生成；空串 = 还没起名）· `system_prompt`（**空串 = 没覆盖** ⇒ 用 agent 的拼装结果）· `provider` / `model` / `agent_id`（都是**软引用**，无外键）· **`favorite`**（布尔值；新建、复制、导入默认 `false`；切换不改 `updated_at`）· **`thinking_level`**（空串 = 跟随模型默认；否则是统一七档之一）· **`native_tools_disabled`**（JSON 数组；历史字段名，语义 = 规则派生的 `server_tools` / 本地工具里用户手动关掉的 id，新规则工具默认仍启用）· **`request_overrides`**（JSON 对象；每次请求体最后写入，允许覆盖任何 key；上下文圆环面板第三 tab）· `created_at` / `updated_at`（收藏优先，然后 `updated_at DESC, id DESC`）

（**没有 `current_leaf`**：线性会话不需要"停在哪儿"，"最新一条" = `ORDER BY id DESC LIMIT 1`。）

### `messages` —— 一条消息，**线性会话里的一格**

`id`（生成回复时**受理那一刻**就算好；**顺序就是它**）· `session_id`（FK CASCADE）· `role`（`CHECK IN ('user','assistant')`）· **`kind`**（`chat` / `tool_run`，实际发生过工具调用才 `tool_run`）· **`status`**（`done` / `canceled` / `failed` / `interrupted` / `truncated`）· **`run_id`**（同一次用户输入产生的多条 assistant 共用的 id；老消息/非多消息为空）· **`tools_snapshot`**（生成时可用工具名的 JSON 数组，不表示实际调用）· `content`（**存档本体**，`<state>` 块原样留着）· `created_at`

`reasoning` 保存可见思考文本，`reasoning_ms` 和 `duration_ms` 记录耗时，`usage` 保存归一化用量。

`exchanges` 是可空的 JSON 数组，结构见 `src/backend/internal/model/exchange.go`。普通 Agent 按步将模型调用记录附在对应的 assistant 消息上，Flow 产物可关联多个带 `node_id` 的 LLM 调用。记录包含渠道、模型、实际协议、上游响应 ID、终态、用量及有序输出项。旧消息和本地回声的记录可为空，回放时使用正文和已有工具记录。
`GET /messages` 的每条还带 **`tools`**（该消息实际发生的工具调用，不占 `idx`、不参与世界状态；来源 UI 刷新后也靠它）。

### `message_tools` —— 一条消息内部的工具调用

`id` · `message_id`（FK CASCADE）· `seq`（消息内部顺序）· `source`（`server` / `client`）· `tool_name` · `item_id`（`source=client` 存配对结果的调用 ID，`source=server` 存上游工具项 ID；Responses 函数项自身的 ID 另在 `exchanges[].items[].id`）· `queries`（JSON 数组）· `sources`（JSON 数组：`type/url/title`）· `arguments` / `result` / `status`（本地执行记录 `done` 或 `failed`，服务端工具可带上游进度）· **`text_offset`**（服务端工具发生时正文已输出的字符数，rune，已剔 `<state>`；旧行为 NULL）· `created_at`

**它不是消息**：不占 `idx`、不参与世界状态、不单独进摘要区间。多条工具调用 = 多条本表行；不要建 `_before` / `_after` 两张表（顺序用 `seq`）。
xAI 的 `web_search_call` 落这里；DeepSeek 服务端 `web_search` 不接（只支持 v4-pro、无 sources），搜索走客户端 Search/Fetch。
**正文／工具时间线**：实时帧保留各次服务端工具调用；历史接口从与存档逐字一致的 Responses 输出项导出 `tools[].body_offset`（原文 UTF-8 字节，不落库）。界面剥离状态块时投影此位置；如果终帧把调用排得比流中记录的 `text_offset` 更晚，显示在较早的已观测位置。没有可靠位置的调用只在「查看过程」里显示，不猜正文位置。

### `models` —— 发现所得 + 用户覆盖（PK `(provider, upstream_id)`）

`upstream_name` / `owned_by` / `context_length` / `max_output` / `upstream_params` / `first_seen_at` / `last_seen_at`（**这次没见到就删行** ⇒ 列表 = 上游当前那份）
**用户列**（刷新永不动）：`display_name` · `params` · `context_override` · `tokenizer`（缺省 `{"kind":"approx","ratio":1.3}`）

### `auth_users` + `auth_sessions`

账号表存稳定 ID、用户名和 PBKDF2 口令记录。登录表存令牌哈希、所属账号和到期时间。单所有者版本的口令与会话迁入固定的 `root`。更早的 `users` 表和会话归属列仍由兼容迁移清理。

### `summaries` + `provider_state`

`summaries`：`id` · `session_id` · `parent_summary_id`（**深度 = 指针链长度**，不存 level）· 出口另带**派生**的 `begin_idx`/`end_idx`（区间两端的消息序号，不落库）· `source_kind`（`message`/`summary`，**同质**）· `begin_message_id` / `end_message_id`（**它盖住的那一段**，闭区间，可空）· `text`（只写叙事；混进 `<state>` 会被剔除并记日志）· `blocks` · `tokens` · `source_ids`（当时吃的是什么，供审计与重做）· `provider`/`model`/`prompt_version`/`usage` · `dirty`（被覆盖的消息被编辑过 ⇒ 1；界面显示"已过期"，**装配时照用**）· `created_at`
`provider_state`：`provider` · `last_refresh_at`（"上次拉取：N 分钟前"）
`tavern_presets`（2026-11-06）：`id`（UUIDv7）· `filename` · `size` · `data`（**BLOB，原始字节**）· `created_at`。
**只存不解析**：导入/导出必须逐字节一致；解析/转换是以后独立的只读步骤。老库由 `store.ensureTavernPresets` 幂等补表。

会话顺序使用 `messages_by_session(session_id, id)` 索引。消息随会话级联删除，工具记录随消息级联删除；删除摘要时，关联消息的 `summary_id` 可以置空。摘要区间及祖先如何随删后缀更新，由 `store.DeletionPlan` 决定。SQLite 使用 WAL，并在每条连接启用外键。

## 摘要的存储与出站装配

- 消息级压缩通过事务插入摘要并设置成员消息的 `summary_id`。合并级插入父摘要并设置孩子的 `parent_summary_id`。两者均保留原始消息、工具记录与调用记录。
- 普通 Agent 装配时，`state.walk` 在区间左端选择可用的最粗摘要，跳到其右端之后。开着的尾块继续发送原文。指针悬空或区间缺失时回退到可用的细层。编辑覆盖区间内的消息会标记摘要 `dirty`，删除后缀按 `store.DeletionPlan` 处理。
- Flow 的 `history` 节点读取原始历史正文。自动压缩适用于普通 Agent。切块、材料与触发条件见上文「后台任务 / 压缩 / 能力」。[区间装配与剪枝设计](docs/reference/compact.md)

## 与上游通信

模型生成用 OpenAI、Anthropic 和 Google 的官方 Go SDK，版本锁在 `src/backend/go.mod`。Anthropic 与 Gemini 的发现也由各自 SDK 执行。SystemOne 判断、DeepSeek Search/Fetch 和兼容端点的模型发现保留各自的 HTTP 调用。
超时别忘：`providers.json` 的 `timeouts`（缺省 connect 15s / total 300s）。**不设总超时 = 上游卡住、界面转一辈子**。
普通对话先结束自动起标题，再将本轮置为 idle。自动起标题的超时为 30 秒。手动异步压缩入口 `compact.Start` 的超时为 60 秒，普通对话的自动压缩在 idle 之后启动。
`usage` 各家字段名不一，**归一化只有一处**；前端只管读 `cached_tokens` 这些键。
**成本：聚合站报，直连渠道不报**（2026-10-20 改口 —— 从前这句写的是"成本算不了：API 不返回 cost"）：
OpenRouter 每一发都在 `usage.cost` 里回**实扣美元金额**（不需要任何额外参数；官方文档明说
`stream_options.include_usage` 已废弃、用量永远给）。归一化把它折进 `usage.cost_usd`（**指针**：
`0` = 免费、`nil` = 上游没说 —— 两者不许混，界面上 `nil` 什么都不显示，绝不显示成 `$0.00`）。
DeepSeek / OpenCode GO 直连**确实不报**，所以那一格在那儿永远是 `nil`（这是诚实的缺失，不是 bug）。
**成本还有一道渠道能力闸**（2026-11-02 用户报的 bug）：`presets[].supportsCost` 只有 OpenRouter 为真；
不支持的渠道即使上游回了 `cost: 0`，也由 `Provider.costAwareUsage` 在**归一化之后、返回之前**摘掉 `cost_usd`
（不是显示成 `$0`，是整格不出现）。从前只看"有没有这一格"，于是不支持费用的渠道回个 0 就会被画成 $0。
消息脚注由 `utils/format.ts` 的 `usageMetrics` 生成；没有实报成本就不显示成本。
普通 Agent 的输入预算取上下文上限减去输出预留。输出预留读模型的 `max_output`，缺省为 4096。OpenRouter 的 `top_provider.max_completion_tokens` 表示单次输出的上限，不能用作这项预留。`chat.ContextUsage` 同时给出本次估算的 `used_tokens` 和上次实报的 `last_prompt_tokens`。

- **硬闸只有一个：`x-opencode-session`**（每会话稳定 UUID = `sessions.id`，裸 UUIDv7 零转换；缺了网关 400）。
  官方"别用通用库名"目前是要求而非强制（仍照做）；`x-opencode-client` 不是必需。实测矩阵见 `docs/reference/gateway.md`。
- **一个会话对上游只表现为一个 session**：凡会调模型的调用（主聊天、摘要、标题、判断、将来的子 Agent）一律带 `sessions.id`；
  **不许派生第二个 id**（UUIDv5 方案作废），**不为没上下文随机铸 id**（`task.Begin()` 当场断言；只有不调模型的 Task 可无会话）。
  缓存按**内容前缀**算、与 session id 无关 ⇒ 别为缓存分子会话；也别为"拒绝缓存"发明 header（Pi 的 `cacheRetention: "none"` 对 OpenCode GO 是 no-op）。
- 思考回传用 `reasoning_content`（网关照收；deepseek 系没思考补空串、别的系不塞）；`reasoning_effort` 关不掉（下限 low）。

### 模型协议与工具调用

普通对话、压缩、标题、消息重摇和 Flow 的 LLM 节点通过 `providers.ForModel` 解析实际协议。各 SDK 适配器负责编码参数并归并响应。预演在 SDK 序列化后截取请求，包含请求体和脱敏后的请求头。调用沿用渠道的超时、并发限制、会话头和请求覆盖。

四种对话协议共用本地的消息、工具记录和摘要，到 `providers` 才转换成 SDK 类型。Anthropic 从顶层 `system` 读取系统提示，Gemini 从 `systemInstruction` 读取系统提示。原生协议支持本地函数调用，托管工具仍按现有兼容渠道能力提供。

| 协议 | 本地函数声明 | 调用与回填 |
|---|---|---|
| Chat Completions（`openai-chat-completion`） | `tools[].function` 带 `name/parameters` | `assistant.tool_calls[].id` 配对 `role:"tool"` 的 `tool_call_id`。 |
| Responses（`openai-response`） | `tools[]` 的 `type:"function"`、`name`、`parameters` 在同一层 | 按 `output_index` 归并流式输出项。收到 `response.completed` 后，按 `function_call.call_id` 配对 `function_call_output.call_id`。工具项可单独构成有效回复。 |
| Anthropic Messages（`anthropic-messages`） | `tools[]` 使用 `name` 与 `input_schema` | 助手的 `tool_use.id` 配对用户消息中的 `tool_result.tool_use_id`。 |
| Gemini GenerateContent（`gemini-generate-content`） | `tools[].functionDeclarations[]` | `contents[]` 中的 `functionCall` 与 `functionResponse` 配对。上游未给 ID 时使用本地 ID 记账，原生请求仍按上游支持的形状回填。 |

- `chat/tool_loop.go` 按模型规则、执行渠道和会话开关选工具。本地 `web_search` / `web_fetch` 由选定的 DeepSeek 渠道执行。xAI 原生搜索和代码执行由上游执行，内置规则限定 Responses。普通对话最多执行 4 轮本地工具，每轮可含多个调用。执行失败时将错误作为结果回填，取消则结束当前轮。
- 历史回放以当次装配后的正文为准。协议、渠道、端点指纹和模型匹配时，Responses 可复用消息阶段、已支持的托管工具项和可用的加密推理项。换渠道时使用通用正文及成对的本地调用与结果。Task ID 只存在于进程内。
- 函数的 JSON Schema 需保留原始类型与数值精度。曾因 SDK 将 `json.Number` 编成字符串，导致 xAI 对 `minimum` / `maximum` 返回 400。`functionDefinition` 按属性保留 `json.RawMessage`。`TestFunctionSchemaPreservesJSONNumbers` 检查两套协议最终发出的 JSON。
- **Grok 实测（2026-11-25，`f628b46`）。** xAI 的 `grok-4.7` 在隔离会话中流式发起函数调用，收到本地搜索返回的固定合成结果后给出了最终回复。手动压缩第 1–3 条、第 4–5 条并合并后，下一轮能从覆盖第 1–5 条的父摘要取回封印码和站名，从原始消息现演的世界状态取回信使。
- 本地回归中，`TestSDKToolRoundTrip` 验证两套协议的工具往返，`TestContextUsageFollowsToolHistoryThroughSummaryMerge` 验证工具结果触发自动压缩和合并后的计量。`TestAutoCompactLoopsUntilBelowExit` 检查退出线，`TestCompactStatusRidesAlong` 检查压缩期间启动和停止对话。旧网关的独立探针记录见 [工具调用](docs/reference/tool-calls.md) 和 [网关](docs/reference/gateway.md)。

### 内建 provider 预设（2026-10-01 起按 `vendor` × `protocol` 两轴；`kind` 只剩废弃读入）

| vendor | base_url（缺省，可覆写） | 密钥从哪来 | 每请求必带的头 |
|---|---|---|---|
| `dummy` | （无，不联网） | 不用 | 无 |
| `custom` | （无，全靠配置给） | 按配置 / 环境 | 无（可覆写端点跑 systemone，见下） |
| `opencode-go` | `https://opencode.ai/zen/go/v1`（官方 discussion 里有人实测这条路 200）| `OPENCODE_API_KEY` | **`x-opencode-session: {{session_id}}`（网关必需** —— 注释原话"required per-conversation routing header"）+ `x-opencode-client: pi` + `user-agent: pi (linux <release>; x64)` + `accept: application/json` |
| `opencode` | `https://opencode.ai/zen` | 同上 | 同上 |
| `openrouter` | `https://openrouter.ai/api/v1` | `OPENROUTER_API_KEY` | `HTTP-Referer: https://pi.dev` / `X-OpenRouter-Title: pi` / `X-OpenRouter-Categories: cli-agent`（**可选**，归属用 —— Pi 那边还跟着"安装遥测开关"一起关）；systemone 走 `https://openrouter.ai/api/alpha/decisions`（verbatim 覆写） |
| `deepseek` | `https://api.deepseek.com` | `DEEPSEEK_API_KEY` | 无（直连官方：标准 UA + `stream_options.include_usage`；思考回传用官方的 `reasoning_content` —— OpenAI 兼容，不会话头、不归属头） |
| `xai` | `https://api.x.ai/v1` | `XAI_API_KEY` | 无（直连官方：标准 Bearer + `stream_options.include_usage`；模型走 `/models` 发现；思考回传用 `reasoning_content`） |
| `openai` | `https://api.openai.com/v1` | `OPENAI_API_KEY` | 会话亲和三条 + `prompt_cache_key`（长缓存才 `24h`） |
| `anthropic` | `https://api.anthropic.com` | `ANTHROPIC_API_KEY` | `x-api-key`、`anthropic-version` |
| `google`（Gemini API） | `https://generativelanguage.googleapis.com` | `GEMINI_API_KEY`（其次 `GOOGLE_API_KEY`） | `x-goog-api-key` |
| `ollama` / `lmstudio` | `http://127.0.0.1:11434/v1` / `http://127.0.0.1:1234/v1` | 不用 | 无（本地） |
| `typesafe`（JEV 决策） | `https://api.typesafe.ai/v1/systemone`（**verbatim 整条 URL，原样 POST，不拼路径**） | `TYPESAFE_API_KEY`（备 `JEV_API_KEY`） | 只有 `Content-Type` + `Accept: application/json` + `Authorization`（无会话头：上下文在 state 里自带） |
- **两轴**：`vendor` 选择服务商预设，`protocol` 选择实际接口。省略协议时，`anthropic` 使用 Messages，`google` 使用 Gemini GenerateContent，其余沿用对话补全缺省值。
- `custom` 可显式选择这两种原生协议并填写网关基址。Anthropic 在基址后使用 `/v1/messages` 和 `/v1/models`。Gemini 默认使用 `/v1beta`，基址末尾可指定如 `/v1` 的版本段。模型发现沿用渠道筛选，模型身份仍是 `(provider, upstream_id)`。
- 兼容矩阵由 `Provider.Validate` 和渠道设置共用。`openai-response` 支持 openai、opencode-go、opencode、openrouter、custom、xai。`systemone` 支持 typesafe、openrouter、custom。原生协议只接受对应官方预设或 custom。
- **不需要搬它们的模型目录** ✓：模型列表是**发现**来的（`GET /models` ⇒ `registry`）；内建预设只提供
  **端点 + 头 + 认证从哪取**，每家十几行。**systemone 例外**：JEV 没有统一 `/models` 口径 ⇒ `refresh` 直接跳过（不算错）。
- **单载体多协议 = 写多条** ✓（2026-10-01 OpenRouter 真测）：一个 vendor 挂多个 protocol 时（如 OpenRouter 同时有 chat / decisions / images），
  **每个 protocol 写一条渠道**（`base_url` 各自 verbatim，key 共用；模型归属照抄 `provider`/`model` 两格）。会话绑的是"渠道+模型"两格，
  跨载体没有统一发现口径本来就是现状 —— **结构不用动**。
- **身份开关（服务器级）**：`config.json` 的 `server.identity` ——
  `""`（默认）= **`pi`**（用户 2026-09-29 定：默认就照 Pi 的形状）/ `"microchat"` / `"bare"` = 什么都不装。
  `providers.json` 里单个渠道的 `identity` **覆盖**它（没写就跟随服务器）✓。视图回**生效值** ✓。
  （诚实标注：文档建议用「自己的 UA」—— 默认选 `pi` 是用户的决定；`microchat` 一行配置可切回。）
- **渠道级三个覆写选项**（`providers.json` 每条上写；都是「空 = 跟随默认」的三态）：

  | 字段 | 三态 | 作用 |
  |---|---|---|
  | `client_ua_override` | 空 = 不用；有值 = **逐字用它** | 覆写 UA，**优先级最高**（高过 `identity` 与服务器默认）|
  | `session_header` | `nil` = 按 vendor（opencode 系 ⇒ `x-opencode-session`）；`""` = **明确不发**；有值 = 用这个名字 | 会话 id 透传成哪个头 |
  | `reasoning_field` | `nil` = 按 vendor（opencode 系 ⇒ `reasoning_content`；deepseek 恒 `reasoning_content`）；`""` = **不回传**；有值 = 用这个名字 | 回传思考用哪个字段名 |
- **Pi 的 UA 里没有版本号** ✓ —— 那截 `<release>` 是**本机内核**（`pi (linux 7.1.13+deb13-amd64; x64)` ✓）：
  `providers` 里读 `/proc/sys/kernel/osrelease` ✓ 天然逐字一致 ✓。

### 模型列表：**一启动就重建一遍**（2026-09-30 定）

"每当我们打开软件，软件就会试图向每个 provider 询问有哪些模型可用" —— 会话里绑的是模型的
**字符串 id**（`provider` + `upstream_id`，例如 `opencode-go` / `deepseek-v4.1-flash`），**不是 UUID** ✓
⇒ 列表**随时可以重建**，重建不会碰到已有会话 ✓。

- **怎么刷只有一份**：`registry.RefreshOne`（拉 `/models` ⇒ `store.RefreshDiscovered`，**只写发现列**）。
  三处共用它：HTTP 的 `POST /providers/{id}/refresh`、**启动时的自动刷新**、`-debug refresh-models`。
  **别写第二份** ✗ —— 第二份几乎必然漏掉"不动用户列"或"这次没见到的删行"，而漏了都是**静默**的。
- **路由表是另一个命令**：`-debug refresh-routes [provider_id]`（拉 models.dev 快照 ⇒ `model_route` 落库，
  只认 opencode-go/opencode；建表按需，`IF NOT EXISTS`）。两个命令**各管各的**：
  models 表管"有哪些模型"，model_route 管"每个模型走哪条 API" —— 别藕断丝连混成一个。
  快照 5MB，一周手跑一次足够；**启动时不跑**（浪费）；快照失败不拦别家（旧行留着）。

## 决策模型（JEV）：**不是聊天模型** —— 现在是 Flow 的 `judge` 节点

`typesafe/jev` 那类是**决策模型**（状态 + 类型化问题 → 概率），不生成文本、不能驱动会话、不走 `refresh`（没有统一 `/models` 口径 ⇒ 跳过不算错）。
落点：`vendor: typesafe`（或承载它的 openrouter / custom）× `protocol: systemone`（verbatim 整条 URL 原样 POST `{model,state,questions}`）；
Flow 的 `judge` 节点吃左侧 `state` 输入，节点配置里填 `provider`/`model`/`questions`/`answer_key`；
执行时通过 `internal/judge.Evaluate` 裸调用（10s 超时、不重试、失败原路返回），有会话时用 `task.KindJudgement` 挂号。
**传统 Agent 没有 JEV 能力**：`judge.Service`、`abilities.judge` 开关已删除；老配置里的 `judge` 只被摘掉，不会恢复成开关。
规划中的用途与四条规矩（只动尾部 / 失败降级 / 产出不进历史与变量 / 阈值实测校准）见 **`docs/reference/jev.md`**。

## 界面（口径）

### 通用（所有前端都要守）

- **纯图标按钮必须留少量内边距**：在留白后的内容框内，图标居中、保持宽高比，放大到不裁切的最大尺寸。不要让图形贴到按钮边缘，也不要沿用素材的固定像素尺寸。SVG 保留正确的 `viewBox`，图片用 `object-fit: contain`；内边距不改变按钮的命中尺寸。图标与文字并排时只占分配给它的空间。
- **只在不需要复制的控件上禁用文字选中**：按钮、页签、拖拽把手等操作控件若容易因拖动、双击或长按误选文字，用 `user-select: none` 限定到控件本身或其标签。不要套在页面、侧栏或对话框容器上；消息正文、代码、输入框、错误详情、路径和标识等仍应允许选中和复制。
- **同一主题下，相同用途的控件保持一致**：跨页面复用同一组件或同一组尺寸、留白、形状和颜色令牌。对话、生图和项目的顶栏共用左右内边距、顶部基线和控件高度；模型按钮宽度可随名称缩放，右侧功能不同也要对齐外框。窄屏和粗指针遵循同一套适配规则。
  Miuix 的侧栏「对话 / 生图 / 项目」与右上工作区使用同一套胶囊轨道和滑动指示器；减少动态效果时直接切换指示器位置。MD3 保留自己的选中样式。
- **当前会话认 `id`、不认位置** ✗：`GET /sessions` 按收藏优先、再按 `updated_at` 重排，发一句话也会重排 —— 存下标必然指到别人身上。
- **不可逆的删除先摊开、等人点头**：消息级删除必须先看删除预览（`GET .../deletion-preview`）并让用户确认，再带 `last_deleted_message_id` 发 DELETE；删整条会话同理。
- **旧数据认会话**：context / reroll / prompt 各记自己属于哪条会话，对不上就不许拿来画（换会话时旧的那份还留着）。
- **状态行的两个数是「人话格式」**（2026-10-17 用户点名）：`formatTokens`（`format.ts`，唯一出口）——
  `9857 ⇒ 9.8K`、`995904 ⇒ 995K`、`1048576 ⇒ 1.04M`，**一律向下取整**（这两个数里有一个是「我用了多少」，
  向上取整会把用量说大；把 995904 写成 996K 还会让人以为分母真是 996K）。状态行**分母 = 输入预算**
  （`ctx_len − max_output`，**不是**模型上下文）—— 悬停给算式（`statusLineTitle`），移动端没有 hover ⇒
  **设置 → 聊天 → 模型上下文 tokens** 底下把同一句话写了一遍（「填 1000000 时显示 995904」就是这么来的 ✓）。
- **用量两处别混**：上下文环显示输入预算；回答脚注显示当次输入（含缓存）、输出（含思考）、实报费用、首字延迟与平均输出速度。首字延迟从受理量到首段正文；平均输出速度按整次请求耗时计算。短数可展开为带分位符的精确值；未知值不补零，生成中不显示上一版用量。
- **分岔 = 复制会话**（`POST /sessions/{session_id}/copy`）：没有"切分支"这回事 ✗（`current_leaf` 已删）。
- **重摇的位次与退出**（消息 / 摘要两家族同一套闸与位次）：进模式并摇一版；`switch <n>` 就地换正文（消息 UUID / 摘要 id 不变）；`delete <n>` 删一版（删到只剩一条 ⇒ 退出且不 apply）；`off` 显式退出。**候选只在内存里** ⇒ 发新消息 / 删目标 / 切会话 / 重启后端 ⇒ 自然消失。
- **web 的重摇入口**（2026-10-10 定，尾条气泡下）：`⟳` = 摇新一版并**自动切到最新那版**（**点下那一刻就把那条气泡切成空白 +「等待 Provider 响应…」**，随候选流长字 —— 2026-10-17 用户定：旧正文一直挂到第一帧才被换掉"有点丑"；空白不等于丢内容，旧版就是候选 #1，切回去/摇失败照旧回来。判据是纯函数 `chatrows.rerollTargetLive`/`bubbleText`（`startingId` 刚落手 ∥ 后端 `running`），契约测试钉着；气泡的 ⟳ 会把**被点那条的 messageId**一起 emit，`rerollNow(targetId)` 优先用它置 `startingId`（命令/版本导航没有 id 才回落 `lastMsgId`）—— 别只靠"尾条 id"猜，猜错时那一拍不会立刻隐藏；摇完切版时**预览与 starting 同一拍清**，不然会闪一帧空白）（无论当前看着哪一版；`/reroll` 命令同一条路）；`◀ n/N ▶` = 翻版，**最右的 ▶ 再按 = 再摇一版**；摇的过程中候选流**就地预览在目标气泡里**（游标读 `/turn/text`，摇完/切版/失效即清），位次牌摇时显示 `n→N`。**位次是 1-based**（`Idx: 1` 是首发候选；`current_idx`/`items[].idx` 同基准 —— 别拿数组下标当位次传 `switch`，踩过：旧 `/reroll` 命令因此切版必错）。
- **`/rename` 只改名**：走已有的 `PATCH /sessions/{session_id}`，**不新增路由**；空名字 ⇒ 拒绝。用户改过名 ⇒ 后端自动起名永不再覆盖（不变量在后端，客户端不多事）。
- **生成中那条回复是合成的**（库里还没有它；发送时就先画助手空气泡：POST 受理前标 **「正在向后端发送请求…」**，202 回来后改成 **「等待 Provider 响应…」**；2026-11-09 细化，旧的「正在输出…」退休）：数据来自 SSE `GET .../turn/events`（status + 游标读；断线重连带 Last-Event-ID；8s 没事件回落 `/turn/poll`），`idle`/`error` 才重拉消息；收到 `idle` 顺带刷一次会话列表（自动起的标题在翻 idle **之前**写好，不刷就一直停在"还没起名"）。等首字节那段气泡显示**三点呼吸**（正文与思考都还没来）；推理先到则换成思考折叠框、标签说「思考中…」（落库后才是「思考过程（2.1s）」）。
- **设置按页加载。** 概览卡显示模型与渠道、Token 与成本占位、智能体与片段数、主题／风格切换及服务器 RAM／CPU。智能体与片段卡各跨两行，用强调色线性图标和大号计数；Token 与成本无统计时只显示「暂未统计」。主题循环亮色／暗色／自动，风格切换 Miuix／MD3，图标提示循环操作；两项同步保存偏好。性能卡按服务器内存与 CPU 占用比画细条。数据卡直达渠道、智能体、片段和性能页。迁入卡片的入口及搜索结果仅从概览隐藏，「全部设置」仍保留完整目录。性能请求仅在概览可见且未搜索时发起，离开／搜索时取消、返回后重新读取；服务器偏好通过 `mc-theme-changed` 更新卡片。下方展示其余入口。概览按需读取渠道／智能体资料。返回子页按来源目录恢复焦点，已访问页面和草稿保留。Esc 由设置外壳交给当前可见的最上层。

### Web（当前主力，`src/frontend/`，Vue 3 + Vite）

- 布局：左会话栏（**2026-11-06 起 Gemini 式**：顶部 **Brand Title「MicroChat」+ 星芒标**，
  其下「＋开启新对话」，再下面是**占满栏宽的功能切换**（`VBtnToggle`；默认「对话 / 生图 / 项目 / Claw」，按设置 → 功能列表的开关过滤）。
  「对话」显示会话列表。「生图」显示绘图任务列表，受理后按提示词显示任务，点一行打开「工作」中的对应任务或结果。「新绘图任务」先开草稿，提交后才新增列表行。「项目」显示可展开的在线 Runner 设备列表，标题取设备主机名。
  「Claw」显示常驻助手列表与「新建 Claw」；主区包含「对话 / 工作区 / 唤醒 / 提示词 / 工具 / 设置」页签。工作区管理器使用目录树、名称搜索、新建文件/文件夹（支持多级路径）、重命名、删除确认、未保存草稿标记和保存快捷键；唤醒页集中展示定时状态/下次与上次唤醒倒计时、间隔预设、唤醒指令、立即唤醒、Webhook 地址/令牌复制和唤醒记录；提示词页提供可编辑系统提示词模板、占位符快捷插入、恢复默认与实时渲染预览；工具页为预留占位，尚未接入工具配置；设置页保留基本信息、独立渠道与模型选择（不显示或继承 Agent）、运行信息和删除。Claw 背后的会话不出现在普通会话列表。
  功能切换时，左栏列表与主工作区同步短滑并交叉淡入淡出。触屏切换模式时保持抽屉打开，点进会话或绘图任务时收起。回到列表保留滚动位置。系统要求减少动态效果时直接切换。
  设置 → 功能列表可以逐个开关四个功能；四项全关被拒绝（服务端 422、界面也会阻止），关闭的入口不再显示，当前模式被关闭时切到第一个开启的功能。
  **品牌右侧、收起键左侧**还有一颗三态主题键（太阳=亮色 / 月亮=暗色 / sun-moon=自动），无文字、**无背景**、按下立即切换；
  **左栏外壳 = Vuetify `VApp` + `VNavigationDrawer`**（2026-11-07）：App 根是 `<VApp>`（外层挂载点已经有 `#app`；VApp 再带 id 会产生重复 id），
  `SessionBar` 根是 `VNavigationDrawer`（`:model-value="true" permanent :scrim="false" :touchless="true"`）——
  VApp 只作 layout provider，不引入 VMain。桌面用 CSS 把抽屉改成 `position: relative !important` 的 280px 布局列，
  内容接 `.v-navigation-drawer__content` 的旧 flex 布局。窄屏用 fixed 抽屉，主界面随抽屉开度右移、压暗并等比缩至 0.9 倍；收起时恢复。压暗层不拦截点击，减少动态效果时松手直接定位。
  `.collapsed` 必须 `transform: translateX(-102%) !important`（否则被 VNavigationDrawer 的 inline transform 压住）。
  ⚠ **collapsed 必须是响应式类绑定**（App `:collapsed="leftHidden"` → SessionBar → VNavigationDrawer `:class`），
  不能只靠 `classList.toggle`：VNavigationDrawer 自己重渲染时会把手写 class 抹掉，表现是"点侧栏开关→关掉→立刻弹回"（2026-11-07 用户报）。
  ⚠ 直接在没有 VApp 的旧 `<aside>` 位置塞 VNavigationDrawer 会整栏不渲染（2026-11-06 实测）——必须保留 VApp 祖先。
  会话按**今天 / 昨天 / 一周内 / 一月内 / 更久**分组，高亮当前；每行一个「会话选项」菜单。`#content` 内聊天和设置互斥显示。
  **聊天没有通栏顶栏。** 左上是模型按钮，右上是工作区切换；中间无背景且不挡点击。桌面按左栏开合状态互斥显示打开键；窄屏的主聊天打开键常驻且可点击，左栏开合与手势拖动都将聊天列同步向右推，聊天露出部分保持交互，按钮或向左滑动可收起。上下文环在输入卡内、发送键左侧。
  聊天区的滚动口占满工作区；约束阅读宽度的是 `.messages-inner`，输入卡共用列宽。下方由 `--composer-h` 保留输入卡的实测高度，上方由 `--chat-controls-h` 给悬浮控件让位。
- **生图**：左上复用对话的模型选择器，右上切换「工作 / 图库」。「工作」的画布固定在可视区，主图按剩余空间完整缩放。备选托盘有独立底色和滚动区域，窄屏在主图下横向滚动。缩略图选项在悬停、键盘聚焦或触屏时可见，可删除指定版本。当前任务中再次提交或点「重新生成」会追加版本，成功图片仍全部进入全局图库。旧图各自作为独立绘图任务，删除最早一张也不影响其余版本的归属。
  工作页可打开「提示词与生成设置」读取完整提示词并复用；图库和备选图显示已加载的数量。
- **项目**：会话信息操作在标题旁；文件页可返回上一级，窄屏也保留文件修改时间。
- 接线全在 `src/App.vue`（SFC 直接挂模板）；`src/api/client.ts` 只调 `/api/v1`；`src/utils/` 放纯函数（contract 测试钉住请求形状）。
- **TypeScript**：应用源码、Vite 配置和行为测试共用一次严格检查（`npm run typecheck`）。领域契约由 `npm test` 执行。`npm run test:browser` 用隔离 Go 服务和真实 Chromium 覆盖桌面与触屏交互，首次安装见 [Web 开发说明](docs/frontend.md)。
- **启动状态。** 页面启动时并行探测同源 `/api/v1` 与首屏数据。设置、生图、项目主视图、上下文和 Flow 画布在打开时按需加载。连接失败显示状态和错误，不要求填写服务器地址、账号或口令。
- **模型选择器**：默认「按归属」，按模型品牌或上游归属浏览。「按渠道」将同一渠道组显示为一个页签，独立渠道仍用别名、名称或标识。成员模型显示所属实际渠道，同款模型在不同入口仍可分别选择。
  两种方式共用「全部」与分组页签，支持鼠标拖动、滚轮、触屏横滑及键盘左右键。切换分组方式保留搜索词，结果从头显示。搜索匹配模型名、上游 ID、归属、渠道和渠道组。设置的渠道列表可以展开单层渠道组，组内新建渠道或编辑已有成员。
  「设当前为新会话默认」用 `PUT /config/defaults` 只保存当前已选的 `provider` / `model`；搜索高亮不算当前模型，默认助手和已有会话不改。继承默认值的草稿重新打开时使用新设置；手动选过模型的草稿保留自己的选择。
  选单底部可编辑正在浏览的渠道（「全部」或按归属时编辑当前模型所属渠道）、新增渠道，以及刷新所有渠道。编辑和新建直达同一渠道表单；「启用渠道」保存后生效，重新启用时表单会刷新模型。批量刷新跳过已停用渠道，成功结果刷新选单，失败按渠道报出。
  **尺寸**（2026-11-18 用户定：「漂亮点、稍微大一点；移动设备几乎占完屏幕」）：
  桌面宽度上限 34em，同时受模型按钮所在列的剩余空间约束；高度上限 40em，并按可视高度扣除顶栏与间距。筛选到零条结果也不收缩面板。
  移动/粗指针（`max-width:700px` 或 `pointer:coarse`）在顶栏下方留一个 `--chat-space`，
  高度按可视窗扣掉顶栏与上下间距，结果列表吃满剩余高度。
  ⚠ 别把移动端高度写成 `bottom: 0.5em` 或百分比：顶栏自己有 transform（滚动隐藏），
  `position: fixed` 的包含块会变成顶栏，百分比高度按顶栏算，实测只剩 18px 一条缝。
  模型、上下文环、助手、推理和工具共用 `useChatMenu` 的单一打开项。打开另一个入口不必先关旧菜单；选择或按 Esc 回到入口，点击输入框则不抢焦点。输入栏的短列表统一用 `ToolbarMenu`。
  ⚠ 顺带删掉了 `modelSel` / `reapplyValues` 那套补丁 —— 那是给 `<select>` 打的（选项异步到、`value` 先落进
  DOM 会被浏览器换掉）；自己的面板里值就只是数据。

- **进会话时模型名不闪**（2026-11-04 用户报 `dummy/dummy → deepseek/deepseek-v4.1-flash → DeepSeek V4.1 Flash`）：
  会话加载期间（`loadingSession`）顶栏渲染骨架并禁用模型按钮；模型列表还没到时 `curModelLabelOf` 回
  「加载模型…」而不是拿 provider/upstream_id 裸串；列表到齐才出显示名。`loadingSession` 由 App 传给 `ChatControls`，
  骨架住 `.model-loading`。
  手动换模型或切换会话时，名称淡出和淡入，胶囊平滑伸缩。会话加载期间保留上一宽度，减少动态效果时直接更新。
  ⚠ **`<script setup>` 里 `defineProps` 必须用 `const props =` 接住**：直接写 `props.loading` 编译器不会报错，
  运行时 `props` 未定义 → computed 抛错被 Vue 吞掉 → 标签**静默空白**（契约测试钉着 `const props = defineProps`）。
- **模型显示名的版本号**（2026-11-04 用户报 `claude-opus-5-5` 显示成 `Claude Opus 5 5`）：`registry.Prettify` 把两个相邻的**单数字**词合成点号（`5-5 → 5.5`），多位数日期段不拼（`4-5-20251101 → 4.5 20251101`）；用户覆盖与上游名仍优先，prettify 只是第三级回退。
- **模型名宽度**：`.model-anchor` 吸收左右控件之间的空位，模型按钮只包住自身内容，`.model-btn-label` 可收缩。
  窄屏**始终单行**（2026-11-22 用户定）：模型名超长用省略号，不换行；完整名字在按钮 `title` 里。
  极窄屏（≤360px）隐藏模型图标，为模型名腾出空间；模型选择与工作区切换仍在同一高度。
- **默认后端地址跟着"你从哪儿打开页面"走**（2026-10-10 加；2026-10-14 改候选序）：没存过 `mc_api` 时启动自检按候选探：`apiBaseCandidates()` = 存过 ⇒ 只认存的；没存过 ⇒ [**同源 `/api/v1`（首选）**，`location.hostname:8787`]—— 同源优先是因为 vite 现在把 `/api` **代理**给后端（见「Docker 部署」），dev 与单容器部署都走它 ⇒ 浏览器**永远同源、零地址配置**；同主机 8787 退为兜底（前端被别的静态服务器端出来、没有代理时，手机从 `192.168.0.110:8788` 打开就直接连 `192.168.0.110:8787`）。非首选胜出 ⇒ 存下来 + 刷新一次（`sharedApi` 等一切读的都是 `apiBase()`，不存会指错）。推导只读不写 —— 不偷偷存。
- **滑动面板**：窄屏右滑展开左栏，左滑收起已打开的左栏。`utils/swipe.ts` 负责轴向锁、开度计算及按中点和速度吸附（快甩阈值为 `0.0025` 开度/ms，方向对称，速度样本最多保留 120ms）。拖动时直接写抽屉位移和主界面开度，松手后清除跟手样式，由 `collapsed` 类完成吸附。锁轴时将 `d.p` 初始化为起点开度，保留 touchstart 的计时，否则速度样本失真。输入控件、代码块、命令面板、模型选择器、设置及模态内的手势保留原用途；抽屉内的代码块仍可起手收起抽屉。
- **滚动收起悬浮控件与输入栏**（触屏默认开，设置 → 外观可关）：往下看时上方控件按位移收起，往回看时输入栏收起。
  **一次只藏一边**，到顶或见底就全部恢复。
  反向不足 6px 算抖动（真手指的滚动是一串正负交替小步，不滤会把栏抖出重影）；一次跳 >200px 视为切会话/贴底 ⇒ 重置。
  判据是纯函数 `utils/chrome.ts` 的 `stepChrome`（契约测试钉着）。滚动事件直接更新顶栏、消息列、输入栏各自的 CSS 变量，不写到文档根节点；位移直接跟随滚动帧，不叠 CSS 过渡延迟，侧栏开关与模型按钮一起移动。
  触屏判定 = `(pointer: coarse)` ⇒ 鼠标滚轮不参与（桌面滚不隐藏）。
- **移动端键盘不遮输入框**：`utils/viewport.ts` 用 `visualViewport` 拟合应用盒；浮层随可视区域缩放，文档本身不滚。适配时保留内部滚动容器。
- **上下文环（2026-11-02 合并后台任务）**：用户定「以上下文指示器的绿色圈圈为主体。中央原本空着的区域，放入代表活跃后台任务数量的数字。在后台任务运行时，绿色圈圈会转动」。
  `ContextRing.vue` 在输入卡发送键左侧。弧长表示已用 / 输入预算，超预算时用错误色；忙碌时只有**同一条占用弧**沿轨道旋转（1.1s 一圈）。轨道与环心数字不转，减少动态效果时弧也不转。普通会话的计数取 `max(/tasks.running, 未结束队列数)`。
  点环打开的面板分**四个 tab**（上下文 / 任务 / 请求体覆盖 / 已注册宏）。上下文显示用量及连接、助手、运行状态；任务页滚动显示全部正在运行的队列与原子任务，名称可换行，每行显示耗时，可取消的任务及队列保留取消入口，结束后消失。请求体覆盖和宏仍各自独立。tab 状态是 `ctxTab`（默认上下文），不写 localStorage。
  浮板由 `VOverlay` 锚在圆环上方，限制在视口内；各页内容由 `.ctx-pane` 单独滚动。四个分页切换不改变浮板尺寸。关闭按钮将焦点返还圆环。
  面板文案要**严谨、专业**（2026-11-02 用户最终定：先嫌太机器，后嫌"还能装 / 给回复留的地方"太口语）：「请求体覆盖」页：JSON 输入省略外层 `{}`，`验证` 只本地检查，`保存` PATCH 到 `request_overrides`；每次主对话请求在**最后**浅合并（允许覆盖任何 key），上下文工作区的载荷预演与真发共用。
  「上下文」页明确标注「本次输入估算」，用完整带分位符的已用量与输入预算、真实占比进度条、剩余可用及自动压缩阈值。上次实际用量单独显示，后端返回 0 代表「暂无实报」。预算写成 `输入预算 995,904 tokens = 上下文上限 1,000,000 − 输出预留 4,096`。
  **FlowAgent**：绿色环重新启用，圆心数字 = **当前并发运行的 LLM 调用数**（`active_llm_calls`），
  有调用时环旋转。点环打开**独立的 LLM 调用面板**（不切工作区）：列出 `active_nodes` 的节点/渠道/模型，
  底部「打开工作流」才切到工作流页；旧的上下文明细不在这块面板里。状态行 `连接状态 / 当前助手 / 运行状态`，相位 `空闲 / 等待响应 / 生成中 / 出错`；任务种类 `刷新模型 / 对话 / 压缩 / 分段压缩 / 起标题 / 重摇 / 判断`（原始 `refresh_models` 不上屏），耗时 `0.4 秒 / 1 分 20 秒`，分组 `模型调用 / 其他任务`；空态 `当前无运行任务`。不写"还能装 / 给回复留的地方 / 没在跑"这类口语。
  有任务但没有可画的占用时（含 Flow）用 18% 短弧表示活动；接近满环时最多画 92%，保留能看见的旋转缺口。面板仍显示真实占用。
  ⚠ 环心数字包一层 `.ctx-ring-n`（字号 0.68em 单独一层）：尺寸与字号写同一个元素会叠乘。
  **没有运行任务时环心留空**：有上下文占用仍画静止的弧，不显示 `0`。
  ⚠ 数字只从 `/tasks` 的 `running` 与 `queues` 推（取 max，见上），别在前端自己 `filter` 数一遍 —— 前端时钟与「什么算在跑」都跟后端不一致时，环心的数与面板里的行数会打架。
  `useTasks` 每 2 秒尝试读取 `/tasks`，慢请求期间跳过定时节拍。受理动作发生在请求期间时，当前请求结束后合并补读一次。输入栏圆环和左栏忙碌标记共用这份快照。
  ⚠ 从前那行小字与 2026-11-01 的独立任务徽标都已删：**同一个数字住两处，只会让两处都可能过期**。
- **共享层。** `utils/prefs.ts` 管服务器偏好、首帧镜像、快捷键和共享 API 客户端。旧散键只走首次迁移。浏览器 API 使用同源 Cookie，错误带 `code` 和 `status`。`api/client.ts` 的 `mergeStreamSlice` 处理流式字节区间，`format.ts` 统一常用键与标签。
- **CSS 复用基线（2026-11-02，用户定「减少 CSS 的使用量、多复用少重写」）**：除底部输入栏与设置界面控件（2026-11-06 起用 Vuetify 4）外，全站仍是手写 CSS（不引 Tailwind —— 它与 em 缩放/大量状态选择器不合，且会把 CSS 搬进模板）。复用只有四处，新样式照此写：
  ① **幽灵按钮底座** `main.css` 那一组（`.icon-btn / .edit-btn / .link-btn / .cp-close / .ctree-tw / .ctree-undo / .collapse-all / .session-item 的两枚 / 模型与 Agent 菜单项 / tabs`）= `background:none; border:none; cursor:pointer` **只写一次**，具体规则只写颜色/尺寸/圆角；
     （底部管理入口 2026-11-06 换 Vuetify `VBtn` 后已退出这张表）
  ② **文字蒙层** 用 `theme.css` 的 `--mix-6 / 8 / 10 / 13 / 18`（加已有的 `--hover` = 7%），别再在 `main.css` 里现写 `color-mix(... N%, transparent)`；
  ③ **圆角** 用 `--r-xs(4) / --r-sm(6) / --r-md(8) / --r-btn / --r-card / --r-shell / --r-bubble`，不写字面量；
  ④ **等宽数字** 只在 `main.css` 末尾那一组写 `font-variant-numeric: tabular-nums`，新数字元素加进选择器清单，别单写一条。
  契约测试钉着这几条（"CSS 复用：幽灵按钮底座与蒙层 token 只有一处"）—— 抄回去不会报错，只会让下一次调色改不动。
- **外观三件（2026-10-28 加，照 OpenWebUI）**：
  **① 自托管 Roboto Flex**（2026-11-06 起，MD3 官方默认字体）：`src/frontend/public/fonts/RobotoFlex-Latin.woff2`
  （84KB 可变字重 100–900 + opsz，只含拉丁/标点/常用符号）+ `RobotoFlex-OFL.txt`；`main.css` 顶部一条
  `@font-face`，`body` 字族排成 `"Roboto Flex", "Roboto", -apple-system, BlinkMacSystemFont, system-ui,
  "Segoe UI", "PingFang SC", "Noto Sans SC", sans-serif` —— **Roboto Flex 第一**是 MD3 的口径；
  中文没有拉丁字形 ⇒ 自然落到后面两个中文字族。
  旧 Inter（81KB）已删：两套都带只会让首屏多背一份用不到的字。
  **② 界面缩放**：`theme.css` 的 `--app-text-scale`（根节点 inline style，`prefs.js` 的
  `applyTextScale`/`saveTextScale`，开机第一帧就应用）。它**只乘 body 的 `font-size`**
  （`calc(15px * var(--app-text-scale, 1))`）—— 全项目尺寸几乎都是 em、0 处 rem、0 处 px 字号，
  于是改这一格 = 整页等比缩放。范围/步长钉在 `prefs.js` 的 `TEXT_SCALE_MIN/MAX/STEP`（0.85–1.3，5% 一格），
  滑杆位于**设置 → 外观**并即时生效；`--r-*` 圆角与滚动条是 px，不随字号缩放。
  **③ 自定义字体（2026-11-04 用户定）**：`prefs.json` 的 `font_body` / `font_mono`，空 = 内置系统字族。
  `applyFonts()` 把自定义值写到根节点 `--app-font-body` / `--app-font-mono`，并**在末尾补内置栈**
  （中文字形/没装的字体仍能回落）；`body` 读前者，`code, pre, kbd, samp` 读后者。
  设置 → 外观 有两格自由输入（CSS `font-family` 写法，可逗号分隔）；`normalizeFontFamily` 拒绝
  `;{}<>`（避免破坏声明），留空/坏值回落系统。
- **输入卡**：`Composer.vue` 用 Vuetify `VSheet` 和 `VTextarea`（1–6 行）；下方左侧为助手、推理和工具，右侧为可选命令菜单、圆环、发送键。已有历史时空输入按发送键或发送快捷键续写，不存空消息；没有历史时禁用空发。
  输入卡的操作键用上箭头表示发送、下箭头表示续写，生成中仍用方块表示停止。「回到最新」的下箭头只滚动，不续写。
  **宽度与正文一致**（2026-11-07 用户定）：`#composer` 不再是 `left:0;right:0` 全宽，而是
  `width: min(calc(100% - 1.2em), var(--read-col, 840px))` + `left:50%` / `translateX(-50%)`；
  桌面宽 840 与 `.messages-inner` 对齐，手机两侧留 0.6em。
  聊天和生图共用输入卡表面。亮色 MD3 用主题容器色与细描边；亮色 Miuix 用白色表面、浅灰细边和轻微阴影区分页面。暗色沿用原有表面。聊天聚焦不改变外框，生图保留自己的焦点提示。
- **思考档位在输入卡下方的控件行**：
  `ThinkingMenu` 住在 toolbar 里，紧挨它右边是**工具状态**：`工具：无` 或
  `工具：2` / `工具：3`（数量来自 `GET /models` 的 `server_tools` + `local_tools`；
  没有工具不编 0；悬停列出中文名）。
  按钮**只显示当前档位**（「默认 / 低 / 中 / 高 / 最高」，2026-11-20 用户定）——
  省掉「推理等级：」前缀，把宽度让给输入栏；悬停与 `aria-label` 仍是「推理等级：…」。
  菜单项显示 **「低 low / 中 medium / 高 high / 最高 max」**
  （中文 + 原始 ASCII）；空档位是「默认 default」。工具状态是**可点击按钮**：
  点开列出模型规则给出的 native tools，自绘勾选框（Vuetify 默认 MDI checkbox 字体没装，会空白）；
  逐项取消/恢复，存进 `sessions.native_tools_disabled`（草稿存 `draftPrefs`，建会话时带上）。
  数字只算**已启用**；全部关掉显示「工具：无」，但菜单仍能重新勾回。服务端工具（xAI）
  以 `{"type":"x_search"}` 进请求体；本地工具有 `web_search` / `web_fetch` 的客户端执行循环
  （DeepSeek Search/Fetch）。MCP 将来单独列，不混进这个数字。
  `VMenu` 是 `location="top end"` + `VList`/`VListItem`，**从输入栏向上弹**。
  推理和工具按钮用半透明主题描边，不填底；打开菜单时强调轮廓和文字，保留键盘焦点环。输入文字区四边共用 `--composer-inset`。
  Session 级字段与后端校验不变（见下）。
  **Session 级**：`sessions.thinking_level`（空 = 跟随模型默认；非空 = `off/minimal/low/medium/high/xhigh/max`），
  建会话 / PATCH / Copy / 草稿预演 / 真发全部带着它；`POST /sessions` 与 `PATCH /sessions/{id}` 都会校验目标模型的能力集。
  **能力集由后端给**（`GET /models` 的 `thinking_levels`，唯一实现 `providers.ThinkingLevels`）—— 前端只摆这些，
  不另抄一张模型表：Claude 没有 `off/minimal`、Gemini 3/4 没有 `off/xhigh/max`、GLM-5.3 只有 `low/high/max`、
  DeepSeek 七档全会映射成 `none/low/high/max`。**换模型后旧档位若不在新能力集里 ⇒ 自动清回默认**（`watch` 里做）。
  **档位映射**（`providers.thinkingEffortFor`，字段由对应 SDK 适配器写入）：DeepSeek 发 `thinking.type` + 映射后的 `reasoning_effort`；
  OpenRouter 发 `reasoning.effort`；其余 OpenAI 兼容发顶层 `reasoning_effort`；Responses 发 `reasoning.effort`。
  （2026-11-06 左栏顶部**重新放回 Brand Title** —— 用户定「原来那个位置更适合放 Brand Title」；
  输入区本身仍不放品牌。）
- 输入行 `/` 进命令面板（**只放已有路由的命令**），`resume` 走 picker；`model` 只是重拉顶栏下拉（不弹 picker）；不可逆的走全屏确认。
  **命令菜单默认关**（2026-10-17 用户定：移动端那颗 ☰ 与 `/` 浮层纯碍事）—— 关着时输入框左侧**没有 ☰**、
  输入 `/` **不弹面板**（但 `/name` 回车照旧执行：命令本身没消失，只是没有"菜单"这一层）；
  开关位于**设置 → 输入**，保存后即时生效。
- **输入栏只有一种布局**（2026-11-04 用户定：「不允许再设置紧凑和宽松布局」）：删掉 `float`/`solid` 二选一、`composer_style` 偏好、`data-composer` 属性与对应设置项；统一用 Vuetify MD3 输入栏（`VTextarea` + 右侧 VBtn）。
- **Vuetify 4 渐进接入**（2026-11-06 用户定：「可以逐渐替换吗？」「使用 Vuetify 内置 MD3 主题，而不是手搓 CSS」）：
  第一块是 **Composer + 顶栏控件**，不套 VMain/QLayout 壳（2026-11-07 起顶栏也用 VNavigationDrawer/VTabs）。`src/plugins/vuetify.ts`：
  `blueprint: md3` 始终保留；`themePalettes.ts` 注册 MD3 与 Miuix 各一套亮、暗配色。运行时用 `theme.change()`，不重挂 Vue。`auto` 只按 `prefers-color-scheme` 选择当前风格的亮暗配色。`theme.css` 的颜色角色（包括旧 `--tg-*`）只映射 Vuetify；首个应用画面用 `mc_prefs` 镜像，运行时 `theme-color` 随主题，PWA 安装启动底色为 MD3 暗色。
  ⚠ Vuetify 4 的样式在 CSS `@layer` 里，本项目旧 CSS 未分层 ⇒ 旧 `button` 基线会压过 VBtn；
  `main.css` 里只对 `#app .v-btn, .v-overlay-container .v-btn, #app .v-tab` 做 `all: revert-layer` 的逃生门。
  旧原生 `input` / `textarea` 基线已用 `:not(.v-field__input)` 排除 Vuetify 字段，不再需要
  给 `#app .v-field__input` 整条 `all: revert-layer`。
  ⚠ 代价要认：Vuetify styles 是全量的，整包 CSS/JS 都明显变大；换来的是输入/按钮/菜单的 MD3 行为与维护面。
  **下一块**若是 tabs：完整 Vuetify 的 CSS 已经进来了 ⇒ 直接用 `VTabs`/`VTabsWindow`（内置 MD3 slider/键盘/ARIA）；
  Vuetify0 的 headless `Tabs` 只在"不想引完整 Vuetify 样式"时才考虑。别再手写第五套。
- **草稿态**（2026-10-09 定，学 DeepSeek 网页版）：点＋/`/new` 只开一张**客户端草稿**（清空消息列与右栏，顶栏显示 `config` defaults 的模型/Agent，改它只改本地 prefs）；草稿**铸一枚 UUIDv7**（`utils/ids.ts`）当将来那会话的 id —— **预演走 `POST /outgoing`**（临时会话、头上就是这枚 id）、**首条发送才 `POST /sessions`**（带上这枚 id 与选定的 provider/model/agent，两次使用同一会话键；受理失败 ⇒ 删掉刚建的空会话、退回草稿）。⚠ **这是 HACK**（客户端铸 `sessions.id`，全项目唯一的口子 —— 动机与代价见上面 `POST /sessions` 那行；别扩散）。库里不再产生空行 ⇒ 旧"启动编排"（先清空会话再预建真会话）连同一起拿掉。改模型/Agent、回草稿都会**立刻重跑预演**（`previewSeq` 丢弃迟到的旧版）。要会话的命令（`/compact` `/cut` `/reroll` `/switch` `/stop` `/resend` `/delete` `/edit` `/editsum`）在草稿里明确拒绝。（TUI 2026-11-01 已删，那句只作历史记录。）
- **压缩树默认全收**（2026-11-03 用户定：上下文面板里压缩后的文本默认折叠）：`PayloadBar.setTree` 用 `collapsibleSet` 把有孩子的节点全放进 `treeCollapsed`；摘要行的压缩预览在折叠时不显示，点 ▸ 才展开看摘要/子节点。⚠ 树为了算体积仍读全量消息结构（不是逐摘要懒加载）；聊天里的**摘要卡**原文才是展开才拉。
- **压缩树**（上下文工作区「压缩」tab，2026-10-10 加）：把压缩结构画成文件管理器那种树（目录 = 摘要、嵌套 = 嵌套压缩、行底 bar = 子树原文占比）。**后端零改动**：现取 `messages` + `summaries` 两个 GET，`utils/tree.ts` 的 `buildCompactTree` 本地建树 —— 口径**逐字复刻 `state.walk`**（左端对齐才用摘要、升到最粗同左端祖先、跳过后不回看），`发` = 装配真跳到它、`脏` = 已过期。树顶一行是 **块数输入 + 压缩按钮**（空 = 用 config 的 `compact_blocks`；与 `/compact` 共用 `compactNow`）。压缩命令受理后 `pollCompact` 盯到收尾（拿受理回执的 `at_ms` 对上——状态位是持久的，别认旧结局）。
- **分段压缩 / 补齐空档（2026-11-05；2026-11-09 并入「压缩」子 tab）**：上下文「压缩」页内的第二、第三子 tab，组件 `AdvancedCompact.vue` 共用（`repair` prop 区分）。参数 `begin_idx/end_idx`、`step_blocks`、`concurrency`、`max_attempts`；先调 `/compact/advanced/preview` 看 chunk、空洞、总请求，再启动。整体只有 running/done/failed/canceled；chunk 在一个父 Task 下并发生成，全部成功才 `RecordSummaryBatch` 单事务落库；修洞模式只把同层已封段之间的空洞转成 chunk（尾部 open tail 不算洞）。
- **消息编号与摘要卡**：`assistantIdentity` 在正文上方显示「助手 · #4」；工具不是身份。有过程的回答从署名旁展开；收起保留各步正文，展开还原各步编号、工具卡及来源。旧工具消息缺 `run_id` 时独立展示，不猜归属。提问的身份仍在气泡外。编号取 `idx`；乐观消息和生成中回复按后缀顺延，合成错误行不给号。
  被**顶层摘要**（没爹的那层 —— 金字塔只露最外）盖住的一段折成**四面圆角卡**（不是气泡）：头 `Summary #a-b`（+`脏`）、正文 = 摘要文本（发给模型的就是这份）、`查看未压缩文本` 展开原始气泡（**只读、无操作行** —— 用户定：展开里不许编辑/修改）。口径全在 `utils/chatrows.ts`（纯函数，契约测试钉住）；端点悬空/不在场 ⇒ 不折（宁可露原文）。卡头右侧三件（2026-10-10 加）：`⟳` 刷新 = 摘要重摇 —— **当前那版先占第 1 版、不丢**（seedSummary 的规矩），摇完自动切最新版；生成走 compact 的“只生成、不落库”半程、**非流式**（卡头标「刷新中…」，没有流式预览）；`✎` 编辑 = 应用内模态编辑器（`/editsum` 同一条路 —— 原生 `window.prompt` 退休）；重摇模式活着时 `◀ n/N ▶`（与气泡同一套语义，最右 ▶ 再按 = 再摇一版）。消息/摘要两族共用一把闸：一族在跑，另一族进模式 ⇒ 后端 409、前端 toast。候选只在内存（发新消息 / 切会话 / 重启就散 —— 应用的那版已在库里）。
  生成失败的详情以可关闭的浅红描边卡显示在消息列。关闭仅影响当前页面，同一轮状态再次返回时保持隐藏。
- **消息编辑和删除直接可点**。`MessageEditor.vue` 用 `VDialog` 挂到 `#app`。助手回复共用一个编辑入口；「正文 / 思考」在标题栏里，紧挨网页全屏与关闭按钮左侧，窗口不投影。切换保留未保存的修改，一次只 PATCH 有改动的字段。用户消息只编辑正文。「编辑最新 Prompt」仍定位到最后一条用户消息。上次选的字段和网页全屏状态记在服务器的 `prefs.json` → `message_editor`，缺省为正文、窗口模式。网页全屏只铺满页面，不调浏览器全屏。尾条回复或紧接在它前面的用户消息仍可「保存并重摇」（Flow 为重新生成）。
  编辑会话末尾尚未收到回复的用户消息时可「保存并发送」；保存后用已存输入生成回复，沿用该消息的 ID。
- **聊天阅读排版**：阅读列与输入卡同宽，上限 840px；共用 `--chat-inset`（桌面 24px / 手机 16px，随缩放）。正文 16px、行高 1.7。问答之间留 0.5em，新的一轮在此基础上多留 1.75em。桌面助手的叙述段落最长 44em；代码块、表格、块公式、图仍可用满阅读列，手机不缩行宽。
  聊天滚动区用透明度遮罩让正文在上下边缘渐隐，透出 VApp 的主题背景和自定义图片。渐隐范围与阅读留白分开，收窄遮罩不改变首尾读位；控件、编辑器和上下文工作区不参与渐隐。
  窄屏或粗指针下，进入消息重摇后，编辑、删除和候选翻版留在一行，48px 命中区域不缩小。复制、编辑最新 Prompt 和直接再摇收进「更多」；末版的「下一版」也能再摇。摘要仍有自己的翻版、刷新和更多操作。用量脚注可以另起一行。
  仅宽屏非粗指针的空草稿把欢迎语与输入卡靠在一起。有开场白、已有消息、窄屏或粗指针时输入卡贴底。命令菜单与会话选择浮层按实际输入卡位置对齐。
- **会话列表只留标题**（2026-11-04 用户定：「除了标题，其他啥元数据也不需要」）：`#session-list` 自己留 `0.25em 0.45em` 内边距；条目**只显示标题**（消息条数、相对时间都删了；`relativeTime` 纯函数也删）；关闭/设置两枚按钮改成线性图标（`ICONS.x` / `ICONS.settings`），圆形幽灵按钮、hover 才给底。列表使用虚拟滚动（日期分组标题与会话行一起拍平），几百条会话也只为视口附近的行建 DOM；键盘上下键与预取仍按拍平后的会话顺序工作。
  「对话」「生图」「项目」侧栏的超长标题用透明渐隐代替省略号。抽屉打开时，只有当前会话或绘图任务的标题往返滚动，到末尾固定停 1 秒再返回；项目中展开的设备、Agent 和工作区保持静止。开启减少动态效果时所有标题保持静止。
  「查找会话」只过滤已加载的标题（忽略大小写和首尾空白），不搜正文、不发搜索请求。标题和行尾选项是两个独立按钮；上下键移动焦点、回车打开，Esc 清除查找并回到入口。移动端打开会话后收起抽屉。
  **星标与三点菜单共用可见规则**：当前会话、鼠标悬停或键盘聚焦时显示；已收藏的金黄色实星及正在展开的三点入口常亮。闲置时用 `opacity:0` 与 `pointer-events:none` 保留布局和键盘可达性。触屏不全量点亮；先选会话再操作。
  **有任务在跑的行，标题右侧一枚小环**（2026-11-05 用户定：「如果一个对话有正在运行的 TASK，那么这个对话在左侧对话列表里，就应该有些反应」）：判定在 `utils/tasks.ts` 的 `busySessionIds`（唯一处）—— 取 `/tasks` 同一拍的快照里 `finished_at` 为空且带 `session` 的原子任务，外加队列 `current.session_id`（两步之间可能短暂没有原子任务）；**已完成的不算**（面板还会把记录列一阵子，那是账不是状态）。App 在 `refreshTasks` 里算好、经 `:busy-ids` 传给 `SessionBar`；读不到 `/tasks` 就清空（别留一条永远转的假象）。样式 `.session-busy`：边框旋转、尺寸随字号、`prefers-reduced-motion` 下停转但保留缺口环。
- **消息列只挂窗口**（2026-10-10 加，防浏览器被撑炸）：进入会话只拉**最后 `history_window` 段**（默认 **5**；段 = 一条消息或**一张顶层摘要卡**，所以原始消息通常 ≤5）；更老的按 `↑ 加载更多历史` 一页一页往回（一页也这么多；值来自 `chat.history_window`，设置 → 聊天可改；插入前记高度、插完补回滚动锚）。**被摘要盖住的原文一个字节都不取**（按"消息段"拼连续区间，走 `POST /messages/batch` 一发拿全；摘要段整段跳过）；`查看未压缩文本` **按下才拉**（每次按下都拉新的一版，不吃旧缓存）。总数拿 `?last=1` 问尾条（比会话列表计数新鲜）；`reloadWindow` = 按最新段布局重拉当前窗口（一轮结束/编辑/删除/压缩/切版后），起点先 `alignWindowFrom` 对回段边界。**压缩树 tab 是例外**：看着它才拉**全量**消息+摘要建树（分析视图 = 用户显式要全量）。
- **PWA 安装与测试验收**：安装入口在「设置 → 关于与更新 → 前端缓存（PWA）」，浏览器提供 `beforeinstallprompt` 时可一键安装；否则按页面提示从 Chrome 菜单安装或先修正 HTTPS 来源。每次测试/验收都必须包含生产构建后的 PWA 冒烟：真 Chromium 打开构建产物，确认 manifest 无安装性错误、192/512 图标与 Service Worker 均成功加载并激活；涉及移动端/PWA 的改动还必须在 Android Chrome 用 HTTPS 实际安装、启动独立窗口并验证更新。仅 `curl`、单测或 dev server 通过不算 PWA 验收。
  **认证部署也必须验**：至少用一个启用了 Cookie 或 Basic Auth 的入口，登录后查 Chromium 实际 `<link rel="manifest">` 请求和安装性诊断。清单默认省略凭据；同源也必须由 Vite PWA 的 `useCredentials: true` 生成 `crossorigin="use-credentials"`。普通 `fetch()` 能读清单、未启用鉴权的 localhost 能安装，都不能覆盖这条回归；不要为安装放宽站点鉴权。
- **部署后网页自动刷新**：所有打开的页面独立核对 `/build.json`，发现构建或服务端启动标记变更时共用顶部五秒倒计时，无需点按钮。与「自动拉取」偏好独立；非 PWA 网页也生效。后台标签页恢复或网络恢复时立即补查。
  `registerType: "autoUpdate"` 保留；SW 回调也只触发版本核对，不绕过倒计时。Go 用构建清单的 `X-Microchat-Started-At` 响应头标记当前进程，因此只重新编译后端也能被识别。
  ⚠ **验证这类事有个方法论陷阱**：`curl` **没有 SW**，它永远拿到服务器上那份新文件 ——
  于是"curl 验证通过"与"用户看到的还是旧的"**可以同时成立**。要验缓存层必须用真浏览器（或清站点数据后看）。
  ⚠ **别再手写 `injectRegister`**：插件检测到 `virtual:pwa-register` 的 import 后会自己把它转成 `false`
  （不再往 index.html 塞那段没有回调的 `registerSW.js`）——手写会跟它的自动检测打架。
- **Vite 8（Rolldown，2026-11-09 用户定）**：`src/frontend` 的 `vite` 从 7.3.6 升到 **8.3.6**。
  Vite 8 内部用 **Rolldown**（Rust 版 Rollup）做生产打包，不再需要 `rolldown-vite` 迁移包。
  本机 `npm run build` 整条脚本从 **10.4s** 降到 **3.9s**（日志里 `built in` 约 1.3s）；
  容器冷重启首次要 `npm ci` 装 Vite 8 依赖（约 16s），之后 restart 约 **7–8s**（含 Go 编译、
  前端构建、preview 启动；Vite 7 时代是 16s+）。PWA 仍由 `vite-plugin-pwa` 生成，
  `vite-plugin-vuetify` 与 `@vitejs/plugin-vue` 均实测兼容。
  ⚠ Node 必须是 20.19+ / 22.12+（Dockerfile 的 Node 24.19 没问题）。
  entrypoint 另有**两份源码哈希缓存**（`/build/.microchat-go-hash` / `.microchat-web-hash`）：
  `src/backend/` 与 `src/frontend`（排除 node_modules/dist/test/.vite，并计入 entrypoint 脚本）各自算哈希；没变就跳过 Go build /
  Vite build，只改哪边就只重建哪边。`restart` 实测 **2.96s**（Vite 8 + 缓存；旧 Vite 7 是 16s+）。
  `up -d` 重建容器会丢 `/build` 缓存（首次重新构建），但数据与依赖卷不受影响。
- **生产交付性能（2026-11-02，用户报"部署后前端响应慢、没有缓冲"）**：
  ① **字体子集**：`public/fonts/RobotoFlex-Latin.woff2` **84KB**（可变 wght 100–900 + opsz；
  只留拉丁、标点、常用箭头/符号；中文本来就落系统字族）。部署契约测试检查体积上限和 wOF2 魔数。
  ② **缓存头**：`vite.config.ts` 的 `assetCacheHeaders()` —— `/assets/*-<hash>.js/css` 与 `workbox-*.js`
  给 `public, max-age=31536000, immutable`；字体 1 周；index / manifest / sw / 图标仍 `no-cache`。
  从前全是 `no-cache`，内容寻址的包每次刷新都要多一个 304 往返。
  ③ **开机少发请求**：boot 拉过的 `/sessions` 直接传给 `enterSession(id, sessions)`；Agent 列表同一拍
  共享 `fetchAgentsOnce()`（从前两发 42KB）；`fillAgentSelect` 不再带上下文（context 从两次变一次）。
  ④ **工作区按需**：`enterSession` 不再无条件 `POST /outgoing` + `GET /state`；`refreshContextLazy()`
  按**当前 tab**（载荷/状态/压缩）只拉那一页，切进工作区 / 换会话时才发。
  ⑤ **加载骨架**：`loadingSession` + `.chat-skeleton`（三条 opacity 呼吸的灰条）——
  切会话时消息列不再是一段纯黑空白。
  ⚠ `vite preview` 只做 gzip、HTTP/1.1，**不是生产级静态服务器**；公网/反代部署应由 Caddy / nginx /
  Cloudflare 终结 TLS 并开 brotli + HTTP/2（缓存头已经由上面的中间件给出，不会被吃掉）。
- **MD3 风格层（2026-11-05 用户定：「目标是完美的 MD3 风格 + 动画 + 加载效果」，先改左栏）**：
  **Vuetify 是颜色权威**：四套配色住 `themePalettes.ts`，MD3 暗色保留 Gemini 的中性底面与降饱和容器色；Miuix 借鉴灰白、纯黑底面和蓝色强调，按网页对比度调整。状态层强度按风格取值，组件不另抄配色。形状、动效和字体令牌仍在 `theme.css`。
  Miuix 的表单和搜索框使用字段填充色、16px 圆角与主色焦点框；Vuetify 选择菜单使用 20px 圆角浮层和留白的 12px 选项。聊天和生图输入卡共用 `composer-shell.css` 的主题表面与描边，保留各自工具栏内距。
  所有 Miuix `VDialog` 统一使用亮一级的表面、32px 圆角和亮暗遮罩，网页上加细边，避免和下方页面混在一起。网页全屏编辑不画外框；锚定菜单与 MD3 不套这组样式。
  **落点先左栏 + 顶栏 + 输入区**（2026-11-05 第二刀；2026-11-06 起上下文三 tab 用 VTabs（压缩内再三个子 tab）、顶栏工作区用 VTabs + VTabsWindow、消息/摘要操作键用 VBtn）：左栏规则以 `#sessions-bar` 前缀收口
  （`.bar-head` / `.empty` 是共享类，直接改会波及上下文工作区）。左栏结构 = MD3 navigation drawer：
  顶部**占满栏宽**的 segmented button（对话 / 生图 / 项目 / Claw，按功能开关过滤，VBtnToggle）+ 标准 icon button；新建 = **extended FAB**（primary-container、elevation 1→2、按下 scale）；
  列表 = 48dp 行、full 圆角、选中 secondary-container、`::after` 状态层（内容 z-index 压在它上面）；
  底部 = navigation drawer item；会话选项和输入栏菜单共用锚定的 `VMenu` 开合动效，滚动后关闭会话选项。
  **忙碌环**改成 MD3 circular progress indicator：SVG 双圆（track 18% + arc），旋转 + dash 伸缩（`session-busy-dash`），
  reduced-motion 停转但保留缺口弧。**加载效果**：`sessionsLoading` → 6 条 shimmer 骨架（`aria-busy` 同步），
  `sessionsRefreshing` → header 下 3dp indeterminate linear progress。刷新和插入会话不重播整条列表的入场动画。
  **上方悬浮控件**没有贯通背景。模型按钮和侧栏开关各用独立的主题表面、全圆角和一级阴影；模型按钮必须用不透明底色，正文滚过时不能透到按钮上。工作区切换保留水平过渡，减少动态效果时不播放位移动效。
  **设置界面控件**（2026-11-06 用户定「按钮和组件也全换成 Vuetify」）：`VTextField` / `VSelect` / `VTextarea` /
  `VSwitch` / `VBtn` / `VTable`；旧 `ToggleSwitch.vue` 与 `TabBar.vue` 已删，原生可见控件（button/select/textarea/input）
  在设置页里不再出现（隐藏的 file input 保留，触发键是 VBtn）。
  **输入区**（2026-11-06 起 Vuetify 4；2026-11-16 改为 `VSheet + plain VTextarea`）：`VSheet`
  给 24px 圆角/低对比表面，`VTextarea` 只管输入与 1..6 行 auto-grow；`VBtn`（发送 primary、
  停止 error、思考 text）。旧的 `.composer-box` / `#input` / `#composer button` 手写样式已删。
  ⚠ 不要改回 `solo-filled`：高亮底正是“组件感”的来源；表面样式只应在 Composer 的 scoped style 里。
  助手和发送按钮共用 `--chat-control`，圆心分别与输入卡的两个底角圆心重合。工具栏两侧和底部的内边距均为卡片圆角半径减去按钮半径和描边宽度。窄屏只让中间选项换行。
  `.messages-inner` 与上下文工作区按实测 `--chat-controls-h` 让出顶部空间。
  ⚠ 共享类暂时还是旧样式：`.bar-head.bar-tabs`、`.empty` 等**不要**在没加 `#sessions-bar` 前缀时改
  （否则会顺手改掉上下文工作区，且契约测试只钉了一部分）。
  ⚠ **全局 input 基线的特异性 (0,4)**（`input:not(...):not(...)`）会压掉 `.model-search` 这类单类选择器 ——
  搜索栏的 full 圆角 / 无下划线 / focus 环必须写成 `#chat-col > header .model-search`（踩过：蓝下划线又回来了）。
  **消息区**（2026-11-05 第三刀）：用户气泡 = `secondary-container` / `on-secondary-container`、
  16dp 圆角 + 4dp 尾巴；AI 仍是纯文本（不包气泡，保留既有形态）。消息头 = label-medium / on-surface-variant；
  操作行 = 32dp MD3 icon button（状态层 / danger 用 error）；思考折叠 = surface-container-low 圆角容器，
  summary 带 ▸/▾ 与 focus 环；摘要卡 = MD3 card（surface-container-low、12dp、elevation 1、dirty 用 error-container）；
  代码块 = surface-container-low + outline-variant 描边；等首字节星芒与流式光标都用 primary；
  「加载更多」= MD3 outlined 按钮（outline-variant 描边、full 圆角、状态层）。
  ⚠ 用户气泡里的 `who` / `foot` 仍有旧规则的 `color: inherit; opacity` 覆盖（气泡内语义色继承是对的，别删）。
  **设置页 + 浮层 + 全局控件**（2026-11-05 第四刀）：
  全局 `button` = MD3 tonal 按钮（secondary-container、full 圆角、40dp），`.primary` = filled primary，
  `.danger` = text error；幽灵按钮族追加 `min-height: 0`（不吃 40dp 下限，否则 2em 的图标键被撑成椭圆）。
  全局输入框/select/textarea = MD3 outlined 字段（outline 1px、4dp 圆角、focus 1px primary 内环）；
  range = MD3 轨道（4px outline-variant）+ primary 圆钮；全站 `VSwitch` 默认 `inset="material"`，采用 52×32 outlined track、未选中 16px / 选中 24px thumb 与 Vuetify 的 focus/disabled 状态，不在模板逐个补变体。
  设置页：`#settings-view` = surface；页签用 Vuetify `VTabs`/`VTab` + `VTabsWindow`/`VTabsWindowItem`
  （MD3 primary tabs；Vuetify 自带 slider / role=tab / tabpanel；旧手写 `TabBar` 已删）；
  h3 竖条改 primary；字段行分隔线 outline-variant；
  `plist` 是真正的表（2026-11-18 修）：`.v-table.plist` 外层 1px 外框 + 12px 圆角，
  表头 surface-container 底色，`th + th` / `td + td` 画列分隔线，行有下边线、最后一行去掉；
  表头 label-small，行 hover 状态层。`.io-card` = outlined 卡片。
  浮层：`.modal-shell`（三处轻量弹窗共用的 VDialog/VCard 壳）/ `.confirm` / `.palette` / `.picker` = MD3 dialog/menu（surface-container-high、
  28dp / 12dp、elevation 3、scrim 45%、`md-dialog-in` 进场）；toast = snackbar（inverse-surface、
  4dp、elevation 3、语义点替代左边框）；更新条 = **顶部独立占位的大横幅**
  （`#app` 里 columns 之前的 flex 子项、primary-container 底、**占满整个顶部左右宽度**、
  大号刷新键；2026-11-06 用户定：「在顶部单独占据一个位置，文本+按钮，要显眼，方便快速切换」
  「占据整个顶部的左右宽度」——出现时把应用整体往下推，不压顶栏/tabs）。
  **上下文工作区**（2026-11-06 第五刀；2026-11-07 真 tabpanel）：三 tab 用 `VTabs` + `VTabsWindow`（压缩页里再嵌三个子 tab）（MD3 primary tabs，左右滑动切换）；
  `.context-window` 的 container/item 高度必须显式 100%，否则内容会把面板撑破；
  载荷行头 40dp + 状态层、role/idx/chars 用 label-small、正文 body-medium；状态表名 primary、
  行分隔 outline-variant；压缩树行 = 8dp 圆角 + hover 状态层 + primary 容量条、
  撤销键 32dp 圆形；高级压缩进度条 = 4px primary、空洞提示 = error-container、
  chunk 行 40dp、运行中圆点 primary；草稿提示 = surface-container-low 卡片；
  原始载荷 = MD3 代码容器（surface-container-low + outline-variant）；
  `#context-workspace` 顶部留白 **4.2em**（与 `.messages-inner` 同数，让开 56dp 顶栏）。
  ⚠ 载荷页的**平铺**口径仍然有效：`.pv-msg` 依旧无边框/无底色/无圆角、块间一条细线，
  role 与 chip 仍是裸文字（契约测试钉着；MD3 只换排版与颜色，不加回卡片）。
  ⚠ 输入框的全局基线特异性很高（`input:not(...):not(...)`），组件要改样式仍得加前缀/ID（模型搜索那条踩过）。
  快修（2026-11-06）：草稿欢迎页（title-large / body-medium / label kbd chip）、
  全局空态（on-surface-variant）、细滚动条（outline-variant）、
  思考/摘要原文/载荷块展开的 `md-fade-in`（reduced-motion 关闭）。
  **按下波纹**：`utils/ripple.ts` 在入口装一次事件委托（`pointerdown` + 键盘 Enter/Space），仅处理原生控件；
  Vuetify 按钮用内建波纹，禁用控件、文本输入和减少动态效果不触发委托波纹。
  波纹以 `currentColor` 绘制，动画后移除裁剪层及临时宿主类。
  ⚠ 波纹圆挂在宿主内的 **`.md-ripple-layer`**（absolute inset 0 + `border-radius: inherit` +
  overflow hidden）上，不是直接挂宿主：某些按钮/列表行的绝对定位子元素会逃出宿主的圆角裁剪
  （用户报「波纹扩散到按钮外部」），独立裁剪层是确定性的兜底。
  ⚠ **tab 类不在这张表里**：设置 / Agent / 顶栏工作区 / 上下文三 tab 都已用 Vuetify `VTabs`，
  状态层与波纹由 `v-tab` 自己管；旧 `.ws-tab` / `.bar-head.bar-tabs .tab` 已删。
  `prefers-reduced-motion` 下**整个不做**。⚠ 圆心 left/top 是**相对宿主**的，
  `rippleSpec` 必须减 `rect.left/top`（漏过：圆画到视口坐标、被裁掉 ⇒ 像没生效）。
  **密度**：会话行保持约 37px（`min-height:2.4em`）、菜单约 40px、设置字段 `0.45em`。聊天页几何在基础规则维护，不再用末尾密度覆盖重写顶栏高度、阅读留白与输入区 padding；侧栏品牌、新建、模式切换和列表统一 0.8em 横向边距，历史分组只用留白区分。
  只改尺寸与层级，不改 MD3 state layer、选中态与字体角色。
  ⚠ 字体：2026-11-06 已按 MD3 换成自托管 **Roboto Flex**（旧 Inter 删除）；`--app-font-body` 的自定义
  字体仍排第一，没配时落 Roboto Flex → 系统 → 中文字族。
- **高延迟（1s+ RTT）下的界面口径**（2026-11-05 用户定：「优化服务器和用户之间存在 1000ms 以上延迟的极端场景」）：
  目标不是"让网络变快"，而是**别让等待凭空多出一个来回**，也别让旧数据挂在新语境里。
  ① **发送先上屏**：`send` / `sendFromDraft` 先 `addMessage("你", …)` 再等 202；回来用服务端 `user` 换掉
  （真 id/idx，编号与编辑/删除都认它），失败就撤掉并把文字 `setText` 还回输入框 —— 绝不留下假装发过的气泡。
  ② **切会话不再先拉列表**：`sessionsCache`（`renderSessions` 写、`refreshSessionsBar` 记时间）直接用；
  只有缓存里没有才 `GET /sessions`，之后 10 秒保鲜期外才在后台补一次（不挡这一屏）。
  ③ **窗口取数压到 1 个 RTT**：第一拍并行取 `listSummaries` + `?last=windowLimit` 尾部消息（末条 idx 就是总数），
  再算段；`seededMissingRuns` 只补"种子没盖住的老段"—— 没有摘要横跨窗口时第二拍是空的。
  ⚠ `GET /messages?last=N` 会带出被摘要盖住的消息，这是**故意**的：`buildChatRows` 只画段里的，
  别再加第二份"哪些该显示"的过滤。
  ④ **共享模型目录缓存**：聊天、设置和工作流同用 `/models` 快照，普通读取缓存 30 秒。渠道、模型或模型规则写成功立即使缓存失效；旧请求归来时由新配置对应的结果接替。
  ⑤ **编辑消息先本地生效**：`PATCH` 回执带回新消息，`onMessageEdited` 先换那一行正文，再
  `reloadWindowKeepingScroll()` 对账（摘要 dirty / 区间可能变）；滚动位置保住。
  ⑥ **回看缓存**（2026-11-05 用户定：「切换不同对话时，最好也预留缓存吧」）：`utils/windowcache.ts` 的
  `rememberWindow` / `recallWindow` / `forgetWindow` 管一个 `Map<sessionId, {rows, segments, windowFrom}>`
  （LRU、上限 8）。`loadWindow` 成功后写、`loadMore` 扩窗后也写；`enterSession` 命中就**先画出来、
  不挂骨架**，等 `status` 说空闲再 `reloadWindowKeepingScroll({ onlyIfUnchanged: true })` 后台对账。
  存/取都拷贝（切走后的乐观消息不会改脏缓存）；对账落屏前比 `localRev` / `pendingSends`：期间发送/编辑/删除/压缩过，或有发送还没等到 202
  ⇒ 这一发作废，绝不拿旧快照覆盖刚画上去的字。回合在跑时（status= pending/streaming）不做对账，
  交给轮询收尾自己重拉。删会话时 `forgetWindow`。
  ⑦ **上下文环在切会话时先清空**（`setContext(null)`）：1s+ 下旧会话的占比会挂满一个 RTT，
  看起来像新会话的账 —— 那是"旧数据住在新语境里"。
  ⑧ **意图预取**（2026-11-05）：`SessionBar` 的行上 —— 桌面 `pointerenter` **停 140ms** 才算想点它
  （扫过列表不发）、键盘 `focusin` / 触屏 `touchstart` 立即 `emit("prefetch", id)`。
  App 的 `prefetchSession` 只把窗口取进 `windowCache`（**不动界面**、不抢当前会话轮询），
  并发上限 **3**、同一条 30 秒内不重复取。`fetchWindow` 的尾部那一屏做**单飞**（`tailInflight`）：
  悬停后马上点下去，两边拿同一个 Promise，不会发两遍。
  ⑨ **开屏并行**（2026-11-05）：boot 的 `/health` 探测与首批 `getChat` + `listSessions` **同时发**，
  warm 用 `apiBaseCandidates()[0]`（不是 `apiBase()` —— 单容器里它默认的 :8787 对外不可达）；
  只有 `winner === firstBase` 才吃 warm，否则丢掉现拉。
  ⑩ **弱网兜底**（2026-11-05）：`call` 对 GET 加 **20s 超时**（`AbortSignal.timeout`）+ 网络层失败
  **重试一次**（超时不重试，那等于把等待翻倍）；POST 等可能打上游长活的方法不套这个上限
  （刷新模型/导入本来就慢，20 秒会把正常请求剪断）。`probeHealth` 自带 **8s** 超时 ——
  黑洞地址不能把启动按住。
  ⚠ 契约测试钉着这些顺序（`高延迟：发送先上屏…` 那条），改回"先 await 再画"会红。
- **前台远端等待**：`RequestLoading.vue` 供缺数据的可见区域使用，操作按钮用 Vuetify 的 `loading`，侧栏会话操作复用行内状态环。会话设置并行读取会话、模型与智能体；数据未齐或读取失败时不显示可编辑表单。轮询和预取不增设遮罩；减少动态效果时保留静态提示。
  消息操作、摘要卡与压缩树的 Vuetify 图标按钮让内容槽占满按钮内框，图标大小按按钮而非内层素材的固有尺寸计算。图标放在内容槽内，加载指示器才能正常显示。
- **设置**：左栏底部的账户入口右侧提供「齿轮图标 + 设置」按钮，使用主题容器色背景和圆角，桌面与触屏沿用侧栏控件高度。目录按「常用设置 / 对话与模型 / 数据与维护」分组，搜索直接定位具体控件。渠道与智能体从目录进入；工作流跳转仍可直达当前智能体。外观、输入与消息渲染由 `AppearancePane.vue` 分页；缩放要显式保存，其余按控件回写。
  **更新面板**（`UpdatePane.vue`，2026-11-20 压成两块简洁版式）：左边「版本」（本地 / GitHub 最新 /
  自动更新 / 拉取并重启），右边「前端缓存（PWA）」；**关于 MicroChat** 独立收底
  （项目一句话 + 作者 Zincles / DeepSeekV4.1Flash + GitHub 链接）。
  **左上角品牌头可点击**（2026-11-11 用户定）：点它直接 `openManage('update')`；完整设置目录里
  也有「关于与更新」入口；其中的品牌图标使用按钮可用内框，不改全局图标尺寸。
  **PWA / 已安装应用**：显示当前页面构建时间（`__BUILD_ID__`）、服务器最新（`GET /build.json`，`cache: no-store`）与 Service Worker 状态；「检查 PWA 更新」调用 `registration.update()`；自动刷新异常时仍可手动「强制重新加载」（注销 SW + 清 Cache Storage + reload，先确认）。
  另提供「安装到此设备」入口（浏览器提供安装事件时）与 HTTPS / Chrome 菜单指引；移除 Service Worker 或安装入口前必须先更新契约与真机验收。
  后端：上「当前本地版本」（提交 / 分支 / 标题 / 完整 hash / 脏工作区），下「GitHub 最新版本」（远端 short/full + `remote_relation` 人话：已是最新 / 本地领先 N（未推送）/ 远端有新提交 N / 已分叉）。**分叉时主按钮自动切成「变基并重启」**（走 `/update/rebase`；默认 `/update/pull` 仍只 `--ff-only`，不会偷改历史）。
  `GET /update` 的 `git ls-remote` 有 6s 超时；读不到只填 `remote_error`，不影响本地区块。
  面板里有 **「自动更新（每 5 分钟）」开关**（`prefs.json` 的 `update_auto_check`，默认开）与独立的 **「自动变基」开关**（`update_auto_rebase`，默认关）：远端确认落后时，工作区干净、容器可重启且任务看板空闲才自动拉取；已确认分叉只有开启自动变基后才自动变基。浅克隆先补齐目标分支历史；仍无法证明关系时按未知处理，不自动变基。运行中的 Task 或队列未全部结束时暂缓更新，任务结束后立即重查并继续。工作区有未提交改动或不支持自动重启时只提示手动处理。
  品牌与工作流的直达路径通过 `only` 进入，对应页面不跑目录滑入；从目录选子页仍保留过渡。
  **酒馆**（2026-11-06 用户定）：专门放 SillyTavern 预设 / 角色卡 / 聊天记录的导入与转换。
  预设、角色卡与聊天记录三条路都已接通；原本在「会话管理」里的 ST 导入卡已整块搬到这里
  （会话管理只留 MicroChat JSON 导入）。
  **角色卡导入**（2026-12-15）：`POST /tavern/character-cards/preview` 只读解析 PNG / JSON，
  面板先展示名称、头像、系统提示词、开场白与忽略项警告；确认后用现有 `POST /agents` 建智能体，
  PNG 卡片自带的图由前端裁成 256px 方形 WebP 作为头像。JSON 卡片没有二进制头像，按名称首字显示。
  映射：`name` → 名称；`first_mes` / `first_message` → 首条开场白；`alternate_greetings` →
  备用开场白列表；`description` / `personality` / `scenario` / `mes_example` / `system_prompt` /
  `post_history_instructions` → 带中文小标题的系统提示词；`creator_notes`（旧卡 `creatorcomment`）或 `tags` → 描述。
  草稿态可以切换候选开场白，选择通过 `greeting_index` 同时传给草稿预演和真发。
  `group_only_greetings` / `character_book` / `assets` 首版不导入，在预览里逐条列出，不静默丢。
  原始 JSON 存档每行有 **解析与导入**（2026-11-11 用户定：把「解析预览」「提取」「查看」合并成一个弹窗）：
  - **有效内容**：`GET /tavern/presets/{id}/effective` 按 prompt_order 执行 setvar/getvar/trim/注释，
    丢掉空结果，展示真正留下的 entries / 变量 / 未解析宏；条目默认折叠，正文只在展开时挂进 DOM
    （有效内容常是整份几千字提示词，远程实例不能一次铺满）。「导入为片段」在条目标题右侧；
    导入带 `preset_id` + 文件名快照；带 `{{…}}` 动态宏的条目不导 —— 段是静态文本。
  - **解析预览**：`GET /tavern/presets/{id}/preview`，按 `prompt_order` 标出 relative/absolute、
    depth/order、跳过原因和未知宏；**只算不动**（不建 Agent、不写库、不执行 ST 变量）。
  - **原始 JSON**：只读树（`JsonNode`），按需下载 → 去 BOM → `JSON.parse`，根展开、子节点按需展开；
    1.5MB 预设不一次铺满 DOM。后两个 tab 都按需加载，不抢默认的第一屏。
  **真正使用**不走“导入成 Agent”：在 Agent 编辑器的「提示词方案」里选这份原始预设（`preset_id`），
  运行时现读现提取（`tavern.Extract`）；预设原件是唯一来源，不复制 54 条 entries。
  **删预设时**：若存在从它导入的片段，先问是否一并删除（`?segments=delete` / `?segments=keep`）；
  被 Agent 引用的片段拒绝一并删。
- 智能体列表五列：**名称 / 标识 / 类型 / 描述 / 是否默认**；类型是从当前配置派生的
  （酒馆预设 / 提示词计划 / 基础提示词），不是手填字段；描述是纯展示，不参与提示词。
  「设为默认」是新会话偏好。「内置助手」面板可启用、隐藏和复制随应用发布的两位助手；隐藏后从新选择中移除，已有会话保留原助手。
  **新建**是菜单二选一：传统智能体 / FlowAgent；FlowAgent 暂时只打开**「流程 / 基本」**
  （流程是最左、也是默认页；起标题/压缩等能力页签对 FlowAgent 关闭，高级能力暂不参与；
  传统 Agent 仍是「基本 / 系统提示词 / 能力」）。
  「流程」是 Vue Flow 画布；画布左上角是「添加节点」，右上角是测试 / 调试 / 节点 / 文本 / 全屏开关；
  右侧是可开合的**节点与连接**侧栏（PS 图层式，浮在画布上、不挤画布），
  侧栏第二个 tab 是**纯文本视图**（节点 id/类型/坐标/高度 + 每个端口去向，随图实时更新）；
  底部是可开合的**测试 / 调试**栏（同样浮在画布上）。
  连线层 `z-index:8` 在节点层 `2` 之上（边只做视觉、`pointer-events:none`，不会抢节点/端口的点击）。
  输入 / 纯文本 / 历史数据 / 调用 LLM / 裁剪 messages / 拼接 messages / 拼装 messages /
  拼接和复制 / JEV 判断 / 调试打印 / 输出。
  LLM 与拼装 messages 节点内是 Prompt 列表（`FlowPortRow`：标签 + role + 左侧输入孔 + 手写正文）；
  **节点结构先登记在 `utils/flowSpecs.ts` 的 `FLOW_NODE_SPECS`**（label / badge / hint / category / defaults / inputs / outputs）：
  `FlowNode.vue` 的显示元信息、`FlowEditor` 的添加菜单与默认 data、`flow.ts` 的端口类型都从这里读；
  新增节点不允许只往模板/switch 里堆代码，必须先有 spec；运行时行为在 `flowNodeRunners` 里登记，执行器只调度。
  每个 LLM 节点带 `max_retry`（缺省 3，**首次失败后再试几次**）；重试耗尽仍失败 ⇒ 整次 FlowAgent 失败，不产出半条回复。
  **纯文本节点**：没有输入，只有一个 string 输出；`data.text` 就是它吐出的常量，可接给 Prompt / join / `output.user` 等任意 string 端口。
  **JEV 判断节点**（`judge`）：左侧接一个 `state` 字符串，节点里填 systemone 渠道、决策模型、`questions` JSON、答案类型（string / bool / number / choice）和可选 `answer_key`；输出是 answers JSON（或指定 key 的值）。它不生成文本，也不自动改世界状态。
  **数据流执行**（2026-11-12）：执行器不再无条件遍历所有节点，而是工作队列 ——
  节点只在自己**已连接**的输入都收到值后才运行；未连接的输入端口视为“不需要”，不会阻塞
  （例如 `output.user` 不接线就不覆写用户输入）。没有任何输入节点的节点（input / text / history）立即就绪。
  节点状态是 `等待 / 进行 / 完成`，通过 Flow trace 的 `node_states` 实时送到工作流面板。
  端口按类型着色：string 蓝 / messages 橙 / bool 绿 / number 紫 / choice 粉；
  LLM 节点可选 `enabled` bool 输入（false ⇒ 跳过该节点，不调模型）。
  **输出节点有三个输入端口**：`text`（助手正文）/ `reasoning`（思考）/ `user`（**写入历史的用户消息**）。
  `user` 接上游（例如把润色后的文本接进来），这一轮图跑完后用它覆盖刚落的用户消息，再写 assistant；
  **Accept 与 Resend 都覆盖**（Resend 改的是“最后一条被回答的 user”，不是新回复的 id）；
  没接 / 空串 ⇒ 保持原文。TestFlow 同样把 `user` 回报给编辑器。
  **FlowAgent 现在会出现在会话的助手切换器、会话设置、默认助手和命令面板里**；
  它的聊天运行时第一版只保证「发一条消息得到一条 assistant」，流式/工具/专用上下文预览仍待接线。
- **设置目录**：五类在 `SettingsHome.vue` 单列排列，点条目直接进入。**用户配置**（对话、渠道与模型规则、智能体、提示词片段）；**外观**（外观与输入）；**数据**（会话与 MicroChat 导入导出）；**服务器**（安全、性能、关于与更新）；**外部**（酒馆、Runner）。「对话」合并新会话默认、上下文与压缩、生成与标题；「外观与输入」合并主题/字体/背景、输入与发送、消息渲染。
  Runner 页说明工作机连接方式，在线设备信息从「项目」左栏展开查看。
  顶层目录和子页不是页签：按需挂载，隐藏时保留查询与编辑草稿；只有 `.settings-body` 滚动，避免搜索定位污染内层窗格的滚动位置。渠道与智能体内部的真实页签仍用 Vuetify。
  设置页的 Vuetify 文本框可垂直调整高度；Flow 画布里的字段不参与，避免拖动文本框意外改变节点布局。每个设置仍按原有保存按钮或自动保存逻辑写回配置。
  「会话设置」仍是紧凑对话框（560px、高随内容）；Esc 一次只关一层。Agent 编辑器仍用独立页签（基本 / 系统提示词 / 每个能力一页），保存行在页签外；会话管理、删除确认、Markdown 类型清单等行为不变。
- **渠道管理**：列表支持组合搜索与范围筛选（全部渠道、已启用、已停用、模型选择器中隐藏）。按模型搜索时，各渠道显示首个匹配名称或标识和匹配数，点击可带着搜索词打开该渠道的模型配置。渠道行打开连接设置，「更多」可查看全部模型或删除渠道。筛选自动展开命中组，清除后恢复原展开状态。新建先选预设，常用托管服务只填密钥，重复添加时自动避开已有标识。渠道标识、别名、开关和导入限制在高级设置中。模型配置页的搜索与能力筛选只影响当前列表。
  「获取模型列表」在上游页按当前渠道的模型 ID 对照本次发现结果，列出预计新增、保留和移除的模型。修改连接或筛选条件会清除预览，保存时重新向上游取数。
- **渠道详情里的模型清单**（2026-11-02 用户定：「具体某个模型的界面里，应该能看到当前这个渠道导入的模型的列表」）：
  `ProviderEditor` 底部「模型（N）」表 —— 家族图标 + 模型名 + 上游 id / `matched_rules` + 上下文；数据直接取 `GET /providers` 的 `models`，
  保存并刷新后用回执里的 `models` 更新（`models` 是唯一状态，数量由它派生）。条目多，表在 `.provider-models` 里内部滚动。
  **2026-11-07**：渠道页本身分「渠道列表」/「全局模型规则」两个 tab（全局规则与渠道列表同级，
  不塞进单个渠道的详情；`ModelRulesEditor.vue` 用**结构化编辑器**直接读写
  `GET/PUT /config/model-rules`，不让人裸改 JSON）。
  渠道详情再分「上游」/「模型配置」两个 tab —— 上游是服务商/端点/密钥/筛选器/并发，
  模型配置是模型清单 + **当前渠道自己的 `model_define_rules`** 结构化编辑器（跟着「保存渠道」
  落进 `providers.json`；后端的校验挡住坏规则）。图标资源本地托管在
  `src/frontend/public/model-icons/*.svg`（models.dev 的 provider logo；`ModelIcon.vue` 用 CSS mask
  + 品牌色（`--model-icon-color`），PWA 的 svg glob 会预缓存）。每行「编辑」打开 `ModelEditor.vue`，
  改该模型自己的**用户列**（显示名 / 上下文覆盖 / JSON 参数）——
  规则（`model_define_rules`）是家族默认，这里是对单个 `(provider, upstream_id)` 的精确覆盖。
  规则编辑器支持匹配协议（`match_protocol`）与**分别追加服务端 / 本地工具**（`server_tools` / `local_tools`）；
  全局规则页分两段：**系统内置规则**（只读，开关启停，不显示编辑/删除/排序）与**用户规则**（可编辑）。
  内建 grok/GPT/Gemini 的搜索规则、DeepSeek 本地工具都在内置段里；用户规则在内置之后应用，可覆盖字段。
  空态说清「保存并刷新后会出现在这里」。
- **设置保存范围**：对话页分节保存。新会话默认仅提交用户已修改的字段，默认智能体随共享目录更新。保存上下文或生成前读最新聊天配置，保留另一分节的已保存值。
- **设置布局与主题分开**：目录、管理列表和常用表单采用 Miuix 式分组，标题在外，组内共用大圆角底面，不逐行投影、不嵌套卡片。「界面风格」和「颜色模式」各自保存；侧栏昼夜键只切颜色模式。两种风格共用组件与布局，目录和常规子页仍共用 760px 阅读列；窄屏长输入换行，开关在行尾。专用编辑器、表格与 Flow 画布保留各自布局和 Vuetify 页签。
  「输入与发送」保留发送方式（`enter` / `shift-enter` / `ctrl-enter` / `alt-enter` / `button`）、输入时预览和命令菜单。修饰键模式只响应选中的单键组合，其余修饰键组合继续换行；已有 `shift-enter` 偏好保持兼容。开关使用 `:model-value` 加更新处理器，先更新值再保存；不要把 `v-model` 与读取旧值的保存监听叠在同一事件上。
- **设置移动端**：酒馆等需要逐列比较的表格在 ≤700px 变成一行一卡，用 `data-label` 显示字段名。提示词片段库改用与智能体管理一致的列表，长名称换行、正文最多两行，来源及引用者在正文下，行尾复制不占独立列；手机和桌面不维护两套布局。设置目录仍用同一套单列列表。
  **文案一律说人话**（2026-11-02 用户「审计设计界面里有哪些不说人话的部分」）：可见标签不再用 `Agent` / `vendor` / `protocol` / `载荷` / `卡带` / `提示词段` 这类内部词 ——
  `Agent → 智能体`、`发送键 → 发送方式`、`预演载荷 → 输入时预览`、`提示词段 → 提示词片段`、`卡带 → 智能体文件`、`首段对话 → 开场白`、`句首贴状态 → 在消息开头附上当前状态`、`走哪家/说什么话 → 服务商/接口类型`。
  内部 id（渠道标识、片段名称）仍可在编辑器里看到（手改配置要对得上号），但只放在输入框/表格里，不写进说明文；`token` 只在“上下文长度”一处保留并加括号解释。
- **渠道管理页（2026-11-02 用户「这都是啥啊」）**：列表从 7 列收成 **渠道 / 服务商 / 模型 / 密钥** ——
  「走哪家 / 说什么话 / 筛选器」三个黑话列删掉：协议只在编辑器里改（有中文名 + 一句人话），
  筛选器并进「模型」那格（非空时一个「筛选」小标 + title 写明规则）。
  编辑器按钮从「保存 / 刷新模型 / 刷路由」收成 **「保存并刷新」+「测试连通性」**：
  保存后总是重拉一次模型；测试走 `POST /providers/{id}/test`，只拉 `/models`、不落库、可带未保存的表单值
  （API Key 留空 = 用已存的），返回 200 + `ok:false` 表示连不上（不是接口挂了）。「清密钥」保留为小号文字按钮。
  编辑器另有 **「在模型选择器中隐藏」** 开关（`hidden_in_picker`）：隐藏后模型不再进 `/models`，但设置里的渠道/模型表和策略组候选仍可见；策略组候选编辑器用 `/models?include_hidden=1` 读取隐藏模型。
- **开机回到上次的会话**（2026-10-11 用户定）：刷新 / 被安卓丢弃后重载 ⇒ **进回"上次在看的那条会话"**（`mc_last_session`，住 localStorage —— 纯本地偏好，与 cookie / 服务端无关），不再是一张空草稿；取不到（删了 / 换人登录 / 别的设备）⇒ 回落草稿（不猜、不串人）。人在草稿 ⇒ 该键清空，开机也回草稿。
- **背景图**：自定义图片由服务器存入 `data/prefs/background.bin`，偏好登记在 `prefs.json`；改图即时上传和生效，随服务器数据备份，不在浏览器 `localStorage` 保存图片副本。
- 交互照 Pi：CJK 宽度对齐 / markdown 渲染（marked + KaTeX）。**渲染口径**（`utils/markdown.ts`，2026-10-11）：
  数学定界符同时认 `$$…$$`、`\[…\]`（DeepSeek 系模型默认写后者；二者都走 displayMode），
  行内 `$…$` / `\(…\)`；`\boxed{…}` 是 KaTeX 原生命令（原生细框），不是外层 CSS 卡片。
  **不能换行的内容用满整列**（2026-10-15：`装 .katex-display / pre 的消息` `:has` 抬到 100% —— 此前被气泡的 70%/80% 上限按住，公式在列里放得下却出横滚 ✗；真比整列宽的仍横滚，那是兜底）；
  `**粗**` / `*斜*`（`_斜_` 同）/ **`__下划线__` ⇒ `<u>`**（marked 默认当 bold —— RP 模型惯用 `__` 表下划线，
  行内扩展改掉它，**代码段里不转换**：`` `__init__` `` 原样）/ 行内码 / `~~删~~` / 引述块 `> OOC`。
  ⚠ 转义先行**只转 `&` 与 `<`**：`>` 必须留着——行首的它就是引述块记号（从前连 `>` 一起转，引述块从来没渲染过）。
  ⚠ **抽数学定界符前先保护代码**（2026-11-03 用户报的"红块"）：模型会在正文写「用 `$$` 包裹」——
  反引号里的 `$$` 不是公式开头；不先遮住它，后面所有 `$$` 配对整体错位，最后一大段正文被当成一条畸形公式，
  KaTeX 用 `.katex-error` 把整段涂红。行内 `$…$` 的**闭合 `$` 后面允许紧跟中文标点**（`$u(x)\to 0$，` / `$A-B$）`），
  旧规则要求后面是空白，于是中文句子里一路吞到下一个 `$`。两条都有契约测试。

## 踩过的坑（都是实测出来的，改代码前扫一眼）

- **删掉一个声明，就别只用"我记得"去清引用** ✗（2026-10-29 白屏事故）：删右栏时删了 `mqlRight` 的声明，
  却漏了底部 `onMounted`/`onUnmounted` 里两处 `mqlRight?.addEventListener(...)` ——
  **构建通过、94 条契约全绿**，浏览器一打开 `ReferenceError`、整页白。
  JS 里"用了没声明的名字"是**运行时**才报的：静态检查不管、字面匹配也搜不到（要搜的正是"它还在"）。
  两条防线（互补，别删任何一个）：
  ① `test/ssr-smoke.test.ts` —— 实际 SSR 渲染 App，检查模块顶层与 `setup()`；
  ② 应用契约里的退休名称清单，以及真实浏览器的挂载与导航验证。
  ⚠ ①**盖不到** `onMounted`/`onUnmounted`/`watch` 回调（SSR 不执行挂载钩子），而那次错的正是这一档；
  ⚠ ②靠人记得往清单里加名字 —— 删声明时顺手加，漏了就等于没查。
  流程上还有一条最便宜的：删完声明**立刻 `grep` 那个名字**（我这次 grep 了 `rightHidden`/`narrowRight`/
  `payload-bar`，唯独没 grep `mqlRight` 本身）。

- **启动时刷模型列表：只许有一份实现、且必须放后台** ✗：HTTP / 启动 / `-debug` 三处走的都是
  `registry.RefreshOne`；启动那条路整批塞进一个 goroutine（**别**在 `main` 里同步跑 —— 上游慢一秒，
  界面就晚一秒可用），逐渠道**各自挂号** Task、**失败只 log**。刷新**只写发现列**
  （`display_name` / `params` / `context_override` / `tokenizer` 一个字都不许动）。
- **不设总超时 = 上游卡住、界面转一辈子**：超时写在 `providers.json` 的 `timeouts`（缺省 connect 15s / total 300s）。
  自动起标题和手动异步压缩各自的超时见「与上游通信」。
- **`db.Exec("PRAGMA …")` 只管当时那一条连接** ✗：连接池后来新开的连接就漏了 —— `foreign_keys` 漏掉 = 级联**静默失效**（`ON DELETE CASCADE` 不生效，还回 204）；
  另外 SQLite 的 `busy_timeout` 默认是 **0** ⇒ 两个进程同时开同一个库（服务在跑 + 一个 `./bin/microchat -debug <op>`）会当场回
  `database is locked (5) (SQLITE_BUSY)`，而"打开库"这一步就要拿一下写锁。两条都挂到 DSN 上（`?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)`）——**每建一条连接生效一次**，池子怎么开都带得上。
- **删消息只删后缀 ⇒ 不留洞**：所以不需要"退 leaf"这套东西（树那会儿要算"退到还活着的最新兄弟"，很绕且踩过）。
  想保住后面的内容 ⇒ **先 Copy 一条会话**再在原会话上删（线性会话里这是唯一的"从这里重新开始"）。
- **配置文件里没有注释**：程序整体重写，JSONC 会给人"写了也会丢"的假象。严格 JSON，写坏了报 `Expecting property name…`。
- **手写配置里 `bool` 的零值会撒谎**：`abilities` 的 `enabled` 若声明成 `bool`，"只填了 `provider`、没写 `enabled`"会**静默变成"关掉"**（Go 的零值就是 `false`）——
  而这一格的口径是"**缺字段 = 默认全开**" ⇒ 类型必须是 `*bool`（`nil` = 没写）。同一个坑在"三态"字段上一再出现（`session_header` / `reasoning_field` 也是 `*string`：空串与"没写"是两件事）。
- **composable 捕获对象引用后别再把它整体重新赋值**（2026-11-08 草稿变 dummy）：`useModelsAgents` 在创建时拿到
  `draftPrefs` 的对象引用；`startDraft` 里 `draftPrefs = {...}` 换了对象，composable 的 `applyModelValue`
  仍在改旧对象，而 `sendFromDraft` 读新对象 ⇒ 草稿里选的模型建会话时退回 defaults。改对象内容用
  `Object.assign(draftPrefs, …)`，不要换引用。
- **`*bool` 的默认值不能共用同一个局部变量**（2026-11-02 实测，设置页"开关点不动"的根因）：`DefaultPrefs` 从前写 `on := true; off := false`，再让 `Preview` / `ChromeHide` 都 `&on`、`CommandMenu` / `PayloadViz` / `BarLeftHidden` 都 `&off`。JSON 解码 `command_menu:true` 会把那个共享的 `off` 改成 true，下一行 `payload_viz:false` 又把它改回来 —— **最终值取决于字段在 JSON 里的顺序**，表现是界面拨了、服务端没变、刷新又回去。每格各写 `new(true)` / `new(false)`（Go 1.26），并有用混合值的 round-trip 测试（`config/prefs_test.go`）。
- **异步内容加载会让滚动条槽突然出现，经典滚动条会挤窄整块内容**：文档本身锁死不滚，真正的滚动口是 `#messages-vue` / `#session-list` / `.settings-body` / 上下文 pane 等内部容器。对这些长期布局滚动口用 `scrollbar-gutter: stable`；消息列桌面用 `stable both-edges` 保持阅读列居中，窄屏 overlay scrollbar 可恢复 `auto`。**不要全局套到所有 `overflow:auto`**：临时浮层、代码块、嵌套滚动区会无谓留空。
- **` overscroll-behavior: contain` 挂在"滚不动的自己"身上 = 断链炸弹** ✗（2026-10-17 实测，用户报"状态面板触屏和滚轮都滚不动"）：右栏原来是**栏自己滚**，而三个面板又各自 `overflow-y: auto` + `contain`，面板没有高度约束 ⇒ 它永远滚不动；`contain` 又只认"滚动者"⇒ 手势/滚轮滚到它就**不再往父级链** ⇒ 什么都不滚（载荷 tab 侥幸没事：它的 `<pre>` 没写 `contain`，链得到父级 ✓ —— 所以症状是"只有状态/压缩两栏死"）。
  **修法照左栏来**：栏改 `flex column; overflow: hidden`（自己不再滚），tabs `flex: none`（常驻），三个面板 `flex: 1 1 auto; min-height: 0; overflow-y: auto; overscroll-behavior: contain` —— **`contain` 只该写在"真的是那个滚动者"的元素上** ✓。
  （排查法：`elementFromPoint` 看链、看每个挂 `contain` 的元素 `scrollHeight > clientHeight` 是不是成立 ✓；⚠ 用合成触摸测时先确认**面板没被手势滑关**、触摸点落在视口内 —— 这两条能把"量不出"误判成"修不好"，都踩过。）
- **移动端"页面还能延展/往上滑不完"**（2026-10-10 真机症状）：`translateY(vv.offsetTop)` 与**文档可滚**是一对正反馈 —— 页面一滚，offsetTop 变大 → 再平移 → transform 又撑大可滚动区域 → 越滚越"延展"。解法：**文档锁死**（`html, body { height: 100%; overflow: hidden; overscroll-behavior: none }`），滚动只发生在内部容器（#messages-vue / #payload-bar / .settings-body / .modal-shell-body / .palette / #session-list …），每个内部滚动容器再各挂 `overscroll-behavior: contain` 断掉滚动链与回弹。
- **连通性探针少一道闸就会"假连通"**（实测）：裸地址（没协议）会被 `fetch` 当**相对路径** ⇒ 撞上 vite 的 SPA 回退拿 200 HTML ⇒ 死地址也能"检查通过"；"随便一个 web 服务"回 200 同理。两道闸缺一不可：地址先 `normalizeApiBase`、回体必须是 JSON 且 `status == "ok"`。
- **flex 列里的卡片不许给 `overflow: hidden` 就完事**：`overflow: hidden`（圆角要它）会让 flex 项的**自动最小高度失效** ⇒ 不加 `flex-shrink: 0`，卡片会被压得比内容矮（展开的摘要原文被裁掉一截、还会把同列的别的卡一起压扁 —— 2026-10-10 在摘要卡上实测）。
- **批量改代码时逐文件落盘**：把 `write` 放在脚本末尾，中途任何断言失败都会让整批改动一起丢。
- **vite dev server 的 transform 缓存会发旧货**：文件已改、浏览器却报旧代码的错（实测：AgentEditor 磁盘上是 `sharedApi()`，5173 端口吐的还是 `createApi` 的混合体；`?t=` 时间戳照给但内容是旧的）。症状 = "代码明明改了怎么还报旧的 ReferenceError"。**处理：`find src -exec touch {} +` 敲一遍 mtime**（或重启 vite），再 curl 一下 `http://127.0.0.1:5173/src/…` 核对吐出来的字节 —— 别怀疑自己刚写的代码。
- **Go 的 `encoding/json` 默认把 `<` `>` `&` 转义成 `\u003c`**（本项目满地 LaTeX）⇒ 关掉 `SetEscapeHTML`；它的 `Encoder.Encode` 还会补一个 `\n` ⇒ 写字节断言时记得它。
- **纯结构之间手搓转换 = 字段静默丢失**：`config.Provider` → `providers.Provider` 字段名一样、类型不同，
  各处手搓字面量时漏一个字段就是静默失效（真发生过：`identity` 声明了却从没被转过去 ⇒ 配置里写 `"identity":"pi"` 被无声忽略）。
  **规矩**：这种转换只许有**一个**函数（`providers.FromConfig`），并配一条"每个字段都要活到请求上"的回归测试。
- **`r.PathValue("x")` 名字不匹配是静默空串** ✗：改了路由里的通配名（`{id}` → `{session_id}`）而忘了改 handler ✓，
  会**编译过、测试过、还回 200** ✓ 只是拿着空 id 去查（→ 404 或**串到别的会话** ✗✗）。改完**必须逐条真发请求验** ✓。
- **Go 的包名会被参数名遮蔽**（`func f(model string)` 里的 `model` 盖住 `model` 包）；**`sync.Mutex` 不可重入**（持锁的方法里别再调公开方法）。
- **正则改源码要小心字面量 `\n`**：源码里 `\n` 是两个字符，`\b`/lookbehind 都会失灵，贪吃匹配会把整行切坏。

## 本机环境

- 搜索：`tavily` MCP（`mcp__tavily_*`，配置在 `~/.omp/agent/mcp.json`）——直连的几家搜索引擎常被反爬挡掉，优先用它。
- Vuetify 文档：`vuetify` MCP（`https://mcp.vuetifyjs.com/mcp`，同一个 `mcp.json`）——组件 API/安装/升级/主题都从它查。
- 真机：SM-X810（Galaxy Tab S9+，2560×1600 横屏），**无线 adb**；可 `adb shell input tap X Y`、`screencap` 截图。

## 本项目的协作习惯

- **完成任务后自动提交并推送**（2026-11-03 用户定自动提交；2026-11-25 补充默认推送）：做完一段有意义的进度 → **交给测试子代理验证并回报** → 用中文「为什么」体提交（正文写验证）→ **直接推送本次提交到当前上游分支**，报告 commit hash。提交只带本次范围；只有用户明确要求暂不推送时才只提交不推送。
- **测试交给子代理**（2026-12-21 用户定）：主线程负责实现与集成；编码完成后把验证任务交给测试子代理，要求它按改动范围跑测试、实跑界面/接口，并回报**具体命令与结果**。主线程核对回报后再提交和向用户汇报；子代理无法执行的检查，主线程补跑并说明原因。
- 提交时只带用户点名的范围（`git commit <文件…>` 只记这些文件；失败的 commit 会把 staged 留在索引里 ⇒ 下次先 `git diff --cached --name-status` 核对）；别把 `config/`、`data/`、大 APK 带进去。
- **部分提交须验证实际发布的源码**：有未选中的工作树改动时，用提交候选的独立副本构建并跑相关契约，避免本机依赖未提交的接线、部署却编译失败。
- 注释、提交信息用**中文**；提交信息写清"**为什么**"，别只写"改了什么"。
- **造了测试数据就按显式 id 清** ✗：别按标题/内容匹配删（会话的自动标题是异步生成的 —— 匹配可能打到用户同名会话头上；实测踩过：按标题 find 首条 = 赌自己的那条标题已生成，别赌）。
- **无头验证的两个测量陷阱**（2026-10-10 实测，一下午的假线索都从这儿来）：① `page.on("console")` **一条都收不到**页面 console —— 别拿"探针没打日志"当证据；② `tab.run` 里的原生 `page.evaluate` 跑在**隔离世界**、`tab.evaluate` 直连才是**主世界** —— expando 探针（`window.__x`）跨世界不可见，读页面里写的探针**必须用 `tab.evaluate`**（写入口用哪个世界，读的时候也得对得上）。
- **模板内联处理器里别用 `Promise`/`window` 这类全局** ✗（2026-10-10 实测，找了很久）：编译器把它们编成 `_ctx.Promise` / `_ctx.window`（组件实例代理上**不存在**）⇒ 点击那一刻当场 TypeError、被 Vue 吞掉，动作**永远不执行且毫无声响**（`@pick="(a,it)=>Promise.resolve(a(it))…"` 让 picker 的**鼠标点击**从写下那天起就是死的 —— 键盘路径绕开它，所以测试一直全绿）。内联处理器只用 setup 能解析的绑定；复杂/异步逻辑挪回 `<script setup>`（如 `onPickAction`）。
- 测试子代理跑 `go -C src/backend test ./...`；**UI 改动必须实跑**（真机或灌事件的无头验证），不要只凭代码断言。
- **改完东西就 `podman compose restart`**（2026-10-17 用户定；2026-11-02 用户再确认：**每次会话完毕**都跑一次，默认动作，别等他问）：容器每次启动都现编译前后端（缺省 ~10–12s 就绪），他刷新 8788 就能看到；只改宿主端的东西（文档、纯纯的脚本）不用重启。容器停着时 `restart` 也会把它拉起来（实测）。
- **后端代码一变就重启后端**：先 `mkdir -p bin && go -C src/backend build -o ../../bin/microchat .`，再重启它（`tmux kill-session -t microchat` 后重起）——不然你验的是旧二进制。自检：`ls -l /proc/<pid>/exe` 带 ` (deleted)` = 跑的是旧货。
- **起服务用 tmux（后台 + 日志落文件）**，别用"受监督进程"那类会一直挂着输出的方式（那样一次工具调用会被进程输出拖住，CLI 卡死）：

  ```bash
  tmux new-session -d -s microchat -c <repo> './script/run_backend.sh'
  ```

  重启 = `ss -ltnp | grep 8787` 拿 PID 精确 `kill`（确认端口空了再起）—— **别用 `tmux kill-session`** ✗：
  它杀不掉 `go run` 起的子进程（孤儿继续占端口 ⇒ 新实例绑不上就退，端口上回答你的是**老二进制** —— 症状就是"新加的路由一直 404"）。
  看日志 = 终端（TUI 删了之后日志不再落 data/microchat.log，直接打 stderr）；**tmux 下崩了没有通知** ⇒ 靠 `pgrep` 与日志。
- **先量再断言**：能实测的就不猜（本项目几乎所有关键结论都来自实测）。
- **重大决策留一句在案**（就写进本文件：结论 + 一句话理由）；**过程与来回不记**（git 里有历史，别把这份撑肿）。
