# AetherFlow

[English](README.md) · **简体中文**

[![CI](https://github.com/reuien/aetherflow/actions/workflows/verify.yml/badge.svg)](https://github.com/reuien/aetherflow/actions/workflows/verify.yml)

**AetherFlow 是面向研发人员的 GitHub 项目调研与版本升级分析工作台。** 选择公开仓库，对比版本说明，查看升级建议，再回到引用原文核对依据。内置分析和自定义可视化 DAG 共用同一套 Go 工作流引擎。

[快速开始](#快速开始) · [第一个工作流](#第一个工作流) · [数据存储](#数据存储) · [API](#api) · [部署](#部署)

| 想解决的问题 | 从哪里开始 |
| --- | --- |
| 这个项目解决什么问题，适合用在哪里？ | **开源项目调研**，结合仓库元数据和 README 了解项目定位。 |
| 升级前应该重点回归哪些功能？ | **版本更新分析**，选择目标版本，可选基准版本，再补充项目用法。 |
| 项目资料是否提到了某项能力？ | **项目资料问答**，围绕当前仓库提出具体问题。 |
| 以前研究过的项目有哪些相关经验？ | **知识库**，检索已收录资料和笔记，可限定仓库或单份资料。 |

只有 Tag 时，分析依据是它指向的提交。选择两个版本时，报告对比两端资料，可能遗漏中间版本的变更。做升级决策前，请先核对引用原文。

## 快速开始

准备 Go 1.26、Make、Node.js 24 和 npm。两个终端都从仓库根目录开始。不配置模型密钥、PostgreSQL 或 Redis 也可以编辑和校验工作流。

**终端一 · 启动后端**

```bash
cd backend
make run
```

**终端二 · 启动工作台**

```bash
curl -fsS http://127.0.0.1:18088/readyz
cd frontend
npm ci
AETHERFLOW_API_TARGET=http://127.0.0.1:18088 npm run dev
```

打开[工作台](http://127.0.0.1:5173/#/analysis)。就绪检查应返回 `{"status":"ready"}`。

**为什么要指定端口？** [Makefile](backend/Makefile) 默认在 `18088` 启动后端，并显式开启仅限回环的开发访问。Vite 默认代理到 `8080`。可以把上面的代理地址写进 `frontend/.env.local`，以后直接执行 `npm run dev`。需要热重载时，将 `make run` 换成 `make hot`，需安装 Python 3。

### 试一次仓库分析

1. 在后端环境中设置 `DEEPSEEK_API_KEY` 后重启服务。密钥不要写入前端变量或工作流定义。
2. 在**项目资料分析**中粘贴 `https://github.com/etcd-io/etcd`，选择**版本更新分析**，再选择一个发布版本。
3. 在**分析上下文**补充具体用法，例如“我们使用 Go 客户端和 Watch API，升级前需要回归哪些行为？”然后点击**开始分析**。
4. 打开**执行记录**，检查资料覆盖情况、查看引用原文，或下载 Markdown、PDF、HTML、JSON、DOCX 格式的报告。

可选的 README 抓取重试失败后，工作流仍可利用其他已获取的资料生成局部报告。必要的仓库信息缺失或模型调用失败仍可能导致运行中断。

## 第一个工作流

**无需模型密钥。** 下面的例子会请求 GitHub 公开仓库，提取仓库全名，判断是否匹配，再合并两项结果。保持后端运行，在第三个终端执行。此示例需要能通过 HTTPS 访问 GitHub API。

```bash
curl -sS http://127.0.0.1:18088/v1/runs \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: etcd-repo-check-v1' \
  -d '{
    "workflow": {
      "name": "etcd_review",
      "nodes": [
        {"id":"repo","type":"http","method":"GET","url":"https://api.github.com/repos/etcd-io/etcd"},
        {"id":"name","type":"extract","depends_on":["repo"],"body":{"path":"/body/full_name"}},
        {"id":"check","type":"filter","depends_on":["name"],"body":{"path":"/value","operator":"eq","value":"etcd-io/etcd"}},
        {"id":"summary","type":"merge","depends_on":["name","check"],"body":{"strategy":"summary","paths":{"name":"/value","check":"/matched"}}}
      ]
    },
    "input": {}
  }'
```

首次提交返回 `202 Accepted`。将响应中的 `run.id` 替换到下面的命令中。运行成功后，`outputs.summary` 应包含 `{"name":"etcd-io/etcd","check":true}`。在幂等记录有效期内，重复提交相同请求会返回原运行。需要重新执行时请更换幂等键。

```bash
curl -sS http://127.0.0.1:18088/v1/runs/REPLACE_WITH_RUN_ID
```

也可以打开**工作流 → 新建工作流**，从空白画布开始或按需选择模板。通过右侧面板选择上游字段，或直接编辑定义 JSON，然后保存、校验并运行。

| 节点 | 执行行为 |
| --- | --- |
| `http` | 请求公开 HTTP(S) 地址，返回状态码、过滤后的响应头和正文。 |
| `extract` | 通过 JSON Pointer 读取一个上游节点的输出。开启 `allow_missing` 可容忍字段缺失。 |
| `filter` | 输出 `matched`、`reason` 和 `value`。未命中时，下游节点仍会执行。 |
| `merge` | 按依赖选择字段，支持按节点 ID 汇总、合并对象或拼接列表。 |
| `llm` | 通过 AI 网关调用 DeepSeek，可能产生模型费用。 |

## 数据存储

| 运行方式 | 重启后保留哪些内容 |
| --- | --- |
| `make run`，未配置存储连接 | 浏览器 IndexedDB 保留知识库资料、笔记和本地对话。服务端草稿与运行记录仅存在内存中。 |
| `make sessions` | 通过 Docker Compose 启动 [Redis](backend/compose.sessions.yaml) 和热重载后端。Redis 保存对话和运行快照，草稿持久化仍需 PostgreSQL。 |
| `AETHERFLOW_DATABASE_URL` | PostgreSQL 保存草稿、运行记录和节点检查点。同时配置 Redis 时，执行状态以 PostgreSQL 为准。 |

**运行恢复。** 仅使用 Redis 执行时，每个工作空间只允许一个写入实例。终态快照先写入本地补偿日志，再由 Redis 确认。请将 `AETHERFLOW_REPAIR_DIR` 挂载到持久卷，重启时保持 Redis 地址、库号和工作空间一致。中断的任务可能需要人工核查。PostgreSQL 恢复执行需显式开启，并通过安全重放检查。

**知识库隐私。** 资料检索在浏览器中完成。调用模型回答时，问题与命中片段会发给模型服务商。启用 Redis 对话同步后，引用片段也可能保存在服务端。清除浏览器存储可能导致无法重新访问原对话。

## API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/healthz`、`/readyz`、`/v1/status` | 存活、就绪和当前服务指标 |
| POST / GET | `/v1/workflows` | 创建草稿 / 列出草稿 |
| GET / PUT / DELETE | `/v1/workflows/{id}` | 查看、更新或删除草稿 |
| POST | `/v1/workflows/{id}/validate` | 校验已保存草稿 |
| POST / GET | `/v1/runs` | 提交运行 / 分页查询历史 |
| GET / DELETE | `/v1/runs/{id}` | 查看运行 / 取消运行 |
| GET | `/v1/runs/{id}/events` | 订阅实时 SSE 事件 |
| GET | `/v1/runs/{id}/checkpoints` | 查看节点检查点 |
| GET / POST | `/v1/runs/{id}/resume-plan`、`/v1/runs/{id}/resume` | 查看恢复计划 / 请求恢复 |
| GET / PUT / DELETE | `/v1/sessions/chat/{id}` | 读取、同步或清空 Redis 对话 |

草稿创建和运行提交需要 `Idempotency-Key`。更新和删除草稿需要携带版本，例如 `If-Match: "1"`；版本冲突返回 `412`。历史列表支持 `limit`、`cursor`，运行历史还支持 `status` 和 `workflow` 筛选。

SSE 只推送实时事件。连接断开后，重新查询运行详情确认最终状态。对话请求需提供独立的 `X-Session-Key`，同步时保留服务端返回的版本与代次，避免覆盖较新的记录。

## 部署

**单工作空间，共享访问。** 原生二进制默认要求认证。只有在回环地址下显式设置 `AETHERFLOW_LOCAL_ACCESS=true` 才可免认证。部署时使用至少 32 个字符的随机令牌，下面的命令仅启动后端。

```bash
export AETHERFLOW_API_TOKEN="$(openssl rand -hex 32)"
docker build -t aetherflow-backend ./backend
docker run --rm -p 127.0.0.1:8080:8080 -e AETHERFLOW_API_TOKEN aetherflow-backend
```

通过 TLS 网关验证用户身份，再由网关为 `/v1` 请求注入 `Authorization: Bearer <token>`，包括 SSE。关闭事件流代理缓冲。令牌只放在服务端，禁止写入 Vite 变量。工作空间成员共享草稿与运行记录，首次连接 PostgreSQL 时请确认工作空间绑定。

| 配置 | 默认值与用途 |
| --- | --- |
| `AETHERFLOW_REQUESTS_PER_MINUTE` | 每分钟 600 次请求，按进程限流 |
| `AETHERFLOW_CHAT_DAYS` / `AETHERFLOW_RUN_DAYS` / `AETHERFLOW_IDEMPOTENCY_DAYS` | Redis 对话、已完成运行、幂等记录分别保留 90、30、7 天 |
| `AETHERFLOW_RESUME_EXECUTION_ENABLED` | 默认关闭，仅 PostgreSQL 模式支持恢复执行 |
| `AETHERFLOW_SHUTDOWN_SECONDS` | 优雅关闭总预算 20 秒 |

[完整配置](backend/internal/app/config.go)以环境变量优先。模型地址 `DEEPSEEK_ENDPOINT` 默认要求 HTTPS。普通 HTTP 节点检查解析地址和重定向目标，不自动使用系统代理。

## 开发与验证

从仓库根目录运行。数据库集成测试仅可将 `AETHERFLOW_TEST_DATABASE_URL` 指向可销毁的测试库，测试会删除表。

```bash
(cd backend && go test ./... && go vet ./... && go test -race ./...)
(cd frontend && npm ci && npm run format:check && npm run build)
```

## 许可

当前仓库未附开源许可证。使用、复制或分发前请联系仓库所有者。
