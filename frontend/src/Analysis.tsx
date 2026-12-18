import { editableAnalysis } from './workflowBasics'
import type { Definition } from './types'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowRight, GitCompare } from 'lucide-react'
import { usePublishedVersions, useRepositoryTags } from './api/versionsApi'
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
  type AnalysisVersionSource,
} from './analysisWorkflows'
import { AnalysisRepository } from './AnalysisRepository'
import { releaseParts } from './analysisSources'
import {
  comparisonPath,
  normalizeRepository,
  type RepositoryContext,
} from './repositoryContext'
import './analysis.css'

type VersionOption = { tag: string; commit?: string }

function versionSource(
  repo: string,
  option: VersionOption,
): AnalysisVersionSource {
  return {
    url: `https://github.com/${repo}/releases/tag/${encodeURIComponent(option.tag)}`,
    commit: option.commit,
  }
}

export function Analysis({
  navigate,
  repository,
  onRepository,
  onEdit,
}: {
  navigate: (path: string) => void
  repository?: RepositoryContext
  onRepository: (repo: string) => void
  onEdit: (definition: Definition) => void
}) {
  const [mode, setMode] = useState<AnalysisMode>('release')
  const [question, setQuestion] = useState('')
  const [repoInput, setRepoInput] = useState(repository?.repo ?? '')
  const [selection, setSelection] = useState<{
    repo: string
    from?: string
    to?: string
    manual?: string
  }>()
  const contextRepo = repository?.repo ?? ''
  const parsedRepo = normalizeRepository(repoInput)
  const repo =
    parsedRepo?.toLowerCase() === contextRepo.toLowerCase() ? contextRepo : ''

  useEffect(() => setRepoInput(contextRepo), [contextRepo])
  useEffect(() => {
    if (!parsedRepo || repo) return
    const timer = window.setTimeout(() => onRepository(parsedRepo), 350)
    return () => window.clearTimeout(timer)
  }, [parsedRepo, repo, onRepository])

  function selectRepo(next: string) {
    setRepoInput(next)
    onRepository(next)
    setError('')
  }

  const releaseMode = mode === 'release'
  const releases = usePublishedVersions(repo, releaseMode)
  const tags = useRepositoryTags(repo, releaseMode)
  const published = releases.data?.releases ?? []
  const versions = new Map<string, VersionOption>()
  for (const { version } of published) versions.set(version, { tag: version })
  for (const { tag, sha } of tags.data?.tags ?? []) {
    if (!versions.has(tag)) versions.set(tag, { tag, commit: sha })
  }
  const options = Array.from(versions.values()).filter(
    ({ tag }) => tag.length <= 200,
  )
  const current = selection?.repo === repo ? selection : undefined
  const validOptions = new Map(options.map((option) => [option.tag, option]))
  const from = validOptions.get(current?.from ?? repository?.from ?? '')
  const to =
    validOptions.get(current?.to ?? repository?.to ?? '') ??
    (releases.isPending ? undefined : options[0])
  const manual = current?.manual ?? ''
  const baseline = from && versionSource(repo, from)
  let target: AnalysisVersionSource | undefined = to && versionSource(repo, to)
  let targetTag = to?.tag
  let manualError = ''
  if (manual.trim()) {
    try {
      const [owner, name, tag] = releaseParts(manual)
      if (`${owner}/${name}`.toLowerCase() !== repo.toLowerCase())
        throw new Error('Release 链接必须属于当前仓库。')
      target = versionSource(repo, { tag })
      targetTag = tag
    } catch (e) {
      manualError =
        e instanceof TypeError || e instanceof URIError
          ? '请输入有效的 GitHub Release 链接。'
          : errorMessage(e)
      target = undefined
    }
  }

  const setVersion = (key: 'from' | 'to' | 'manual', value: string) => {
    setSelection({ ...current, repo, [key]: value })
    setError('')
  }
  const [omitReadme, setOmitReadme] = useState(false)
  const [background, setBackground] = useState('')
  const [relationship, setRelationship] = useState('技术参考')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const form = useRef<HTMLFormElement>(null)
  const inFlight = useRef(false)
  const pending = useRef<
    { body: string; key: string; digest?: string } | undefined
  >(undefined)
  useEffect(() => {
    const shortcut = (event: KeyboardEvent) => {
      if (
        event.defaultPrevented ||
        event.isComposing ||
        event.key !== 'Enter' ||
        (!event.ctrlKey && !event.metaKey)
      )
        return
      event.preventDefault()
      form.current?.requestSubmit()
    }
    window.addEventListener('keydown', shortcut)
    return () => window.removeEventListener('keydown', shortcut)
  }, [])
  const loadingVersions = !!repo && (releases.isFetching || tags.isFetching)
  const dateOrTag = (option: VersionOption) =>
    `${option.tag} · ${option.commit ? 'Tag' : 'Release'}`
  const reason = !repo
    ? '请选择公开 GitHub 仓库。'
    : releaseMode && manualError
      ? manualError
      : releaseMode && !target
        ? loadingVersions
          ? '正在读取版本…'
          : '请选择目标版本或填写特殊 Release 链接。'
        : releaseMode && from && from.tag === targetTag
          ? '起始版本与目标版本必须不同。'
          : mode === 'question' && !question.trim()
            ? '请先填写问题。'
            : ''

  function currentAnalysis() {
    return buildAnalysis(mode, {
      repo: 'https://github.com/' + repo,
      release: target?.url ?? '',
      releaseCommit: target?.commit,
      baseline,
      background,
      relationship,
      question,
      omitReadme,
    })
  }
  async function submit(event: FormEvent) {
    event.preventDefault()
    if (reason || inFlight.current) return
    inFlight.current = true
    setBusy(true)
    setError('')
    try {
      const { definition, input } = currentAnalysis()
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
          ? '请求未完成，请检查网络和仓库地址后重试。'
          : errorMessage(e),
      )
    } finally {
      inFlight.current = false
      setBusy(false)
    }
  }

  const compare =
    repo && target && from?.tag !== targetTag
      ? comparisonPath({ repo, from: from?.tag, to: targetTag })
      : undefined
  return (
    <form className="research-workbench" ref={form} onSubmit={submit}>
      <header className="research-toolbar">
        <h1>项目资料分析</h1>
        <div className="research-actions">
          <span id="analysis-action-status" role="status">
            {busy ? '正在创建分析任务…' : reason || 'Ctrl / ⌘ + Enter'}
          </span>
          <button
            type="button"
            className="button secondary"
            disabled={busy || !!reason}
            title={reason || '带入当前资料和分析参数，编辑后另存草稿'}
            onClick={() => {
              try {
                onEdit(editableAnalysis(currentAnalysis()))
              } catch (e) {
                setError(errorMessage(e))
              }
            }}
          >
            在编辑器中打开
          </button>
          <button
            type="submit"
            className="button primary"
            disabled={busy || !!reason}
            aria-describedby="analysis-action-status"
            aria-keyshortcuts="Control+Enter Meta+Enter"
          >
            {busy ? '提交中…' : '开始分析'}
            {!busy && <ArrowRight size={15} aria-hidden />}
          </button>
        </div>
      </header>
      <div className="research-body">
        <ErrorBanner message={error} />
        <fieldset className="research-fields" disabled={busy}>
          <div className="research-modes" role="group" aria-label="分析类型">
            {(['research', 'release', 'question'] as const).map((item) => (
              <button
                key={item}
                type="button"
                aria-pressed={mode === item}
                onClick={() => {
                  setMode(item)
                  setError('')
                }}
              >
                {analysisLabels[analysisNames[item]]}
              </button>
            ))}
          </div>
          <section className="research-sources" aria-label="资料来源">
            <AnalysisRepository
              value={repoInput}
              onChange={(value) => {
                setRepoInput(value)
                setError('')
              }}
              onSelect={selectRepo}
            />
            {releaseMode && repo && (
              <>
                <div className="research-version-row">
                  <Field label="起始版本（可选）">
                    <select
                      value={from?.tag ?? ''}
                      onChange={(e) => setVersion('from', e.target.value)}
                      disabled={!options.length}
                    >
                      <option value="">仅分析目标版本</option>
                      {options.map((option) => (
                        <option key={option.tag} value={option.tag}>
                          {dateOrTag(option)}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field label="目标版本">
                    <select
                      value={to?.tag ?? ''}
                      onChange={(e) => setVersion('to', e.target.value)}
                      disabled={!options.length || !!manual.trim()}
                    >
                      {!to && (
                        <option value="">
                          {loadingVersions ? '读取版本中…' : '没有可选版本'}
                        </option>
                      )}
                      {options.map((option) => (
                        <option key={option.tag} value={option.tag}>
                          {dateOrTag(option)}
                        </option>
                      ))}
                    </select>
                  </Field>
                </div>
                {(releases.isError || tags.isError) && (
                  <div className="research-notice" role="status">
                    <span>
                      {releases.isError && tags.isError
                        ? '版本列表暂不可用。'
                        : `${releases.isError ? 'Release' : 'Tag'} 列表暂不可用。`}
                    </span>
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => {
                        if (releases.isError) void releases.refetch()
                        if (tags.isError) void tags.refetch()
                      }}
                    >
                      重试
                    </button>
                  </div>
                )}
                <div className="research-version-meta">
                  {options.length > 0 && (
                    <small>
                      {options.length} 个版本
                      {releases.data?.truncated || tags.data?.truncated
                        ? ' · 仅显示近期版本'
                        : ''}
                    </small>
                  )}
                  {(from?.commit || target?.commit) && (
                    <small>Tag 仅分析其所指提交</small>
                  )}
                  {baseline && target && <small>区间分析比较两端资料</small>}
                  {compare && !from?.commit && !target?.commit && (
                    <a className="text-button" href={`#${compare}`}>
                      <GitCompare size={14} aria-hidden /> 查看版本差异
                    </a>
                  )}
                </div>
                <details className="research-special">
                  <summary>指定特殊 Release 链接</summary>
                  <Field label="Release 链接（可选）">
                    <input
                      type="text"
                      value={manual}
                      onChange={(e) => setVersion('manual', e.target.value)}
                      placeholder="https://github.com/owner/repo/releases/tag/版本"
                      aria-invalid={!!manualError}
                    />
                  </Field>
                </details>
              </>
            )}
            {mode === 'question' && (
              <Field label="你想了解什么">
                <textarea
                  rows={2}
                  maxLength={4000}
                  value={question}
                  onChange={(e) => setQuestion(e.target.value)}
                  placeholder="例如：这个项目提供哪些故障恢复能力？"
                />
              </Field>
            )}
          </section>
          <details className="research-context">
            <summary>
              分析上下文 <span>可选</span>
            </summary>
            <div className="research-context-fields">
              <Field label="项目与组件的关系">
                <select
                  className="relationship-select"
                  value={relationship}
                  onChange={(e) => setRelationship(e.target.value)}
                >
                  <option>技术参考</option>
                  <option>实际依赖</option>
                </select>
              </Field>
              <Field label="项目背景与关注点">
                <textarea
                  rows={2}
                  maxLength={12000}
                  value={background}
                  onChange={(e) => setBackground(e.target.value)}
                  placeholder="架构、当前版本或重点关注的问题"
                />
              </Field>
              {releaseMode && (
                <label className="research-checkbox">
                  <input
                    type="checkbox"
                    checked={omitReadme}
                    onChange={(e) => setOmitReadme(e.target.checked)}
                  />
                  跳过 README
                </label>
              )}
            </div>
          </details>
        </fieldset>
      </div>
    </form>
  )
}
