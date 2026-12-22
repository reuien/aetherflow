import type { Run, RuntimeEvent } from './types'
import { runDuration } from './RunDetailPresentation'

function outputText(value: unknown): string {
  return typeof value === 'string'
    ? value
    : (JSON.stringify(value, null, 2) ?? '')
}

// A read-only view of existing run data, not a new log or execution-state source.
export function runTerminalOutput(
  run: Run,
  events: RuntimeEvent[],
  text: Record<string, string>,
  connection: string,
  error: string,
) {
  const lines = [`> 运行工作流 ${run.workflow}`, `run_id: ${run.id}`]
  if (run.workflow_source)
    lines.push('workflow_source:', outputText(run.workflow_source))
  lines.push(
    `状态: ${run.status} · ${connection}`,
    `开始: ${run.started_at || '尚未开始'}`,
    '',
    '── 节点状态与尝试 ──',
  )
  for (const [id, node] of Object.entries(run.state?.nodes ?? {})) {
    lines.push(`[${node.status}] ${id}`)
    for (const attempt of node.attempts ?? []) {
      lines.push(
        `  #${attempt.number} ${attempt.status}${attempt.duration_ms === undefined ? '' : ` · ${attempt.duration_ms} ms`}`,
      )
      if (attempt.error) lines.push(`  ${attempt.error}`)
      if (attempt.diagnostic) lines.push(outputText(attempt.diagnostic))
    }
  }
  if (events.length) {
    lines.push('', '── 最近实时事件 · 仅当前连接 ──')
    for (const event of events) lines.push(outputText(event))
  }
  if (Object.keys(text).length) {
    lines.push('', '── 模型流式输出 · 仅当前连接 ──')
    for (const [node, content] of Object.entries(text))
      lines.push(`[${node}]`, content)
  }
  const outputs = Object.entries(run.outputs ?? {})
  if (outputs.some(([id]) => id !== run.output_node_id)) {
    lines.push('', '── 节点输出 ──')
    for (const [id, value] of outputs)
      if (id !== run.output_node_id) lines.push(`[${id}]`, outputText(value))
  }
  if (
    run.output_node_id &&
    run.outputs &&
    Object.hasOwn(run.outputs, run.output_node_id)
  )
    lines.push(
      '',
      `── 最终输出 · ${run.output_node_id} ──`,
      outputText(run.outputs[run.output_node_id]),
    )
  if (run.error) lines.push('', `运行错误: ${run.error}`)
  if (run.state?.diagnostic)
    lines.push('运行诊断:', outputText(run.state.diagnostic))
  if (error) lines.push('', `提示: ${error}`)
  lines.push('')
  if (['SUCCESS', 'FAILED', 'CANCELLED'].includes(run.status))
    lines.push(
      `[运行结束] ${run.status} · 耗时 ${runDuration(run.started_at, run.completed_at)}`,
    )
  else lines.push(`[${run.status}] 等待后续输出…`)
  return lines.join('\n')
}
