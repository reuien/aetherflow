import type { Edge, Node, XYPosition } from '@xyflow/react'
import type { Definition, WorkflowNode } from './types'

export type CanvasNode = Node<
  { definition: WorkflowNode; status?: string },
  'workflow'
>

export function readDefinition(value: unknown): Definition {
  if (!value || typeof value !== 'object' || Array.isArray(value))
    throw new Error('定义必须是 JSON 对象。')
  const definition = value as Definition
  if (definition.nodes !== undefined && !Array.isArray(definition.nodes))
    throw new Error('nodes 必须是数组。')
  const ids = new Set<string>()
  for (const node of definition.nodes || []) {
    if (
      !node ||
      typeof node.id !== 'string' ||
      !node.id ||
      typeof node.type !== 'string'
    )
      throw new Error('每个节点需要 id 和 type。')
    if (ids.has(node.id)) throw new Error(`节点标识重复：${node.id}`)
    if (
      node.depends_on &&
      (!Array.isArray(node.depends_on) ||
        node.depends_on.some((id) => typeof id !== 'string'))
    )
      throw new Error('depends_on 必须是字符串数组。')
    ids.add(node.id)
  }
  for (const n of definition.nodes ?? []) {
    if (
      n.when !== undefined &&
      (!n.when ||
        !['true', 'false'].includes(n.when.branch) ||
        !n.depends_on?.includes(n.when.node) ||
        definition.nodes?.find((x) => x.id === n.when?.node)?.type !== 'if')
    )
      throw new Error(
        n.id + ' 的 when 必须引用直接上游 IF 的 true 或 false 端口。',
      )
  }
  return definition
}

function layoutKey(id: string) {
  return `aetherflow:layout:${id}`
}

export function readPositions(id?: string): Record<string, XYPosition> {
  if (!id) return {}
  try {
    const value = JSON.parse(
      localStorage.getItem(layoutKey(id)) || '{}',
    ) as Record<string, XYPosition>
    return Object.fromEntries(
      Object.entries(value).filter(
        ([, point]) =>
          point && Number.isFinite(point.x) && Number.isFinite(point.y),
      ),
    )
  } catch {
    return {}
  }
}

export function savePositions(id: string, nodes: CanvasNode[]) {
  try {
    localStorage.setItem(
      layoutKey(id),
      JSON.stringify(
        Object.fromEntries(nodes.map((node) => [node.id, node.position])),
      ),
    )
  } catch {
    /* The definition can still be saved when local storage is unavailable. */
  }
}

export function arrange(
  definition: Definition,
  saved: Record<string, XYPosition> = {},
): { nodes: CanvasNode[]; edges: Edge[] } {
  const configs = definition.nodes || []
  const levels = new Map<string, number>()
  for (let pass = 0; pass < configs.length; pass++) {
    let progressed = false
    for (const node of configs) {
      if (levels.has(node.id)) continue
      const dependencies = node.depends_on || []
      if (dependencies.every((id) => levels.has(id))) {
        levels.set(
          node.id,
          dependencies.length
            ? Math.max(...dependencies.map((id) => levels.get(id) || 0)) + 1
            : 0,
        )
        progressed = true
      }
    }
    if (!progressed) break
  }
  const rows = new Map<number, number>()
  const nodes: CanvasNode[] = configs.map((node) => {
    const depth = levels.get(node.id) || 0
    const row = rows.get(depth) || 0
    rows.set(depth, row + 1)
    return {
      id: node.id,
      type: 'workflow',
      position: saved[node.id] || { x: 64 + depth * 300, y: 88 + row * 156 },
      data: { definition: { ...node } },
    }
  })
  const edges: Edge[] = configs.flatMap((node) =>
    (node.depends_on || []).map((source, index) => ({
      id: `${source}-${node.id}-${index}`,
      source,
      target: node.id,
      ...(node.when?.node === source ? branchEdge(node.when.branch) : {}),
      type: 'smoothstep',
    })),
  )
  return { nodes, edges }
}

export function branchEdge(branch: string | null | undefined): Partial<Edge> {
  if (branch !== 'true' && branch !== 'false') return {}
  return {
    sourceHandle: branch,
    label: branch === 'true' ? 'True' : 'False',
    labelBgStyle: { fill: 'var(--card)' },
    labelStyle: { fill: 'var(--foreground)' },
    style: { stroke: branch === 'true' ? '#56bd91' : '#e6a364' },
  }
}
export function serialize(
  base: Definition,
  nodes: CanvasNode[],
  edges: Edge[],
): Definition {
  return {
    ...base,
    nodes: nodes.map((node) => {
      const definition = { ...node.data.definition, id: node.id }
      const guard = edges.find(
        (e) =>
          e.target === node.id &&
          (e.sourceHandle === 'true' || e.sourceHandle === 'false'),
      )
      if (
        guard &&
        (guard.sourceHandle === 'true' || guard.sourceHandle === 'false')
      )
        definition.when = { node: guard.source, branch: guard.sourceHandle }
      else delete definition.when
      if (!edges.some((e) => e.target === node.id)) delete definition.join
      const dependencies = edges
        .filter((edge) => edge.target === node.id)
        .map((edge) => edge.source)
      if (dependencies.length)
        definition.depends_on = [...new Set(dependencies)]
      else delete definition.depends_on
      return definition
    }),
  }
}

