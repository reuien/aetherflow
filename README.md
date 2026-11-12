# AetherFlow

High-performance AI workflow orchestration engine written in Go.

AetherFlow compiles validated JSON/YAML workflow definitions into dependency graphs and executes ready nodes concurrently through a bounded worker pool. V0.1 is intentionally a single-process runtime: it focuses on deterministic DAG execution, failure handling, resource bounds, and measurable overhead before introducing distributed infrastructure.

## Current status

V0.1 provides:

- strict JSON/YAML workflow parsing and runtime input validation;
- explicit, typed node input bindings for workflow fields and direct dependency outputs;
- deterministic DAG compilation, cycle detection, and topological ordering;
- dependency-aware scheduling and parallel node execution;
- bounded workers, queues, and active runs;
- cancellation, node timeout, bounded retry, and idempotent run submission;
- HTTP nodes with public-network SSRF protection;
- DeepSeek Chat Completions nodes;
- provider-neutral AI Gateway contract with a DeepSeek Provider;
- per-node and aggregate token usage;
- asynchronous REST API and structured JSON logs;
- PostgreSQL run persistence with optimistic locking;
- atomic per-node checkpoints containing attempts, output, usage, errors, and timestamps;
- runtime reconstruction, conservative resume plans, and policy-aware safe resume;
- unit, integration, race, and microbenchmark coverage.

MCP, distributed workers, message queues, adaptive routing, OpenTelemetry, and the visual dashboard are deliberately deferred. Safe Resume is opt-in and remains conservative: exactly-once execution is not assumed.

## Runtime path

```text
REST API
  -> Run Service
  -> Workflow Parser / Validator
  -> DAG Compiler
  -> Scheduler
  -> Bounded Worker Pool
  -> AI Gateway -> DeepSeek Provider / HTTP Executor
  -> Runtime Events
  -> Atomic PostgreSQL Checkpoints + Token Usage + JSON Logs
```

The core packages do not depend on HTTP transport, databases, queues, or vendor SDKs. External behavior enters through executor and service interfaces.

## Run locally

Requirements: Go 1.26 or newer.

```bash
cd backend
go run ./cmd/aetherflow
```

Open <http://127.0.0.1:8080/> for the API overview or call:

```bash
curl http://127.0.0.1:8080/healthz
```

The server works without a model key for health checks and HTTP workflows. LLM execution is enabled only when a DeepSeek key is configured.

## Local configuration

Run backend commands from `backend/`. AetherFlow reads `config/aetherflow.local.yaml` relative to that directory when it exists. This file is intentionally ignored by Git and must only be readable by its owner:

```bash
mkdir -p config
touch config/aetherflow.local.yaml
chmod 600 config/aetherflow.local.yaml
```

```yaml
address: 127.0.0.1:8080

deepseek_api_key: ""
deepseek_endpoint: https://api.deepseek.com/chat/completions
deepseek_model: deepseek-flash

max_runs: 1000
max_concurrent_runs: 16
max_parallelism: 8
queue_capacity: 8
max_request_bytes: 1048576
max_response_bytes: 4194304

resume_execution_enabled: false

allow_private_http: false

database_url: ""
database_max_connections: 8
database_acquire_timeout_ms: 5000
database_query_timeout_ms: 10000
```

Configuration precedence is: defaults, local YAML, then environment variables. `AETHERFLOW_CONFIG` selects another YAML file. Environment overrides include `DEEPSEEK_API_KEY`, `DEEPSEEK_ENDPOINT`, `DEEPSEEK_MODEL`, `AETHERFLOW_ADDRESS`, `AETHERFLOW_RESUME_EXECUTION_ENABLED`, and each limit shown above.

Never commit the local file or place a key in a workflow definition. AetherFlow does not return or log the configured key.

## Submit a workflow

```bash
curl -X POST http://127.0.0.1:8080/v1/runs \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: research-001' \
  -d '{
    "workflow": {
      "name": "research",
      "input": {"query": "string"},
      "nodes": [
        {"id": "draft", "type": "llm", "inputs": {"prompt": {"from": "workflow.query", "type": "string"}}},
        {"id": "review", "type": "llm", "depends_on": ["draft"], "prompt": "Review the draft.",
         "inputs": {"draft": {"from": "dependencies.draft", "type": "string"}}}
      ]
    },
    "input": {"query": "How does DAG scheduling work?"}
  }'
```

