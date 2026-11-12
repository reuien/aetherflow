# AetherFlow 前端

React + TypeScript + Vite，使用 React Flow 编辑 DAG。需要 Node.js 22.12+（或 Vite 支持的更新版本）。

```sh
cd frontend
npm ci
npm run dev
```

打开 http://127.0.0.1:5173。先在另一个终端启动后端：

```sh
cd backend
go run ./cmd/aetherflow
```

默认代理 `/v1`、`/healthz`、`/readyz` 到 `http://127.0.0.1:8080`。可复制 `.env.example` 为 `.env.local` 修改 `AETHERFLOW_API_TARGET`，然后重启前端。不要在前端配置模型密钥。

```sh
npm run typecheck
npm run build
npm run preview
```

生产部署将 `dist/` 交给静态服务器，并将 API 路径反向代理到 Go 后端。`vite preview` 仅用于本地构建验收。路由使用 URL hash，不要求服务器配置页面回退。

首版包含草稿增删改查、HTTP/LLM 节点拖拽与连线、节点配置、完整定义 JSON 编辑、服务端校验、运行提交/取消、运行历史筛选、实时预览与运行结果、后端恢复计划和服务指标。高级输入声明、恢复策略、节点标识修改可通过定义 JSON 编辑。

草稿更新使用版本条件，执行使用幂等键。SSE 中断后继续轮询；流式文本仅为当前订阅的有界预览，完整结果以服务端运行记录为准。画布坐标仅保存在当前浏览器；后端未启用 PostgreSQL 时，数据只存在进程内存，恢复接口会提示不可用。当前没有用户登录及多租户管理，默认仅绑定本机地址。
