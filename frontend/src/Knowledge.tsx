import { ReaderDetails, TextReader } from './features/citations/TextReader'
import { LibraryChat } from './LibraryChat'
import { useRef, useState } from 'react'
import { BookOpen, Download, X, Plus, Search } from 'lucide-react'
import { errorMessage, formatDate } from './api'
import { readRepositoryMaterial } from './api/versionsApi'
import { ErrorBanner, Field, Loading } from './components'
import { useResource } from './hooks'
import {
  knowledgeRepository,
  knowledgeRequest,
  MAX_DOCUMENT_LENGTH,
  retrieveKnowledge,
  type KnowledgeDocument,
} from './knowledgeLibrary'
import {
  listKnowledge,
  removeKnowledge,
  saveKnowledge,
} from './knowledgeStorage'
import { KnowledgeAnswer, useKnowledgeAnalysis } from './KnowledgeAnswer'
import type { RepositoryContext } from './repositoryContext'
import './knowledge.css'

type Scope = 'combined' | 'repository'
const kindLabels = { note: '笔记', source: '原始资料', answer: '分析结果' }
const documentKind = (document: KnowledgeDocument) =>
  document.kind ?? (document.id.startsWith('note:') ? 'note' : 'source')

export function Knowledge({ repository }: { repository?: RepositoryContext }) {
  const drawer = useRef<HTMLDialogElement>(null)
  const library = useResource('personal-knowledge', listKnowledge)
  const analysis = useKnowledgeAnalysis()
  const [scope, setScope] = useState<Scope>('combined')
  const [question, setQuestion] = useState('')
  const [title, setTitle] = useState('')
  const [note, setNote] = useState('')
  const [noteOpen, setNoteOpen] = useState(false)
  const [repoFilter, setRepoFilter] = useState('')
  const [kindFilter, setKindFilter] = useState('')
  const [keyword, setKeyword] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)
  const documents = library.data ?? []
  const repo = repository?.repo
  const readsLibrary = scope !== 'repository'
  const repositories = new Map<string, string>()
  for (const document of documents) {
    const name = knowledgeRepository(document)
    if (name) repositories.set(name.toLowerCase(), name)
  }
  const scopedDocuments = documents.filter(
    (document) =>
      (!repoFilter ||
        knowledgeRepository(document)?.toLowerCase() === repoFilter) &&
      (!kindFilter || documentKind(document) === kindFilter),
  )
  const needle = keyword.trim().toLowerCase()
  const visible = scopedDocuments.filter(
    (document) =>
      !needle ||
      `${document.title} ${knowledgeRepository(document) ?? ''}`
        .toLowerCase()
        .includes(needle),
  )
  const canAsk =
    !!question.trim() &&
    !analysis.busy &&
    !!repository &&
    (!readsLibrary || (!library.loading && !library.error))

  async function changeLibrary(
    operation: () => Promise<void>,
    confirmation: string,
  ) {
    if (busy) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await operation()
      library.reload()
      setNotice(confirmation)
    } catch (error) {
      setError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }

  function ask() {
    if (!canAsk) return
    setNotice('')
    const matches = readsLibrary
      ? retrieveKnowledge(scopedDocuments, question)
      : []
    if (readsLibrary && !matches.length)
      setNotice('知识库无相关资料，本次使用当前仓库资料。')
    void analysis.start(
      () => knowledgeRequest(question, matches, { repository }),
      question.trim().slice(0, 180),
      repo,
    )
  }

  const archiveLabel = repository?.to ? '收录目标 Release' : '收录仓库 README'
  const selectedVersion = repository?.to
  function archiveCurrent() {
    if (!repo) return
    void changeLibrary(async () => {
      const material = await readRepositoryMaterial(repo, selectedVersion)
      if (!material.text.trim()) throw new Error('当前来源没有可收录的正文。')
      await saveKnowledge([
        {
          id: `github:${repo.toLowerCase()}:${selectedVersion ? 'release:' + selectedVersion : 'readme'}`,
          title: material.name,
          text: material.text,
          url: material.url,
          date: new Date().toISOString(),
          kind: 'source',
          repo,
        },
      ])
    }, '已收录当前资料。')
  }

  return (
    <div className="knowledge-workbench">
      <LibraryChat
        documents={documents}
        loading={library.loading}
        failed={!!library.error}
        manage={() => drawer.current?.showModal()}
      />
      <dialog
        className="library-drawer"
        ref={drawer}
        aria-label="我的资料与笔记管理"
        onClick={(e) => {
          if (e.target === e.currentTarget) drawer.current?.close()
        }}
      >
        <div className="library-drawer-body">
          <header className="knowledge-bar knowledge-heading">
            <div>
              <h2>资料与笔记</h2>
              <p>
                {repo ? <code title={repo}>{repo}</code> : '浏览器本地资料库'}
                {repository?.to && (
                  <span
                    title={[repository.from, repository.to]
                      .filter(Boolean)
                      .join(' → ')}
                  >
                    {repository.from ? `${repository.from} → ` : ''}
                    {repository.to}
                  </span>
                )}
              </p>
            </div>
            <div className="knowledge-actions">
              {repo && (
                <button
                  type="button"
                  className="button secondary"
                  disabled={busy}
                  onClick={archiveCurrent}
                >
                  {archiveLabel}
                </button>
              )}
              <button
                type="button"
                className="button secondary"
                onClick={() => setNoteOpen(!noteOpen)}
                aria-expanded={noteOpen}
                aria-controls="knowledge-note"
              >
                <Plus size={14} aria-hidden /> 添加笔记
              </button>
              <button
                type="button"
                className="text-button"
                aria-label="关闭资料面板"
                onClick={() => drawer.current?.close()}
              >
                <X size={17} />
              </button>
            </div>
          </header>
          <ErrorBanner
            message={library.error || error}
            onRetry={library.error ? library.reload : undefined}
          />
          {notice && (
            <p className="knowledge-notice" role="status">
              {notice}
            </p>
          )}
          {repo && (
            <details className="knowledge-card">
              <summary>联网分析 · {repo}</summary>
              <form
                className="knowledge-ask"
                onSubmit={(event) => {
                  event.preventDefault()
                  ask()
                }}
              >
                <div className="knowledge-bar">
                  <h2>仓库分析</h2>
                  <select
                    aria-label="分析资料范围"
                    value={scope}
                    onChange={(event) => setScope(event.target.value as Scope)}
                  >
                    <option value="combined">知识库 + 当前仓库</option>
                    <option value="repository">仅当前仓库</option>
                  </select>
                </div>
                <div className="knowledge-query">
                  <textarea
                    rows={2}
                    maxLength={4000}
                    aria-label="仓库分析问题"
                    value={question}
                    onChange={(event) => setQuestion(event.target.value)}
                    placeholder="询问升级影响、迁移步骤或项目背景"
                  />
                  <button
                    type="submit"
                    className="button primary"
                    disabled={!canAsk}
                  >
                    {analysis.busy ? '提交中…' : '开始分析'}
                  </button>
                </div>
                <div className="knowledge-actions knowledge-suggestions">
                  {['这次升级有哪些风险？', '需要哪些迁移与验证步骤？'].map(
                    (example) => (
                      <button
                        type="button"
                        key={example}
                        className="text-button"
                        onClick={() => setQuestion(example)}
                      >
                        {example}
                      </button>
                    ),
                  )}
                </div>
                <p className="muted knowledge-privacy">
                  问题和选中的资料会发送给后端及所配置的模型。
                </p>
              </form>
              <ErrorBanner message={analysis.error} />
              {analysis.answer && (
                <KnowledgeAnswer
                  key={analysis.answer.id}
                  {...analysis.answer}
                  onArchive={library.reload}
                />
              )}
            </details>
          )}
          <section
            className="knowledge-card"
            id="knowledge-note"
            hidden={!noteOpen}
          >
            <h2>添加笔记</h2>
            <form
              className="knowledge-note"
              onSubmit={(event) => {
                event.preventDefault()
                if (!title.trim() || !note.trim()) return
                void changeLibrary(async () => {
                  await saveKnowledge([
                    {
                      id: `note:${crypto.randomUUID()}`,
                      title: title.trim(),
                      text: note.trim(),
                      date: new Date().toISOString(),
                      repo,
                      kind: 'note',
                    },
                  ])
                  setTitle('')
                  setNote('')
                  setNoteOpen(false)
                }, '已保存笔记。')
              }}
            >
              <Field label="笔记标题">
                <input
                  value={title}
                  onChange={(event) => setTitle(event.target.value)}
                  required
                  maxLength={200}
                />
              </Field>
              <Field label="笔记内容">
                <textarea
                  rows={3}
                  value={note}
                  onChange={(event) => setNote(event.target.value)}
                  required
                  maxLength={MAX_DOCUMENT_LENGTH}
                />
              </Field>
              <button className="button primary" disabled={busy}>
                保存笔记
              </button>
            </form>
          </section>
          <section className="knowledge-card">
            <div className="knowledge-bar">
              <h2>
                我的资料 <span className="muted">{documents.length} 份</span>
              </h2>
              <button
                type="button"
                className="text-button"
                disabled={
                  !documents.length || library.loading || !!library.error
                }
                onClick={() => {
                  const url = URL.createObjectURL(
                    new Blob(
                      [JSON.stringify({ version: 1, documents }, null, 2)],
                      {
                        type: 'application/json',
                      },
                    ),
                  )
                  const link = document.createElement('a')
                  link.href = url
                  link.download = 'aetherflow-knowledge.json'
                  link.click()
                  setTimeout(() => URL.revokeObjectURL(url), 30_000)
                }}
              >
                <Download size={14} aria-hidden /> 下载备份
              </button>
            </div>
            {library.loading ? (
              <Loading label="正在读取知识库" />
            ) : library.error ? null : !documents.length ? (
              <div className="knowledge-empty">
                <BookOpen size={18} aria-hidden />
                <div>
                  <strong>还没有收录资料</strong>
                  <p>
                    {repo
                      ? '可收录当前仓库资料、添加笔记，或从已有报告开始。'
                      : '从执行记录收录报告，或添加第一份个人笔记。'}
                  </p>
                  <a className="text-button" href="#/runs">
                    查看执行记录
                  </a>
                  {!repo && (
                    <a className="text-button" href="#/analysis">
                      分析公开仓库
                    </a>
                  )}
                </div>
              </div>
            ) : (
              <>
                <div className="knowledge-filters">
                  <label>
                    <Search size={14} aria-hidden />
                    <input
                      aria-label="搜索资料标题"
                      placeholder="搜索标题"
                      value={keyword}
                      onChange={(event) => setKeyword(event.target.value)}
                    />
                  </label>
                  <select
                    aria-label="按仓库筛选"
                    value={repoFilter}
                    onChange={(event) => setRepoFilter(event.target.value)}
                  >
                    <option value="">所有仓库</option>
                    {Array.from(repositories)
                      .sort((a, b) => a[0].localeCompare(b[0]))
                      .map(([key, name]) => (
                        <option key={key} value={key}>
                          {name}
                        </option>
                      ))}
                  </select>
                  <select
                    aria-label="按类型筛选"
                    value={kindFilter}
                    onChange={(event) => setKindFilter(event.target.value)}
                  >
                    <option value="">所有类型</option>
                    {Object.entries(kindLabels).map(([kind, label]) => (
                      <option key={kind} value={kind}>
                        {label}
                      </option>
                    ))}
                  </select>
                </div>
                {!visible.length && (
                  <p className="knowledge-notice">
                    没有符合筛选条件的资料。
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => {
                        setKeyword('')
                        setRepoFilter('')
                        setKindFilter('')
                      }}
                    >
                      清空筛选
                    </button>
                  </p>
                )}
                <ul className="knowledge-list">
                  {visible.map((document) => (
                    <li key={document.id}>
                      <ReaderDetails
                        summary={
                          <>
                            <span
                              className="knowledge-entry-title"
                              title={document.title}
                            >
                              {document.title}
                            </span>
                            <span>
                              {kindLabels[documentKind(document)]}
                              {knowledgeRepository(document)
                                ? ` · ${knowledgeRepository(document)}`
                                : ''}
                            </span>
                            <time dateTime={document.date}>
                              {formatDate(document.date)}
                            </time>
                          </>
                        }
                      >
                        <TextReader
                          text={document.text}
                          name={document.title}
                          url={document.url}
                          fallback={document.kind === 'answer' ? 'md' : 'text'}
                        />
                        {!!document.sources?.length && (
                          <ul
                            className="knowledge-references"
                            aria-label="报告来源"
                          >
                            {document.sources.map(
                              ({ id, title, url, text }) => (
                                <li key={id}>
                                  [{id}]{' '}
                                  {url ? (
                                    <a
                                      href={url}
                                      target="_blank"
                                      rel="noreferrer"
                                    >
                                      {title}
                                    </a>
                                  ) : (
                                    title
                                  )}
                                  {text && (
                                    <details>
                                      <summary>查看当时的资料</summary>
                                      <TextReader
                                        text={text}
                                        name={title}
                                        url={url}
                                      />
                                    </details>
                                  )}
                                </li>
                              ),
                            )}
                          </ul>
                        )}
                        <div className="knowledge-actions">
                          {document.url && (
                            <a
                              className="text-button"
                              href={document.url}
                              target="_blank"
                              rel="noreferrer"
                            >
                              打开原始资料
                            </a>
                          )}
                          {document.runId && (
                            <a
                              className="text-button"
                              href={`#/runs/${encodeURIComponent(document.runId)}`}
                            >
                              查看来源运行
                            </a>
                          )}
                          <button
                            type="button"
                            className="text-button"
                            disabled={busy}
                            onClick={() => {
                              if (confirm('从知识库删除这份资料？'))
                                void changeLibrary(
                                  () => removeKnowledge(document.id),
                                  '已删除资料。',
                                )
                            }}
                          >
                            删除资料
                          </button>
                        </div>
                      </ReaderDetails>
                    </li>
                  ))}
                </ul>
              </>
            )}
          </section>
        </div>
      </dialog>
    </div>
  )
}
