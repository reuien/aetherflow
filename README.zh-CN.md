# AetherFlow

[English](README.md) | **简体中文**

面向 AI 工作流的执行平台。AetherFlow 将工作流定义校验并编译为有向无环图（DAG），通过有界调度器执行 HTTP 和模型节点，并提供运行记录、节点检查点和恢复能力。

项目目前处于**开发与验证阶段**。它可以在本地运行，并提供初版可视化工作台；尚未完成公开商用所需的访问控制、多租户、整体部署及真实模型端到端验收。

## 当前可以做什么

- **定义和执行工作流**：解析 JSON/YAML，校验节点与依赖，编译 DAG，按依赖顺序并发执行。
- **连接外部能力**：通过 HTTP 节点调用公网服务，通过 AI Gateway 与当前接入的 DeepSeek 模型执行器调用模型。
- **管理执行过程**：限制并发和队列，支持超时、有限重试、取消、提交幂等键及模型 Token 用量统计。
- **保存与恢复**：可将运行、节点检查点和草稿存入 PostgreSQL；提供恢复计划与受策略约束的恢复执行。
- **使用工作台**：拖拽编辑 DAG、配置节点、保存和校验草稿、执行工作流、查看运行历史与结果。
- **技术变更分析**：输入公开 GitHub 项目和 Release 链接，结合仓库元数据、README 与发布说明生成初步分析。该功能尚未完成真实模型端到端验收。

目前仅注册 **HTTP 和 LLM** 两类执行器。工作流定义中提到的其他节点类型不代表已可在标准部署中执行。

## 系统结构

```text
React / TypeScript 工作台
          │  HTTP + SSE
          ▼
Go API → 工作流服务 → 解析、校验与 DAG 编译
                       │
                       ▼
                有界调度器 / Worker Pool
                    ├─ HTTP 执行器
                    └─ AI Gateway → DeepSeek
                       │
                       ▼
              PostgreSQL（可选）
              运行、节点检查点、草稿
```

核心工作流逻辑通过接口与 HTTP、数据库及模型适配器分离。运行采用单进程执行模型；不要把当前实现描述为分布式工作流平台或 exactly-once 执行。

## 本地快速开始

### 环境要求

- Go **1.26** 或与 `backend/go.mod` 兼容的版本。
- Node.js **20.19+（20.x）或 22.12+**，以及 npm。
- PostgreSQL：可选；不配置时使用内存存储，进程重启后数据丢失。
- DeepSeek API 凭据：仅运行模型节点时需要。健康检查、草稿编辑和 HTTP 工作流不需要模型密钥。

以下命令均从仓库根目录开始，在两个终端分别执行。

### 1. 启动后端

```bash
cd backend
go run ./cmd/aetherflow
```

默认监听 `127.0.0.1:8080`。另开终端检查：

```bash
curl http://127.0.0.1:8080/healthz
curl http://127.0.0.1:8080/readyz
```

`healthz` 表示进程存活；`readyz` 用于判断服务当前能否安全接收工作。如果启动时提示端口已占用，可以先确认现有进程，或使用 `AETHERFLOW_ADDRESS=127.0.0.1:18080 go run ./cmd/aetherflow` 启动在另一个端口，并相应调整前端代理。

### 2. 启动前端

```bash
cd frontend
npm ci
npm run dev
```

浏览器打开 <http://127.0.0.1:5173>。默认将 `/v1`、`/healthz`、`/readyz` 代理到 `http://127.0.0.1:8080`。若后端使用其他地址，在 `frontend/.env.local` 设置 `AETHERFLOW_API_TARGET`，例如：

```dotenv
AETHERFLOW_API_TARGET=http://127.0.0.1:18080
```

修改后重启前端开发服务器。前端依赖安装和构建说明见 [frontend/README.md](frontend/README.md)。

### 3. 使用工作台

1. 打开“工作流”，选择“新建工作流”。
2. 添加或拖动 HTTP、模型节点，并从一个节点右侧的连接点拖到另一个节点左侧，建立依赖。
3. 点击节点填写参数；在未选中节点时编辑工作流名称和说明。高级输入绑定与恢复策略可通过“编辑定义 JSON”配置。
4. 保存后点击“校验”。校验通过后可执行，并在“执行记录”中查看节点状态和结果。

模型节点需要先配置后端模型凭据。草稿更新使用版本检查；若其他位置已修改同一草稿，页面会提示冲突，避免直接覆盖。

