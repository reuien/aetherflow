import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from 'react'
import {
  QueryClient,
  QueryClientProvider,
  type UseQueryResult,
} from '@tanstack/react-query'
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
  type ColumnDef,
} from '@tanstack/react-table'
import ReactMarkdown, { type Components } from 'react-markdown'
import ReactDiffViewer from 'react-diff-viewer-continued'
import {
  AlertTriangle,
  ArrowUpRight,
  ChevronDown,
  ChevronUp,
  GitCompare,
  ListFilter,
  RefreshCw,
} from 'lucide-react'
import {
  type VersionDocument,
  useAffectedFiles,
  usePublishedVersions,
  useVersionFiles,
} from '../../../api/versionsApi'
import { Citation, CitationDrawer } from '../../citations/Citation'
import {
  changeLabels,
  peerDifferences,
  releaseChanges,
  type EvidenceReference,
} from '../versionComparison'
import { Badge, Skeleton } from '../ui/comparePrimitives'
import { githubRepoId } from '../../../repositoryContext'
import './componentCompare.css'

const client = new QueryClient({
  defaultOptions: {
    queries: { refetchOnWindowFocus: false, gcTime: 5 * 60_000 },
  },
})
const releaseMarkdown: Components = {
  img: ({ alt }) => <span>{alt}</span>,
  a: ({ href, children }) =>
    href?.startsWith('https://') ? (
      <a href={href} target="_blank" rel="noreferrer">
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
}
const previewMarkdown: Components = {
  ...releaseMarkdown,
  a: ({ children }) => <span>{children}</span>,
}
const diffStyles = {
  diffContainer: { minWidth: 0 },
  lineContent: { overflow: 'visible', overflowWrap: 'anywhere' },
  titleBlock: { whiteSpace: 'normal', overflowWrap: 'anywhere' },
} satisfies NonNullable<ComponentProps<typeof ReactDiffViewer>['styles']>
const filters = [
  'all',
  'breaking',
  'added',
  'changed',
  'fixed',
  'removed',
] as const
type Peer = ReturnType<typeof peerDifferences>[number]
type Cite = (reference: EvidenceReference) => ReactNode

function ChangeDescription({
  text,
  markdown,
}: {
  text: string
  markdown?: boolean
}) {
  const id = useId()
  const excerpt = useRef<HTMLDivElement>(null)
  const [expanded, setExpanded] = useState(false)
  const [clipped, setClipped] = useState(false)
  useEffect(() => {
    const element = excerpt.current
    if (expanded || !element) return
    const measure = () =>
      setClipped(element.scrollHeight > element.clientHeight)
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(element)
    return () => observer.disconnect()
  }, [expanded, text])

  return (
    <div className="compare-description">
      <div
        className="compare-excerpt"
        data-expanded={expanded}
        id={id}
        ref={excerpt}
      >
        {markdown ? (
          <ReactMarkdown
            skipHtml
            components={
              clipped && !expanded ? previewMarkdown : releaseMarkdown
            }
          >
            {text}
          </ReactMarkdown>
        ) : (
          text
        )}
      </div>
      {(clipped || expanded) && (
        <button
          type="button"
          className="compare-disclosure"
          aria-expanded={expanded}
          aria-controls={id}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? '收起' : '展开全文'}
        </button>
      )}
    </div>
  )
}

function Section({
  title,
  extra,
  children,
}: {
  title: string
  extra?: ReactNode
  children: ReactNode
}) {
  return (
    <section className="compare-panel">
      <header className="compare-panel-header">
        <h2>{title}</h2>
        {extra}
      </header>
      {children}
    </section>
  )
}

function QueryState<T>({
  query,
  label,
  children,
}: {
  query: UseQueryResult<T>
  label: string
  children: (value: T) => ReactNode
}) {
  if (query.isPending)
    return (
      <div
        className="compare-placeholder"
        role="status"
        aria-label={`正在加载${label}`}
      >
        <Skeleton />
        <Skeleton />
        <Skeleton />
      </div>
    )
  if (query.isError)
    return (
      <div className="compare-empty" role="alert">
        <p>{query.error.message}</p>
        <button
          type="button"
          className="compare-button"
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          <RefreshCw size={13} />
          重试
        </button>
      </div>
    )
  return children(query.data)
}

