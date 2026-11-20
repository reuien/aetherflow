# AetherFlow

**English** | [简体中文](README.zh-CN.md)

AetherFlow is an execution platform for AI workflows. It validates workflow definitions, compiles them into directed acyclic graphs (DAGs), and runs HTTP and model nodes through a bounded scheduler. It also provides run history, node checkpoints, and recovery capabilities.

The project is **under development and validation**. It runs locally and includes an initial visual workbench, but access control, multi-tenancy, integrated deployment, and end-to-end validation with a real model are not yet complete for public commercial use.

## Current capabilities

- **Define and execute workflows:** parse JSON/YAML, validate nodes and dependencies, compile DAGs, and execute nodes concurrently according to their dependencies.
- **Connect external services:** call public services through HTTP nodes and use the currently integrated DeepSeek executor through the AI Gateway.
- **Manage execution:** limit concurrency and queue capacity; support timeouts, bounded retries, cancellation, submission idempotency keys, and model token usage tracking.
- **Persist and recover:** optionally store runs, node checkpoints, and drafts in PostgreSQL; inspect recovery plans and request recovery subject to safety policies.
- **Use the workbench:** edit DAGs by dragging nodes and connections, configure nodes, save and validate drafts, run workflows, and inspect history and results.
- **Analyze technical changes:** provide public GitHub repository and Release links to generate a preliminary analysis based on repository metadata, README, and release notes. End-to-end validation with a real model is still pending.

Only **HTTP and LLM** executors are registered in the standard deployment. Other node types named in workflow definitions are not necessarily executable.

## Architecture

```text
React / TypeScript workbench
          │  HTTP + SSE
          ▼
Go API → workflow service → parsing, validation, DAG compilation
                             │
                             ▼
                    bounded scheduler / worker pool
                         ├─ HTTP executor
                         └─ AI Gateway → DeepSeek
                             │
                             ▼
                    PostgreSQL (optional)
                    runs, node checkpoints, drafts
```

Core workflow logic communicates with HTTP, database, and model adapters through interfaces. Execution currently uses a single-process model; it should not be described as a distributed workflow platform or as guaranteeing exactly-once execution.

## Quick start

### Requirements

- Go **1.26** or a version compatible with `backend/go.mod`.
- Node.js **20.19+ (20.x) or 22.12+**, and npm.
- PostgreSQL is optional. Without it, state is held in memory and is lost when the process restarts.
- DeepSeek API credentials are required only for model nodes. Health checks, draft editing, and HTTP workflows do not require a model key.

Run the following commands from the repository root in two separate terminals.

### 1. Start the backend

```bash
cd backend
go run ./cmd/aetherflow
```

The default address is `127.0.0.1:8080`. Check it from another terminal:

```bash
curl http://127.0.0.1:8080/healthz
curl http://127.0.0.1:8080/readyz
```

`healthz` indicates process liveness; `readyz` indicates whether the service can safely accept work. If the port is occupied, check the existing process or start on another port with `AETHERFLOW_ADDRESS=127.0.0.1:18080 go run ./cmd/aetherflow` and update the frontend proxy accordingly.

### 2. Start the frontend

```bash
cd frontend
npm ci
npm run dev
```

Open <http://127.0.0.1:5173>. The development server proxies `/v1`, `/healthz`, and `/readyz` to `http://127.0.0.1:8080` by default. If the backend uses another address, set `AETHERFLOW_API_TARGET` in `frontend/.env.local`, for example:

```dotenv
AETHERFLOW_API_TARGET=http://127.0.0.1:18080
```

Restart the frontend development server after changing it. See [frontend/README.md](frontend/README.md) for frontend installation and build details.

### 3. Use the workbench

The current interface is in Chinese:

1. Open **工作流** (Workflows) and select **新建工作流** (New workflow).
2. Add or drag HTTP and model nodes. Drag from a node's right connector to another node's left connector to create a dependency.
3. Select a node to configure it; deselect nodes to edit the workflow name and description. Use **编辑定义 JSON** (Edit definition JSON) for advanced input bindings and recovery policies.
4. Save and select **校验** (Validate). Once valid, execute the workflow and inspect node states and results under **执行记录** (Run history).

Configure backend model credentials before executing model nodes. Draft updates use version checks; a conflict is shown when the draft has changed elsewhere so it is not silently overwritten.

