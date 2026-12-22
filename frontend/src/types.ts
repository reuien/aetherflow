export interface WorkflowNode {
  id: string
  type: string
  when?: { node: string; branch: 'true' | 'false' }
  join?: 'all_success' | 'selected_success'
  depends_on?: string[]
  model?: string
  prompt?: string
  system_prompt?: string
  url?: string
  optional_source?: boolean
  method?: string
  headers?: Record<string, string>
  body?: Record<string, unknown>
  inputs?: Record<string, { from: string; type?: string }>
  timeout?: string
  retry?: { max_attempts?: number; backoff?: string }
  execution_policy?: string
  credential_id?: string
  idempotency_header?: string
  [key: string]: unknown
}

export interface Definition {
  name?: string
  input?: Record<string, string>
  nodes?: WorkflowNode[]
  [key: string]: unknown
}

export interface DraftSummary {
  id: string
  name: string
  description: string
  version: number
  created_at: string
  updated_at: string
}

export interface Draft extends DraftSummary {
  definition: Definition
}

export type DraftInput = Pick<Draft, 'name' | 'description' | 'definition'>
export interface Page<T> {
  items: T[]
  next_cursor?: string
}
export interface Validation {
  id: string
  version: number
  valid: boolean
  errors: string[]
  topological_order: string[]
}

export type RunStatus =
  'PENDING' | 'RUNNING' | 'WAITING' | 'SUCCESS' | 'FAILED' | 'CANCELLED'
export interface Usage {
  input_tokens: number
  output_tokens: number
  cached_input_tokens: number
  reasoning_tokens: number
}
export interface Diagnostic {
  code: string
  stage: string
  message: string
  hint: string
  retryable: boolean
  http_status?: number
}
export interface Attempt {
  diagnostic?: Diagnostic
  duration_ms?: number
  number: number
  status: string
  error?: string
  started_at?: string
  completed_at?: string
  trigger?: string
}
export interface NodeSnapshot {
  status: string
  attempts: Attempt[]
}
export interface RunSummary {
  id: string
  workflow: string
  status: RunStatus
  usage: Usage
  created_at: string
  started_at?: string
  completed_at?: string
}
export interface Run extends RunSummary {
  workflow_source?: Record<string, unknown>
  retry_node_id?: string
  output_node_id?: string
  topology?: WorkflowNode[]
  state: {
    diagnostic?: Diagnostic
    parent_run_id?: string
    status: RunStatus
    version: number
    nodes: Record<string, NodeSnapshot> | null
  }
  outputs?: Record<string, unknown>
  node_usage?: Record<string, Usage>
  error?: string
}
export interface RuntimeEvent {
  stage?: string
  diagnostic?: Diagnostic
  duration_ms?: number
  type: string
  run_id: string
  node_id?: string
  attempt?: number
  delta?: string
  status?: string
  time?: string
}
export interface Checkpoint extends NodeSnapshot {
  node_id: string
  type?: string
  output?: unknown
  error?: string
  quota_delay?: { not_before: string; deadline: string }
}
export interface ResumePlan {
  run_id: string
  run_status: RunStatus
  nodes: Array<{
    node_id: string
    decision: string
    reason: string
    execution_policy: string
    quota_delay?: { not_before: string; deadline: string }
  }>
}
export interface Stats {
  registered_runs: number
  active_runs: number
  executing_runs: number
  queued_runs: number
  max_records: number
  max_concurrent: number
  subscribers: number
  max_subscribers: number
  event_buffer: number
  slow_consumer_disconnects: number
  persistence_fault: boolean
  resume_preparations: number
  max_resume_preparations: number
  resume_preparation_rejections: number
}