The response is `202 Accepted`. Use the returned ID with:

```text
GET    /v1/runs/{id}
GET    /v1/runs/{id}/checkpoints
GET    /v1/runs/{id}/resume-plan
POST   /v1/runs/{id}/resume
DELETE /v1/runs/{id}
```

Node `inputs` are optional. A binding source is either `workflow.<field-path>` or `dependencies.<direct-node-id>.<field-path>`; the latter must name a node in `depends_on`. Bindings are required at runtime, may declare one of the workflow input types (`string`, `boolean`, `integer`, `number`, `object`, or `array`), and fail with a path-only error when missing or mismatched. LLM nodes may bind `prompt`; their other bound inputs form the context. HTTP nodes without a fixed `body` send only their bound inputs. Definitions without `inputs` retain the legacy implicit behavior.

The resume-plan endpoint is diagnostic and read-only. `POST /resume` always reloads and re-plans from the latest durable state. With `resume_execution_enabled: false` it stops after validation and ownership preparation; with it enabled, it atomically claims the eligible node, reconstructs the existing Scheduler state, and executes only `replay_safe` or capability-verified `idempotent` nodes. Workflow nodes may declare `execution_policy` as `replay_safe` or `idempotent`; an idempotent HTTP node must also declare `idempotency_header`. An omitted policy is treated as `unknown`.

Error responses contain both a stable machine code and a readable message:

```json
{"code":"invalid_input","error":"invalid workflow input: ..."}
```

## Security defaults

- Local configuration must have `0600` permissions.
- HTTP nodes reject loopback, private, link-local, carrier-grade NAT, metadata-adjacent, and other non-public destinations by default.
- DNS results are checked before dialing the resolved IP; redirected connections use the same restricted transport.
- Set `allow_private_http: true` only for trusted workflows that intentionally call local or intranet services.
- Request and response sizes, concurrency, queues, retries, and timeouts are bounded.

## Docker

Build from the repository root.

```bash
docker build -t aetherflow:v0.1 ./backend
docker run --rm -p 8080:8080 \
  -e DEEPSEEK_API_KEY="$DEEPSEEK_API_KEY" \
  aetherflow:v0.1
```

The runtime image contains only the static binary and CA certificates and runs as a non-root user. Local configuration is excluded from the Docker build context.

## Verification

Run these commands from `backend/`.

```bash
go test ./...
go vet ./...
go test -race ./...
```

## Benchmark snapshot

Measured on 2026-09-23 using Go 1.26.3, macOS/arm64, Apple M2 (8 cores), 8 GB RAM:

```bash
go test -run '^$' -bench . -benchmem -benchtime=500ms -count=1 \
  ./internal/dag ./internal/scheduler ./internal/api
```

| Benchmark | Time | Memory | Allocations |
|---|---:|---:|---:|
| DAG compile, 20 nodes | 72.6 µs/op | 13,089 B/op | 106 allocs/op |
| DAG compile, 100 nodes | 181 µs/op | 56,032 B/op | 428 allocs/op |
| DAG compile, 1,000 nodes | 2.32 ms/op | 714,936 B/op | 4,043 allocs/op |
| Worker pool round trip | 3.63 µs/op | 416 B/op | 6 allocs/op |
| Worker pool parallel | 4.72 µs/op | 421 B/op | 6 allocs/op |
| Scheduler, 20 nodes | 282 µs/op | 43,080 B/op | 389 allocs/op |
| Scheduler, 100 nodes | 1.00 ms/op | 189,523 B/op | 1,679 allocs/op |
| API health handler | 9.19 µs/op | 6,609 B/op | 26 allocs/op |
| API submit decode | 34.4 µs/op | 10,645 B/op | 73 allocs/op |
| API run lookup | 6.46 µs/op | 6,652 B/op | 24 allocs/op |

