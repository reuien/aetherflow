import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { duration } from './api'
import { TextReader } from './features/citations/TextReader'
import './runDetail.css'

export function runDuration(start?: string, end?: string) {
  if (start && end) {
    const elapsed = Date.parse(end) - Date.parse(start)
    if (Number.isFinite(elapsed) && elapsed >= 0 && elapsed < 100)
      return '< 0.1 秒'
  }
  return duration(start, end)
}

export function CopyValue({ text, label }: { text: string; label: string }) {
  const [copy, setCopy] = useState({ text: '', message: '' })
  const feedback = copy.text === text ? copy.message : ''
  return (
    <span className="run-copy-control">
      <button
        type="button"
        className="icon-button run-copy"
        aria-label={label}
        title={feedback || label}
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(text)
            setCopy({ text, message: '已复制' })
          } catch {
            setCopy({ text, message: '复制失败，请选择文本手动复制' })
          }
        }}
      >
        {feedback === '已复制' ? (
          <Check size={14} aria-hidden="true" />
        ) : (
          <Copy size={14} aria-hidden="true" />
        )}
      </button>
      <span className="sr-only" role="status">
        {feedback}
      </span>
    </span>
  )
}

export function RunFinalOutput({
  value,
  nodeId,
}: {
  value: unknown
  nodeId?: string
}) {
  const fields =
    value && typeof value === 'object' && !Array.isArray(value)
      ? Object.entries(value)
      : undefined
  return (
    <section className="panel run-final-output" aria-label="最终输出">
      <div className="section-header">
        <h2>最终输出</h2>
        <code className="run-node-label">{nodeId}</code>
      </div>
      {fields ? (
        <div className="run-output-fields">
          {fields.map(([key, field]) => {
            const text =
              typeof field === 'string'
                ? field
                : (JSON.stringify(field, null, 2) ?? '')
            return (
              <div className="run-output-field" key={key}>
                <div className="run-output-label">
                  <code>{key}</code>
                  <CopyValue text={text} label={`复制输出 ${key}`} />
                </div>
                <pre className="run-output-value">{text}</pre>
              </div>
            )
          })}
        </div>
      ) : (
        <div className="run-output-fields">
          <div className="run-output-label">
            <span className="muted">输出内容</span>
            <CopyValue
              text={JSON.stringify(value, null, 2) ?? ''}
              label="复制最终输出"
            />
          </div>
          <TextReader
            name="result.json"
            text={JSON.stringify(value, null, 2)}
          />
        </div>
      )}
    </section>
  )
}
