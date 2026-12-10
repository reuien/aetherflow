import semver from 'semver'
import { findNodeAtLocation, parseTree, type ParseError } from 'jsonc-parser'
import type { PublishedRelease, VersionDocument } from '../../api/versionsApi'
import type { CitationData } from '../citations/citationRange'

export const changeLabels = {
  all: '全部',
  breaking: 'Breaking',
  added: '新增',
  changed: '变更',
  fixed: '修复',
  removed: '移除',
  unclassified: '未分类',
} as const

export type ChangeKind = Exclude<keyof typeof changeLabels, 'all'>
export type ChangeFilter = keyof typeof changeLabels
export interface EvidenceReference {
  citation: CitationData
  document: VersionDocument
}
export interface ChangeItem {
  kind: ChangeKind
  text: string
  evidence: EvidenceReference
  migration?: string
}

function sectionKind(heading: string): ChangeKind {
  if (/breaking|不兼容|破坏性/i.test(heading)) return 'breaking'
  if (/^(added|features?)(\b|$)|新增/i.test(heading)) return 'added'
  if (/^(changed|improvements?)(\b|$)|变更/i.test(heading)) return 'changed'
  if (/^(fixed|bug fixes)(\b|$)|修复/i.test(heading)) return 'fixed'
  if (/^(removed|removals?)(\b|$)|移除/i.test(heading)) return 'removed'
  return 'unclassified'
}

function migrationUrl(text: string, base: string) {
  const match = text.match(
    /\[([^\]]*(?:migrat|升级指南|迁移)[^\]]*)\]\(([^\s)]+)\)/i,
  )
  if (!match) return undefined
  try {
    const url = new URL(match[2], base)
    if (url.protocol === 'https:' && !url.username && !url.password)
      return url.href
  } catch {
    return undefined
  }
}

export function releaseChanges(release: PublishedRelease): ChangeItem[] {
  const source = release.document
  const result: ChangeItem[] = []
  let section: ChangeKind = 'unclassified'
  let fence: string | undefined
  for (const [index, raw] of source.text.split(/\r\n|\r|\n/).entries()) {
    const line = raw.trim()
    const delimiter = line.match(/^(`{3,}|~{3,})/)?.[1]
    if (
      delimiter &&
      (!fence ||
        (delimiter[0] === fence[0] && delimiter.length >= fence.length))
    ) {
      fence = fence ? undefined : delimiter
      continue
    }
    if (fence || !line) continue
    const heading = line.match(/^#{1,6}\s+(.+)/)
    if (heading) {
      section = sectionKind(heading[1])
      continue
    }
    const bullet = line.match(/^(?:[-*+]\s+|\d+\.\s+)(.+)/)?.[1]
    if (
      !bullet &&
      section === 'unclassified' &&
      !/^breaking change\b/i.test(line)
    )
      continue
    const text = bullet || line
    const kind =
      /\bBREAKING(?:[ -]CHANGE(?:S)?\b|\s*:)|^[a-z]+(?:\([^)]+\))?!:/i.test(
        text,
      )
        ? 'breaking'
        : section
    result.push({
      kind,
      text,
      evidence: {
        document: source,
        citation: {
          doc_id: source.id,
          doc_name: source.name,
          line_start: index + 1,
          line_end: index + 1,
          chunk_text: raw,
        },
      },
      migration:
        kind === 'breaking' ? migrationUrl(text, source.url) : undefined,
    })
  }
  if (!result.length && source.text.trim()) {
    const first =
      source.text.split(/\r\n|\r|\n/).findIndex((line) => line.trim()) + 1
    const excerpt = source.text.split(/\r\n|\r|\n/)[first - 1]
    result.push({
      kind: 'unclassified',
      text: excerpt,
      evidence: {
        document: source,
        citation: {
          doc_id: source.id,
          doc_name: source.name,
          line_start: first,
          line_end: first,
          chunk_text: excerpt,
        },
      },
    })
  }
  return result
}

function manifestPeers(document: VersionDocument | null) {
  const peers = new Map<
    string,
    { range: string; evidence: EvidenceReference }
  >()
  if (!document) return peers
  const errors: ParseError[] = []
  const root = parseTree(document.text, errors, {
    disallowComments: true,
    allowTrailingComma: false,
  })
  if (errors.length || root?.type !== 'object')
    throw new Error(`${document.name} 不是有效的 package.json。`)
  const group = findNodeAtLocation(root, ['peerDependencies'])
  if (group && group.type !== 'object')
    throw new Error(`${document.name} 的 peerDependencies 格式无效。`)
  for (const property of group?.children || []) {
    const [key, value] = property.children || []
    if (
      typeof key?.value !== 'string' ||
      typeof value?.value !== 'string' ||
      peers.has(key.value)
    )
      throw new Error(
        `${document.name} 的 peerDependencies 存在重复键或非字符串版本范围。`,
      )
    const end = property.offset + property.length
    peers.set(key.value, {
      range: value.value,
      evidence: {
        document,
        citation: {
          doc_id: document.id,
          doc_name: document.name,
          char_start: property.offset,
          char_end: end,
          chunk_text: document.text.slice(property.offset, end),
        },
      },
    })
  }
  return peers
}

function peerRisk(from?: string, to?: string) {
  if (from === undefined) return '升级前检查是否满足新增依赖'
  if (to === undefined) return '已移除声明，检查运行期依赖'
  if (!semver.validRange(from) || !semver.validRange(to))
    return '非 SemVer 范围，需人工检查'
  if (!semver.intersects(from, to)) return '高风险 · 版本范围无交集'
  if (!semver.subset(from, to)) return '潜在冲突 · 原范围有部分版本不再匹配'
  return '原范围仍被覆盖'
}

export function peerDifferences(
  before: VersionDocument | null,
  after: VersionDocument | null,
) {
  const oldEntries = manifestPeers(before)
  const newEntries = manifestPeers(after)
  return [...new Set([...oldEntries.keys(), ...newEntries.keys()])]
    .sort()
    .flatMap((name) => {
      const from = oldEntries.get(name)
      const to = newEntries.get(name)
      if (from?.range === to?.range) return []
      const kind = !from ? 'added' : !to ? 'removed' : 'changed'
      return [
        {
          name,
          from,
          to,
          kind: kind as 'added' | 'removed' | 'changed',
          risk: peerRisk(from?.range, to?.range),
        },
      ]
    })
}
