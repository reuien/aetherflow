import { useQuery } from '@tanstack/react-query'
import { githubRepoId } from '../repositoryContext'

const API = 'https://api.github.com/repos'
const MAX_SOURCE_BYTES = 192_000

export interface VersionDocument {
  id: string
  name: string
  url: string
  text: string
}

export interface PublishedRelease {
  version: string
  name: string
  date: string
  document: VersionDocument
}

interface ReleaseIndex {
  releases: PublishedRelease[]
  truncated: boolean
}

class GitHubError extends Error {
  constructor(readonly status: number) {
    super(
      status === 403 || status === 429
        ? 'GitHub 拒绝了请求或请求额度已用完，请稍后重试。'
        : status === 404
          ? 'GitHub 找不到该公开仓库、版本或文件。'
          : `GitHub 请求失败（HTTP ${status}）。`,
    )
  }
}

function retryGitHub(count: number, error: Error) {
  return count < 1 && (!(error instanceof GitHubError) || error.status >= 500)
}

function repoPath(repo: string) {
  if (!githubRepoId(repo))
    throw new Error('请输入 GitHub 仓库标识，例如组织名/仓库名。')
  return repo.split('/').map(encodeURIComponent).join('/')
}

async function request(
  path: string,
  signal: AbortSignal,
  accept = 'application/vnd.github+json',
) {
  const response = await fetch(`${API}/${path}`, {
    headers: { Accept: accept },
    signal: AbortSignal.any([signal, AbortSignal.timeout(12_000)]),
    credentials: 'omit',
  })
  if (!response.ok) throw new GitHubError(response.status)
  return response
}

function releaseFrom(value: unknown, repo: string): PublishedRelease {
  if (
    typeof value !== 'object' ||
    !value ||
    !('tag_name' in value) ||
    typeof value.tag_name !== 'string' ||
    !('published_at' in value) ||
    typeof value.published_at !== 'string'
  )
    throw new Error('GitHub 返回的发布记录不完整。')
  const version = value.tag_name
  const url = `https://github.com/${repoPath(repo)}/releases/tag/${encodeURIComponent(version)}`
  return {
    version,
    name:
      'name' in value && typeof value.name === 'string' && value.name
        ? value.name
        : version,
    date: value.published_at,
    document: {
      id: url,
      name: `Release ${version}`,
      url,
      text: 'body' in value && typeof value.body === 'string' ? value.body : '',
    },
  }
}

export function usePublishedVersions(repo: string, enabled = true) {
  return useQuery<ReleaseIndex>({
    queryKey: ['compare-release-index', repo],
    enabled: enabled && githubRepoId(repo),
    staleTime: 3 * 60_000,
    retry: retryGitHub,
    queryFn: async ({ signal }) => {
      const response = await request(
        `${repoPath(repo)}/releases?per_page=100`,
        signal,
      )
      const data: unknown = await response.json()
      if (!Array.isArray(data))
        throw new Error('GitHub 返回的版本列表格式不正确。')
      const releases = data
        .filter(
          (entry: unknown) =>
            typeof entry === 'object' &&
            entry !== null &&
            'draft' in entry &&
            entry.draft === false &&
            'published_at' in entry &&
            typeof entry.published_at === 'string',
        )
        .map((entry: unknown) => releaseFrom(entry, repo))
        .sort(
          (a, b) =>
            b.date.localeCompare(a.date) || a.version.localeCompare(b.version),
        )
      return {
        releases,
        truncated: /rel="next"/.test(response.headers.get('link') || ''),
      }
    },
  })
}

export function useRepositoryTags(repo: string, enabled: boolean) {
  return useQuery({
    queryKey: ['repository-tags', repo],
    enabled: enabled && githubRepoId(repo),
    staleTime: 3 * 60_000,
    retry: retryGitHub,
    queryFn: async ({ signal }) => {
      const response = await request(
        `${repoPath(repo)}/tags?per_page=100`,
        signal,
      )
      const data: unknown = await response.json()
      if (!Array.isArray(data))
        throw new Error('GitHub 返回的标签列表格式不正确。')
      const tags = data.flatMap((entry: unknown) => {
        if (
          !entry ||
          typeof entry !== 'object' ||
          !('name' in entry) ||
          typeof entry.name !== 'string' ||
          !('commit' in entry) ||
          !entry.commit ||
          typeof entry.commit !== 'object' ||
          !('sha' in entry.commit) ||
          typeof entry.commit.sha !== 'string' ||
          !/^[a-f0-9]{40}$/i.test(entry.commit.sha)
        )
          return []
        return [{ tag: entry.name, sha: entry.commit.sha }]
      })
      return {
        tags,
        truncated: /rel="next"/.test(response.headers.get('link') || ''),
      }
    },
  })
}