### 4. Optional: analyze a technical change

Open **技术分析** (Technical analysis) and provide:

- A public GitHub repository URL for the project.
- A public GitHub Release URL, for example `https://github.com/dbos-inc/dbos-transact-golang/releases/tag/v1.9.0`.
- The relationship between the component and the project, and relevant project context or questions.

The workflow fetches repository metadata, the README, and the specified Release, then uses a model to generate a report. The run details page displays the retrieved sources and report text.

Analysis currently covers **public GitHub repository metadata, a README, and one Release**. It does not read source code or private repositories, and does not automatically crawl arbitrary web pages. The repository must have a README. Model output is preliminary and should be checked against the original sources; individual facts are not automatically verified. GitHub API limits apply, and model calls incur usage.

## Configuration

The backend reads `backend/config/aetherflow.local.yaml` by default; this file is ignored by Git. Configuration precedence is defaults → local YAML → environment variables. Do not put real secrets in workflow definitions, frontend configuration, or the repository.

Configure the model with environment variables:

```bash
cd backend
export DEEPSEEK_API_KEY='set-your-key-locally'
# Optional overrides:
# export DEEPSEEK_ENDPOINT='your-chat-completions-endpoint'
# export DEEPSEEK_MODEL='your-model-name'
go run ./cmd/aetherflow
```

The standard configuration targets DeepSeek. Other services that claim Chat Completions compatibility still require validation of their request, response, and streaming behavior. Do not paste real credentials into documentation or chat.

With PostgreSQL configured, drafts and run records survive process restarts, and database migrations run when the service starts:

```bash
cd backend
export AETHERFLOW_DATABASE_URL='postgres://user:password@127.0.0.1:5432/database?sslmode=disable'
go run ./cmd/aetherflow
```

The connection string is a format example. Configure access, permissions, and backups for your environment. **Without a database, state exists only in memory.**

To create a local YAML configuration readable only by its owner:

```bash
mkdir -p backend/config
touch backend/config/aetherflow.local.yaml
chmod 600 backend/config/aetherflow.local.yaml
```

See [backend/internal/app/config.go](backend/internal/app/config.go) for supported fields and defaults. Optional model quota settings include RPM, TPM, maximum output tokens, and waiting time; these are not monetary spending limits.

## API overview

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/healthz`, `/readyz`, `/v1/status` | Liveness, readiness, and current operational counts |
| POST / GET | `/v1/workflows` | Create / list drafts |
| GET / PUT / DELETE | `/v1/workflows/{id}` | Read, update, or delete a draft |
| POST | `/v1/workflows/{id}/validate` | Validate a saved draft |
| POST / GET | `/v1/runs` | Submit a run / list run history |
| GET / DELETE | `/v1/runs/{id}` | Read / cancel a run |
| GET | `/v1/runs/{id}/events` | Subscribe to live SSE events |
| GET | `/v1/runs/{id}/checkpoints` | Read node checkpoints |
| GET / POST | `/v1/runs/{id}/resume-plan`, `/v1/runs/{id}/resume` | Inspect a recovery plan / request recovery |

Draft creation and run submission require an `Idempotency-Key`. Draft updates and deletions require a version, for example `If-Match: "1"`; a stale version returns `412`. Lists support `limit` and `cursor`; run history also supports `status` and `workflow` filters.

### API example: create and validate a draft

This draft contains an HTTP node. **Creating and validating it makes no external request and requires no model key**:

```bash
curl -X POST http://127.0.0.1:8080/v1/workflows \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: draft-demo-001' \
  -d '{"name":"HTTP example","definition":{"name":"http_demo","nodes":[{"id":"fetch","type":"http","method":"GET","url":"https://example.com","timeout":"30s"}]}}'
