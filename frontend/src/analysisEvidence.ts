import { githubSource } from './analysisSources'
import type { Run } from './types'

const sourceDefinitions = [
  { node: 'project', id: 'S1', title: '仓库元数据' },
  { node: 'readme', id: 'S2', title: 'README' },
  { node: 'release', id: 'S3', title: 'Release 发布说明' },
  { node: 'baseline', id: 'S4', title: '起始版本发布说明' },
] as const

export interface Evidence {
  id: string
  title: string
  text: string
  url?: string
}

function sourceBody(output: unknown) {
  if (!output || typeof output !== 'object' || !('body' in output)) return ''
  return typeof output.body === 'string' ? output.body.trim() : ''
}

export function collectedEvidence(run: Run): Evidence[] {
  const repo = githubSource(run.outputs?.project)
  return sourceDefinitions.flatMap(({ node, id, title }) => {
    const output = run.outputs?.[node]
    const raw = sourceBody(output)
    const state = run.state?.nodes?.[node]
    if (!raw || (state && state.status !== 'SUCCESS')) return []
    const link = node === 'readme' ? repo : githubSource(output)
    if (!link && node !== 'readme') return []
    let text = raw
    let sourceTitle: string = title
    if (node !== 'readme') {
      const data = JSON.parse(raw) as Record<string, unknown>
      const isTagCommit = node !== 'project' && typeof data.sha === 'string'
      if (isTagCommit)
        sourceTitle = node === 'baseline' ? '起始标签提交' : '目标标签提交'
      const fields =
        node === 'project'
          ? [
              'full_name',
              'description',
              'language',
              'default_branch',
              'topics',
              'archived',
            ]
          : isTagCommit
            ? ['sha', 'commit']
            : ['name', 'tag_name', 'published_at', 'body', 'prerelease']
      text = JSON.stringify(
        Object.fromEntries(
          fields.filter((key) => key in data).map((key) => [key, data[key]]),
        ),
        null,
        2,
      )
    }
    return [
      {
        id,
        title: link ? `${sourceTitle} · ${link.title}` : sourceTitle,
        text,
        url: link?.url,
      },
    ]
  })
}

export function readmeGap(run: Run): string {
  const output = run.outputs?.readme
  if (!output || typeof output !== 'object' || !('unavailable' in output))
    return ''
  const reason = output.unavailable
  if (typeof reason !== 'string' || !reason) return ''
  if (reason === 'HTTP 404') return '未找到或不可访问（404）'
  if (/^HTTP [0-9]{3}$/.test(reason)) return '获取失败（' + reason + '）'
  if (reason === 'timeout') return '获取超时'
  if (reason === 'empty') return '内容为空'
  if (reason === 'too_large') return '超出大小限制'
  if (/^(fake_ip_|trusted_dns_)/.test(reason))
    return '请检查代理分流和可信 DNS（' + reason + '）'
  return '网络或读取失败'
}

export function analysisCoverage(run: Run, evidence = collectedEvidence(run)) {
  const nodes = run.state?.nodes || {}
  return sourceDefinitions
    .filter(
      ({ node }) =>
        node !== 'release' || run.workflow === 'technical_change_analysis',
    )
    .filter(
      ({ node }) =>
        node !== 'baseline' || nodes.baseline || run.outputs?.baseline,
    )
    .map((source) => {
      const state = nodes[source.node]
      let status = state?.status || '未运行'
      if (evidence.some((item) => item.id === source.id)) status = '已获取'
      else if (source.node === 'readme' && readmeGap(run))
        status = readmeGap(run)
      else if (status === 'SUCCESS') status = '已完成，来源内容不可用'
      else if (status === 'CANCELLED') status = '已取消'
      else if (status === 'FAILED') {
        const fromRun = run.error?.includes(`node "${source.node}"`)
          ? run.error
          : ''
        const detail = state?.attempts?.at(-1)?.error || fromRun || ''
        if (/status 404\b/i.test(detail)) status = '未找到或不可访问'
        else if (/status (403|429)\b/i.test(detail)) status = '访问受限'
        else if (/timeout|deadline exceeded/i.test(detail)) status = '超时'
        else if (/outside the allowed public network range/i.test(detail))
          status = '被网络策略拦截'
        else status = '获取失败'
      } else if (
        source.node === 'readme' &&
        !state &&
        nodes.release &&
        nodes.report
      )
        status = '本次未选择'
      else if (status === 'RUNNING') status = '获取中'
      else if (status === 'PENDING' || status === 'READY') status = '等待获取'
      else if (status === 'SKIPPED') status = '已跳过'
      return { ...source, status }
    })
}

export function citedText(text: string, sources: Evidence[]) {
  return text.split(/(\[S\d+\])/g).map((part) => ({
    text: part,
    source: sources.find((source) => part === `[${source.id}]`),
    unverified:
      /^\[S\d+\]$/.test(part) &&
      !sources.some((source) => part === `[${source.id}]`),
  }))
}
