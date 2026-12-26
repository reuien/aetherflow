import {
  ReaderDetails,
  responseMime,
  TextReader,
} from './features/citations/TextReader'
import { KnowledgeAnswer, useKnowledgeAnalysis } from './KnowledgeAnswer'
import { knowledgeRequest } from './knowledgeLibrary'
import { NodeTrace, FailureSummary, ParentRun, FocusedTrace } from './NodeTrace'
import { recalledDefinition } from './graph'
import {
  lazy,
  Suspense,
  useEffect,
  useState,
  useRef,
  useSyncExternalStore,
} from 'react'
import { githubSource } from './analysisSources'
import { useQuery, useQueries } from '@tanstack/react-query'
import {
  analysisCoverage,
  collectedEvidence,
  readmeGap,
} from './analysisEvidence'
import { CitedReport, EvidenceList } from './EvidenceView'
import { saveKnowledge } from './knowledgeStorage'
import { knowledgeRepository, KNOWLEDGE_WORKFLOW } from './knowledgeLibrary'
import { analysisFailure } from './analysisErrors'
import { analysisLabels, isAnalysisWorkflow } from './analysisWorkflows'
import { exportReport, type ReportFormat } from './reportExport'
import {
  ArrowUpRight,
  ArrowLeft,
  ChevronRight,
  Plus,
  RefreshCw,
  Trash2,
  Terminal,
} from 'lucide-react'
import { CopyValue, runDuration } from './RunDetailPresentation'
import { RunTerminal } from './RunTerminal'
import { canvasRunPath, requestCanvasReturn } from './canvasRunNavigation'
import {
  isRunTerminalOpen,
  setRunTerminalOpen,
  subscribeRunTerminal,
} from './runTerminalState'
import {
  api,
  duration,
  errorMessage,
  formatDate,
  request,
  terminal,
} from './api'
import {
  EmptyState,
  ErrorBanner,
  Loading,
  PaginationFooter,
  StatusBadge,
} from './components'
import { useLiveRun, usePages } from './hooks'
import type { DraftSummary, RunSummary, Stats } from './types'