These are in-process microbenchmarks with fake executors. They measure framework overhead, not socket throughput, model latency, percentile latency, or production capacity. Results vary with machine load; no P50/P95/P99 claim is made from this sample.

## Repository layout

```text
backend/
  cmd/aetherflow       process entry point
  internal/api         REST transport
  internal/app         configuration and dependency wiring
  internal/workflow    definitions, parsing, and validation
  internal/dag         graph compilation
  internal/runtime     run and node state machines
  internal/scheduler   scheduling and bounded workers
  internal/executor    HTTP and DeepSeek adapters
  internal/runservice  asynchronous run lifecycle
  internal/workflowcatalog draft management
  internal/persistence PostgreSQL repository, migrations, and generated sqlc queries
  config/             local runtime configuration
  scripts/            backend verification
  go.mod / go.sum     Go module
  sqlc.yaml           database query generation
  Dockerfile          backend image
.github/              repository CI
docs/                 ignored local working documents
```

## License

No license has been selected yet.

---

# 中文说明

## 项目定位

AetherFlow 是一个使用 Go 编写的高性能 AI 工作流编排与执行引擎。它不是简单的“拖拽节点 + 调用模型 API”演示项目，而是围绕 DAG 调度、并发执行、资源边界、失败处理、状态管理、模型接入和性能分析构建的 AI Infrastructure 项目。

当前版本已完成 **V0.1 单进程 Runtime**，并完成 **V0.2 持久化与 Safe Resume 基础闭环**：Run 权威状态、逐节点原子 Checkpoint、Runtime Reconstruction、Run/Node 原子抢占、稳定执行键、策略化恢复和现有 Scheduler 复用均已实现。MCP、分布式 Worker、消息队列、自适应调度、完整可观测性和前端 Dashboard 尚未实现。

## 当前执行链路

```text
REST API
  → Run Service
  → Workflow 解析与输入校验
  → DAG 编译
  → Scheduler
  → 有界 Worker Pool
  → HTTP / DeepSeek Executor
  → Runtime Event
  → PostgreSQL 原子 Checkpoint、Token Usage 与 JSON 日志
```

Workflow 定义经过严格解析和校验后进入 DAG Compiler。Scheduler 根据依赖计数发现可执行节点，将无依赖或依赖已完成的节点并行提交到有界 Worker Pool。Executor 负责具体外部调用，Scheduler 只负责调度决策和状态推进，不包含模型厂商或 HTTP 协议细节。

## 已完成功能

- JSON/YAML Workflow DSL；
- 严格字段解析和确定性错误；
- Workflow 输入类型校验；
- 工作流输入与直接依赖输出的显式、可选类型节点绑定；
- 重复节点、缺失依赖、非法类型和循环依赖检测；
- 确定性拓扑排序与 Ready Node 发现；
- Workflow 和 Node 运行状态机；
- Attempt 记录、超时、取消和有限重试；
- 有界并发、有界任务队列和背压；
- Executor 注册中心；
- HTTP Node；
- DeepSeek Chat Completions LLM Node；
- 异步 Workflow Run API；
- Idempotency-Key 幂等提交；
- 运行查询和取消；
- PostgreSQL Run 权威状态与 version 乐观锁；
- 节点状态、Attempt、输出、Usage、错误和时间戳的原子 Checkpoint；
- 只读 Runtime Reconstruction 与保守 Resume Plan；
- 总 Token Usage 与节点级 Token Usage；
- JSON 结构化访问日志和运行日志；
- HTTP Node SSRF 网络访问限制；
- 本地 YAML 配置文件；
- 单元测试、集成测试、竞态检查和 Benchmark；
- 静态二进制与最小 Docker 镜像定义。

## 本地启动

项目要求 Go 1.26 或更高版本：

```bash
cd backend
go run ./cmd/aetherflow
```

启动后访问：

```text
http://127.0.0.1:8080/
```

健康检查：

```bash
curl http://127.0.0.1:8080/healthz
```

## 本地配置与密钥

后端命令在 `backend/` 目录执行，默认配置文件相对于该目录为：

```text
config/aetherflow.local.yaml
```