function PeerTable({ rows, cite }: { rows: Peer[]; cite: Cite }) {
  const columns: ColumnDef<Peer>[] = [
    {
      id: 'dependency',
      header: '依赖 / 影响',
      cell: ({ row: { original } }) => (
        <>
          <div className="compare-dependency">
            <code>{original.name}</code>
            <Badge kind={original.kind}>{changeLabels[original.kind]}</Badge>
          </div>
          <small>{original.risk}</small>
        </>
      ),
    },
    {
      id: 'range',
      header: '旧范围 → 新范围',
      cell: ({ row: { original } }) => (
        <>
          <div className="compare-range">
            {original.from ? (
              <>
                <code>{original.from.range}</code>
                {cite(original.from.evidence)}
              </>
            ) : (
              '—'
            )}
          </div>
          <div className="compare-range">
            {original.to ? (
              <>
                <code>{original.to.range}</code>
                {cite(original.to.evidence)}
              </>
            ) : (
              '—'
            )}
          </div>
        </>
      ),
    },
  ]
  const table = useReactTable({
    data: rows,
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <div className="compare-table-scroll">
      <table className="compare-table">
        <thead>
          {table.getHeaderGroups().map((group) => (
            <tr key={group.id}>
              {group.headers.map((header) => (
                <th scope="col" key={header.id}>
                  {flexRender(
                    header.column.columnDef.header,
                    header.getContext(),
                  )}
                </th>
              ))}
            </tr>
          ))}
        </thead>
        <tbody>
          {table.getRowModel().rows.map((row) => (
            <tr key={row.id}>
              {row.getVisibleCells().map((cell) => (
                <td key={cell.id}>
                  {flexRender(cell.column.columnDef.cell, cell.getContext())}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function AffectedFiles({
  repo,
  from,
  to,
  valid,
  waiting,
}: {
  repo: string
  from: string
  to: string
  valid: boolean
  waiting: ReactNode
}) {
  const { configured, query } = useAffectedFiles(repo, from, to, valid)
  const [message, setMessage] = useState('')
  return (
    <Section title="受影响文件">
      {!configured ? (
        <div className="compare-empty">调用方扫描尚未接入。</div>
      ) : !valid ? (
        waiting
      ) : (
        <QueryState query={query} label="受影响文件">
          {(files) =>
            files.length ? (
              <>
                <ul className="compare-breaks">
                  {files.map((file, index) => (
                    <li key={`${file.path}:${file.line}:${index}`}>
                      <details className="compare-file">
                        <summary title={file.path}>
                          <code>{file.path}</code>
                          <span>第 {file.line} 行</span>
                        </summary>
                        <code>{file.path}</code>
                      </details>
                      <ChangeDescription text={file.impact} />
                      {file.url ? (
                        <a
                          href={file.url}
                          target="_blank"
                          rel="noreferrer"
                          className="compare-text-link"
                        >
                          查看源码 <ArrowUpRight size={13} />
                        </a>
                      ) : (
                        <button
                          type="button"
                          className="compare-button"
                          onClick={async () => {
                            const location = `${file.path}:${file.line}`
                            try {
                              await navigator.clipboard.writeText(location)
                              setMessage(`已复制 ${location}`)
                            } catch {
                              setMessage(
                                `无法写入剪贴板，请手动复制 ${location}`,
                              )
                            }
                          }}
                        >
                          复制路径与行号
                        </button>
                      )}
                    </li>
                  ))}
                </ul>
                {message && (
                  <p role="status" className="compare-scope">
                    {message}
                  </p>
                )}
              </>
            ) : (
              <div className="compare-empty">
                当前仓库未检测到直接调用受影响点。
              </div>
            )
          }
        </QueryState>
      )}
    </Section>
  )
}

function TextDiff({
  before,
  after,
  from,
  to,
  full,
  onEvidence,
  kind,
}: {
  before: VersionDocument
  after: VersionDocument
  from: string
  to: string
  full: boolean
  onEvidence: (reference: EvidenceReference) => void
  kind: 'changelog' | 'release'
}) {
  if (before.text === after.text) {
    const message = !before.text
      ? '这两个版本没有可比较的原文。'
      : kind === 'changelog'
        ? '两个版本间无 CHANGELOG 差异。'
        : '两个版本间无发布说明差异。'
    return <div className="compare-empty">{message}</div>
  }
  const oldLines = before.text.split(/\r\n|\r|\n/)
  const newLines = after.text.split(/\r\n|\r|\n/)
  return (
    <div
      className="compare-diff"
      role="region"
      aria-label={kind === 'changelog' ? 'CHANGELOG 差异' : '发布说明差异'}
      tabIndex={0}
    >
      <ReactDiffViewer
        oldValue={oldLines.join('\n')}
        newValue={newLines.join('\n')}
        splitView={false}
        showDiffOnly={!full}
        useDarkTheme
        styles={diffStyles}
        leftTitle={from}
        rightTitle={to}
        loadingElement={() => (
          <div className="compare-placeholder">
            <Skeleton role="status" aria-label="正在计算差异" />
          </div>
        )}
        renderGutter={({
          lineNumber,
          prefix,
          additionalLineNumber,
          additionalPrefix,
        }) => {
          const buttons = [
            [prefix, lineNumber],
            [additionalPrefix, additionalLineNumber],
          ] as const
          return (
            <td className="compare-diff-source">
              {buttons.map(([side, line]) => {
                if (!side || !line) return null
                const document = side === 'L' ? before : after
                const chunk = (side === 'L' ? oldLines : newLines)[line - 1]
                if (!chunk) return null
                const citation = {
                  doc_id: document.id,
                  doc_name: document.name,
                  line_start: line,
                  line_end: line,
                  chunk_text: chunk,
                }
                return (
                  <Citation
                    key={side}
                    data={citation}
                    onOpen={() => onEvidence({ document, citation })}
                  >
                    {`${side}${line}`}
                  </Citation>
                )
              })}
            </td>
          )
        }}
      />
    </div>
  )
}

function Compare({
  repo,
  search,
  navigate,
  versionsOpen,
  onVersionsOpen,
}: {
  repo: string
  search: string
  navigate: (path: string, replace?: boolean) => void
  versionsOpen: boolean
  onVersionsOpen: (open: boolean) => void
}) {
  const route = repo
    ? `/components/${encodeURIComponent(repo)}/compare`
    : '/components/compare'
  const [fullDiff, setFullDiff] = useState(false)
  const [diffKind, setDiffKind] = useState<'changelog' | 'release'>('changelog')
  const [selectedSource, setSelectedSource] = useState<{
    scope: string
    reference: EvidenceReference
  }>()
  const params = new URLSearchParams(search)
  const rawFilter = params.get('filter')
  const filter = filters.find((item) => item === rawFilter) || 'all'
  const index = usePublishedVersions(repo)
  const releases = index.data?.releases
  const from = params.get('from') ?? releases?.[1]?.version ?? ''
  const to = params.get('to') ?? releases?.[0]?.version ?? ''
  const oldRelease = releases?.find((release) => release.version === from)
  const newRelease = releases?.find((release) => release.version === to)
  const sourceScope = JSON.stringify([repo, from, to, filter])
  const source =
    selectedSource?.scope === sourceScope ? selectedSource.reference : undefined
  function openEvidence(reference: EvidenceReference) {
    setSelectedSource({ scope: sourceScope, reference })
  }
  const valid = !!oldRelease && !!newRelease && from !== to
  const changelog = useVersionFiles(repo, from, to, 'CHANGELOG.md', valid)
  const manifests = useVersionFiles(repo, from, to, 'package.json', valid)
  const peer = useMemo(() => {
    if (!manifests.data) return undefined
    try {
      return {
        rows: peerDifferences(manifests.data.before, manifests.data.after),
      }
    } catch (error) {
      return {
        error: error instanceof Error ? error.message : '无法读取依赖声明。',
      }
    }
  }, [manifests.data])
  useEffect(() => {
    if (from && to) {
      const next = new URLSearchParams(search)
      if (!next.has('from') || !next.has('to')) {
        next.set('from', from)
        next.set('to', to)
        navigate(`${route}?${next}`, true)
      }
    }
  }, [from, to, route, search, navigate])

  function update(key: 'from' | 'to' | 'filter', value: string) {
    const next = new URLSearchParams(search)
    next.set('from', from)
    next.set('to', to)
    if (key === 'filter' && value === 'all') next.delete(key)
    else next.set(key, value)
    setSelectedSource(undefined)
    navigate(`${route}?${next}`)
  }

  const cite: Cite = (reference) => (
    <Citation
      data={reference.citation}
      onOpen={() => openEvidence(reference)}
    />
  )
  const interval =
    oldRelease && newRelease && releases
      ? releases
          .slice(
            0,
            Math.max(
              releases.indexOf(oldRelease),
              releases.indexOf(newRelease),
            ) + 1,
          )
          .slice(
            Math.min(
              releases.indexOf(oldRelease),
              releases.indexOf(newRelease),
            ),
            -1,
          )
      : []
  const timeline = interval.map((release) => ({
    release,
    changes: releaseChanges(release),
  }))
  const breaking = timeline.flatMap(({ changes }) =>
    changes.filter((change) => change.kind === 'breaking'),
  )
  const visibleBreaking =
    filter === 'all' || filter === 'breaking' ? breaking : []
  const chooseMessage =
    from && from === to
      ? '起始版本与目标版本相同，请选择两个不同的版本。'
      : from && to && !valid
        ? '所选版本未出现在当前发布列表。请重新选择。'
        : '选择两个已发布版本以查看对比。'
  const waitingForSelection =
    githubRepoId(repo) && (index.isPending || index.isError) ? (
      <QueryState query={index} label="版本列表">
        {() => <div className="compare-empty">{chooseMessage}</div>}
      </QueryState>
    ) : (
      <div className="compare-empty">{chooseMessage}</div>
    )

  const canSelect = !!releases?.length
  const settingsVisible = versionsOpen || (canSelect && !valid)
  return (
    <div className="compare-workbench">
      <h1 className="sr-only">版本对比</h1>
      {!githubRepoId(repo) ? (
        <div className="compare-setup">
          <GitCompare size={20} aria-hidden />
          <div>
            <h2>选择要对比的仓库</h2>
            <p>从顶部选择公开 GitHub 仓库，即可查看发布差异和升级影响。</p>
          </div>
        </div>
      ) : (
        <section className="compare-control-strip" aria-label="对比设置">
          <div className="compare-control-head">
            <button
              type="button"
              className="compare-button"
              disabled={canSelect && !valid}
              aria-expanded={settingsVisible}
              aria-controls="compare-settings"
              onClick={() => onVersionsOpen(!settingsVisible)}
            >
              <ListFilter size={14} aria-hidden />
              版本与筛选
              {settingsVisible ? (
                <ChevronUp size={14} aria-hidden />
              ) : (
                <ChevronDown size={14} aria-hidden />
              )}
            </button>
            <span>筛选：{changeLabels[filter]}</span>
            {canSelect && !valid && (
              <span className="compare-inline-error" role="alert">
                {chooseMessage}
              </span>
            )}
          </div>
          <div id="compare-settings" hidden={!settingsVisible}>
            <QueryState query={index} label="版本列表">
              {({ releases: options, truncated }) =>
                options.length ? (
                  <div className="compare-settings-row">
                    {(
                      [
                        ['from', '起始版本', from],
                        ['to', '目标版本', to],
                      ] as const
                    ).map(([key, label, value]) => (
                      <label key={key}>
                        {label}
                        <select
                          value={value}
                          onChange={(event) => update(key, event.target.value)}
                        >
                          {!options.some((item) => item.version === value) && (
                            <option value={value}>
                              {value || '请选择版本'}
                            </option>
                          )}
                          {options.map((item) => (
                            <option key={item.version} value={item.version}>
                              {item.version}
                            </option>
                          ))}
                        </select>
                      </label>
                    ))}
                    <div className="compare-filters" aria-label="变更类别">
                      {filters.map((value) => (
                        <button
                          key={value}
                          type="button"
                          className="compare-filter"
                          disabled={!valid}
                          aria-pressed={filter === value}
                          onClick={() => update('filter', value)}
                        >
                          {changeLabels[value]}
                        </button>
                      ))}
                    </div>
                    {truncated && <small>列出最近 100 个 Release</small>}
                  </div>
                ) : (
                  <div className="compare-empty">该仓库没有公开 Release。</div>
                )
              }
            </QueryState>
          </div>
          {valid && oldRelease.date > newRelease.date && (
            <p className="compare-control-note">
              当前为回退方向，时间线显示两次发布之间的记录。
            </p>
          )}
        </section>
      )}
      {githubRepoId(repo) && !valid && !settingsVisible && (
        <div className="compare-selection-state">{waitingForSelection}</div>
      )}
      {valid && (
        <div className="compare-columns">
          <div className="compare-main">
            <Section
              title="文本差异"
              extra={
                valid && (
                  <button
                    className="compare-button"
                    aria-pressed={fullDiff}
                    onClick={() => setFullDiff(!fullDiff)}
                  >
                    {fullDiff ? '折叠上下文' : '展开上下文'}
                  </button>
                )
              }
            >
              {!valid ? (
                waitingForSelection
              ) : (
                <>
                  <div
                    className="compare-filters compare-diff-tabs"
                    aria-label="差异资料来源"
                  >
                    <button
                      className="compare-filter"
                      aria-pressed={diffKind === 'changelog'}
                      onClick={() => setDiffKind('changelog')}
                    >
                      CHANGELOG
                    </button>
                    <button
                      className="compare-filter"
                      aria-pressed={diffKind === 'release'}
                      onClick={() => setDiffKind('release')}
                    >
                      发布说明
                    </button>
                  </div>
                  {diffKind === 'release' ? (
                    <TextDiff
                      before={oldRelease.document}
                      after={newRelease.document}
                      from={from}
                      to={to}
                      full={fullDiff}
                      kind="release"
                      onEvidence={openEvidence}
                    />
                  ) : (
                    <QueryState query={changelog} label="CHANGELOG 差异">
                      {({ before, after }) =>
                        before && after ? (
                          <TextDiff
                            before={before}
                            after={after}
                            from={from}
                            to={to}
                            full={fullDiff}
                            kind="changelog"
                            onEvidence={openEvidence}
                          />
                        ) : (
                          <>
                            <p className="compare-scope">
                              缺少一侧或两侧根目录
                              CHANGELOG.md。以下比较两侧发布说明。
                            </p>
                            <TextDiff
                              before={oldRelease.document}
                              after={newRelease.document}
                              from={from}
                              to={to}
                              full={fullDiff}
                              kind="release"
                              onEvidence={openEvidence}
                            />
                          </>
                        )
                      }
                    </QueryState>
                  )}
                </>
              )}
            </Section>
            <Section
              title="版本演进"
              extra={valid && <small>按发布时间</small>}
            >
              {!valid ? (
                waitingForSelection
              ) : (
                <QueryState query={index} label="版本演进">
                  {() => {
                    const entries = timeline
                      .map(({ release, changes }) => ({
                        release,
                        changes: changes.filter(
                          (change) =>
                            filter === 'all' || change.kind === filter,
                        ),
                      }))
                      .filter(({ changes }) => changes.length)
                    return entries.length ? (
                      <ol className="compare-timeline">
                        {entries.map(({ release, changes }) => (
                          <li key={release.version}>
                            <h3>
                              <a
                                href={release.document.url}
                                target="_blank"
                                rel="noreferrer"
                              >
                                <code title={release.version}>
                                  {release.version}
                                </code>
                                <ArrowUpRight size={13} aria-hidden />
                              </a>
                              <time dateTime={release.date}>
                                {release.date.slice(0, 10)}
                              </time>
                            </h3>
                            <ul>
                              {changes.map((change) => (
                                <li key={change.evidence.citation.line_start}>
                                  <Badge kind={change.kind}>
                                    {changeLabels[change.kind]}
                                  </Badge>
                                  <div className="compare-timeline-copy">
                                    <ChangeDescription
                                      text={change.text}
                                      markdown
                                    />
                                    <div className="compare-evidence-actions">
                                      {cite(change.evidence)}
                                    </div>
                                  </div>
                                </li>
                              ))}
                            </ul>
                          </li>
                        ))}
                      </ol>
                    ) : (
                      <div className="compare-empty">
                        此版本范围没有符合当前筛选的发布说明。
                      </div>
                    )
                  }}
                </QueryState>
              )}
            </Section>
          </div>
          <aside className="compare-impact" aria-label="升级影响">
            <Section
              title="Breaking Changes"
              extra={<AlertTriangle size={16} className="compare-alert-icon" />}
            >
              {!valid ? (
                waitingForSelection
              ) : (
                <QueryState query={index} label="Breaking Changes">
                  {() =>
                    visibleBreaking.length ? (
                      <ul className="compare-breaks">
                        {visibleBreaking.map((change) => (
                          <li
                            key={`${change.evidence.citation.doc_id}:${change.evidence.citation.line_start}`}
                          >
                            <small className="compare-change-source">
                              {change.evidence.citation.doc_name}
                            </small>
                            <ChangeDescription text={change.text} markdown />
                            <div className="compare-evidence-actions">
                              {cite(change.evidence)}
                              {change.migration ? (
                                <a
                                  className="compare-text-link"
                                  href={change.migration}
                                  target="_blank"
                                  rel="noreferrer"
                                >
                                  迁移指南 <ArrowUpRight size={13} />
                                </a>
                              ) : (
                                <small>暂无独立迁移指南</small>
                              )}
                            </div>
                          </li>
                        ))}
                      </ul>
                    ) : (
                      <div className="compare-empty">
                        {filter === 'all' || filter === 'breaking'
                          ? '所读发布说明中没有明确标记的 Breaking Changes。'
                          : '当前筛选已隐藏 Breaking Changes。'}
                      </div>
                    )
                  }
                </QueryState>
              )}
            </Section>
            <Section title="peerDependencies Diff">
              {!valid ? (
                waitingForSelection
              ) : (
                <QueryState query={manifests} label="依赖声明">
                  {({ before, after }) => (
                    <>
                      {before && after ? null : (
                        <p className="compare-scope">
                          缺少根目录 package.json，无法比较依赖范围。
                        </p>
                      )}
                      {peer?.error ? (
                        <div className="compare-empty" role="alert">
                          <p>{peer.error}</p>
                          <button
                            className="compare-button"
                            onClick={() => void manifests.refetch()}
                          >
                            重试
                          </button>
                        </div>
                      ) : before && after ? (
                        peer?.rows?.length ? (
                          <PeerTable rows={peer.rows} cite={cite} />
                        ) : (
                          <div className="compare-empty">
                            两侧根目录清单的 peerDependencies 没有变化。
                          </div>
                        )
                      ) : null}
                    </>
                  )}
                </QueryState>
              )}
            </Section>
            <AffectedFiles
              key={`${from}:${to}`}
              repo={repo}
              from={from}
              to={to}
              valid={valid}
              waiting={waitingForSelection}
            />
          </aside>
        </div>
      )}
      {source && (
        <CitationDrawer
          key={`${source.citation.doc_id}:${source.citation.line_start ?? source.citation.char_start}`}
          citation={source.citation}
          scope={sourceScope}
          onClose={() => setSelectedSource(undefined)}
          load={async (id) =>
            source.document.id === id ? source.document : null
          }
        />
      )}
    </div>
  )
}

export default function ComponentCompare(props: {
  repo: string
  search: string
  navigate: (path: string, replace?: boolean) => void
  versionsOpen: boolean
  onVersionsOpen: (open: boolean) => void
}) {
  return (
    <QueryClientProvider client={client}>
      <Compare key={props.repo} {...props} />
    </QueryClientProvider>
  )
}