async function readSource(response: Response) {
  const reader = response.body?.getReader()
  if (!reader) return ''
  let size = 0
  let text = ''
  const decoder = new TextDecoder()
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return text + decoder.decode()
      size += value.byteLength
      if (size > MAX_SOURCE_BYTES) {
        await reader.cancel()
        throw new Error('源文件超过当前工作台的 192 KB 阅读上限。')
      }
      text += decoder.decode(value, { stream: true })
    }
  } finally {
    reader.releaseLock()
  }
}

export async function readRepositoryMaterial(repo: string, tag?: string) {
  const signal = AbortSignal.timeout(12_000)
  const path = repoPath(repo)
  if (tag) {
    const response = await request(
      `${path}/releases/tags/${encodeURIComponent(tag)}`,
      signal,
    )
    return releaseFrom(await response.json(), repo).document
  }
  const response = await request(
    `${path}/readme`,
    signal,
    'application/vnd.github.raw+json',
  )
  const url = `https://github.com/${path}#readme`
  return {
    id: url,
    name: `${repo} · README`,
    url,
    text: await readSource(response),
  }
}

async function versionFile(
  repo: string,
  tag: string,
  path: string,
  signal: AbortSignal,
): Promise<VersionDocument | null> {
  const pathSegments = path.split('/').map(encodeURIComponent).join('/')
  try {
    const response = await request(
      `${repoPath(repo)}/contents/${pathSegments}?ref=${encodeURIComponent(tag)}`,
      signal,
      'application/vnd.github.raw+json',
    )
    const url = `https://github.com/${repoPath(repo)}/blob/${encodeURIComponent(tag)}/${pathSegments}`
    return {
      id: url,
      name: `${tag} · ${path}`,
      url,
      text: await readSource(response),
    }
  } catch (error) {
    if (error instanceof GitHubError && error.status === 404) return null
    throw error
  }
}

export function useVersionFiles(
  repo: string,
  from: string,
  to: string,
  file: 'CHANGELOG.md' | 'package.json',
  enabled: boolean,
) {
  return useQuery({
    queryKey: ['compare-version-files', repo, from, to, file],
    enabled,
    retry: retryGitHub,
    staleTime: 3 * 60_000,
    queryFn: async ({ signal }) => {
      const [before, after] = await Promise.all([
        versionFile(repo, from, file, signal),
        versionFile(repo, to, file, signal),
      ])
      return { before, after }
    },
  })
}

export interface AffectedFile {
  path: string
  line: number
  impact: string
  url?: string
}

export function useAffectedFiles(
  repo: string,
  from: string,
  to: string,
  enabled: boolean,
) {
  const configured = import.meta.env.VITE_AETHERFLOW_CALLER_SCAN === 'true'
  const query = useQuery({
    queryKey: ['compare-caller-scan', repo, from, to],
    enabled: enabled && configured,
    retry: false,
    queryFn: async ({ signal }): Promise<AffectedFile[]> => {
      const params = new URLSearchParams({ from, to })
      const response = await fetch(
        `/v1/components/${encodeURIComponent(repo)}/compare/affected-files?${params}`,
        {
          signal: AbortSignal.any([signal, AbortSignal.timeout(12_000)]),
          headers: { Accept: 'application/json' },
        },
      )
      if (!response.ok)
        throw new Error(`调用方扫描结果读取失败（HTTP ${response.status}）。`)
      const data: unknown = await response.json()
      if (
        !data ||
        typeof data !== 'object' ||
        !('files' in data) ||
        !Array.isArray(data.files)
      )
        throw new Error('调用方扫描没有返回有效的文件列表。')
      return data.files.map((file: unknown) => {
        if (
          !file ||
          typeof file !== 'object' ||
          !('path' in file) ||
          typeof file.path !== 'string' ||
          !file.path.trim() ||
          /[\r\n\u0000]/.test(file.path) ||
          !('line' in file) ||
          typeof file.line !== 'number' ||
          !Number.isSafeInteger(file.line) ||
          file.line < 1 ||
          !('impact' in file) ||
          typeof file.impact !== 'string'
        )
          throw new Error('调用方扫描结果缺少文件路径、有效行号或影响类型。')
        let url: string | undefined
        if ('url' in file && typeof file.url === 'string') {
          try {
            const candidate = new URL(file.url)
            if (
              candidate.protocol === 'https:' &&
              candidate.hostname === 'github.com' &&
              !candidate.username &&
              !candidate.password &&
              !candidate.port &&
              /^\/[^/]+\/[^/]+\/blob\//.test(candidate.pathname)
            ) {
              candidate.hash = `L${file.line}`
              url = candidate.href
            }
          } catch {
            /* The file can still be located by copying its path. */
          }
        }
        return { path: file.path, line: file.line, impact: file.impact, url }
      })
    },
  })
  return { configured, query }
}