该文件已被 Git 忽略，必须使用仅当前用户可读写的权限：

```bash
chmod 600 config/aetherflow.local.yaml
```

配置示意：

```yaml
address: 127.0.0.1:8080

deepseek_api_key: ""
deepseek_endpoint: https://api.deepseek.com/chat/completions
deepseek_model: deepseek-flash

max_runs: 1000
max_concurrent_runs: 16
max_parallelism: 8
queue_capacity: 8
max_request_bytes: 1048576
max_response_bytes: 4194304

allow_private_http: false

database_url: ""
database_max_connections: 8
database_acquire_timeout_ms: 5000
database_query_timeout_ms: 10000
```

加载顺序为：程序默认值 → 本地 YAML → 环境变量。密钥不能写入 Workflow、日志或 Git 仓库。AetherFlow 不会通过 API 返回完整密钥。

## API

当前提供以下接口：

```text
GET    /healthz
POST   /v1/runs
GET    /v1/runs/{id}
GET    /v1/runs/{id}/checkpoints
GET    /v1/runs/{id}/resume-plan
POST   /v1/runs/{id}/resume
GET    /v1/runs/{id}/events
DELETE /v1/runs/{id}
```

Resume Plan 仅用于诊断，不会启动节点。它把节点分类为 `PRESERVE`、`READY`、`BLOCKED`、`REQUIRES_IDEMPOTENCY` 或 `MANUAL_REVIEW`，并始终返回 `execution_enabled: false`。节点可声明 `execution_policy: replay_safe` 或 `execution_policy: idempotent`；未声明时按 `unknown` 处理。

提交接口必须包含 `Idempotency-Key`。错误响应同时包含供程序判断的稳定错误码和供人阅读的错误消息：

```json
{
  "code": "invalid_input",
  "error": "invalid workflow input: ..."
}
```

## 安全边界

- 本地密钥配置文件权限必须为 `0600`；
- HTTP Node 默认禁止访问回环、私网、链路本地、CGNAT 和其他非公网地址；
- DNS 解析结果会在连接前检查，实际连接已校验的 IP，以降低 DNS Rebinding 风险；
- 重定向请求仍使用同一受限 Transport；
- 只有可信本地工作流需要访问内网时，才应显式设置 `allow_private_http: true`；
- 请求大小、响应大小、运行数量、并发度、队列、重试和超时都有明确上限；
- 模型密钥不会记录到结构化日志。

## 真实 DeepSeek 端到端验证

2026-09-23 使用本地安全配置的真实 API Key 完成了一次单节点 DeepSeek 端到端验证。调用链经过 API、输入校验、DAG 编译、Run Service、Scheduler、Worker Pool 和 DeepSeek Executor，最终正常收敛到 `SUCCESS`。

验证结果：

```json
{
  "status": "SUCCESS",
  "outputs": {
    "answer": "AetherFlow E2E OK"
  },
  "usage": {
    "input_tokens": 51,
    "output_tokens": 42,
    "cached_input_tokens": 0,
    "reasoning_tokens": 34
  }
}
```

本次节点只执行 1 个 Attempt，执行时间约 964ms。API Key 未出现在请求结果和运行日志中，Token Usage 能够从 DeepSeek 响应传递到节点记录和 Workflow 汇总。

节点现在可通过 `inputs.<名称>.from` 显式绑定 `workflow.<字段路径>` 或 `dependencies.<直接依赖节点>.<字段路径>`，并用可选 `type` 声明类型。依赖来源必须出现在节点的 `depends_on` 中，缺失字段和类型错误会定位到节点、绑定名和来源路径，但不会输出敏感值。LLM 可绑定 `prompt`，其他绑定作为上下文；未设置固定 `body` 的 HTTP 节点只发送显式绑定。未声明 `inputs` 的旧工作流继续使用原有隐式装配逻辑。

## Benchmark

当前 README 英文部分列出的数字来自 Apple M2、8GB RAM、Go 1.26.3 环境下的真实 Go microbenchmark。它们用于测量 DAG 编译、Scheduler、Worker Pool 和 API Handler 的框架开销。

