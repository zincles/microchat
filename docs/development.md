# 本地开发

在仓库根目录运行以下脚本。后端默认使用根目录的 `data/`。如果容器正在使用同一份数据，可直接启动前端并通过 Vite 访问容器的 8787 端口。

```bash
./script/run_backend.sh                  # 后端默认监听 127.0.0.1:8787
./script/run_frontend.sh                 # 在另一个终端启动 Vite，默认监听 127.0.0.1:5173
./script/run_runner.sh http://127.0.0.1:8787
```

## 构建与验证

```bash
go -C src/backend test ./...
go -C src/backend generate ./internal/flow
mkdir -p bin
go -C src/backend build -o ../../bin/microchat .
go -C src/runner test ./...
npm --prefix src/frontend run typecheck
npm --prefix src/frontend run build
```

后端和 Runner 各自有独立的 Go 模块。前端首次构建需要先安装依赖，命令和界面约定见 [Web 前端](frontend.md)。容器部署见 [部署与更新](deployment.md)。
