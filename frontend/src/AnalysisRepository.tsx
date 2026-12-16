import { useEffect, useId, useState } from 'react'
import { Search } from 'lucide-react'
import { normalizeRepository } from './repositoryContext'

type Candidate = { repo: string; description: string }

export function AnalysisRepository({
  value,
  onChange,
  onSelect,
}: {
  value: string
  onChange: (value: string) => void
  onSelect: (repo: string) => void
}) {
  const id = useId()
  const [focused, setFocused] = useState(false)
  const [active, setActive] = useState(-1)
  const [result, setResult] = useState<{
    query: string
    items: Candidate[]
    message?: string
  }>()
  const input = value.trim()
  const direct = normalizeRepository(input)
  const looksLikeLink = /[/:]/.test(input)
  const query = !direct && !looksLikeLink && input.length >= 3 ? input : ''
  useEffect(() => {
    if (!query || !focused) return
    const controller = new AbortController()
    const timer = window.setTimeout(async () => {
      try {
        const response = await fetch(
          `https://api.github.com/search/repositories?per_page=5&q=${encodeURIComponent(query + ' is:public')}`,
          {
            credentials: 'omit',
            headers: { Accept: 'application/vnd.github+json' },
            signal: AbortSignal.any([
              controller.signal,
              AbortSignal.timeout(10000),
            ]),
          },
        )
        if (!response.ok) {
          throw new Error(
            response.status === 403 || response.status === 429
              ? 'GitHub 搜索受限，可直接粘贴仓库地址。'
              : 'GitHub 搜索失败，可直接粘贴仓库地址。',
          )
        }
        const data: unknown = await response.json()
        if (
          !data ||
          typeof data !== 'object' ||
          !('items' in data) ||
          !Array.isArray(data.items)
        )
          throw new Error('GitHub 返回的搜索结果无法读取。')
        const items = data.items.flatMap((item: unknown) => {
          if (
            !item ||
            typeof item !== 'object' ||
            !('html_url' in item) ||
            typeof item.html_url !== 'string'
          )
            return []
          const repo = normalizeRepository(item.html_url)
          if (!repo) return []
          return [
            {
              repo,
              description:
                'description' in item && typeof item.description === 'string'
                  ? item.description
                  : '',
            },
          ]
        })
        if (!controller.signal.aborted)
          setResult({
            query,
            items,
            message: items.length
              ? undefined
              : '未找到公开仓库，试试输入 owner/repo 或粘贴完整链接。',
          })
      } catch (error) {
        if (!controller.signal.aborted)
          setResult({
            query,
            items: [],
            message:
              error instanceof Error && error.message.startsWith('GitHub')
                ? error.message
                : '无法连接 GitHub，可直接粘贴仓库地址。',
          })
      }
    }, 350)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [query, focused])
  const matches =
    focused && query && result?.query === query ? result.items : []
  const status =
    focused && query
      ? result?.query === query
        ? result.message
        : '正在搜索 GitHub…'
      : focused && looksLikeLink && !direct
        ? '请输入 owner/repo 或公开 GitHub 仓库地址。'
        : undefined

  function choose(repo: string) {
    onSelect(repo)
    setActive(-1)
    setFocused(false)
  }

  return (
    <div className="analysis-repository">
      <label htmlFor={id}>GitHub 仓库</label>
      <div className="analysis-repository-input">
        <Search size={16} aria-hidden />
        <input
          id={id}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={matches.length > 0}
          aria-controls={`${id}-results`}
          aria-activedescendant={
            matches[active] ? `${id}-option-${active}` : undefined
          }
          value={value}
          autoComplete="off"
          spellCheck={false}
          maxLength={300}
          onFocus={() => setFocused(true)}
          onBlur={() => {
            setFocused(false)
            setActive(-1)
          }}
          onChange={(event) => {
            onChange(event.target.value)
            setActive(-1)
            setFocused(true)
          }}
          onKeyDown={(event) => {
            if (event.key === 'Escape') {
              setFocused(false)
              setActive(-1)
            } else if (
              event.key === 'Enter' &&
              !event.ctrlKey &&
              !event.metaKey
            ) {
              event.preventDefault()
              const candidate = matches[active]?.repo ?? direct
              if (candidate) choose(candidate)
            } else if (
              matches.length &&
              (event.key === 'ArrowDown' || event.key === 'ArrowUp')
            ) {
              event.preventDefault()
              const next =
                event.key === 'ArrowDown'
                  ? active + 1
                  : active === -1
                    ? matches.length - 1
                    : active - 1
              setActive((next + matches.length) % matches.length)
            }
          }}
          placeholder="搜索关键词，或粘贴 owner/repo"
        />
      </div>
      <ul
        id={`${id}-results`}
        role="listbox"
        aria-label="匹配的公开仓库"
        className="analysis-repo-results"
        hidden={!matches.length}
      >
        {matches.map(({ repo, description }, index) => (
          <li
            key={repo}
            id={`${id}-option-${index}`}
            role="option"
            aria-selected={index === active}
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => choose(repo)}
          >
            <strong>{repo}</strong>
            {description && <small title={description}>{description}</small>}
          </li>
        ))}
      </ul>
      {status && (
        <p className="analysis-feedback" role="status">
          {status}
        </p>
      )}
    </div>
  )
}