### 4. 可选：运行技术变更分析

在工作台打开“技术分析”，输入：

- 一个公开 GitHub 项目的仓库地址；
- 一个公开 GitHub Release 地址，例如 `https://github.com/dbos-inc/dbos-transact-golang/releases/tag/v1.9.0`；
- 组件与项目的关系，以及希望关注的项目背景。

提交后，工作流读取仓库元数据、README 和指定 Release，再由模型生成报告。在运行详情中可查看已获取的资料和报告正文。

当前分析范围**仅限公开 GitHub 仓库元数据、README 和单个 Release**：不读取源码或私有仓库，也不自动爬取普通网页。仓库必须有 README。模型输出是初步分析，应核对原文；目前没有自动验证所有报告事实。GitHub 请求受其 API 限额约束，模型调用会产生用量。

## 配置

后端默认读取 `backend/config/aetherflow.local.yaml`，该文件已被 Git 忽略。配置优先级为：默认值 → 本地 YAML → 环境变量。请勿将真实密钥写入工作流定义、前端配置或仓库。

可通过环境变量配置模型：

```bash
cd backend
export DEEPSEEK_API_KEY='在本机设置你的密钥'
# 如需覆盖默认值：
# export DEEPSEEK_ENDPOINT='模型服务的 Chat Completions 地址'
# export DEEPSEEK_MODEL='模型名称'
go run ./cmd/aetherflow
```

当前标准配置面向 DeepSeek；其他服务即使声明兼容 Chat Completions，也需要验证请求、响应和流式行为。不要将实际密钥粘贴进文档或聊天记录。

配置 PostgreSQL 后，草稿和运行记录可跨进程重启保留，服务启动时会执行数据库迁移：

```bash
cd backend
export AETHERFLOW_DATABASE_URL='postgres://用户名:密码@127.0.0.1:5432/数据库名?sslmode=disable'
go run ./cmd/aetherflow
```

上述连接串仅为格式示例。请根据部署环境设置连接、访问权限和备份。**没有配置数据库时，数据只保存在内存中。**

如需使用本地 YAML，可先创建只允许文件所有者读取的配置：

```bash
mkdir -p backend/config
touch backend/config/aetherflow.local.yaml
chmod 600 backend/config/aetherflow.local.yaml
```

支持的配置字段和默认值以 [backend/internal/app/config.go](backend/internal/app/config.go) 为准。可选的模型配额包括 RPM、TPM、最大输出 Token 和等待时限；这些限制不等于货币费用上限。

## API 概览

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

草稿创建和运行提交需要 `Idempotency-Key`。更新和删除草稿需要携带版本，例如 `If-Match: "1"`；版本冲突返回 `412`。历史列表支持 `limit`、`cursor`，运行历史还支持 `status` 和 `workflow` 筛选。

### API 示例：创建并校验草稿

下面的草稿定义包含一个 HTTP 节点。**创建和校验不会发出外部请求，也不需要模型密钥**：

```bash
curl -X POST http://127.0.0.1:8080/v1/workflows \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: draft-demo-001' \
  -d '{"name":"HTTP 示例","definition":{"name":"http_demo","nodes":[{"id":"fetch","type":"http","method":"GET","url":"https://example.com","timeout":"30s"}]}}'
```

从响应中复制草稿的 `id`，执行校验。有效定义返回 `valid: true`：

```bash
curl -X POST http://127.0.0.1:8080/v1/workflows/替换为草稿ID/validate
```

### API 示例：提交 HTTP 工作流

以下示例调用一个公开 HTTPS 地址，不使用模型。执行需要能访问该地址，且 DNS 解析出的地址必须通过后端的公网限制；在某些代理或受限网络中，即便草稿校验通过，HTTP 调用仍可能失败：

```bash
curl -X POST http://127.0.0.1:8080/v1/runs \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: http-demo-001' \
  -d '{
    "workflow": {
      "name": "http_demo",
      "nodes": [
        {"id": "fetch", "type": "http", "method": "GET", "url": "https://example.com", "timeout": "30s"}
      ]
    },
    "input": {}
  }'
```

首次成功提交返回 `202 Accepted` 和运行对象；用响应中的 `run.id` 查询：

```bash
curl http://127.0.0.1:8080/v1/runs/替换为运行ID
```