这些数字不包含：

- 真实网络 Socket 吞吐；
- DeepSeek 或其他模型的网络延迟；
- 数据库和消息队列开销；
- 生产环境 P50/P95/P99；
- 多机或分布式 Worker 性能。

因此这些结果不能直接解释为生产吞吐能力，也不会被包装成未经验证的性能承诺。

## 本阶段开发总结

项目当前从空仓库逐步建立了 V0.1 执行闭环，并完成第一阶段持久化基础：

1. 初始化 Go/Git 项目并建立仓库开发规则；
2. 定义 Workflow DSL，完成 JSON/YAML 解析；
3. 实现 Workflow 校验、DAG 构建、拓扑排序和循环检测；
4. 实现 Workflow/Node Runtime 状态机和 Attempt 记录；
5. 实现有界 Worker Pool 和单所有者 Scheduler；
6. 接入 HTTP Executor 和 DeepSeek Executor；
7. 实现异步 Run Service、幂等、取消和容量控制；
8. 提供 REST API、根说明页和 JSON 结构化日志；
9. 增加输入类型校验、稳定错误码和 Token Usage 汇总；
10. 增加本地安全配置与 HTTP SSRF 防护；
11. 补充 DAG、Scheduler、Worker Pool 和 API Benchmark；
12. 完成静态构建、Dockerfile、README 和真实 DeepSeek 端到端验证。
13. 引入 PostgreSQL、迁移、pgx、sqlc 和薄 Repository；
14. 将 PostgreSQL 设为持久化模式下的 Run 权威状态源；
15. 建立 Scheduler → Runtime Event → Checkpoint Service → Repository 边界；
16. 完成逐节点原子 Checkpoint、乐观锁和崩溃一致性测试；
17. 完成只读 Runtime Reconstruction 和保守 Resume Plan。

当前已经证明 AetherFlow 能够在单进程内正确完成：

```text
Workflow Definition
→ Validation
→ DAG Compilation
→ Concurrent Scheduling
→ DeepSeek Execution
→ State Convergence
→ Token Usage
→ API Result
```

这代表 **V0.2 Persistence + Safe Resume 已形成可验证闭环**，具备 Durable Run、Per-node Durable Checkpoint、Runtime Reconstruction、Atomic Claim 和 policy-aware Resume。它仍不代表完整 V1.0：外部副作用必须依赖 replay-safe 或可验证幂等语义，系统不声称 exactly-once。


## Streaming execution and event API

`GET /v1/runs/{id}/events` subscribes to live SSE notifications:

```bash
curl -N http://127.0.0.1:8080/v1/runs/RUN_ID/events
```

The connection begins with `snapshot` (run ID, status and usage), followed by node lifecycle events (`ATTEMPT_STARTED`, `ATTEMPT_FAILED`, `NODE_SUCCEEDED`, `NODE_FAILED`, `NODE_CANCELLED`) and provisional `text_delta` events containing `node_id`, `attempt`, and `delta`. A `run_terminal` event ends the connection after the authoritative run reaches a terminal state. Query `GET /v1/runs/{id}` for final outputs and usage. Node success notifications follow checkpoint acceptance when persistence is enabled.

LLM execution through Gateway uses provider streaming and aggregates successful output; providers without streaming fall back to Generate. Streaming is independent of whether a subscriber is connected. Interrupted streams fail the attempt; fragments are not successful outputs. Retries keep separate attempt numbers; clients must discard or separate failed-attempt text. Only successful completion contributes final usage. Aggregated text is limited to 4 MiB; DeepSeek wire responses also use `max_response_bytes` and existing provider/node timeouts.

Events are transient and cannot be replayed. Reconnecting returns a current snapshot; `Last-Event-ID` is rejected. Disconnecting does not cancel the run; use the cancellation endpoint. Heartbeats run every 10 seconds, stalled writes time out after 10 seconds, and terminal-state checks run every second. Slow consumers receive `subscription_closed` when possible and must query run state. Service shutdown closes SSE handlers.