export function wouldCycle(source: string, target: string, edges: Edge[]) {
  if (source === target) return true
  const visited = new Set<string>()
  const pending = [target]
  while (pending.length) {
    const current = pending.pop()!
    if (current === source) return true
    if (visited.has(current)) continue
    visited.add(current)
    for (const edge of edges)
      if (edge.source === current) pending.push(edge.target)
  }
  return false
}

export const emptyWorkflow: Definition = {
  name: 'untitled_workflow',
  nodes: [],
}

export const designNodes: ReadonlyArray<{
  type: 'extract' | 'filter' | 'if' | 'merge'
  label: string
  hint: string
}> = [
  {
    type: 'extract',
    label: '数据提取',
    hint: 'path 使用 JSON Pointer，例如 /body/items/0；allow_missing 可选。',
  },
  {
    type: 'filter',
    label: '条件过滤',
    hint: '设置 path 和 operator（exists、is_null、truthy、eq、contains、regex）；后三种还需 value。',
  },
  {
    type: 'if',
    label: '条件分支',
    hint: '从 True 和 False 端口分别连接两条路径。',
  },
  {
    type: 'merge',
    label: '结果合并',
    hint: 'strategy 可选 summary、object、concat；skip_missing 可选。',
  },
]

export function designNode(type: string) {
  return designNodes.find(
    (node) => node.type === (type === 'transform' ? 'extract' : type),
  )
}

export const singleStep: Definition = {
  name: 'untitled_workflow',
  nodes: [
    {
      id: 'llm_1',
      type: 'llm',
      prompt: '请用一句话介绍 AetherFlow 的用途。',
      timeout: '60s',
      retry: { max_attempts: 1 },
    },
  ],
}

const RUN_DEFINITIONS = 'aetherflow:recent-definitions'
export function rememberRun(id: string, definition: Definition) {
  try {
    const values = JSON.parse(
      sessionStorage.getItem(RUN_DEFINITIONS) || '{}',
    ) as Record<string, Definition>
    const entries = Object.entries(values)
      .filter(([key]) => key !== id)
      .slice(-9)
    sessionStorage.setItem(
      RUN_DEFINITIONS,
      JSON.stringify(Object.fromEntries([...entries, [id, definition]])),
    )
  } catch {
    /* Run results are always available from the backend. */
  }
}
export function recalledDefinition(id: string): Definition | undefined {
  try {
    return JSON.parse(sessionStorage.getItem(RUN_DEFINITIONS) || '{}')[id]
  } catch {
    return undefined
  }
}

export const dataPipeline: Definition = {
  name: 'release_data_pipeline',
  nodes: [
    {
      id: 'release',
      type: 'http',
      method: 'GET',
      url: 'https://api.github.com/repos/dbos-inc/dbos-transact-golang/releases/latest',
    },
    {
      id: 'tag',
      type: 'extract',
      depends_on: ['release'],
      body: { path: '/body/tag_name' },
    },
    {
      id: 'check',
      type: 'filter',
      depends_on: ['tag'],
      body: { path: '/value', operator: 'regex', value: '^v[0-9]' },
    },
    {
      id: 'summary',
      type: 'merge',
      depends_on: ['tag', 'check'],
      body: { strategy: 'summary' },
    },
    {
      id: 'report',
      type: 'llm',
      depends_on: ['summary'],
      inputs: { data: { from: 'dependencies.summary', type: 'object' } },
      prompt: '根据 data 总结版本标签和匹配结果。',
    },
  ],
}
export const dataPresets: Record<string, [string, Record<string, unknown>][]> =
  {
    extract: [
      ['发布版本号', { path: '/body/tag_name' }],
      ['仓库全名', { path: '/body/full_name' }],
      ['完整输出', { path: '' }],
    ],
    if: [
      ['字段存在', { path: '', operator: 'exists' }],
      ['布尔值为真', { path: '', operator: 'truthy' }],
      ['数字大于零', { path: '', operator: 'gt', value: 0 }],
    ],
    filter: [
      ['字段存在', { path: '/value', operator: 'exists' }],
      ['等于 true', { path: '/value', operator: 'eq', value: true }],
      [
        '包含指定文字',
        { path: '/value', operator: 'contains', value: 'release' },
      ],
      ['匹配版本标签', { path: '/value', operator: 'regex', value: '^v[0-9]' }],
    ],
    merge: [
      ['按上游节点名汇总', { strategy: 'summary' }],
      ['合并对象，后者覆盖同名键', { strategy: 'object' }],
      ['按依赖顺序拼接数组', { strategy: 'concat' }],
    ],
  }