同一幂等键重复提交相同内容会返回既有运行；提交不同内容会产生冲突。再次创建一条独立运行时，请换用新的幂等键。

## 恢复、事件与安全边界

- **恢复**：持久化运行可以检查恢复计划。恢复执行默认关闭，启用 `AETHERFLOW_RESUME_EXECUTION_ENABLED=true` 后仍须通过节点执行策略和幂等能力检查；系统不假设外部调用 exactly-once，也不会在启动时自动重放所有外部调用。
- **配额延期**：启用模型配额后，延期信息可以随检查点持久化。当前调度器在运行期间仍会等待计时器；它不是已实现的数据库挂起队列。中断后的安全恢复仍受上述策略和执行时限约束。
- **实时事件**：SSE 文本是当前订阅的临时预览，不持久化或重放。断线后查询运行详情获取权威状态；失败 attempt 的片段不能当作最终结果。
- **网络**：HTTP 节点默认限制回环、私网及其他非公网地址。只有可信工作流确需访问内部服务时才考虑调整后端网络配置。
- **访问控制**：当前 API 没有内置用户认证与 TLS，前端也没有登录和多租户管理。默认只在本机使用；网络部署需要受信任的访问控制和 TLS 终止，不能直接暴露到公网。
- **持久化数据**：运行输入、节点输出和错误可能包含业务信息。请避免在输入或 HTTP 请求头中放入不应持久化的密钥，并根据部署要求管理数据访问与备份。

## Docker 与部署状态

仓库提供的是**后端镜像**：

```bash
docker build -t aetherflow-backend ./backend
docker run --rm -p 8080:8080 aetherflow-backend
```

镜像以非 root 用户运行。传入模型或数据库配置时，请使用部署环境的密钥管理方式；不应将密钥打入镜像。当前 Docker 配置不包含前端或数据库编排；前端需要单独构建并由静态服务器提供，同时将 API 和 SSE 请求代理到后端。反向代理应关闭 SSE 缓冲并设置足够的空闲超时。

## 测试与验证

后端命令在 `backend/` 执行：

```bash
cd backend
go test ./...
go vet ./...
go test -race ./...
```

未设置 `AETHERFLOW_TEST_DATABASE_URL` 时，依赖 PostgreSQL 的集成测试会跳过。数据库测试会删除测试表，**不要将它指向含真实数据的数据库**。仓库的 [verify-local.sh](backend/scripts/verify-local.sh) 会创建独立临时 PostgreSQL，执行完整检查和模拟模型的进程级验证，需要本机安装 PostgreSQL 工具和 Python 3。

前端命令在 `frontend/` 执行：

```bash
cd frontend
npm run typecheck
npm run build
npm run format:check
```

当前仓库未配置前端单元测试脚本；以上是类型、构建和格式检查，不代表完整前端测试覆盖。GitHub Actions 当前覆盖 Go 测试、`go vet`、竞态检查与 PostgreSQL 集成测试，尚未包含前端检查。

## 项目目录

```text
AetherFlow/
├── backend/
│   ├── cmd/aetherflow/          服务入口
│   ├── internal/workflow/       定义、解析与校验
│   ├── internal/dag/            DAG 编译
│   ├── internal/scheduler/      调度与有界 Worker Pool
│   ├── internal/runtime/        运行与节点状态
│   ├── internal/executor/       HTTP 与模型执行器
│   ├── internal/runservice/     运行生命周期与恢复
│   ├── internal/persistence/    PostgreSQL、迁移与 sqlc 查询
│   ├── internal/api/            HTTP API 与 SSE
│   └── Dockerfile               后端镜像
├── frontend/                    React 工作台
├── .github/workflows/           后端 CI
├── README.md                    英文说明
└── README.zh-CN.md              中文说明
```

`docs/` 是本地设计和验证记录目录，按仓库约定不提交；其他人克隆仓库后不会获得本地 `docs/`。

## 当前限制

- 没有内置用户认证、多租户隔离或正式发布流程。
- 前后端及数据库尚无统一的生产部署配置。
- 技术分析尚未实现普通网页、源码或私有仓库读取；报告证据未自动逐条核验。
- 草稿与运行没有持久化关联，画布坐标只保存在当前浏览器。
- 没有真实模型端到端验收结论，不应将本地微基准视为生产吞吐。

## 许可证

当前尚未选择开源许可证。使用、复制或分发前请先与项目所有者确认授权。
