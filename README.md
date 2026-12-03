# MicroChat

轻量 SillyTavern 替代，面向角色扮演与长对话。采用 Go 后端、Vue 3 / TypeScript / Vuetify Web 前端与 SQLite 存档；模型生成使用官方 OpenAI Go SDK，支持 Chat Completions 和 Responses 兼容渠道。

> 本项目由 AI 辅助开发，未逐行人工审阅。重要数据请先备份。

## 当前能做什么

- 流式阅读对话，编辑正文或思考，续写已有历史，重摇回复或摘要。支持工具进度、来源和用量明细。
- 在上下文工作区查看请求、世界状态和历史压缩；压缩保留原文。智能体可用提示词片段、SillyTavern 预设或 Flow 图。智能体或片段有更改时，各标签收到失效通知并重新校验；消息或摘要提交后，其他标签按历史版本对账，不打断活动流，也不覆盖仍打开的智能体/片段编辑草稿。
- 复制、导入与导出会话；导入 SillyTavern 聊天记录。导出会话不是完整数据备份。
- 安装为 PWA，换设备继续使用同一服务器。页面和会话均从服务器读取。
- 在左栏「生图」用 OpenAI GPT Image 或 xAI Grok Image 生成单张图片，也可配置兼容渠道。左上选模型，在「工作」输入提示词并选尺寸或画幅、画质。全局「图库」可下载、复用参数或删除历史图片。
- 左栏「项目」可展开查看在线 Runner 的设备名称、操作系统和架构。

## 开始使用

- [部署与更新](docs/deployment.md)
- [连接工作机 Runner](docs/runner.md)
- [本地开发](docs/development.md)
- [完整文档](docs/index.md) · [工程约定](AGENTS.md)

## 许可

AGPL-3.0，见 [LICENSE](LICENSE)。


