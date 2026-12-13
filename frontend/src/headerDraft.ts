import { parseTree, type ParseError } from 'jsonc-parser'

export type HeaderRow = { id: string; name: string; value: string }
export type HeaderDraft =
  { mode: 'pairs'; rows: HeaderRow[] } | { mode: 'json'; text: string }

type RowIssue = { field: 'name' | 'value'; message: string }
type HeaderResult =
  | { headers: Record<string, string> }
  | { error: string; issues?: (RowIssue | undefined)[] }

const invalidHeaderName = /[^!#$%&'*+.^_`|~0-9A-Za-z-]/
const invalidHeaderValue = /[\u0000-\u0008\u000a-\u001f\u007f]/

function validateRows(
  rows: readonly { name: unknown; value: unknown }[],
): HeaderResult {
  const seen = new Set<string>()
  const entries: [string, string][] = []
  const issues = rows.map(({ name, value }): RowIssue | undefined => {
    if (typeof name !== 'string' || !name || invalidHeaderName.test(name))
      return {
        field: 'name',
        message: name
          ? '头名称不能包含空格、冒号或其他非法字符。'
          : '请填写头名称。',
      }
    const key = name.toLowerCase()
    if (seen.has(key))
      return { field: 'name', message: '头名称重复，大小写视为相同。' }
    seen.add(key)
    if (typeof value !== 'string')
      return { field: 'value', message: '头值必须是字符串。' }
    if (invalidHeaderValue.test(value))
      return { field: 'value', message: '头值不能包含换行或其他非法控制字符。' }
    entries.push([name, value])
  })
  const first = issues.findIndex(Boolean)
  if (first !== -1)
    return { error: `第 ${first + 1} 项：${issues[first]?.message}`, issues }
  return { headers: Object.fromEntries(entries) }
}

export function validateHeaderDraft(draft: HeaderDraft): HeaderResult {
  if (draft.mode === 'pairs') return validateRows(draft.rows)
  const errors: ParseError[] = []
  const root = parseTree(draft.text, errors, { disallowComments: true })
  if (errors.length) {
    const lines = draft.text.slice(0, errors[0].offset).split(/\r\n|\r|\n/)
    return {
      error: `JSON 格式错误（第 ${lines.length} 行，第 ${(lines.at(-1)?.length ?? 0) + 1} 列）。`,
    }
  }
  if (root?.type !== 'object') return { error: '请求头必须是 JSON 对象。' }
  return validateRows(
    (root.children ?? []).map((property) => ({
      name: property.children?.[0]?.value,
      value: property.children?.[1]?.value,
    })),
  )
}

export function headerDraftFrom(value: unknown): HeaderDraft {
  const draft: HeaderDraft = {
    mode: 'json',
    text: JSON.stringify(value ?? {}, null, 2),
  }
  const result = validateHeaderDraft(draft)
  if ('error' in result) return draft
  return {
    mode: 'pairs',
    rows: Object.entries(result.headers).map(([name, value], index) => ({
      id: `existing-${index}`,
      name,
      value,
    })),
  }
}
