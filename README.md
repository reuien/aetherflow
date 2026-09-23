# AetherFlow

High-performance AI workflow orchestration engine written in Go.

AetherFlow compiles validated JSON/YAML workflow definitions into dependency graphs and executes ready nodes concurrently through a bounded worker pool. V0.1 is intentionally a single-process runtime: it focuses on deterministic DAG execution, failure handling, resource bounds, and measurable overhead before introducing distributed infrastructure.

## Current status

V0.1 provides:

- strict JSON/YAML workflow parsing and runtime input validation;
- deterministic DAG compilation, cycle detection, and topological ordering;
- dependency-aware scheduling and parallel node execution;
- bounded workers, queues, active runs, and in-memory run records;
- cancellation, node timeout, bounded retry, and idempotent run submission;
- HTTP nodes with public-network SSRF protection;
- DeepSeek Chat Completions nodes;
- per-node and aggregate token usage;
- asynchronous REST API and structured JSON logs;
- unit, integration, race, and microbenchmark coverage.

Persistence, checkpoints, MCP, distributed workers, message queues, adaptive routing, OpenTelemetry, and the visual dashboard are deliberately deferred.

## Runtime path

```text
REST API
  -> Run Service
  -> Workflow Parser / Validator
  -> DAG Compiler
  -> Scheduler
  -> Bounded Worker Pool
  -> HTTP / DeepSeek Executor
  -> Runtime State + Token Usage + JSON Logs
```

The core packages do not depend on HTTP transport, databases, queues, or vendor SDKs. External behavior enters through executor and service interfaces.

## Run locally

Requirements: Go 1.26 or newer.

```bash
go run ./cmd/aetherflow
```

Open <http://127.0.0.1:8080/> for the API overview or call:

```bash
curl http://127.0.0.1:8080/healthz
```

The server works without a model key for health checks and HTTP workflows. LLM execution is enabled only when a DeepSeek key is configured.

## Local configuration

AetherFlow reads `config/aetherflow.local.yaml` when it exists. This file is intentionally ignored by Git and must only be readable by its owner:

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

allow_private_http: false
```

Configuration precedence is: defaults, local YAML, then environment variables. `AETHERFLOW_CONFIG` selects another YAML file. Environment overrides include `DEEPSEEK_API_KEY`, `DEEPSEEK_ENDPOINT`, `DEEPSEEK_MODEL`, `AETHERFLOW_ADDRESS`, and each limit shown above.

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
        {"id": "draft", "type": "llm", "prompt": "Draft a concise answer."},
        {"id": "review", "type": "llm", "depends_on": ["draft"], "prompt": "Review the draft."}
      ]
    },
    "input": {"query": "How does DAG scheduling work?"}
  }'
```

The response is `202 Accepted`. Use the returned ID with:

```text
GET    /v1/runs/{id}
DELETE /v1/runs/{id}
```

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

```bash
docker build -t aetherflow:v0.1 .
docker run --rm -p 8080:8080 \
  -e DEEPSEEK_API_KEY="$DEEPSEEK_API_KEY" \
  aetherflow:v0.1
```

The runtime image contains only the static binary and CA certificates and runs as a non-root user. Local configuration is excluded from the Docker build context.

## Verification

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
cmd/aetherflow       process entry point
internal/api         REST transport
internal/app         configuration and dependency wiring
internal/workflow    definitions, parsing, and validation
internal/dag         graph compilation
internal/runtime     run and node state machines
internal/scheduler   scheduling and bounded workers
internal/executor    HTTP and DeepSeek adapters
internal/runservice  asynchronous run lifecycle
```

## License

No license has been selected yet.
