import { runDuration } from './RunDetailPresentation'
import type { Run, RuntimeEvent } from './types'

function time(value?: string) {
  if (!value || !Number.isFinite(Date.parse(value))) return '—'
  return new Intl.DateTimeFormat('zh-CN', {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  }).format(new Date(value))
}
function text(value: unknown) {
  return typeof value === 'string'
    ? value
    : (JSON.stringify(value, null, 2) ?? '')
}

// Only the selected final result (or sink results), never the complete debug snapshots.
export function canvasRunOutput(
  run: Run,
  streaming: Record<string, string>,
  latest?: RuntimeEvent,
  error = '',
) {
  const nodes = Object.values(run.state?.nodes ?? {})
  const done = nodes.filter(
    (node) => node.status === 'SUCCESS' || node.status === 'SKIPPED',
  ).length
  const lines = [
    `> 运行工作流 ${run.workflow}`,
    `${run.started_at ? '开始 ' + time(run.started_at) : '已提交 ' + time(run.created_at)} · ${run.id}`,
    `[${run.status}] 已完成 ${done}/${nodes.length} 个节点`,
  ]
  if (latest?.node_id)
    lines.push(`最近回显: ${latest.node_id} · ${latest.status || latest.type}`)
  const outputs = run.outputs ?? {}
  if (run.output_node_id && Object.hasOwn(outputs, run.output_node_id)) {
    lines.push('', '结果:', text(outputs[run.output_node_id]))
  } else if (Object.keys(streaming).length) {
    lines.push('', ...Object.values(streaming))
  } else {
    const upstream = new Set(
      run.topology?.flatMap((node) => node.depends_on ?? []) ?? [],
    )
    const sinks =
      run.topology?.filter(
        (node) => !upstream.has(node.id) && Object.hasOwn(outputs, node.id),
      ) ?? []
    for (const node of sinks) {
      const value = outputs[node.id]
      const body =
        value && typeof value === 'object' && 'body' in value
          ? value.body
          : value
      lines.push('', `结果 · ${node.id}:`, text(body))
    }
    if (!sinks.length && Object.keys(outputs).length)
      lines.push(
        '',
        `已收到 ${Object.keys(outputs).length} 项节点结果，完整内容可查看运行详情。`,
      )
  }
  if (run.error) lines.push('', `错误: ${run.error}`)
  else if (run.state?.diagnostic)
    lines.push(
      '',
      `${run.state.diagnostic.message} · ${run.state.diagnostic.hint}`,
    )
  if (error) lines.push('', `连接提示: ${error}`)
  if (['SUCCESS', 'FAILED', 'CANCELLED'].includes(run.status))
    lines.push(
      '',
      `结束 ${time(run.completed_at)} · ${run.status} · 耗时 ${runDuration(run.started_at, run.completed_at)}`,
    )
  else lines.push('', '等待后续输出…')
  return lines.join('\n')
}
