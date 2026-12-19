import type {
  Attempt,
  Diagnostic,
  NodeSnapshot,
  Run,
  RuntimeEvent,
} from './types'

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
  expanded,
}: {
  node: NodeSnapshot
  expanded?: boolean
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
    <details open={expanded} className="node-trace">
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
export function ParentRun({ id }: { id?: string }) {
  return id ? (
    <p className="trace-parent">
      续跑记录 ·{' '}
      <a href={'#/runs/' + encodeURIComponent(id)}>查看原运行 · {id}</a> ·
      沿用已完成和跳过的节点
    </p>
  ) : null
}
function failures(run: Run) {
  return Object.entries(run.state?.nodes ?? {}).filter(
    ([, node]) => node.status === 'FAILED',
  )
}
function diagnosis(run: Run, id: string) {
  const node = run.state?.nodes?.[id]
  return (
    node?.attempts?.at(-1)?.diagnostic ??
    (node?.status === 'FAILED' && failures(run).length === 1
      ? run.state?.diagnostic
      : undefined)
  )
}
export function FailureSummary({
  run,
  busy,
  retry,
  locate,
  fallback,
}: {
  run: Run
  busy: boolean
  retry: (id: string) => void
  locate: (id: string) => void
  fallback?: string
}) {
  const failed = failures(run)
  const id = run.retry_node_id
  const global = run.state?.diagnostic
  return (
    <section className="panel failure-summary" aria-label="失败诊断">
      {failed.length !== 1 && global && (
        <>
          <strong>{global.message}</strong>
          <Code value={global} />
          <span>{global.hint}</span>
        </>
      )}
      {!failed.length && !global && (
        <strong>{fallback || run.error || '运行失败，未记录失败节点。'}</strong>
      )}
      {failed.map(([key, node]) => {
        const last = node.attempts?.at(-1)
        const d = diagnosis(run, key)
        return (
          <button
            key={key}
            type="button"
            className="trace-card"
            onClick={() => locate(key)}
          >
            <strong>
              {key} ·{' '}
              {last
                ? '第 ' + last.number + ' 次尝试 · ' + durationLabel(last)
                : '无尝试记录'}
              　<span>定位节点 ↘</span>
            </strong>
            {d && <Code value={d} />}
            <span>
              {d?.message ||
                last?.error ||
                fallback ||
                run.error ||
                '节点执行失败'}
            </span>
            <small>{d?.hint || '请检查节点输入和上游输出。'}</small>
          </button>
        )
      })}
      {id ? (
        <>
          <button
            className="button secondary small"
            disabled={busy}
            onClick={() => retry(id)}
          >
            {busy ? '正在处理…' : '从失败节点续跑 · ' + id}
          </button>
          <small>
            将创建关联运行，沿用已完成和跳过的节点。提交时重新检查检查点与幂等条件。
          </small>
        </>
      ) : (
        run.status === 'FAILED' && (
          <small>
            当前不可续跑 · 需满足安全重试条件并具备可用检查点。可检查恢复条件。
          </small>
        )
      )}
    </section>
  )
}
export function FocusedTrace({
  run,
  id,
  events,
  fallback,
}: {
  run: Run
  id: string
  events: RuntimeEvent[]
  fallback?: string
}) {
  const node = run.state?.nodes?.[id]
  const d = diagnosis(run, id)
  const related = events.filter((e) => e.run_id === run.id && e.node_id === id)
  return (
    <section className="panel trace-inspector" aria-label="节点追溯">
      <h2>
        {id} · {node?.status ?? '暂无状态'}
      </h2>
      {d ? (
        <>
          <Code value={d} />
          <span>
            {d.message} · {d.hint}
          </span>
        </>
      ) : (
        node?.status === 'FAILED' && (
          <span>
            {node.attempts?.at(-1)?.error ||
              fallback ||
              run.error ||
              '未记录详细错误'}
          </span>
        )
      )}
      {node && <NodeTrace node={node} expanded />}
      <strong>本次连接事件 · {related.length}</strong>
      {related.length ? (
        related.map((e, i) => (
          <code key={i}>
            {e.type} {e.stage} {e.attempt ? '#' + e.attempt : ''}{' '}
            {e.diagnostic?.code}{' '}
            {e.duration_ms !== undefined ? e.duration_ms + ' ms' : ''}
          </code>
        ))
      ) : (
        <small>本次连接未收到此节点事件，可查看上方尝试记录。</small>
      )}
    </section>
  )
}
