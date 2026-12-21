import { useId, useRef } from 'react'
import { Plus, X } from 'lucide-react'
import {
  headerDraftFrom,
  validateHeaderDraft,
  type HeaderDraft,
  type HeaderRow,
} from './headerDraft'

const presets = [
  { name: 'Content-Type', value: 'application/json' },
  { name: 'Accept', value: 'application/json' },
  { name: 'Authorization', value: '' },
]
const bearerHint = 'Bearer <访问令牌>'

export function RequestHeaders({
  managed,
  draft,
  savedHeaders,
  onChange,
}: {
  managed: boolean
  draft: HeaderDraft
  savedHeaders: unknown
  onChange: (draft: HeaderDraft, edited: boolean) => void
}) {
  const id = useId()
  const section = useRef<HTMLElement>(null)
  const result = validateHeaderDraft(draft)
  const error = 'error' in result ? result.error : undefined
  const issues = 'error' in result ? result.issues : undefined

  function setRows(rows: HeaderRow[]) {
    onChange({ mode: 'pairs', rows }, true)
  }

  function insert(rows: HeaderRow[], name = '', value = '') {
    const matching = rows.findIndex(
      (row) => row.name.toLowerCase() === name.toLowerCase(),
    )
    const existing = name !== '' && matching !== -1
    if (!existing) setRows([...rows, { id: crypto.randomUUID(), name, value }])
    const field = name ? 'value' : 'name'
    requestAnimationFrame(() => {
      const inputs = section.current?.querySelectorAll<HTMLElement>(
        `[data-header-field="${field}"]`,
      )
      inputs?.[existing ? matching : rows.length]?.focus()
    })
  }

  return (
    <section className="request-headers" ref={section} aria-labelledby={id}>
      <div className="request-headers-toolbar">
        <h3 id={id}>请求头</h3>
        {draft.mode === 'json' && (
          <button
            type="button"
            className="text-button"
            disabled={!!error}
            onClick={() => {
              if ('headers' in result)
                onChange(
                  {
                    mode: 'json',
                    text: JSON.stringify(result.headers, null, 2),
                  },
                  false,
                )
            }}
          >
            格式化
          </button>
        )}
        <button
          type="button"
          className="text-button"
          disabled={!!error}
          onClick={() => {
            if ('headers' in result)
              onChange(
                draft.mode === 'pairs'
                  ? {
                      mode: 'json',
                      text: JSON.stringify(result.headers, null, 2),
                    }
                  : headerDraftFrom(result.headers),
                false,
              )
          }}
        >
          {draft.mode === 'pairs' ? '编辑 JSON' : '键值编辑'}
        </button>
        <button
          type="button"
          className="text-button"
          title="恢复上次保存的请求头"
          onClick={() => {
            const reset = headerDraftFrom(savedHeaders)
            onChange(
              draft.mode === 'json' && reset.mode === 'pairs'
                ? {
                    mode: 'json',
                    text: JSON.stringify(savedHeaders ?? {}, null, 2),
                  }
                : reset,
              true,
            )
          }}
        >
          重置
        </button>
      </div>
      {draft.mode === 'json' ? (
        <>
          <textarea
            className="code-input"
            rows={3}
            spellCheck={false}
            aria-label="请求头 JSON"
            aria-invalid={!!error}
            aria-describedby={error ? `${id}-error` : undefined}
            value={draft.text}
            onChange={(event) =>
              onChange({ mode: 'json', text: event.target.value }, true)
            }
          />
          {error && (
            <p className="field-error" id={`${id}-error`} role="status">
              {error}
            </p>
          )}
        </>
      ) : (
        <>
          <div
            className="request-header-presets"
            role="group"
            aria-label="常用请求头"
          >
            {presets
              .filter((p) => !managed || p.name !== 'Authorization')
              .map(({ name, value }) => (
                <button
                  type="button"
                  key={name}
                  title={value || bearerHint}
                  onClick={() => insert(draft.rows, name, value)}
                >
                  {name}
                </button>
              ))}
          </div>
          {draft.rows.length > 0 && (
            <ul className="request-header-list">
              {draft.rows.map((row, index) => {
                const issue = issues?.[index]
                const errorId = `${id}-row-${index}`
                const edit = (field: 'name' | 'value', value: string) =>
                  setRows(
                    draft.rows.map((entry) =>
                      entry.id === row.id
                        ? { ...entry, [field]: value }
                        : entry,
                    ),
                  )
                return (
                  <li key={row.id}>
                    <textarea
                      aria-label={`头名称 ${index + 1}`}
                      data-header-field="name"
                      rows={1}
                      value={row.name}
                      placeholder="名称"
                      spellCheck={false}
                      aria-invalid={issue?.field === 'name'}
                      aria-describedby={
                        issue?.field === 'name' ? errorId : undefined
                      }
                      onChange={(event) => edit('name', event.target.value)}
                    />
                    <textarea
                      aria-label={`头值 ${index + 1}`}
                      data-header-field="value"
                      rows={1}
                      value={row.value}
                      placeholder={
                        row.name.toLowerCase() === 'authorization'
                          ? bearerHint
                          : '值'
                      }
                      spellCheck={false}
                      aria-invalid={issue?.field === 'value'}
                      aria-describedby={
                        issue?.field === 'value' ? errorId : undefined
                      }
                      onChange={(event) => edit('value', event.target.value)}
                    />
                    <button
                      className="editor-tool"
                      type="button"
                      aria-label={`删除第 ${index + 1} 个请求头`}
                      onClick={() =>
                        setRows(
                          draft.rows.filter((entry) => entry.id !== row.id),
                        )
                      }
                    >
                      <X size={13} aria-hidden />
                    </button>
                    {issue && (
                      <p className="field-error" id={errorId} role="status">
                        {issue.message}
                      </p>
                    )}
                  </li>
                )
              })}
            </ul>
          )}
          {draft.rows.some(
            (row) => row.name.toLowerCase() === 'authorization',
          ) && (
            <p className="request-header-hint">
              鉴权头会随草稿保存，建议删除后改用调用凭据。
            </p>
          )}
          <button
            type="button"
            className="text-button request-header-add"
            onClick={() => insert(draft.rows)}
          >
            <Plus size={13} aria-hidden /> 自定义请求头
          </button>
        </>
      )}
    </section>
  )
}
