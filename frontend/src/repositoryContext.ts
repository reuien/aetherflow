export interface RepositoryContext {
  repo: string
  from?: string
  to?: string
  filter?: string
}

export const compareRoute = /^\/components(?:\/([^/?]+))?\/compare(?:\?(.*))?$/

export function githubRepoId(value: string) {
  return (
    /^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}\/[a-zA-Z0-9_.-]{1,100}$/.test(value) &&
    !value.endsWith('/.') &&
    !value.endsWith('/..')
  )
}

export function normalizeRepository(value: string): string | undefined {
  let input = value.trim()
  if (input.startsWith('https://')) {
    try {
      const url = new URL(input)
      if (
        url.host !== 'github.com' ||
        url.username ||
        url.password ||
        url.search ||
        url.hash
      )
        return undefined
      input = url.pathname
        .slice(1)
        .replace(/\/$/, '')
        .replace(/\.git$/, '')
    } catch {
      return undefined
    }
  }
  return githubRepoId(input) ? input : undefined
}

export function readCompare(path: string): RepositoryContext | undefined {
  const match = path.match(compareRoute)
  if (!match?.[1]) return undefined
  let repo: string
  try {
    repo = decodeURIComponent(match[1])
  } catch {
    return undefined
  }
  if (!githubRepoId(repo)) return undefined
  const params = new URLSearchParams(match[2])
  return {
    repo,
    from: params.get('from') || undefined,
    to: params.get('to') || undefined,
    filter: params.get('filter') || undefined,
  }
}

export function comparisonPath(context?: RepositoryContext) {
  if (!context) return '/components/compare'
  const query = new URLSearchParams()
  if (context.from) query.set('from', context.from)
  if (context.to) query.set('to', context.to)
  if (context.filter) query.set('filter', context.filter)
  const search = query.toString()
  return `/components/${encodeURIComponent(context.repo)}/compare${search ? `?${search}` : ''}`
}

const preferenceKey = 'aetherflow:workspace-repo'

export function storedContext() {
  try {
    return readCompare(sessionStorage.getItem(preferenceKey) || '')
  } catch {
    return undefined
  }
}

export function rememberContext(context: RepositoryContext) {
  try {
    sessionStorage.setItem(preferenceKey, comparisonPath(context))
  } catch {
    // The workspace remains usable with browser storage disabled.
  }
}
