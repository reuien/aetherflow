import type { Edge } from '@xyflow/react'
import { Field } from './components'
import { wouldCycle, type CanvasNode } from './graph'

type Body = Record<string, unknown>
const fields: Record<string, string[]> = {
  http: [
    '/body',
    '/status_code',
    '/header',
    '/body/full_name',
    '/body/tag_name',
  ],
  extract: ['/value', '/found'],
  transform: ['/value', '/found'],
  if: ['/branch', '/matched', '/value', '/reason'],
  filter: ['/matched', '/value', '/reason'],
}
const operators = {
  exists: '字段存在',
  is_null: '值为 null',
  truthy: '布尔值为真',
  eq: '严格相等',
  contains: '包含文本',
  regex: '匹配正则',
}
export function DataNodeConfig({
  node,
  nodes,
  edges,
  type,
  update,
  connect,
}: {
  node: CanvasNode
  nodes: CanvasNode[]
  edges: Edge[]
  type: 'extract' | 'filter' | 'if' | 'merge'
  update: (body: Body) => void
  connect: (ids: string[]) => void
}) {
  const body = node.data.definition.body ?? {}
  const merge = type === 'merge'
  const ids = edges.filter((e) => e.target === node.id).map((e) => e.source)
  const available = nodes.filter(
    (n) =>
      n.data.definition.type !== 'output' &&
      (n.data.definition.type !== 'if' || ids.includes(n.id)) &&
      n.id !== node.id &&
      !wouldCycle(n.id, node.id, edges),
  )
  const paths: Body =
    body.paths && typeof body.paths === 'object' && !Array.isArray(body.paths)
      ? (body.paths as Body)
      : {}
  const op = String(body.operator ?? '')
  const strategy = String(body.strategy ?? '')
  function pointer(id: string) {
    const src = nodes.find((n) => n.id === id)?.data.definition
    const options =
      src?.type === 'start'
        ? Object.keys(src.body?.fields ?? {}).map((key) => '/' + key)
        : src?.type === 'merge' && src.body?.strategy === 'summary'
          ? edges
              .filter((e) => e.target === id)
              .map(
                (e) =>
                  '/' + e.source.replaceAll('~', '~0').replaceAll('/', '~1'),
              )
          : (fields[src?.type ?? ''] ?? [])
    const path = String((merge ? paths[id] : body.path) ?? '')
    function change(value: string) {
      update(
        merge
          ? { ...body, paths: { ...paths, [id]: value } }
          : { ...body, path: value },
      )
    }
    return (
      <div key={id} className="data-source">
        <Field label={merge ? id : '输出字段'}>
          <select
            value={path && !options.includes(path) ? 'custom' : path}
            onChange={(e) =>
              change(e.target.value === 'custom' ? '/' : e.target.value)
            }
          >
            <option value="">完整输出</option>
            {options.map((p) => (
              <option key={p}>{p}</option>
            ))}
            <option value="custom">自定义路径</option>
          </select>
        </Field>
        <input
          aria-label={id + ' JSON Pointer'}
          value={path}
          placeholder="JSON Pointer · 留空取全部"
          onChange={(e) => change(e.target.value)}
        />
        {path &&
          !path.startsWith('{{') &&
          (!path.startsWith('/') || /~(?![01])/.test(path)) && (
            <small className="field-error">
              路径以 / 开头，转义使用 ~0 或 ~1。
            </small>
          )}
        {merge && (
          <button
            type="button"
            onClick={() => {
              const rest = { ...paths }
              delete rest[id]
              update({ ...body, paths: rest })
              connect(ids.filter((i) => i !== id))
            }}
          >
            移除此来源
          </button>
        )}
      </div>
    )
  }
  return (
    <>
      <Field
        label={merge ? '添加上游 · 至少一路' : '上游节点'}
        help={
          !available.length
            ? '请先添加可连接的上游节点。'
            : '选择后同步画布连线，嵌套字段以实际响应为准。'
        }
      >
        <select
          value={merge ? '' : (ids[0] ?? '')}
          onChange={(e) =>
            connect(
              merge
                ? [...ids, e.target.value]
                : e.target.value
                  ? [e.target.value]
                  : [],
            )
          }
        >
          <option value="" disabled={merge}>
            {merge ? '选择来源' : '未连接'}
          </option>
          {available
            .filter((n) => !merge || !ids.includes(n.id))
            .map((n) => (
              <option key={n.id} value={n.id}>
                {n.id} · {n.data.definition.type}
              </option>
            ))}
        </select>
      </Field>
      {merge ? ids.map(pointer) : pointer(ids[0] ?? '')}
      {(type === 'filter' || type === 'if') && (
        <>
          <Field
            label="匹配条件"
            help={
              type === 'if'
                ? '仅执行命中端口的路径，其余跳过。'
                : '未命中仍继续执行，matched 为假，value 为 null。'
            }
          >
            <select
              value={op}
              onChange={(e) => {
                const operator = e.target.value
                const next: Body = { ...body, operator }
                delete next.value
                if (['gt', 'gte', 'lt', 'lte'].includes(operator))
                  next.value = 0
                else if (['eq', 'neq', 'contains', 'regex'].includes(operator))
                  next.value = ''
                update(next)
              }}
            >
              {Object.entries(
                type === 'if'
                  ? {
                      ...operators,
                      neq: '不等于',
                      gt: '大于',
                      gte: '大于等于',
                      lt: '小于',
                      lte: '小于等于',
                      empty: '为空',
                    }
                  : operators,
              ).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          </Field>
          {(op === 'eq' || op === 'neq') && (
            <Field label="值类型">
              <select
                value={body.value === null ? 'null' : typeof body.value}
                onChange={(e) =>
                  update({
                    ...body,
                    value: (
                      {
                        string: '',
                        number: 0,
                        boolean: true,
                        null: null,
                      } as Body
                    )[e.target.value],
                  })
                }
              >
                <option value="string">文本</option>
                <option value="number">数字</option>
                <option value="boolean">布尔</option>
                <option value="null">null</option>
                {typeof body.value === 'object' && body.value !== null && (
                  <option value="object">结构化值 · 高级 JSON 编辑</option>
                )}
              </select>
            </Field>
          )}
          {[
            'contains',
            'regex',
            'eq',
            'neq',
            'gt',
            'gte',
            'lt',
            'lte',
          ].includes(op) &&
            typeof body.value !== 'object' && (
              <Field label={op === 'regex' ? '正则表达式' : '比较值'}>
                {typeof body.value === 'boolean' ? (
                  <select
                    value={String(body.value)}
                    onChange={(e) =>
                      update({ ...body, value: e.target.value === 'true' })
                    }
                  >
                    <option>true</option>
                    <option>false</option>
                  </select>
                ) : (
                  <input
                    type={typeof body.value === 'number' ? 'number' : 'text'}
                    step="any"
                    value={String(body.value ?? '')}
                    onChange={(e) =>
                      update({
                        ...body,
                        value:
                          typeof body.value === 'number'
                            ? Number(e.target.value)
                            : e.target.value,
                      })
                    }
                  />
                )}
              </Field>
            )}
        </>
      )}
      {merge && (
        <Field label="合并策略">
          <select
            value={strategy}
            onChange={(e) => update({ ...body, strategy: e.target.value })}
          >
            <option value="summary">按节点 ID 汇总</option>
            <option value="object">合并对象 · 后者覆盖</option>
            <option value="concat">顺序拼接数组</option>
          </select>
        </Field>
      )}
      {type !== 'filter' && type !== 'if' && (
        <label className="data-toggle">
          <input
            type="checkbox"
            checked={body[merge ? 'skip_missing' : 'allow_missing'] === true}
            onChange={(e) =>
              update({
                ...body,
                [merge ? 'skip_missing' : 'allow_missing']: e.target.checked,
              })
            }
          />
          {merge
            ? '跳过缺失或 null，类型错误仍失败'
            : '允许缺失，返回 found=false'}
        </label>
      )}
    </>
  )
}