```

Copy the draft `id` from the response and validate it. A valid definition returns `valid: true`:

```bash
curl -X POST http://127.0.0.1:8080/v1/workflows/REPLACE_WITH_DRAFT_ID/validate
```

### API example: submit an HTTP workflow

This example calls a public HTTPS address without using a model. Execution requires access to that address and a DNS result permitted by the backend's public-network restrictions. It may fail behind some proxies or restricted networks even when the draft validates:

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

A successful first submission returns `202 Accepted` and a run object. Query it using `run.id` from the response:

```bash
curl http://127.0.0.1:8080/v1/runs/REPLACE_WITH_RUN_ID
```

Repeating the same request with the same idempotency key returns the existing run; using that key with different content causes a conflict. Use a new key to create a separate run.

## Recovery, events, and security boundaries

- **Recovery:** inspect a persisted run's recovery plan. Recovery execution is disabled by default; setting `AETHERFLOW_RESUME_EXECUTION_ENABLED=true` still requires node execution-policy and idempotency checks. External calls are not assumed to be exactly-once, and startup does not automatically replay all external calls.
- **Quota deferral:** when model quota is enabled, deferral information can be persisted in checkpoints. The current scheduler still waits on a timer while the run is active; a database-backed suspension queue is not yet implemented. Recovery remains subject to safety policies and execution time limits.
- **Live events:** SSE text is a transient preview for the current subscription and is neither persisted nor replayed. Query run details for authoritative state after disconnecting; fragments from failed attempts are not final results.
- **Network:** HTTP nodes restrict loopback, private, and other non-public destinations by default. Only change backend network configuration for trusted workflows that require internal access.
- **Access control:** the API has no built-in user authentication or TLS, and the frontend has no login or tenant isolation. The default is local-only. A network deployment needs trusted access control and TLS termination; do not expose the service directly to the public internet.
- **Persisted data:** run inputs, node outputs, and errors may contain business data. Avoid putting secrets that should not be persisted in inputs or HTTP headers, and manage access and backups for the deployment.

## Docker and deployment status

The repository provides a **backend image**:

```bash
docker build -t aetherflow-backend ./backend
docker run --rm -p 8080:8080 aetherflow-backend
```

The image runs as a non-root user. Use the deployment environment's secret management when supplying model or database settings; do not bake credentials into the image. The Docker configuration does not include frontend or database orchestration. Build and serve the frontend separately and proxy API and SSE requests to the backend. Disable SSE buffering and configure an adequate proxy idle timeout.

## Tests and verification

Run backend commands in `backend/`:

```bash
cd backend
go test ./...
go vet ./...
go test -race ./...
```

PostgreSQL integration tests are skipped when `AETHERFLOW_TEST_DATABASE_URL` is unset. Database tests drop test tables: **never point them at a database containing real data**. [verify-local.sh](backend/scripts/verify-local.sh) creates an isolated temporary PostgreSQL cluster and runs the full checks plus process-level verification with a fake model; it requires local PostgreSQL tools and Python 3.

Run frontend commands in `frontend/`:

```bash
cd frontend
npm run typecheck
npm run build
npm run format:check
```

The repository does not currently define a frontend unit-test script. These commands check types, build, and formatting; they do not establish complete frontend test coverage. GitHub Actions currently runs Go tests, `go vet`, race checks, and PostgreSQL integration tests, but does not yet include frontend checks.

## Repository layout

```text
AetherFlow/
├── backend/
│   ├── cmd/aetherflow/          service entry point
│   ├── internal/workflow/       definitions, parsing, validation
│   ├── internal/dag/            DAG compilation
│   ├── internal/scheduler/      scheduling and bounded worker pool
│   ├── internal/runtime/        run and node state
│   ├── internal/executor/       HTTP and model executors
│   ├── internal/runservice/     run lifecycle and recovery
│   ├── internal/persistence/    PostgreSQL, migrations, sqlc queries
│   ├── internal/api/            HTTP API and SSE
│   └── Dockerfile               backend image
├── frontend/                    React workbench
├── .github/workflows/           backend CI
├── README.md                    English documentation
└── README.zh-CN.md              Chinese documentation
```

`docs/` is a local directory for design and verification notes. It is ignored by Git and will not be present in a fresh clone.

## Current limitations

- No built-in user authentication, tenant isolation, or formal release process.
- No unified production deployment configuration for the frontend, backend, and database.
- Technical analysis does not read arbitrary web pages, source code, or private repositories; report evidence is not automatically verified item by item.
- Drafts and runs do not have a durable association, and canvas coordinates are stored only in the current browser.
- There is no completed real-model end-to-end acceptance result; local microbenchmarks should not be presented as production throughput.

## License

No open-source license has been selected. Contact the project owner before using, copying, or distributing the project.
