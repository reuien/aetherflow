import { setRunTerminalOpen } from './runTerminalState'
import type {
  Diagnostic,
  Draft,
  DraftInput,
  ResumePlan,
  Run,
  Validation,
} from './types'

const messages: Record<string, string> = {
  unauthorized: '后端鉴权未通过，请检查本地访问模式或 API 代理的认证配置。',
  forbidden: '后端拒绝访问，请检查工作空间与本地访问配置。',
  workflow_version_conflict:
    '草稿版本已更新。请重新加载最新版本，或保留修改另存为新草稿。',
  idempotency_conflict:
    '这次请求的内容与上次不同。请先查看列表确认上次请求的结果。',
  capacity_exceeded: '服务当前已达到容量上限，请稍后重试。',
  workflow_not_found: '草稿已被删除，或当前后端没有这份草稿。',
  run_not_found: '未找到这次运行，请确认运行编号和后端地址。',
  service_unavailable: '服务暂不可用，请检查后端和数据库连接后重试。',
  gateway_unavailable:
    '暂时无法连接工作流后端，请检查后端端口与前端代理地址是否一致；若刚才已提交，请先查看执行记录。',
  resume_manual_review: '这次运行需要人工确认外部副作用，后端暂不允许恢复。',
  resume_unsafe: '节点尚未满足安全恢复条件。',
  resume_conflict: '这次运行正在执行或由其他恢复操作持有，请稍后查询。',
  corrupt_checkpoint: '持久化状态异常，需要检查服务端记录。',
  invalid_workflow: '工作流定义不符合要求，请先校验草稿。',
  invalid_input: '执行输入与工作流声明不匹配。',
  invalid_workflow_draft: '请填写草稿名称，并确认定义是有效的 JSON 对象。',
}

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
    public diagnostic?: Diagnostic,
  ) {
    super(
      diagnostic?.message && diagnostic.hint
        ? `${diagnostic.message} · ${diagnostic.hint} [${diagnostic.code}]`
        : messages[code] || message || '请求失败，请稍后重试。',
    )
    this.name = 'ApiError'
  }
}

export async function request<T>(
  path: string,
  options: RequestInit = {},
  timeout = 15_000,
): Promise<T> {
  const deadline = AbortSignal.timeout(timeout)
  const signal = options.signal
    ? AbortSignal.any([options.signal, deadline])
    : deadline
  let response: Response
  try {
    response = await fetch(path, {
      ...options,
      signal,
      headers: {
        ...(options.body ? { 'Content-Type': 'application/json' } : {}),
        ...options.headers,
      },
    })
  } catch (error) {
    if (options.signal?.aborted) throw error
    throw new Error(
      deadline.aborted
        ? '请求超时，请稍后查询结果再重试。'
        : '无法连接后端，请确认 Go 服务已启动。',
    )
  }
  if (response.status === 204) return undefined as T
  let body: unknown
  try {
    body = await response.json()
  } catch {
    throw new ApiError(
      response.status,
      response.status === 401
        ? 'unauthorized'
        : response.status === 403
          ? 'forbidden'
          : response.status >= 500
            ? 'gateway_unavailable'
            : 'invalid_response',
      response.ok
        ? '服务返回了无法识别的响应，请检查 API 代理地址。'
        : `请求未完成（HTTP ${response.status}），请检查服务状态后重试。`,
    )
  }
  if (!response.ok) {
    const failure = body as {
      code?: string
      error?: string
      diagnostic?: Diagnostic
    }
    throw new ApiError(
      response.status,
      failure.code || 'request_failed',
      failure.error || '请求失败',
      failure.diagnostic,
    )
  }
  return body as T
}

export const api = {
  draft: (id: string, signal?: AbortSignal) =>
    request<Draft>(`/v1/workflows/${encodeURIComponent(id)}`, { signal }),
  create: (input: DraftInput, key: string) =>
    request<Draft>('/v1/workflows', {
      method: 'POST',
      body: JSON.stringify(input),
      headers: { 'Idempotency-Key': key },
    }),
  update: (id: string, input: DraftInput, version: number) =>
    request<Draft>(`/v1/workflows/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(input),
      headers: { 'If-Match': `"${version}"` },
    }),
  remove: (id: string, version: number) =>
    request<void>(`/v1/workflows/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      headers: { 'If-Match': `"${version}"` },
    }),
  validate: (id: string) =>
    request<Validation>(`/v1/workflows/${encodeURIComponent(id)}/validate`, {
      method: 'POST',
    }),
  submit: (
    definition: DraftInput['definition'],
    input: Record<string, unknown>,
    key: string,
  ) =>
    request<{ run: Run; created: boolean }>('/v1/runs', {
      method: 'POST',
      body: JSON.stringify({ workflow: definition, input }),
      headers: { 'Idempotency-Key': key },
    }).then((result) => {
      if (result.run?.id) setRunTerminalOpen(result.run.id, true)
      return result
    }),
  run: (id: string, signal?: AbortSignal) =>
    request<Run>(`/v1/runs/${encodeURIComponent(id)}`, { signal }),
  cancel: (id: string) =>
    request<unknown>(`/v1/runs/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  plan: (id: string, signal?: AbortSignal) =>
    request<ResumePlan>(`/v1/runs/${encodeURIComponent(id)}/resume-plan`, {
      signal,
    }),
  retryNode: (id: string, node_id: string) =>
    request<{ run: Run; created: boolean }>(
      `/v1/runs/${encodeURIComponent(id)}/retry`,
      { method: 'POST', body: JSON.stringify({ node_id }) },
    ).then((result) => {
      if (result.run?.id) setRunTerminalOpen(result.run.id, true)
      return result
    }),
  resume: (id: string) => {
    setRunTerminalOpen(id, true)
    return request<{ execution_enabled: boolean }>(
      `/v1/runs/${encodeURIComponent(id)}/resume`,
      { method: 'POST' },
      145_000,
    )
  },
}

export const errorMessage = (error: unknown) =>
  error instanceof Error ? error.message : '发生了未知错误，请重试。'
export const terminal = (status?: string) =>
  ['SUCCESS', 'FAILED', 'CANCELLED'].includes(status || '')
export const formatDate = (value?: string) =>
  value
    ? new Intl.DateTimeFormat('zh-CN', {
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
      }).format(new Date(value))
    : '—'
export const duration = (start?: string, end?: string) => {
  if (!start) return '尚未开始'
  const seconds = Math.max(
    0,
    ((end ? new Date(end).getTime() : Date.now()) - new Date(start).getTime()) /
      1000,
  )
  return seconds < 60
    ? `${seconds.toFixed(1)} 秒`
    : `${Math.floor(seconds / 60)} 分 ${Math.floor(seconds % 60)} 秒`
}
