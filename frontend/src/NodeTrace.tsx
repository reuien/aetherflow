import type { Attempt, Diagnostic, NodeSnapshot, Run } from './types'

export function durationLabel(a: Attempt) {
  if (a.duration_ms !== undefined) return a.duration_ms + ' ms'
  if (!a.started_at || !a.completed_at) return '—'
  const ms = Date.parse(a.completed_at) - Date.parse(a.started_at)
  return Number.isFinite(ms) && ms >= 0 ? ms + ' ms' : '—'
}
function Code({ value }: { value: Diagnostic }) {
  return (
    <code>
      {value.stage} / {value.code}
      {value.http_status ? ' · HTTP ' + value.http_status : ''}
    </code>
  )
}
export function NodeTrace({
  node,
  fallback,
}: {
  node: NodeSnapshot
  fallback?: string
}) {
  const last = node.attempts?.at(-1)
  if (!last)
    return (
      <span className="muted">
        {node.status === 'SKIPPED'
          ? '未命中分支 · 未执行'
          : fallback || '暂无尝试记录'}
      </span>
    )
  return (
    <details className="node-trace">
      <summary>
        #{last.number} · {durationLabel(last)}{' '}
        {last.diagnostic ? <Code value={last.diagnostic} /> : last.status}
      </summary>
      {node.attempts.map((a) => (
        <div key={a.number}>
          <strong>
            #{a.number} · {a.status} · {durationLabel(a)}
          </strong>
          {a.diagnostic ? (
            <>
              <Code value={a.diagnostic} />
              <span>
                {a.diagnostic.message} · {a.diagnostic.hint}
              </span>
            </>
          ) : (
            a.error && <span>{fallback || a.error}</span>
          )}
        </div>
      ))}
    </details>
  )
}
export function FailureSummary({
  run,
  diagnostic: d,
  busy,
  retry,
}: {
  run: Run
  diagnostic: Diagnostic
  busy: boolean
  retry: (id: string) => void
}) {
  const failed = Object.entries(run.state.nodes ?? {}).find(
    ([, n]) => n.status === 'FAILED',
  )
  const id = run.retry_node_id
  return (
    <section className="panel failure-summary" role="alert">
      <strong>
        {failed && (
          <>
            {failed[0]} ·{' '}
            {failed[1].attempts?.length
              ? `第 ${failed[1].attempts.length} 次尝试`
              : '执行前'}{' '}
            ·{' '}
          </>
        )}
        {d.message}
      </strong>
      <Code value={d} />
      <span>{d.hint}</span>
      {id ? (
        <button
          type="button"
          className="button secondary small"
          disabled={busy}
          onClick={() => retry(id)}
        >
          {busy ? '正在处理…' : '从失败节点续跑'}
        </button>
      ) : (
        <small>
          {d.retryable
            ? '当前未开放安全续跑，请检查恢复条件和存储配置。'
            : '不会自动重试，请先排查失败原因。'}
        </small>
      )}
    </section>
  )
}