function workflowLabel(name: string) {
  if (name === KNOWLEDGE_WORKFLOW) return '知识库问答'
  return isAnalysisWorkflow(name) ? analysisLabels[name] : name
}
function DraftTools({
  draft,
  navigate,
}: {
  draft: DraftSummary
  navigate: (path: string) => void
}) {
  const detail = useQuery({
    queryKey: ['draft-composition', draft.id, draft.version],
    queryFn: ({ signal }) => api.draft(draft.id, signal),
    staleTime: Infinity,
  })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const key = useRef(crypto.randomUUID())
  if (detail.isError)
    return (
      <ErrorBanner
        message="节点构成加载失败"
        onRetry={() => void detail.refetch()}
      />
    )
  if (!detail.data) return <small>正在读取节点…</small>
  const { definition, name, description } = detail.data
  const counts = new Map<string, number>()
  for (const node of definition.nodes ?? [])
    counts.set(node.type, (counts.get(node.type) ?? 0) + 1)
  return (
    <div className="draft-composition">
      {[...counts].map(([type, n]) => (
        <code key={type}>
          {type} × {n}
        </code>
      ))}
      {!counts.size && <small>空白草稿</small>}
      <button
        className="text-button"
        disabled={busy}
        onClick={async () => {
          setBusy(true)
          try {
            const copy = await api.create(
              { name: name.slice(0, 195) + ' 副本', description, definition },
              key.current,
            )
            navigate('/workflows/' + copy.id)
          } catch (e) {
            setError(errorMessage(e))
          } finally {
            setBusy(false)
          }
        }}
      >
        复制并编辑
      </button>
      <ErrorBanner message={error} />
    </div>
  )
}
export function Workflows({ navigate }: { navigate: (path: string) => void }) {
  const page = usePages<DraftSummary>('/v1/workflows?limit=20')
  const [error, setError] = useState('')
  return (
    <>
      <header className="page-header">
        <div>
          <h1>让想法成为可执行的流程</h1>
          <p>编排模型与服务，保存定义，追踪每次执行。</p>
        </div>
        <button
          className="button primary"
          onClick={() => navigate('/workflows/new')}
        >
          <Plus size={17} />
          新建工作流
        </button>
      </header>
      <section className="panel">
        <div className="section-header">
          <h2>
            工作流草稿 <span className="count">{page.items.length}</span>
          </h2>
          <button
            className="icon-button"
            aria-label="刷新草稿"
            onClick={page.reload}
          >
            <RefreshCw size={16} />
          </button>
        </div>
        <ErrorBanner message={error || page.error} onRetry={page.reload} />
        {page.loading && !page.items.length ? (
          <Loading />
        ) : !page.items.length && !page.error ? (
          <EmptyState
            title="从第一个节点开始"
            action={
              <button
                className="button primary"
                onClick={() => navigate('/workflows/new')}
              >
                <Plus size={16} />
                创建工作流
              </button>
            }
          >
            将模型生成与 HTTP 请求连接起来，构建你的第一条工作流。
          </EmptyState>
        ) : (
          <div
            className="table-scroll"
            role="region"
            aria-label="工作流草稿"
            tabIndex={0}
          >
            <table>
              <thead>
                <tr>
                  <th>工作流</th>
                  <th>版本</th>
                  <th>最近更新</th>
                  <th>
                    <span className="sr-only">操作</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {page.items.map((d) => (
                  <tr key={d.id}>
                    <td>
                      <button
                        className="row-link"
                        onClick={() => navigate(`/workflows/${d.id}`)}
                        title={d.name}
                      >
                        <span>{d.name}</span>
                        <ArrowUpRight size={14} aria-hidden />
                      </button>
                      <DraftTools
                        key={d.version}
                        draft={d}
                        navigate={navigate}
                      />
                      {d.description && (
                        <small
                          className="table-description"
                          title={d.description}
                        >
                          {d.description}
                        </small>
                      )}
                    </td>
                    <td>
                      <span className="version">v{d.version}</span>
                    </td>
                    <td>{formatDate(d.updated_at)}</td>
                    <td>
                      <button
                        className="icon-button danger"
                        aria-label={`删除 ${d.name}`}
                        onClick={async () => {
                          if (
                            !confirm(
                              `确定删除草稿“${d.name}”？历史运行将保留。`,
                            )
                          )
                            return
                          try {
                            await api.remove(d.id, d.version)
                            setError('')
                            page.reload()
                          } catch (e) {
                            setError(errorMessage(e))
                          }
                        }}
                      >
                        <Trash2 size={16} />
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <PaginationFooter
          count={page.items.length}
          loading={page.loading}
          hasMore={!!page.cursor}
          onMore={page.more}
        />
      </section>
      <div className="workspace-note">
        <span className="live-dot" />
        草稿与运行记录由当前连接的后端管理。持久化能力取决于后端配置。
      </div>
    </>
  )
}
export function Runs({ navigate }: { navigate: (path: string) => void }) {
  const [status, setStatus] = useState('')
  const [workflow, setWorkflow] = useState('')
  const [kind, setKind] = useState('')
  const [filter, setFilter] = useState('')
  const page = usePages<RunSummary>(`/v1/runs?limit=20${filter}`)
  const [keyword, setKeyword] = useState('')
  const contexts = useQueries({
    queries: page.items.map((r) => ({
      queryKey: ['run-source-summary', r.id, r.status],
      enabled: isAnalysisWorkflow(r.workflow),
      staleTime: 60000,
      queryFn: async ({ signal }: { signal: AbortSignal }) => {
        const { outputs } = await api.run(r.id, signal)
        const project = githubSource(outputs?.project)
        const tags = [outputs?.baseline, outputs?.release]
          .map((output) => githubSource(output)?.url.split('/releases/tag/')[1])
          .filter(Boolean)
        return [
          project && new URL(project.url).pathname.slice(1),
          tags.join(' → '),
        ]
          .filter(Boolean)
          .join(' · ')
      },
    })),
  })
  const visible = page.items
    .map((run, i) => ({ run, context: contexts[i]?.data || '' }))
    .filter(({ run, context }) =>
      [run.id, run.workflow, workflowLabel(run.workflow), context]
        .join(' ')
        .toLowerCase()
        .includes(keyword.trim().toLowerCase()),
    )
  return (
    <>
      <header className="page-header">
        <div>
          <h1>每次执行，都有迹可循</h1>
          <p>查看节点状态、尝试记录与执行结果。</p>
        </div>
        <button className="button secondary" onClick={page.reload}>
          <RefreshCw size={15} />
          刷新
        </button>
      </header>
      <section className="panel">
        <form
          className="filter-bar"
          onSubmit={(e) => {
            e.preventDefault()
            setFilter(
              `${status ? `&status=${status}` : ''}${kind || workflow.trim() ? `&workflow=${encodeURIComponent(kind || workflow.trim())}` : ''}`,
            )
          }}
        >
          <label>
            运行状态
            <select value={status} onChange={(e) => setStatus(e.target.value)}>
              <option value="">全部状态</option>
              {[
                'PENDING',
                'RUNNING',
                'WAITING',
                'SUCCESS',
                'FAILED',
                'CANCELLED',
              ].map((x) => (
                <option key={x}>{x}</option>
              ))}
            </select>
          </label>
          <label>
            分析类型
            <select value={kind} onChange={(e) => setKind(e.target.value)}>
              <option value="">全部类型</option>
              {Object.entries({
                ...analysisLabels,
                [KNOWLEDGE_WORKFLOW]: '知识库问答',
              }).map(([id, title]) => (
                <option key={id} value={id}>
                  {title}
                </option>
              ))}
            </select>
          </label>
          <label>
            工作流标识
            <input
              disabled={!!kind}
              placeholder="精确匹配工作流名称"
              value={workflow}
              onChange={(e) => setWorkflow(e.target.value)}
            />
          </label>
          <button className="button secondary">筛选</button>
        </form>
        <input
          aria-label="搜索已加载记录"
          placeholder="搜索仓库、版本、分析类型或运行编号"
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
        />
        <small className="muted">
          仓库与版本来自已获取的资料。快速搜索仅筛选已加载记录。
        </small>
        <ErrorBanner message={page.error} onRetry={page.reload} />
        {page.loading && !page.items.length ? (
          <Loading />
        ) : !page.items.length && !page.error ? (
          <EmptyState
            action={
              filter ? (
                <button
                  className="text-button"
                  onClick={() => {
                    setStatus('')
                    setKind('')
                    setWorkflow('')
                    setFilter('')
                    setKeyword('')
                  }}
                >
                  清空筛选
                </button>
              ) : (
                <a href="#/analysis">开始分析</a>
              )
            }
            title={filter ? '没有匹配的执行记录' : '还没有执行记录'}
          >
            在工作流编辑器中校验并执行，结果会显示在这里。
          </EmptyState>
        ) : (
          <div
            className="table-scroll"
            role="region"
            aria-label="执行记录"
            tabIndex={0}
          >
            <table>
              <thead>
                <tr>
                  <th>工作流 / 运行编号</th>
                  <th>状态</th>
                  <th>开始时间</th>
                  <th>耗时</th>
                  <th>Token</th>
                </tr>
              </thead>
              <tbody>
                {!visible.length && (
                  <tr>
                    <td colSpan={5}>
                      已加载记录中没有匹配项。
                      <button
                        className="text-button"
                        onClick={() => setKeyword('')}
                      >
                        清空搜索
                      </button>
                    </td>
                  </tr>
                )}
                {visible.map(({ run: r, context }) => (
                  <tr key={r.id}>
                    <td>
                      <button
                        className="row-link"
                        onClick={() => navigate(`/runs/${r.id}`)}
                        title={context || workflowLabel(r.workflow)}
                      >
                        <span>{context || workflowLabel(r.workflow)}</span>
                        <ArrowUpRight size={14} aria-hidden />
                      </button>
                      <small className="mono table-id" title={r.id}>
                        {context && workflowLabel(r.workflow) + ' · '}
                        {r.id}
                      </small>
                    </td>
                    <td>
                      <StatusBadge status={r.status} />
                    </td>
                    <td>{formatDate(r.created_at)}</td>
                    <td>{duration(r.started_at, r.completed_at)}</td>
                    <td>
                      {(r.usage?.input_tokens || 0) +
                        (r.usage?.output_tokens || 0)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <PaginationFooter
          count={page.items.length}
          hasMore={!!page.cursor}
          loading={page.loading}
          onMore={page.more}
        />
      </section>
    </>
  )
}
function ReturnCanvasButton({ runId }: { runId: string }) {
  const available = !!canvasRunPath(runId)
  return (
    <button
      type="button"
      className="button secondary"
      title={
        available
          ? '返回原画布并展开本次运行终端'
          : '未记录该运行的画布来源，将返回工作流列表'
      }
      onClick={() => {
        location.hash = requestCanvasReturn(runId) || '/workflows'
      }}
    >
      <ArrowLeft size={15} aria-hidden="true" />
      {available ? '返回画布终端' : '返回工作流'}
    </button>
  )
}
export function RunDetail({ id }: { id: string }) {
  const terminalOpen = useSyncExternalStore(
    subscribeRunTerminal,
    () => isRunTerminalOpen(id),
    () => false,
  )
  const live = useLiveRun(id)
  const terminalToggle = useRef<HTMLButtonElement>(null)
  const [selection, setSelection] = useState<{ run: string; id: string }>()
  const focus = selection?.run === id ? selection : undefined
  const trace = useRef<HTMLDivElement>(null)
  function locate(node: string) {
    setSelection({ run: id, id: node })
  }
  useEffect(() => {
    if (!focus) return
    trace.current?.focus({ preventScroll: true })
    trace.current?.scrollIntoView({ block: 'start', behavior: 'smooth' })
  }, [focus])
  const [actionError, setActionError] = useState('')
  const [busy, setBusy] = useState(false)
  const [plan, setPlan] = useState('')
  const [exportFormat, setExportFormat] = useState<ReportFormat>('md')
  const [exportBusy, setExportBusy] = useState(false)
  const [archiveBusy, setArchiveBusy] = useState(false)
  const [archived, setArchived] = useState(false)
  const continuation = useKnowledgeAnalysis()
  const [reportArchive, setReportArchive] = useState<'saving' | 'saved'>()
  if (!live.run)
    return live.error ? (
      <div className="run-detail">
        <ErrorBanner message={live.error} onRetry={live.reload} />
        <div className="actions">
          <ReturnCanvasButton runId={id} />
        </div>
      </div>
    ) : (
      <Loading />
    )
  const run = live.run
  const topology = run?.topology ?? (run && recalledDefinition(run.id)?.nodes)
  const fromAnalysis = isAnalysisWorkflow(run.workflow)
  const fromKnowledge = run.workflow === KNOWLEDGE_WORKFLOW
  const showFailure =
    run.status === 'FAILED' ||
    !!run.state?.diagnostic ||
    Object.values(run.state?.nodes ?? {}).some((n) => n.status === 'FAILED')
  const analysisError =
    fromAnalysis || fromKnowledge ? analysisFailure(run) : run.error
  const report =
    (fromAnalysis || fromKnowledge) && typeof run.outputs?.report === 'string'
      ? run.outputs.report
      : undefined
  const evidence = isAnalysisWorkflow(run.workflow)
    ? collectedEvidence(run)
    : []
  const gap = fromAnalysis ? readmeGap(run) : ''
  const coverage = isAnalysisWorkflow(run.workflow)
    ? analysisCoverage(run, evidence)
    : []
  return (
    <div className="run-detail">
      <header className="page-header run-detail-header">
        <div className="run-heading">
          <div className="run-title-row">
            <h1>{workflowLabel(run.workflow)}</h1>
            <StatusBadge status={run.status} />
          </div>
          <div className="run-identifier">
            <code>{run.id}</code>
            <CopyValue key={run.id} text={run.id} label="复制运行 ID" />
          </div>
        </div>
        <div className="actions">
          <ReturnCanvasButton runId={id} />
          <button
            type="button"
            ref={terminalToggle}
            className="button secondary run-terminal-toggle"
            aria-expanded={terminalOpen}
            aria-controls="run-terminal-panel"
            onClick={() => setRunTerminalOpen(id, !terminalOpen)}
          >
            <Terminal size={15} aria-hidden="true" />
            终端
          </button>
          <button className="button secondary" onClick={live.reload}>
            <RefreshCw size={15} />
            刷新
          </button>
          {!terminal(run.status) && (
            <button
              className="button secondary danger"
              disabled={busy}
              onClick={async () => {
                setBusy(true)
                try {
                  await api.cancel(id)
                  live.reload()
                } catch (e) {
                  setActionError(errorMessage(e))
                } finally {
                  setBusy(false)
                }
              }}
            >
              取消运行
            </button>
          )}
          <button
            className="button secondary"
            disabled={busy}
            onClick={async () => {
              setBusy(true)
              try {
                setPlan(JSON.stringify(await api.plan(id), null, 2))
                setActionError('')
              } catch (e) {
                setActionError(errorMessage(e))
              } finally {
                setBusy(false)
              }
            }}
          >
            检查恢复条件
          </button>
        </div>
      </header>
      <ErrorBanner
        message={
          actionError || live.error || (!showFailure && analysisError) || ''
        }
      />
      <ParentRun id={run.state?.parent_run_id} />
      {showFailure && (
        <FailureSummary
          run={run}
          fallback={analysisError}
          locate={locate}
          busy={busy}
          retry={async (node) => {
            setBusy(true)
            setActionError('')
            try {
              const result = await api.retryNode(run.id, node)
              location.hash = '/runs/' + encodeURIComponent(result.run.id)
            } catch (e) {
              setActionError(errorMessage(e))
            } finally {
              setBusy(false)
            }
          }}
        />
      )}
      <div className="run-overview" aria-label="运行指标">
        <div>
          <small>连接状态</small>
          <strong>
            <span className="live-dot" />
            {live.connection}
          </strong>
        </div>
        <div>
          <small>开始时间</small>
          <strong>{formatDate(run.started_at)}</strong>
        </div>
        <div>
          <small>运行耗时</small>
          <strong>{runDuration(run.started_at, run.completed_at)}</strong>
        </div>
        <div>
          <small>使用 Token</small>
          <strong>
            {(run.usage?.input_tokens || 0) + (run.usage?.output_tokens || 0)}
          </strong>
        </div>
      </div>
      <RunTerminal
        key={id}
        run={run}
        events={live.events}
        text={live.text}
        connection={live.connection}
        error={actionError || live.error}
        open={terminalOpen}
        close={() => {
          setRunTerminalOpen(id, false)
          terminalToggle.current?.focus()
        }}
      />
      {report && (
        <section className="panel">
          <div className="section-header">
            <h2>
              {gap
                ? '局部报告'
                : run.workflow === 'repository_question'
                  ? '资料回答'
                  : '分析报告'}
            </h2>
            <div className="report-actions">
              <span className="muted">
                {gap
                  ? 'README ' + gap + ' · 仅依据已获取资料'
                  : '模型生成 · 请核对原始资料'}
              </span>
              {run.status === 'SUCCESS' && (
                <button
                  className="button secondary small"
                  type="button"
                  disabled={!!reportArchive}
                  onClick={async () => {
                    setReportArchive('saving')
                    setActionError('')
                    try {
                      const url = evidence[0]?.url
                      const repo = knowledgeRepository({ url })
                      await saveKnowledge([
                        {
                          id: `${run.id}:answer`,
                          title: [workflowLabel(run.workflow), repo]
                            .filter(Boolean)
                            .join(' · '),
                          text: report,
                          date: run.completed_at || run.created_at,
                          runId: run.id,
                          url,
                          repo,
                          kind: 'answer',
                          sources: evidence.map(({ id, title, url }) => ({
                            id,
                            title,
                            url,
                          })),
                        },
                      ])
                      setReportArchive('saved')
                    } catch (error) {
                      setActionError(errorMessage(error))
                      setReportArchive(undefined)
                    }
                  }}
                >
                  {reportArchive === 'saved'
                    ? '报告已收录'
                    : reportArchive === 'saving'
                      ? '收录中…'
                      : '收录报告'}
                </button>
              )}
              <label className="sr-only" htmlFor="report-format">
                报告导出格式
              </label>
              <select
                id="report-format"
                value={exportFormat}
                onChange={(e) =>
                  setExportFormat(e.target.value as ReportFormat)
                }
              >
                <option value="md">Markdown</option>
                <option value="pdf">PDF</option>
                <option value="html">HTML</option>
                <option value="json">JSON</option>
                <option value="docx">Word（DOCX）</option>
              </select>
              <button
                className="button secondary small"
                disabled={exportBusy}
                onClick={async () => {
                  setExportBusy(true)
                  try {
                    await exportReport(run, report, exportFormat)
                    setActionError('')
                  } catch (e) {
                    if (!(e instanceof DOMException && e.name === 'AbortError'))
                      setActionError(errorMessage(e))
                  } finally {
                    setExportBusy(false)
                  }
                }}
              >
                {exportBusy ? '处理中…' : '导出'}
              </button>
            </div>
          </div>
          {evidence.length ? (
            <CitedReport text={report} sources={evidence} />
          ) : (
            <TextReader text={report} fallback="md" />
          )}
        </section>
      )}
      {coverage.length > 0 && (
        <section className="panel">
          <div className="section-header">
            <h2>资料覆盖情况</h2>
            {evidence.length > 0 &&
              terminal(run.status) &&
              (archived ? (
                <a href="#/knowledge" className="text-button">
                  已收录 · 查看知识库
                </a>
              ) : (
                <button
                  className="button secondary small"
                  disabled={archiveBusy}
                  onClick={async () => {
                    setArchiveBusy(true)
                    setActionError('')
                    try {
                      await saveKnowledge(
                        evidence.map(({ id, title, text, url }) => ({
                          id: `${run.id}:${id}`,
                          title,
                          text,
                          url,
                          runId: run.id,
                          date: run.completed_at || run.created_at,
                        })),
                      )
                      setArchived(true)
                    } catch (error) {
                      setActionError(errorMessage(error))
                    } finally {
                      setArchiveBusy(false)
                    }
                  }}
                >
                  {archiveBusy ? '正在收录…' : '收录到我的知识库'}
                </button>
              ))}
          </div>
          <div className="analysis-sources">
            <ul>
              {coverage.map((source) => (
                <li key={source.id}>
                  {source.title} · {source.status}
                </li>
              ))}
            </ul>
            {run.status === 'FAILED' &&
              evidence.length > 0 &&
              coverage.some(
                (item) => run.state?.nodes?.[item.node]?.status === 'FAILED',
              ) && (
                <div>
                  <button
                    className="button secondary small"
                    disabled={continuation.busy || !!continuation.answer}
                    onClick={() => {
                      const gaps = coverage
                        .filter((item) => item.status !== '已获取')
                        .map((item) => item.title + ' · ' + item.status)
                        .join('、')
                      const question =
                        '生成局部' +
                        workflowLabel(run.workflow) +
                        '报告。仅依据已获取的资料，明确记录覆盖缺口：' +
                        gaps
                      void continuation.start(
                        () => knowledgeRequest(question, [], { evidence }),
                        '局部报告 · ' + workflowLabel(run.workflow),
                        knowledgeRepository({ url: evidence[0]?.url }),
                      )
                    }}
                  >
                    {continuation.busy
                      ? '正在提交…'
                      : '跳过缺失资料，生成局部报告'}
                  </button>
                  <ErrorBanner message={continuation.error} />
                  {continuation.answer && (
                    <KnowledgeAnswer
                      key={continuation.answer.id}
                      {...continuation.answer}
                    />
                  )}
                </div>
              )}
            {evidence.length > 0 && (
              <details open={run.status === 'FAILED'}>
                <summary>查看已获取资料 · {evidence.length} 项</summary>
                <EvidenceList sources={evidence} />
              </details>
            )}
          </div>
        </section>
      )}
      <div ref={trace} className="trace-target" tabIndex={-1}>
        {topology?.length ? (
          <section className="panel">
            <div className="section-header">
              <h2>执行路径</h2>
              <small className="run-path-legend">
                <span aria-hidden="true" />
                虚线节点已跳过 · 未发起执行
              </small>
            </div>
            <div className="run-graph-frame">
              <Suspense fallback={<p>加载执行路径…</p>}>
                <RunGraph
                  key={id}
                  focus={focus}
                  locate={locate}
                  nodes={topology}
                  state={run.state?.nodes}
                />
              </Suspense>
            </div>
          </section>
        ) : null}
        {focus && (
          <FocusedTrace
            key={focus.id}
            run={run}
            id={focus.id}
            events={live.events}
            fallback={analysisError}
          />
        )}
      </div>
      <details className="panel run-disclosure" open={run.status === 'FAILED'}>
        <summary>
          <ChevronRight size={16} aria-hidden="true" />
          <span>节点执行与尝试记录</span>
        </summary>
        {live.events.length > 0 && (
          <details className="node-trace">
            <summary>本次连接事件 · {live.events.length}</summary>
            {live.events
              .slice()
              .reverse()
              .map((e, i) => (
                <div key={i}>
                  <code>
                    {e.node_id} {e.type}
                  </code>{' '}
                  {e.stage} {e.attempt ? '#' + e.attempt : ''}{' '}
                  {e.diagnostic?.code}{' '}
                  {e.duration_ms !== undefined ? e.duration_ms + ' ms' : ''}
                </div>
              ))}
          </details>
        )}
        <div className="section-header">
          <h2>节点执行</h2>
          <span className="muted">状态以服务端记录为准</span>
        </div>
        <div
          className="table-scroll"
          role="region"
          aria-label="节点状态"
          tabIndex={0}
        >
          <table>
            <thead>
              <tr>
                <th>节点</th>
                <th>状态</th>
                <th>尝试次数</th>
                <th>尝试耗时与诊断</th>
              </tr>
            </thead>
            <tbody>
              {Object.entries(run.state?.nodes || {}).map(([key, value]) => (
                <tr key={key}>
                  <td>
                    <button
                      className="trace-link mono"
                      onClick={() => locate(key)}
                    >
                      {key}
                    </button>
                  </td>
                  <td>
                    <StatusBadge status={value.status} />
                  </td>
                  <td>{value.attempts?.length || 0}</td>
                  <td>
                    <NodeTrace
                      node={value}
                      fallback={
                        fromAnalysis && value.status === 'FAILED'
                          ? analysisError
                          : undefined
                      }
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
      <details className="panel run-disclosure run-results" open>
        <summary>
          <ChevronRight size={16} aria-hidden="true" />
          <span>执行结果</span>
        </summary>
        {Object.entries(run.outputs ?? {})
          .filter(
            ([name]) =>
              name !== run.output_node_id && (name !== 'report' || !report),
          )
          .map(([name, value]) => {
            const body =
              typeof value === 'object' && value && 'body' in value
                ? value.body
                : value
            return (
              <ReaderDetails key={name} summary={name}>
                <TextReader
                  name={name}
                  mime={responseMime(value)}
                  text={
                    typeof body === 'string'
                      ? body
                      : (JSON.stringify(body, null, 2) ?? '')
                  }
                />
              </ReaderDetails>
            )
          })}
        {run.outputs && Object.keys(run.outputs).length ? (
          <details>
            <summary>原始执行数据</summary>
            <TextReader
              name="outputs.json"
              text={JSON.stringify(run.outputs, null, 2)}
            />
          </details>
        ) : (
          <p>
            {terminal(run.status)
              ? '本次运行未返回可用输出。'
              : '结果将在节点完成后显示。'}
          </p>
        )}
      </details>
      {Object.keys(live.text).length > 0 && (
        <section className="panel">
          <div className="section-header">
            <h2>模型流式预览</h2>
            <small>仅当前订阅 · 最多 256 KB</small>
          </div>
          {Object.entries(live.text).map(([key, value]) => (
            <div className="stream-output" key={key}>
              <small>{key}</small>
              <pre>{value}</pre>
            </div>
          ))}
        </section>
      )}
      {plan && (
        <details className="panel" open>
          <summary>安全恢复计划</summary>
          <pre className="json-output">{plan}</pre>
          <div className="panel-actions">
            <button
              className="button secondary"
              disabled={busy}
              onClick={async () => {
                if (
                  !confirm('确认按后端安全恢复策略执行？外部请求可能再次调用。')
                )
                  return
                setBusy(true)
                try {
                  const result = await api.resume(id)
                  if (!result.execution_enabled)
                    setActionError('后端已准备恢复计划，但未启用恢复执行。')
                  live.reload()
                } catch (e) {
                  setActionError(errorMessage(e))
                } finally {
                  setBusy(false)
                }
              }}
            >
              请求恢复
            </button>
          </div>
        </details>
      )}
    </div>
  )
}
export function ServiceStatus() {
  const [automatic, setAutomatic] = useState(true)
  const [seconds, setSeconds] = useState(15)
  const failures = useRef(0)
  const stats = useQuery({
    queryKey: ['service-status'],
    retry: false,
    refetchOnWindowFocus: automatic,
    refetchOnReconnect: automatic,
    refetchIntervalInBackground: false,
    refetchInterval: () =>
      automatic
        ? Math.min(120, seconds * 2 ** Math.min(failures.current, 5)) * 1000
        : false,
    queryFn: async ({ signal }) => {
      try {
        const value = await request<Stats>('/v1/status', { signal })
        failures.current = 0
        return value
      } catch (error) {
        if (!signal.aborted) failures.current++
        throw error
      }
    },
  })
  const data = stats.data
  return (
    <>
      <header className="page-header">
        <div>
          <h1>服务状态</h1>
          <p>
            最后成功更新 ·{' '}
            {stats.dataUpdatedAt
              ? new Date(stats.dataUpdatedAt).toLocaleTimeString('zh-CN', {
                  hour12: false,
                })
              : '尚未取得数据'}
          </p>
        </div>
        <div className="actions status-toolbar">
          <label className="status-toggle">
            <input
              type="checkbox"
              role="switch"
              checked={automatic}
              onChange={(e) => setAutomatic(e.target.checked)}
            />{' '}
            自动刷新
          </label>
          <select
            aria-label="刷新间隔"
            value={seconds}
            disabled={!automatic}
            onChange={(e) => setSeconds(Number(e.target.value))}
          >
            {[5, 15, 30].map((n) => (
              <option key={n} value={n}>
                {n} 秒
              </option>
            ))}
          </select>
          <button
            className="button secondary"
            disabled={stats.isFetching}
            onClick={() => void stats.refetch()}
          >
            <RefreshCw size={15} />
            {stats.isFetching ? '刷新中…' : '立即刷新'}
          </button>
        </div>
      </header>
      <ErrorBanner
        message={
          stats.error
            ? errorMessage(stats.error) +
              (automatic ? ' · 自动刷新已退避。' : '')
            : ''
        }
      />
      {stats.isPending && <Loading />}
      {data && (
        <>
          <section className="panel">
            <div className="section-header">
              <h2>执行容量</h2>
              <span>
                {data.persistence_fault
                  ? '持久化异常'
                  : data.queued_runs
                    ? '有运行正在排队'
                    : data.executing_runs >= data.max_concurrent
                      ? '并发已满'
                      : '当前无排队'}
              </span>
            </div>
            <div className="stats-grid status-metrics">
              {[
                ['登记运行', data.registered_runs, data.max_records],
                ['正在执行', data.executing_runs, data.max_concurrent],
                ['活跃运行', data.active_runs],
                ['排队运行', data.queued_runs],
              ].map(([label, value, max]) => (
                <div className="stat" key={label}>
                  <span>{label}</span>
                  <strong>
                    {value}
                    {max !== undefined && <small> / {max}</small>}
                  </strong>
                </div>
              ))}
            </div>
          </section>
          <section className="panel">
            <div className="section-header">
              <h2>事件流</h2>
              <span>
                {data.subscribers >= data.max_subscribers
                  ? '订阅容量已满'
                  : data.slow_consumer_disconnects
                    ? '曾发生慢消费者断连'
                    : '暂无慢消费者断连'}
              </span>
            </div>
            <div className="stats-grid status-metrics">
              <div className="stat">
                <span>事件订阅</span>
                <strong>
                  {data.subscribers} / {data.max_subscribers}
                </strong>
              </div>
              <div className="stat">
                <span>慢消费者断连（累计）</span>
                <strong>{data.slow_consumer_disconnects}</strong>
              </div>
            </div>
          </section>
        </>
      )}
    </>
  )
}

const RunGraph = lazy(() => import('./RunGraph'))
