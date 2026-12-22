import { useEffect, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { duration } from './api'
import './runDetail.css'

export function runDuration(start?: string, end?: string) {
  if (start && end) {
    const elapsed = Date.parse(end) - Date.parse(start)
    if (Number.isFinite(elapsed) && elapsed >= 0 && elapsed < 100)
      return '< 0.1 秒'
  }
  return duration(start, end)
}

export function CopyValue({
  text,
  label,
  showLabel = false,
}: {
  text: string
  label: string
  showLabel?: boolean
}) {
  const [copy, setCopy] = useState({ text: '', message: '' })
  const feedback = copy.text === text ? copy.message : ''
  useEffect(() => {
    if (!feedback) return
    const timer = setTimeout(() => setCopy({ text: '', message: '' }), 2000)
    return () => clearTimeout(timer)
  }, [feedback, copy])
  return (
    <span className="run-copy-control">
      <button
        type="button"
        className={
          showLabel ? 'button secondary small' : 'icon-button run-copy'
        }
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
        {showLabel && (feedback === '已复制' ? feedback : label)}
      </button>
      <span className="sr-only" role="status">
        {feedback}
      </span>
    </span>
  )
}
