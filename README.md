# AetherFlow

**English** · [简体中文](README.zh-CN.md)

[![CI](https://github.com/reuien/aetherflow/actions/workflows/verify.yml/badge.svg)](https://github.com/reuien/aetherflow/actions/workflows/verify.yml)

**AetherFlow is a developer workbench for researching public GitHub repositories and evaluating upgrades.** Pick a repository, compare release notes, and trace a recommendation back to the material behind it. The same Go workflow engine powers the built-in analyses and your own visual DAGs.

[Quick start](#quick-start) · [First workflow](#first-workflow) · [Storage](#storage) · [API](#api) · [Deployment](#deployment)

| What you want to know | Where to start |
| --- | --- |
| What does this project do, and where might it fit? | **开源项目调研** uses repository metadata and the README. |
| What should we test before upgrading? | **版本更新分析** compares a target release with an optional baseline. Add your usage context to narrow the review. |
| Does the project document a specific capability? | **项目资料问答** answers a focused question about the selected repository. |
| What have we already learned? | **知识库** searches saved material and notes across projects. Narrow the scope to a repository or a single document. |

A tag without a release provides commit information. A two-version report compares the selected endpoints and may miss intermediate changes. Check the cited material before acting on a recommendation.

## Quick start

Use Go 1.26, Make, Node.js 24 and npm. Start both terminals at the repository root. You can edit and validate workflows without a model key, PostgreSQL or Redis.

**Terminal 1 · API**

```bash
cd backend
make run
```

**Terminal 2 · Workbench**

```bash
curl -fsS http://127.0.0.1:18088/readyz
cd frontend
npm ci
AETHERFLOW_API_TARGET=http://127.0.0.1:18088 npm run dev
```

Open [the workbench](http://127.0.0.1:5173/#/analysis). The UI is currently in Chinese. The readiness check should return `{"status":"ready"}`.

**Why specify the port?** The [Makefile](backend/Makefile) starts the API on `18088` and enables loopback-only development access. Vite otherwise targets `8080`. Save the target in `frontend/.env.local` to reuse it. For hot reload, replace `make run` with `make hot` (Python 3 required).

### Try a repository analysis

1. Set `DEEPSEEK_API_KEY` in the backend environment and restart it. Keep credentials out of frontend variables and workflow definitions.
2. Paste `https://github.com/etcd-io/etcd` into **项目资料分析**. Choose **版本更新分析** and pick a release.
3. Add a concrete question under **分析上下文**, such as “We use the Go client and watch API. Which behaviors should we regression-test?” Select **开始分析**.
4. Open **执行记录** to check source coverage, inspect citations and download the report as Markdown, PDF, HTML, JSON or DOCX.

If the optional README fetch fails after retries, the workflow can still use the other available sources. Missing required repository data or a model failure can still stop the run.

## First workflow

**No model key required.** This example fetches a public GitHub repository, extracts its full name, checks it and merges both results. It requires outbound HTTPS access to the GitHub API. Run it from a third terminal with the local API running.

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

A first submission returns `202 Accepted`. Copy `run.id` into the command below. Once the run succeeds, `outputs.summary` should contain `{"name":"etcd-io/etcd","check":true}`. Reuse the same key to retrieve the same run within its retention window. Change the key for a new run.

```bash
curl -sS http://127.0.0.1:18088/v1/runs/REPLACE_WITH_RUN_ID
```

Prefer the canvas? Open **工作流 → 新建工作流**. Start blank or select a template. Choose upstream fields visually or edit the JSON definition. Save, validate and run the draft.

| Node | Behavior |
| --- | --- |
| `http` | Calls a public HTTP(S) endpoint and returns status, filtered headers and body. |
| `extract` | Reads one upstream output using JSON Pointer. `allow_missing` permits missing values. |
| `filter` | Returns `matched`, `reason` and `value`. A non-match does not skip downstream nodes. |
| `merge` | Selects fields per dependency and groups by node ID, merges objects or concatenates lists. |
| `llm` | Sends context to DeepSeek through the AI gateway. Model calls may incur charges. |

## Storage

| Mode | What survives a restart |
| --- | --- |
| `make run` without storage URLs | The browser retains knowledge documents, notes and local chat history in IndexedDB. Server drafts and runs are in memory. |
| `make sessions` | Starts [Redis](backend/compose.sessions.yaml) with Docker Compose and a hot-reloading backend. Redis stores chats and run snapshots. Drafts still require PostgreSQL for durability. |
| `AETHERFLOW_DATABASE_URL` | PostgreSQL stores drafts, runs and node checkpoints. When Redis is also configured, PostgreSQL remains authoritative for execution. |

**Recovery.** Redis-only execution allows one writer per workspace. Terminal snapshots are journaled locally before Redis confirmation. Keep `AETHERFLOW_REPAIR_DIR` on durable storage and reuse the same Redis address, database and workspace when restarting. Interrupted work may require manual review. PostgreSQL recovery execution is opt-in and subject to replay-safety checks.

**Knowledge privacy.** Document search runs in the browser. Model-backed answers send the question and selected excerpts to the provider. Redis chat synchronization can also store these excerpts. Clearing browser storage can remove the credential needed to reopen a conversation.

## API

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
| GET / PUT / DELETE | `/v1/sessions/chat/{id}` | Read, sync or clear a Redis conversation |

Draft creation and run submission require an `Idempotency-Key`. Draft updates and deletions require a version, for example `If-Match: "1"`. A stale version returns `412`. Lists support `limit` and `cursor`. Run history also supports `status` and `workflow` filters.

SSE delivers live events only. After a disconnect, fetch the run again to confirm its final state. Chat requests require a separate `X-Session-Key`. Keep the version and generation returned by the server when syncing to avoid overwriting newer messages.

## Deployment

**One shared workspace.** The standalone binary requires authentication by default. Unauthenticated access requires both a loopback listener and explicit `AETHERFLOW_LOCAL_ACCESS=true`. Use a random token of at least 32 characters for deployment. This example starts only the backend.

```bash
export AETHERFLOW_API_TOKEN="$(openssl rand -hex 32)"
docker build -t aetherflow-backend ./backend
docker run --rm -p 127.0.0.1:8080:8080 -e AETHERFLOW_API_TOKEN aetherflow-backend
```

Authenticate users at a TLS gateway. Have the gateway inject `Authorization: Bearer <token>` for all `/v1` requests, including SSE, and disable buffering for event streams. Keep the token out of Vite variables. Members share drafts and runs. Check the workspace binding when connecting PostgreSQL for the first time.

| Setting | Default and purpose |
| --- | --- |
| `AETHERFLOW_REQUESTS_PER_MINUTE` | 600 requests per minute, enforced per process |
| `AETHERFLOW_CHAT_DAYS` / `AETHERFLOW_RUN_DAYS` / `AETHERFLOW_IDEMPOTENCY_DAYS` | Redis retains chats for 90 days, completed runs for 30 and idempotency records for 7 |
| `AETHERFLOW_RESUME_EXECUTION_ENABLED` | Off by default. Execution recovery requires PostgreSQL |
| `AETHERFLOW_SHUTDOWN_SECONDS` | 20 seconds for graceful shutdown |

Environment variables take precedence in the [configuration loader](backend/internal/app/config.go). The model endpoint `DEEPSEEK_ENDPOINT` requires HTTPS by default. HTTP nodes check resolved addresses and redirect targets and ignore system proxy settings.

## Development checks

Run from the repository root. Only set `AETHERFLOW_TEST_DATABASE_URL` to a disposable database. Integration tests drop tables.

```bash
(cd backend && go test ./... && go vet ./... && go test -race ./...)
(cd frontend && npm ci && npm run format:check && npm run build)
```

## License

This repository has no open-source license. Contact the owner before using, copying or distributing the code.