Limits default to 128 global subscriptions and 64 events per subscriber. Configure `max_event_subscribers` / `event_buffer` in YAML or `AETHERFLOW_MAX_EVENT_SUBSCRIBERS` / `AETHERFLOW_EVENT_BUFFER` in the environment. Overflow disconnects only the slow subscriber and never blocks workflow execution.

流式执行已通过 Gateway 接入工作流。使用 `GET /v1/runs/{id}/events` 订阅 SSE；文本片段为临时数据，不持久化、不重放，最终结果与 Usage 以运行查询为准。断开订阅不会取消运行；不同 attempt 的文本须分开处理。使用 `POST /v1/runs/{id}/resume` 恢复运行，恢复执行仍由配置开关和安全策略控制。

## Operations and LAN clients

- `GET /healthz`: process liveness, independent of database availability.
- `GET /readyz`: `200` when accepting work is safe; `503` during shutdown, a database outage, or after a durable transition failure that needs reconciliation and restart. A database probe is bounded to two seconds.
- `GET /v1/status`: in-memory counts and configured limits for registered, active, executing, queued runs and SSE subscriptions, plus slow-consumer disconnects and persistence-fault indication. These are operational snapshots, not durable run history or production capacity measurements.

To accept LAN clients, set `address: 0.0.0.0:8080` (or `AETHERFLOW_ADDRESS`) and have clients use `http://<server-LAN-IP>:8080`. Keep the default loopback address for local-only use. Allow the port on the host firewall only for the intended network. Binding a server to LAN does not require `allow_private_http`; that option controls workflow nodes calling private destinations. This API currently has no built-in authentication or TLS. Use an authenticated trusted reverse proxy/VPN when network users are untrusted; do not expose it directly to the public internet. Browser clients from a different origin need a same-origin proxy; permissive CORS is not enabled.

For reverse-proxied SSE, disable response buffering and caching on `/v1/runs/*/events`, and set the proxy idle timeout above the 10-second heartbeat interval. Reconnect by querying run state and opening a new subscription. Streams do not replay missed fragments.

Recovery execution shares the normal concurrency limit and supports explicit cancellation and shutdown. Concurrent recovery of a locally active run is rejected. Synchronous recovery is bounded to two minutes, with a three-minute ownership lease; it no longer inherits the short database-query timeout. Successful checkpoint outputs and usage are reconstructed, and HTTP idempotency keys remain stable across execution and recovery. Longer recovery requirements need a revised execution/lease design. The supported deployment remains one process per database execution authority.

### Repeatable validation

From the repository root, with Go, Python 3 and PostgreSQL tools (`initdb`, `pg_ctl`, `createdb`, `psql`) installed:

```bash
./backend/scripts/verify-local.sh
```

This creates and removes its own temporary database cluster and runs uncached full tests, vet and race checks, then a process-level HTTP/SSE smoke test with a fake model provider, database outage/restart and graceful shutdown. Database integration fixtures drop their tables: **never point `AETHERFLOW_TEST_DATABASE_URL` at a database containing real data**. CI uses a disposable PostgreSQL service and enables these same integration tests; a default test run without the variable still skips database tests.

运维接入：局域网客户端使用服务端的局域网 IP 访问 HTTP/SSE；先检查 `/readyz`，用 `/v1/status` 查看容量和订阅情况。`/healthz` 仅表示进程存活。数据库异常与持久化状态故障不能仅靠健康检查判断。验证脚本使用独立临时数据库，不依赖真实模型或密钥。

### Optional model quota

Add this block to the local YAML configuration to share a rolling one-minute
request and token budget across runs for the configured `deepseek_model`.

```yaml
model_quota:
  rpm: 60
  tpm: 60000
  max_output_tokens: 1024
  max_wait_ms: 120000
```

Set the budgets to match the upstream quota. The scheduler defers a model
node before creating an attempt or reserving a worker. Input cost is estimated
from the request, output cost is reserved up to the configured limit, and
successful provider usage reconciles the reservation. External traffic and
provider accounting differences can still produce 429 responses.

