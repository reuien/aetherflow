import { useState, useEffect, useRef } from 'react'
import { request } from './api'
import { defaultInput } from './workflowBasics'
import type { Definition } from './types'

export type DebugResult = { status: 'SUCCESS' | 'SKIPPED'; output: unknown }
function object(text: string, label: string): Record<string, unknown> {
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch {
    throw new Error(label + ' JSON 格式错误')
  }
  if (!value || typeof value !== 'object' || Array.isArray(value))
    throw new Error(label + ' 需要 JSON 对象')
  return value as Record<string, unknown>
}
export function previewPaths(value: unknown) {
  const paths: string[] = []
  function visit(item: unknown, path: string, depth: number) {
    if (!item || typeof item !== 'object' || depth > 5) return
    for (const key of Object.keys(item)) {
      if (paths.length >= 32) return
      const next = path + '/' + key.replaceAll('~', '~0').replaceAll('/', '~1')
      paths.push(next)
      visit((item as Record<string, unknown>)[key], next, depth + 1)
    }
  }
  visit(value, '', 0)
  return paths
}

export function NodeDebug({
  id,
  definition,
  samples,
  remember,
  invalid,
}: {
  id: string
  definition: Definition
  samples: Map<string, DebugResult>
  remember: (r: DebugResult) => void
  invalid: boolean
}) {
  const node = definition.nodes!.find((n) => n.id === id)!
  const deps = node.depends_on ?? []
  const external = ['http', 'llm'].includes(node.type)
  const [input, setInput] = useState(() => defaultInput(definition))
  const [confirmed, confirm] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState<DebugResult>()
  const [skipped, setSkipped] = useState(() =>
    deps.filter((k) => samples.get(k)?.status === 'SKIPPED'),
  )
  const startID = definition.nodes?.find(
    (n) => n.type === 'start' && deps.includes(n.id),
  )?.id
  function upstreamText() {
    return JSON.stringify(
      Object.fromEntries(
        deps.flatMap((k) => {
          const sample = samples.get(k)
          if (sample)
            return sample.status === 'SUCCESS' ? [[k, sample.output]] : []
          return definition.nodes?.some((n) => n.id === k && n.type === 'start')
            ? [[k, object(input, '工作流输入')]]
            : []
        }),
      ),
      null,
      2,
    )
  }
  const [upstream, setUpstream] = useState(upstreamText)
  const [manual, setManual] = useState(false)
  function changeInput(text: string) {
    setInput(text)
    if (!startID || manual) return
    try {
      setUpstream(
        JSON.stringify(
          {
            ...object(upstream, '上游输出'),
            [startID]: object(text, '工作流输入'),
          },
          null,
          2,
        ),
      )
    } catch {
      // Incomplete JSON is normal while typing. The submit handler validates it.
    }
  }
  const controller = useRef<AbortController | null>(null)
  const signature = JSON.stringify(node)
  useEffect(() => {
    setResult(undefined)
    setError('')
    confirm(false)
    setBusy(false)
    return () => controller.current?.abort()
  }, [signature])
  async function debug() {
    const cancel = new AbortController()
    controller.current = cancel
    setBusy(true)
    setError('')
    setResult(undefined)
    try {
      const values = object(upstream, '上游输出')
      for (const k of skipped) delete values[k]
      const data = await request<DebugResult>('/v1/workflows/debug', {
        method: 'POST',
        signal: cancel.signal,
        body: JSON.stringify({
          workflow: definition,
          node_id: id,
          input: object(input, '工作流输入'),
          upstream: values,
          skipped,
          confirm_external: confirmed,
        }),
      })
      if (!cancel.signal.aborted) {
        setResult(data)
        remember(data)
      }
    } catch (e) {
      if (!cancel.signal.aborted)
        setError(e instanceof Error ? e.message : '调试失败')
    } finally {
      if (!cancel.signal.aborted) {
        setBusy(false)
        confirm(false)
      }
    }
  }
  return (
    <details className="node-debug">
      <summary>单节点调试 · 输入与输出</summary>
      <small>只执行当前节点一次，不写入运行记录。请使用非敏感测试数据。</small>
      <fieldset
        disabled={busy}
        onChange={() => {
          setResult(undefined)
          setError('')
        }}
      >
        <label>
          工作流输入
          <textarea
            className="mono"
            rows={3}
            value={input}
            onChange={(e) => changeInput(e.target.value)}
          />
        </label>
        {!!deps.length && (
          <>
            <label>
              直接上游输出 · 按节点 ID 填写
              <textarea
                className="mono"
                rows={5}
                value={upstream}
                onChange={(e) => {
                  setManual(true)
                  setUpstream(e.target.value)
                }}
              />
            </label>
            {startID && (
              <small>
                {manual
                  ? '已手动指定开始节点输出，工作流输入不会覆盖它。'
                  : '修改工作流输入时会同步开始节点输出。'}
              </small>
            )}
            <button
              type="button"
              className="text-button"
              onClick={() => {
                try {
                  setUpstream(upstreamText())
                  setManual(false)
                  setSkipped(
                    deps.filter((k) => samples.get(k)?.status === 'SKIPPED'),
                  )
                  setError('')
                  setResult(undefined)
                } catch (e) {
                  setError(String(e))
                }
              }}
            >
              载入上次调试输出 / 开始节点输入
            </button>
            {deps.map((k) => (
              <label key={k} className="data-toggle">
                <input
                  type="checkbox"
                  checked={skipped.includes(k)}
                  onChange={(e) =>
                    setSkipped(
                      e.target.checked
                        ? [...skipped, k]
                        : skipped.filter((x) => x !== k),
                    )
                  }
                />
                模拟跳过 {k}
              </label>
            ))}
          </>
        )}
        {external && (
          <label className="data-toggle">
            <input
              type="checkbox"
              checked={confirmed}
              onChange={(e) => confirm(e.target.checked)}
            />
            {node.type === 'http'
              ? '确认真实请求（仅 GET / HEAD）'
              : '确认调用模型并消耗额度'}
          </label>
        )}
        <button
          className="button primary small"
          type="button"
          disabled={invalid || busy || (external && !confirmed)}
          onClick={debug}
        >
          {busy ? '正在调试…' : '调试当前节点'}
        </button>
      </fieldset>
      {invalid && <small>请先完成编辑并修正无效配置。</small>}
      {error && <div role="alert">{error}</div>}
      {result && (
        <div role="status">
          {result.status === 'SKIPPED' ? (
            '未命中执行条件 · 已跳过'
          ) : (
            <>
              <strong>本次输出</strong>
              <pre>{JSON.stringify(result.output, null, 2)}</pre>
              {previewPaths(result.output).map((p) => (
                <code key={p}>{p}</code>
              ))}
            </>
          )}
        </div>
      )}
    </details>
  )
}
