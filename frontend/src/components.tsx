import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type ReactElement,
  Children,
  cloneElement,
  isValidElement,
} from 'react'
import {
  AlertCircle,
  CheckCircle2,
  CircleDot,
  GitBranch,
  LoaderCircle,
  RefreshCw,
  X,
} from 'lucide-react'

export function Logo() {
  return (
    <span className="brand-mark" aria-hidden="true">
      <GitBranch size={22} strokeWidth={2.1} />
    </span>
  )
}

const statusLabels: Record<string, string> = {
  PENDING: '待执行',
  READY: '已就绪',
  RUNNING: '执行中',
  WAITING: '等待恢复',
  SUCCESS: '已完成',
  FAILED: '失败',
  CANCELLED: '已取消',
  RETRYING: '重试中',
  SKIPPED: '已跳过',
}

export function StatusBadge({ status }: { status: string }) {
  const icon =
    status === 'SUCCESS' ? (
      <CheckCircle2 size={13} />
    ) : status === 'RUNNING' ? (
      <LoaderCircle size={13} className="spin" />
    ) : (
      <CircleDot size={12} />
    )
  return (
    <span className={`status-badge status-${status.toLowerCase()}`}>
      {icon}
      {statusLabels[status] || status}
    </span>
  )
}

export function ErrorBanner({
  message,
  onRetry,
}: {
  message: string
  onRetry?: () => void
}) {
  if (!message) return null
  return (
    <div className="error-banner" role="alert">
      <AlertCircle size={17} />
      <span>{message}</span>
      {onRetry && (
        <button className="text-button" onClick={onRetry}>
          <RefreshCw size={14} />
          重试
        </button>
      )}
    </div>
  )
}

export function EmptyState({
  title,
  children,
  action,
}: {
  title: string
  children: ReactNode
  action?: ReactNode
}) {
  return (
    <div className="empty-state">
      <h2>{title}</h2>
      <p>{children}</p>
      {action}
    </div>
  )
}

export function Loading({ label = '正在加载' }: { label?: string }) {
  return (
    <div className="loading-state" role="status">
      <LoaderCircle size={21} className="spin" />
      <span>{label}</span>
    </div>
  )
}

export function useDialogBackdrop(close: () => void) {
  const startedOutside = useRef(false)
  function outside(event: React.MouseEvent<HTMLDialogElement>) {
    const rect = event.currentTarget.getBoundingClientRect()
    return (
      event.target === event.currentTarget &&
      (event.clientX < rect.left ||
        event.clientX >= rect.right ||
        event.clientY < rect.top ||
        event.clientY >= rect.bottom)
    )
  }
  return {
    onPointerDown(event: React.PointerEvent<HTMLDialogElement>) {
      startedOutside.current = outside(event)
    },
    onClick(event: React.MouseEvent<HTMLDialogElement>) {
      event.stopPropagation()
      if (startedOutside.current && outside(event)) close()
      startedOutside.current = false
    },
    onCancel(event: React.SyntheticEvent<HTMLDialogElement>) {
      event.preventDefault()
      event.stopPropagation()
      close()
    },
  }
}

export function Modal({
  title,
  children,
  onClose,
  wide = false,
}: {
  title: string
  children: ReactNode
  onClose: () => void
  wide?: boolean
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const backdrop = useDialogBackdrop(onClose)
  const titleId = useId()
  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal()
    return () => dialog.current?.close()
  }, [])
  return (
    <dialog
      ref={dialog}
      className={`modal ${wide ? 'modal-wide' : ''}`}
      aria-labelledby={titleId}
      {...backdrop}
    >
      <div className="modal-header">
        <h2 id={titleId}>{title}</h2>
        <button
          type="button"
          className="icon-button"
          aria-label="关闭弹窗"
          onClick={onClose}
        >
          <X size={19} />
        </button>
      </div>
      {children}
    </dialog>
  )
}

export function Field({
  label,
  help,
  children,
}: {
  label: string
  help?: string
  children: ReactNode
}) {
  return (
    <label className="field">
      <span>{label}</span>
      {Children.map(children, (child) =>
        isValidElement(child) &&
        ['input', 'textarea', 'select'].includes(String(child.type))
          ? cloneElement(child as ReactElement<{ 'aria-label'?: string }>, {
              'aria-label': label,
            })
          : child,
      )}
      {help && <small>{help}</small>}
    </label>
  )
}

export function JsonField({
  label,
  value,
  onChange,
  help,
  rows = 5,
  onValidity,
  drafts = {},
  draftKey = '',
  onText,
}: {
  drafts?: Record<string, string>
  draftKey?: string
  onText?: (key: string, text: string) => void
  onValidity?: (valid: boolean, label: string) => void
  label: string
  value: unknown
  onChange: (value: Record<string, unknown>) => void
  help?: string
  rows?: number
}) {
  const [text, setText] = useState(
    drafts[`${draftKey}:${label}`] ?? JSON.stringify(value || {}, null, 2),
  )
  const [invalid, setInvalid] = useState(() => {
    try {
      const v = JSON.parse(drafts[`${draftKey}:${label}`] ?? '{}')
      return v && typeof v === 'object' && !Array.isArray(v)
        ? ''
        : '请输入有效的 JSON 对象'
    } catch {
      return '请输入有效的 JSON 对象'
    }
  })
  return (
    <Field label={label} help={help}>
      <textarea
        rows={rows}
        spellCheck={false}
        className="code-input"
        value={text}
        aria-invalid={!!invalid}
        onChange={(event) => {
          const raw = event.target.value
          setText(raw)
          onText?.(`${draftKey}:${label}`, raw)
          try {
            const parsed: unknown = JSON.parse(raw)
            if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed))
              throw new Error('需要 JSON 对象')
            event.target.setCustomValidity('')
            setInvalid('')
            onValidity?.(true, label)
            onChange(parsed as Record<string, unknown>)
          } catch {
            event.target.setCustomValidity('请输入有效的 JSON 对象')
            setInvalid('请输入有效的 JSON 对象')
            onValidity?.(false, label)
          }
        }}
      />
      {invalid && <small className="field-error">{invalid}</small>}
    </Field>
  )
}

export function PaginationFooter({
  count,
  loading,
  hasMore,
  onMore,
}: {
  count: number
  loading: boolean
  hasMore: boolean
  onMore: () => void
}) {
  return (
    <div className="pagination-footer">
      <span>已显示 {count} 条记录</span>
      {hasMore && (
        <button
          className="button secondary small"
          disabled={loading}
          onClick={onMore}
        >
          {loading && <LoaderCircle size={14} className="spin" />}加载更多
        </button>
      )}
      {!hasMore && count > 0 && <span className="muted">已显示全部</span>}
    </div>
  )
}
