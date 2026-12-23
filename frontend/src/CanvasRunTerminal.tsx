import { useLayoutEffect, useMemo, useRef, type ReactNode } from 'react'
import { ChevronDown, Terminal } from 'lucide-react'
import { useLiveRun } from './hooks'
import { CopyValue } from './RunDetailPresentation'
import { canvasRunOutput } from './canvasRunOutput'
import type { Run } from './types'
import './canvasRunTerminal.css'

// Keep the original disabled fieldset while the terminal remains operable during submission.
export function CanvasRunWorkspace({
  busy,
  children,
  terminal,
}: {
  busy: boolean
  children: ReactNode
  terminal: ReactNode
}) {
  const workspace = useRef<HTMLDivElement>(null)
  const slot = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const root = workspace.current
    const canvas = root?.querySelector<HTMLElement>('.canvas')
    const layer = slot.current
    if (!root || !canvas || !layer) return
    const align = () => {
      const outer = root.getBoundingClientRect()
      const inner = canvas.getBoundingClientRect()
      layer.style.left = `${inner.left - outer.left}px`
      layer.style.right = `${outer.right - inner.right}px`
      layer.style.top = `${inner.top - outer.top}px`
      layer.style.bottom = `${outer.bottom - inner.bottom}px`
    }
    align()
    const observer = new ResizeObserver(align)
    observer.observe(root)
    observer.observe(canvas)
    return () => observer.disconnect()
  }, [])
  return (
    <div className="editor-workspace-shell" ref={workspace}>
      <fieldset
        disabled={busy}
        className="editor-workspace"
        aria-label="DAG 工作区"
      >
        {children}
      </fieldset>
      <div className="canvas-terminal-slot" ref={slot}>
        {terminal}
      </div>
    </div>
  )
}

type Props = {
  open: boolean
  close: () => void
  name: string
  message: string
  run?: Run
}

export function CanvasRunTerminal(props: Props) {
  if (props.run)
    return <LiveCanvasTerminal key={props.run.id} {...props} seed={props.run} />
  return (
    <CanvasTerminalFrame
      open={props.open}
      close={props.close}
      output={`> 运行工作流 ${props.name}\n\n${props.message}`}
    />
  )
}

function LiveCanvasTerminal({ seed, open, close }: Props & { seed: Run }) {
  // Keep observing while hidden; only a new explicit execution opens the panel again.
  const live = useLiveRun(seed.id)
  const run = live.run?.id === seed.id ? live.run : seed
  const output = useMemo(
    () =>
      open
        ? canvasRunOutput(run, live.text, live.events.at(-1), live.error)
        : '',
    [run, live.text, live.events, live.error, open],
  )
  return (
    <CanvasTerminalFrame
      open={open}
      close={close}
      output={output}
      runId={seed.id}
    />
  )
}

function CanvasTerminalFrame({
  open,
  close,
  output,
  runId,
}: {
  open: boolean
  close: () => void
  output: string
  runId?: string
}) {
  if (!open) return null
  return (
    <section
      className="canvas-run-terminal"
      aria-label="画布运行终端"
      id="canvas-run-terminal"
    >
      <header className="canvas-terminal-header">
        <h2>
          <Terminal size={15} aria-hidden="true" />
          运行终端
        </h2>
        <div className="canvas-terminal-actions">
          {runId && (
            <a
              className="editor-tool"
              href={`#/runs/${encodeURIComponent(runId)}`}
            >
              详情
            </a>
          )}
          <CopyValue text={output} label="复制输出" showLabel />
          <button
            type="button"
            className="editor-tool"
            onClick={close}
            aria-label="收起画布运行终端"
          >
            <ChevronDown size={15} aria-hidden="true" />
            收起
          </button>
        </div>
      </header>
      <div
        className="canvas-terminal-output"
        role="region"
        aria-label="当前运行输出，可滚动查看"
        tabIndex={0}
      >
        <pre>{output}</pre>
      </div>
    </section>
  )
}
