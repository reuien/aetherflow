import { useEffect, useRef, useState } from 'react'
import { ArrowRight, GitCompare } from 'lucide-react'
import { api, errorMessage } from './api'
import { ErrorBanner, Field } from './components'
import { rememberRun } from './graph'
import {
  analysisSubmissionKey,
  clearAnalysisSubmission,
} from './analysisSubmission'
import {
  analysisLabels,
  analysisNames,
  buildAnalysis,
  type AnalysisMode,
} from './analysisWorkflows'

import { repoParts, releaseParts } from './analysisSources'
import {
  comparisonPath,
  normalizeRepository,
  type RepositoryContext,
} from './repositoryContext'

export function Analysis({
  navigate,
  repository,
  onRepository,
}: {
  navigate: (path: string) => void
  repository?: RepositoryContext
  onRepository: (repo: string) => void
}) {
  const [mode, setMode] = useState<AnalysisMode>('release')
  const [question, setQuestion] = useState('')
  const contextRepo = repository?.repo
  const contextRelease =
    contextRepo && repository?.to
      ? `https://github.com/${contextRepo}/releases/tag/${encodeURIComponent(repository.to)}`
      : ''
  const [repo, setRepo] = useState(
    contextRepo ? `https://github.com/${contextRepo}` : '',
  )
  const [release, setRelease] = useState(contextRelease)
  const previousContextRelease = useRef(contextRelease)
  useEffect(() => {
    if (contextRepo) setRepo(`https://github.com/${contextRepo}`)
  }, [contextRepo])
  useEffect(() => {
    const previous = previousContextRelease.current
    previousContextRelease.current = contextRelease
    setRelease((current) => (current === previous ? contextRelease : current))
  }, [contextRelease])
  function confirmRepo(input: string) {
    const parsed = normalizeRepository(input)
    if (parsed) onRepository(parsed)
  }
  const [omitReadme, setOmitReadme] = useState(false)
  const [background, setBackground] = useState('')
  const [relationship, setRelationship] = useState('技术参考')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [search, setSearch] = useState('')
  const [candidates, setCandidates] = useState<
    Array<{ name: string; url: string; description: string }>
  >([])
  const [searchStatus, setSearchStatus] = useState('')
  const pending = useRef<
    { body: string; key: string; digest?: string } | undefined
  >(undefined)
  useEffect(() => {
    const query = search.trim()
    if (query.length < 3) {
      setCandidates([])
      setSearchStatus('')
      return
    }
    const controller = new AbortController()
    setCandidates([])
    setSearchStatus('等待搜索…')
    const timer = window.setTimeout(async () => {
      setSearchStatus('正在搜索 GitHub…')
      try {
        const response = await fetch(
          `https://api.github.com/search/repositories?per_page=5&q=${encodeURIComponent(query)}`,
          {
            signal: AbortSignal.any([
              controller.signal,
              AbortSignal.timeout(10000),
            ]),
            headers: { Accept: 'application/vnd.github+json' },
          },
        )
        if (!response.ok)
          throw new Error(
            response.status === 403 || response.status === 429
              ? '搜索受限，请稍后重试或手动填写仓库链接。'
              : '搜索暂不可用，请手动填写仓库链接。',
          )
        const body: unknown = await response.json()
        if (
          !body ||
          typeof body !== 'object' ||
          !('items' in body) ||
          !Array.isArray(body.items)
        )
          throw new Error('搜索结果无法识别，请手动填写仓库链接。')
        const results = body.items.flatMap((item: unknown) => {
          if (
            !item ||
            typeof item !== 'object' ||
            !('html_url' in item) ||
            typeof item.html_url !== 'string'
          )
            return []
          try {
            const [owner, name] = repoParts(item.html_url)
            return [
              {
                name: `${owner}/${name}`,
                url: `https://github.com/${owner}/${name}`,
                description:
                  'description' in item && typeof item.description === 'string'
                    ? item.description
                    : '',
              },
            ]
          } catch {
            return []
          }
        })
        if (!controller.signal.aborted) {
          setCandidates(results)
          setSearchStatus(
            results.length
              ? '选择符合预期的仓库'
              : '没有找到匹配仓库，可以手动填写链接。',
          )
        }
      } catch (e) {
        if (!controller.signal.aborted) {
          setCandidates([])
          setSearchStatus(
            e instanceof Error && e.name === 'TimeoutError'
              ? '搜索超时，请检查网络或手动填写链接。'
              : e instanceof Error && e.message.startsWith('搜索')
                ? e.message
                : '无法连接 GitHub，请检查网络或手动填写链接。',
          )
        }
      }
    }, 500)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [search])
  let suggestedRepo = ''
  try {
    const [owner, name] = releaseParts(release)
    suggestedRepo = `https://github.com/${owner}/${name}`
  } catch {
    // A partially entered link is not yet a candidate.
  }
  async function submit(event: React.FormEvent) {
    event.preventDefault()
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const { definition, input } = buildAnalysis(mode, {
        repo,
        release,
        background,
        relationship,
        question,
        omitReadme,
      })
      const body = JSON.stringify({ definition, input })
      pending.current = await analysisSubmissionKey(body, pending.current)
      const result = await api.submit(definition, input, pending.current.key)
      if (!result?.run || typeof result.run.id !== 'string' || !result.run.id)
        throw new Error('服务返回的执行信息不完整，请先查看执行记录后再重试。')
      clearAnalysisSubmission(pending.current.digest)
      pending.current = undefined
      rememberRun(result.run.id, definition)
      navigate(`/runs/${result.run.id}`)
    } catch (e) {
      setError(
        e instanceof TypeError || e instanceof URIError
          ? '链接格式无效，请检查后重试。'
          : errorMessage(e),
      )
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <header className="page-header analysis-header">
        <div>
          <h1>项目资料分析</h1>
          <p>基于公开仓库资料，调研项目、分析版本或提出问题。</p>
        </div>
        {repository && (
          <a
            className="button secondary"
            href={`#${comparisonPath(repository)}`}
          >
            <GitCompare size={15} />
            对比版本
          </a>
        )}
      </header>
      <div className="analysis-layout">
        <section className="panel analysis-panel">
          <div className="analysis-panel-heading">
            <h2>分析设置</h2>
          </div>
          <form onSubmit={submit} className="analysis-form">
            <Field label="分析类型">
              <select
                value={mode}
                onChange={(e) => {
                  setMode(e.target.value as AnalysisMode)
                  setError('')
                }}
              >
                {(['research', 'release', 'question'] as const).map((item) => (
                  <option key={item} value={item}>
                    {analysisLabels[analysisNames[item]]}
                  </option>
                ))}
              </select>
            </Field>
            <div className="analysis-form-section">
              <div>
                <strong>资料来源</strong>
                <small>
                  {mode === 'release'
                    ? '公开仓库及指定版本'
                    : '公开 GitHub 仓库'}
                </small>
              </div>
            </div>
            <Field
              label="搜索公开仓库"
              help="输入至少 3 个字符，搜索词会发送给 GitHub。选择候选后填入链接。"
            >
              <input
                value={search}
                maxLength={150}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="例如：dbos-transact-golang"
              />
            </Field>
            {searchStatus && (
              <p className="repo-search-status" role="status">
                {searchStatus}
              </p>
            )}
            {candidates.length > 0 && (
              <ul className="repo-candidates">
                {candidates.map((candidate) => (
                  <li key={candidate.url}>
                    <button
                      type="button"
                      onClick={() => {
                        setRepo(candidate.url)
                        confirmRepo(candidate.url)
                        setSearch('')
                      }}
                    >
                      <strong title={candidate.name}>{candidate.name}</strong>
                      {candidate.description && (
                        <small title={candidate.description}>
                          {candidate.description}
                        </small>
                      )}
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <Field label="项目仓库链接">
              <input
                type="url"
                required
                value={repo}
                onChange={(e) => setRepo(e.target.value)}
                onBlur={(e) => confirmRepo(e.target.value)}
                placeholder="https://github.com/组织名/仓库名"
              />
            </Field>
            {mode === 'release' && (
              <Field label="Release 链接">
                <input
                  type="url"
                  required
                  value={release}
                  onChange={(e) => setRelease(e.target.value)}
                  placeholder="https://github.com/组织名/仓库名/releases/tag/版本"
                />
              </Field>
            )}
            {mode === 'release' &&
              suggestedRepo &&
              suggestedRepo.toLowerCase() !==
                repo.trim().replace(/\/$/, '').toLowerCase() && (
                <div className="repo-suggestion">
                  <span>
                    从 Release 链接识别到：<strong>{suggestedRepo}</strong>
                  </span>
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => {
                      setRepo(suggestedRepo)
                      confirmRepo(suggestedRepo)
                    }}
                  >
                    使用此仓库
                  </button>
                </div>
              )}
            {mode === 'release' && (
              <label className="readme-option">
                <input
                  type="checkbox"
                  checked={omitReadme}
                  onChange={(event) => setOmitReadme(event.target.checked)}
                />
                跳过 README，仅使用仓库信息与 Release
              </label>
            )}
            <div className="analysis-form-section context-heading">
              <div>
                <strong>分析上下文</strong>
              </div>
            </div>
            {mode === 'question' && (
              <Field
                label="你想了解什么"
                help="回答只基于已获取的仓库信息和 README。"
              >
                <textarea
                  rows={4}
                  required
                  maxLength={4000}
                  value={question}
                  onChange={(e) => setQuestion(e.target.value)}
                  placeholder="例如：这个项目提供哪些故障恢复能力？"
                />
              </Field>
            )}
            <Field label="项目与组件的关系">
              <select
                value={relationship}
                onChange={(e) => setRelationship(e.target.value)}
              >
                <option>技术参考</option>
                <option>实际依赖</option>
              </select>
            </Field>
            <Field
              label="项目背景与关注点"
              help="可补充现有架构、使用版本和希望重点了解的问题。"
            >
              <textarea
                rows={5}
                maxLength={12000}
                value={background}
                onChange={(e) => setBackground(e.target.value)}
                placeholder="例如：我们正在构建一个 Go 工作流平台，希望了解持久化和故障恢复方面的变化。"
              />
            </Field>
            <ErrorBanner message={error} />
            <div className="analysis-submit">
              <span>模型调用可能产生费用</span>
              <button className="button primary" disabled={busy}>
                {busy ? '提交中…' : '开始分析'}
                {!busy && <ArrowRight size={16} />}
              </button>
            </div>
          </form>
        </section>
        <aside className="analysis-aside" aria-label="分析范围">
          <h2>分析范围</h2>
          <dl>
            <div>
              <dt>开源项目调研</dt>
              <dd>公开仓库资料与 README。</dd>
            </div>
            <div>
              <dt>版本更新分析</dt>
              <dd>发布说明与项目背景。没有 README 时可跳过。</dd>
            </div>
            <div>
              <dt>项目资料问答</dt>
              <dd>基于仓库资料和 README 回答问题。</dd>
            </div>
          </dl>
          <p>分析结论以获取的资料为准，源码验证需要单独完成。</p>
        </aside>
      </div>
    </>
  )
}
