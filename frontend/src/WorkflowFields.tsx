import { useState } from 'react'
import { Field } from './components'
import type { Definition, WorkflowNode } from './types'
import { parameters, type Parameter } from './workflowBasics'

function InputValue({
  field,
  value,
  update,
  label,
}: {
  field: Parameter
  value: unknown
  update: (value: Parameter['default']) => void
  label: string
}) {
  const text = String(value ?? '')
  if (field.type === 'boolean' || field.type === 'select')
    return (
      <select
        aria-label={label}
        value={text}
        onChange={(e) => {
          const v = e.target.value
          update(!v ? undefined : field.type === 'boolean' ? v === 'true' : v)
        }}
      >
        <option value="">未设置</option>
        {field.type === 'boolean' ? (
          <>
            <option value="true">是</option>
            <option value="false">否</option>
          </>
        ) : (
          field.options?.map((v, i) => (
            <option key={i} value={v}>
              {v}
            </option>
          ))
        )}
      </select>
    )
  const numeric = ['number', 'integer'].includes(field.type)
  return (
    <input
      aria-label={label}
      type={numeric ? 'number' : 'text'}
      step={field.type === 'integer' ? 1 : 'any'}
      value={text}
      onChange={(e) =>
        update(
          e.target.value === ''
            ? undefined
            : numeric
              ? e.target.valueAsNumber
              : e.target.value,
        )
      }
    />
  )
}

export function StartFields({
  node,
  update,
}: {
  node: WorkflowNode
  update: (fields: Record<string, Parameter>) => void
}) {
  const fields = parameters({ nodes: [node] })
  const entries = Object.entries(fields)
  return (
    <div className="starter-fields">
      {entries.map(([name, field], i) => {
        function edit(change: Partial<Parameter>) {
          update({ ...fields, [name]: { ...field, ...change } })
        }
        return (
          <div className="starter-field" key={i}>
            <div className="starter-line">
              <input
                aria-label="参数名称"
                required
                pattern="[a-zA-Z_][a-zA-Z0-9_\x2d]{0,63}"
                value={name}
                onChange={(e) => {
                  const next = e.target.value
                  if (next !== name && Object.hasOwn(fields, next)) {
                    e.target.setCustomValidity('字段名重复')
                    return
                  }
                  e.target.setCustomValidity('')
                  update(
                    Object.fromEntries(
                      entries.map(([k, f]) => [k === name ? next : k, f]),
                    ),
                  )
                }}
              />
              <select
                aria-label="参数类型"
                value={field.type}
                onChange={(e) =>
                  edit({
                    type: e.target.value,
                    default: undefined,
                    options: e.target.value === 'select' ? [] : undefined,
                  })
                }
              >
                <option value="string">文本</option>
                <option value="number">数字</option>
                <option value="boolean">布尔</option>
                <option value="select">下拉</option>
              </select>
            </div>
            {field.type === 'select' && (
              <Field label="选项 · 英文逗号分隔">
                <input
                  value={field.options?.join(',') ?? ''}
                  onChange={(e) =>
                    edit({
                      options: e.target.value.split(','),
                      default: undefined,
                    })
                  }
                />
              </Field>
            )}
            <Field label="默认值">
              <InputValue
                label={name + ' 默认值'}
                field={field}
                value={field.default}
                update={(v) => edit({ default: v })}
              />
            </Field>
            <div className="starter-line">
              <label>
                <input
                  type="checkbox"
                  checked={!!field.required}
                  onChange={(e) => edit({ required: e.target.checked })}
                />{' '}
                必填
              </label>
              <button
                type="button"
                className="text-button"
                onClick={() =>
                  update(
                    Object.fromEntries(entries.filter(([k]) => k !== name)),
                  )
                }
              >
                移除
              </button>
            </div>
          </div>
        )
      })}
      <button
        type="button"
        className="button secondary small"
        onClick={() => {
          let i = 1
          while (Object.hasOwn(fields, 'field_' + i)) i++
          update({ ...fields, ['field_' + i]: { type: 'string' } })
        }}
      >
        ＋ 添加输入参数
      </button>
      <small>输入和默认值会随运行保存，请勿填写密钥。</small>
    </div>
  )
}

export function RunFields({
  definition,
  text,
  onChange,
}: {
  definition: Definition
  text: string
  onChange: (s: string) => void
}) {
  const entries = Object.entries(parameters(definition))
  let values: Record<string, unknown> | undefined
  try {
    const v: unknown = JSON.parse(text)
    if (v && typeof v === 'object' && !Array.isArray(v))
      values = v as Record<string, unknown>
  } catch {
    /* Edit invalid JSON below. */
  }
  const [advanced, setAdvanced] = useState(false)
  const raw = advanced || !values
  const editor = (
    <Field label="执行输入 · JSON 对象">
      <textarea
        className="code-input"
        rows={6}
        value={text}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  )
  if (
    !entries.length ||
    entries.some(([, v]) => ['array', 'object'].includes(v.type))
  )
    return editor
  if (raw)
    return (
      <>
        {editor}
        <button
          type="button"
          className="text-button"
          disabled={!values}
          onClick={() => setAdvanced(false)}
        >
          {values ? '返回参数表单' : '请先修正 JSON 对象'}
        </button>
      </>
    )
  return (
    <div className="starter-fields">
      {entries.map(([key, field]) => (
        <Field key={key} label={key + (field.required ? ' *' : '')}>
          <InputValue
            label={key}
            field={field}
            value={values?.[key] ?? field.default}
            update={(value) =>
              onChange(
                JSON.stringify(
                  {
                    ...values,
                    [key]:
                      value === undefined && field.type === 'string'
                        ? ''
                        : value,
                  },
                  null,
                  2,
                ),
              )
            }
          />
        </Field>
      ))}
      <button
        type="button"
        className="text-button"
        onClick={() => setAdvanced(true)}
      >
        编辑输入 JSON
      </button>
    </div>
  )
}