The first minute after startup is a quota cooldown. Each admission sequence
is bounded by `max_wait_ms`. With PostgreSQL, the node checkpoint retains its
earliest retry and original deadline across an ungraceful restart. An interrupted
run with a quota deferral returns as `WAITING`. Use its resume plan to inspect
`quota_delay` and `POST /v1/runs/{id}/resume` to continue under the existing
safe-resume policies. Resuming still uses the two-minute execution budget and
the three-minute ownership lease. Recovery requires `resume_execution_enabled`
and does not automatically replay external calls on startup. Graceful shutdown
uses the existing cancellation policy.

The quota option requires a configured DeepSeek provider. Enabling it together
with safe resume requires PostgreSQL. To disable it, drain or cancel deferred
runs, omit `model_quota`, and restart.

### Optional resume preparation limit

Set `max_resume_preparations` in YAML or `AETHERFLOW_MAX_RESUME_PREPARATIONS`
in the environment to limit concurrent recovery preparation. The limit defaults
to zero (disabled). A positive value requires PostgreSQL and must be smaller
than `database_max_connections`. With a four-connection pool, two is a starting
point to evaluate under mixed recovery and normal workflow load.

When all preparation slots are busy, the resume endpoint returns HTTP 429
before it reads or claims the run. Clients can retry with bounded backoff.
The slot is released before resumed node execution. Read-only resume plans and
normal checkpoint writes do not use these slots. `GET /v1/status` reports current
preparations, the configured maximum, and cumulative preparation rejections.

## Workflow drafts and run history

The management API provides editable drafts and bounded history pages.

| Method | Path | Operation |
|---|---|---|
| POST | `/v1/workflows` | Create a draft with `Idempotency-Key` |
| GET | `/v1/workflows?limit=20&cursor=...` | List draft summaries |
| GET | `/v1/workflows/{id}` | Read the definition and version |
| PUT | `/v1/workflows/{id}` | Replace a draft with `If-Match` |
| DELETE | `/v1/workflows/{id}` | Delete a draft with `If-Match` |
| POST | `/v1/workflows/{id}/validate` | Check the saved definition and DAG |
| GET | `/v1/runs?limit=20&status=SUCCESS&workflow=demo` | List run summaries |

Create and replace bodies contain `name`, optional `description`, and a
`definition` JSON object. A draft can be incomplete. The validation response
contains `valid`, `errors`, `topological_order`, and the validated `version`.
A valid draft can be executed by passing its `definition` to the existing
`POST /v1/runs` endpoint as `workflow`.

```json
{
  "name": "Demo workflow",
  "description": "An editable workflow",
  "definition": {
    "name": "demo",
    "nodes": [
      {"id": "answer", "type": "llm", "prompt": "Hello"}
    ]
  }
}
```

Creation returns 201 and an ETag such as `"1"`. Retrying the same creation key
and content returns 200 with the current draft. A reused key with different
content returns 409. Creation keys remain reserved while their draft exists.

Updates and deletes require one quoted positive version in `If-Match`, for
example `If-Match: "1"`. Missing versions return 428, malformed versions return
400, and stale versions return 412. An update increments the version. A successful
delete returns 204 and preserves run history.

Lists return `{"items": [...], "next_cursor": "..."}`. The default page size
is 20 and the maximum is 100. Pages sort by creation time and ID descending.
Continue with `next_cursor` and the same filters. Unknown, duplicated, or invalid
query parameters return 400. Run status filters use the existing uppercase
statuses, and `workflow` matches the submitted definition name exactly. The
history page omits definitions, inputs, outputs, and detailed runtime state.

With PostgreSQL configured, drafts and run history survive process restarts.
Without PostgreSQL, drafts are limited to 1000 in memory and history reflects the
bounded in-memory run registry. Draft edits do not modify previously submitted
runs.

## 前端工作台

前端位于 [frontend/](frontend/README.md)，使用 React + TypeScript + Vite 和 React Flow，提供拖拽式 DAG 编辑、草稿管理、校验执行及运行记录。

启动后端后，在另一终端运行 `cd frontend && npm ci && npm run dev`，访问 http://127.0.0.1:5173。API 默认代理到 8080；其他端口可通过前端 `.env.local` 中的 `AETHERFLOW_API_TARGET` 设置。
