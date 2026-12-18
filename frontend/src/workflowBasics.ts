import type { Definition, WorkflowNode } from './types'
import { buildAnalysis } from './analysisWorkflows'

export type Parameter = {
  type: string
  required?: boolean
  default?: string | boolean | number
  options?: string[]
}
export function parameters(definition: Definition): Record<string, Parameter> {
  const fields = definition.nodes?.find((n) => n.type === 'start')?.body?.fields
  const entries: [string, Parameter][] = Object.entries(
    definition.input ?? {},
  ).map(([name, type]) => [name, { type, required: true }])
  if (fields && typeof fields === 'object' && !Array.isArray(fields)) {
    for (const [name, value] of Object.entries(fields)) {
      if (!value || typeof value !== 'object') continue
      const f = value as Parameter
      entries.push([
        name,
        {
          type: String(f.type),
          required: f.required === true,
          default: f.default,
          options: Array.isArray(f.options) ? f.options.map(String) : undefined,
        },
      ])
    }
  }
  return Object.fromEntries(entries)
}

export function defaultInput(d: Definition) {
  return JSON.stringify(
    Object.fromEntries(
      Object.entries(parameters(d))
        .filter(([, field]) => field.default !== undefined)
        .map(([key, field]) => [key, field.default]),
    ),
    null,
    2,
  )
}

export function checkInput(d: Definition, input: Record<string, unknown>) {
  const fields = parameters(d)
  for (const [key, field] of Object.entries(fields)) {
    const v = Object.hasOwn(input, key) ? input[key] : field.default
    if (v === undefined && !field.required) continue
    if (
      v === undefined ||
      v === null ||
      (v === '' && field.required && !Object.hasOwn(d.input ?? {}, key))
    )
      throw new Error('请填写参数 ' + key)
    const valid =
      field.type === 'select'
        ? typeof v === 'string' && field.options?.includes(v)
        : field.type === 'integer'
          ? Number.isInteger(v)
          : field.type === 'array'
            ? Array.isArray(v)
            : typeof v === field.type && !Array.isArray(v)
    if (!valid)
      throw new Error(key + ' 需要 ' + field.type + ' 类型或有效选项。')
  }
  for (const key of Object.keys(input))
    if (!Object.hasOwn(fields, key)) throw new Error('未声明的参数 ' + key)
}

export function basicNode(type: string, id: string): WorkflowNode {
  const body =
    type === 'start'
      ? {
          fields: {
            name: { type: 'string', required: true, default: 'World' },
          },
        }
      : type === 'template'
        ? { text: 'Hello, {{input.name}}!' }
        : { fields: { message: '' } }
  return { type, id, body, execution_policy: 'replay_safe' }
}
export function helloWorld(): Definition {
  return {
    name: 'hello_world',
    nodes: [
      basicNode('start', 'start'),
      {
        ...basicNode('template', 'greeting'),
        depends_on: ['start'],
        body: { text: 'Hello, {{dependencies.start.name}}!' },
      },
      {
        ...basicNode('output', 'result'),
        depends_on: ['greeting'],
        body: { fields: { message: '{{dependencies.greeting}}' } },
      },
    ],
  }
}
export function extractExample(): Definition {
  return {
    name: 'extract_name',
    nodes: [
      basicNode('start', 'start'),
      {
        id: 'name',
        type: 'extract',
        depends_on: ['start'],
        body: { path: '/name' },
        execution_policy: 'replay_safe',
      },
      {
        ...basicNode('output', 'result'),
        depends_on: ['name'],
        body: {
          fields: {
            name: '{{dependencies.name.value}}',
            found: '{{dependencies.name.found}}',
          },
        },
      },
    ],
  }
}

// Pin source URLs to the analyzed revision. Only user context is editable at run time.
export function editableAnalysis({
  definition,
  input,
}: ReturnType<typeof buildAnalysis>): Definition {
  const fields = Object.fromEntries(
    Object.entries(input).map(([k, v]) => [
      k,
      k.endsWith('_url')
        ? { type: 'select', options: [v], required: true, default: v }
        : { type: 'string', required: k === 'question', default: v },
    ]),
  )
  const start = { ...basicNode('start', 'context'), body: { fields } }
  const nodes = (definition.nodes ?? []).map((node) =>
    node.type === 'http' ? { ...node, depends_on: ['context'] } : node,
  )
  return { name: definition.name, nodes: [start, ...nodes] }
}

export function repositoryExample(latest = false) {
  return editableAnalysis(
    buildAnalysis(latest ? 'release' : 'research', {
      repo: 'https://github.com/etcd-io/etcd',
      release: latest ? 'https://github.com/etcd-io/etcd/releases/latest' : '',
      background: '',
      relationship: '技术参考',
      question: '',
    }),
  )
}

export function repositoryLookup(): Definition {
  return {
    name: 'github_lookup',
    nodes: [
      {
        ...basicNode('start', 'start'),
        body: {
          fields: {
            owner: { type: 'string', default: 'etcd-io', required: true },
            repository: { type: 'string', default: 'etcd', required: true },
          },
        },
      },
      {
        id: 'repo',
        type: 'http',
        method: 'GET',
        depends_on: ['start'],
        url: 'https://api.github.com/repos/{{input.owner}}/{{input.repository}}',
        timeout: '30s',
        headers: { Accept: 'application/vnd.github+json' },
        execution_policy: 'replay_safe',
      },
      {
        id: 'name',
        type: 'extract',
        depends_on: ['repo'],
        body: { path: '/body/full_name' },
        execution_policy: 'replay_safe',
      },
      {
        ...basicNode('output', 'result'),
        depends_on: ['name'],
        body: { fields: { repository: '{{dependencies.name.value}}' } },
      },
    ],
  }
}

export function branchExample(): Definition {
  return {
    name: 'branches',
    nodes: [
      {
        id: 'input_age',
        type: 'start',
        body: { fields: { age: { type: 'number', default: 18 } } },
      },
      {
        id: 'check',
        type: 'if',
        depends_on: ['input_age'],
        body: { path: '/age', operator: 'gte', value: 18 },
      },
      {
        id: 'adult',
        type: 'template',
        depends_on: ['check'],
        when: { node: 'check', branch: 'true' },
        body: { text: '已满 18 岁' },
      },
      {
        id: 'welcome',
        type: 'template',
        depends_on: ['adult'],
        body: { text: '{{dependencies.adult}}，可直接参加。' },
      },
      {
        id: 'minor',
        type: 'template',
        depends_on: ['check'],
        when: { node: 'check', branch: 'false' },
        body: { text: '未满 18 岁，请由监护人陪同。' },
      },
      {
        id: 'join',
        type: 'merge',
        depends_on: ['welcome', 'minor'],
        join: 'selected_success',
        body: { strategy: 'summary' },
      },
      {
        id: 'result',
        type: 'output',
        depends_on: ['join'],
        body: { fields: { decision: '{{dependencies.join}}' } },
      },
    ],
  }
}
