# TODO.md — 下一步做什么

当前先完善聊天。这里只列要做、要验证或要决定的事。工程约定见 [AGENTS.md](https://github.com/zincles/microchat/blob/main/AGENTS.md)，术语见 [DEFINE.md](DEFINE.md)。

## 接下来先做聊天

1. [ ] **对齐待发请求预演与真发。** 普通发送 `chat.Accept` 会先剔除新输入里的 `<state>`，`chat.PreviewWire` 仍将待发原文交给装配，可能把不会存档的变量算进预演。对同一输入比较草稿、已有会话的预演与真实请求；覆盖智能体开场白和空输入续写，确认预演不写库、不调模型、不更新上次真实请求快照。
2. [ ] **梳理输入卡的圆环面板。** 优先让上下文占用和正在运行的任务好找，明确估算与上次实报；保留取消入口以及请求体覆盖、宏的独立页。验证触屏阅读、切页和返回；Flow 会话仍独立看节点模型调用，不套普通上下文数字。

## 待验证：上游协议

- [ ] **补 OpenAI 官方端点的无状态工具续传实测。** 有可用的授权配置后，用隔离会话验证 `store:false` 下的推理项、多次函数调用及按 `call_id` 回填后的最终回复。不用兼容网关或本地模拟结果替代官方实测，记录模型、协议与观察，不记密钥。已有 xAI 验证和本地回归见 [工具调用](reference/tool-calls.md#验证记录)。

## 后续设计，未排期

- **Flow 的摘要输入。** 先定义图怎样显式选摘要与覆盖区间，再实现；旧 `history` 节点继续输出原始历史。
- **能力提示词占位符。** 决定不同能力能取得哪些值（`system_time`、`state_before`、`state_after`、`range`、`blocks`）。白名单单次替换，未知宏原样；不要混进酒馆控制宏。
- **归档与剪枝。** 先解决删原文后怎样还原世界状态、追溯摘要和恢复会话，再讨论导出和事务写入。见 [压缩专题](reference/compact.md#剪枝待定)。
- **Flow 的 JEV 判断。** 先定 Switch 分支、默认分支与失败策略，再用样本校准概率阈值；多角色动作集之后再谈。见 [JEV 设计](reference/jev.md)。
- **消息角色与内嵌思考。** 是否允许 `system` 作为存档消息；对将思考写在正文里的渠道，先定识别、留档和回放口径。

## 后续：项目绑定与本机 Agent 执行

「项目」左栏可按主机、Agent、工作区浏览 OMP／Codex 会话目录。Runner 默认分享 Agent 已记录的工作区，也能在本机限制分享范围。尚不能在网页创建工作区或会话、选模、查看正文或续聊。

- **执行与归属。** 项目绑定一台 Runner 与一个本机批准的目录；客户端按项目 ID 派发，不交任意路径、启动命令或凭据。原生会话与登录在工作机；聊天机只保存经授权回传的可见进度，不读或同步 Agent 的配置目录、密钥和原始诊断日志。工作会话/运行不并入现有聊天 `agents.json` 或进程内 Task。
- **会话正文。** 先验证 OMP `session/load` 和 Codex `thread/read` 的历史展示：原生会话不导入普通会话库；可复用 Markdown 和消息展示组件，不复用普通 `/sessions` 发送协议。Claude Code 和 Pi 按各自适配能力补接。后续运行须支持停止确认与断线按稳定运行 ID 对账，不盲目补派。
- **权限前提。** 公网操作者鉴权、Runner 配对与撤销、本机执行权限分别设计。目录选择不等于沙箱，停止不回滚已改文件。不能挂到现有无鉴权 API；是否做完整多用户注册、角色和租户管理另议。
- **参考，不引入依赖。** [HAPI](https://hapi.run/docs/guide/how-it-works) 的 Hub 拓扑接近；[T3 Code 的远程架构](https://github.com/pingdotgg/t3code/blob/79f1432a17643eb1a9a3fc91709bc85ac40f092d/docs/internals/05_remote.md) 和 [Codex App Server](https://developers.openai.com/codex/app-server) 可参考。未安装或运行 T3 Code。


