import { useEffect, useId, useMemo, useRef } from 'react'
import { ChevronDown, Terminal } from 'lucide-react'
import { CopyValue } from './RunDetailPresentation'
import { runTerminalOutput } from './runTerminalOutput'
import type { Run, RuntimeEvent } from './types'
import './runTerminal.css'

export function RunTerminal({
  run,
  events,
  text,
  connection,
  error,
  open,
  close,
}: {
  run: Run
  events: RuntimeEvent[]
  text: Record<string, string>
  connection: string
  error: string
  open: boolean
  close: () => void
}) {
  const heading = useId()
  const viewport = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  // Hidden panels do not format or duplicate large outputs in memory.
  const output = useMemo(
    () => (open ? runTerminalOutput(run, events, text, connection, error) : ''),
    [run, events, text, connection, error, open],
  )
  useEffect(() => {
    if (!open) return
    follow.current = true
    const panel = viewport.current?.closest('section')
    if (
      panel &&
      (panel.getBoundingClientRect().top < 0 ||
        panel.getBoundingClientRect().top > window.innerHeight - 100)
    )
      panel.scrollIntoView({ block: 'start' })
  }, [open])
  useEffect(() => {
    if (open && follow.current && viewport.current)
      viewport.current.scrollTop = viewport.current.scrollHeight
  }, [open, output])
  if (!open) return null
  return (
    <section
      id="run-terminal-panel"
      className="panel run-terminal"
      aria-labelledby={heading}
    >
      <header className="run-terminal-header">
        <h2 id={heading}>
          <Terminal size={16} aria-hidden="true" />
          运行终端
        </h2>
        <div className="run-terminal-actions">
          <CopyValue text={output} label="复制输出" showLabel />
          <button
            type="button"
            className="button secondary small"
            onClick={close}
            aria-label="收起运行终端"
          >
            <ChevronDown size={15} aria-hidden="true" />
            收起
          </button>
        </div>
      </header>
      <div
        ref={viewport}
        className="run-terminal-viewport"
        role="region"
        aria-label="运行输出，可滚动查看"
        tabIndex={0}
        onScroll={(event) => {
          const el = event.currentTarget
          follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40
        }}
      >
        <pre className="run-terminal-output">{output}</pre>
      </div>
      <footer className="run-terminal-footer">
        <span role="status">
          {run.status} · {connection}
        </span>
        <span>结果保留至手动收起</span>
      </footer>
    </section>
  )
}
