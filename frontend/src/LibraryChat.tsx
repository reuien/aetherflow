import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowUp, BookOpen, MessagesSquare, Trash2 } from 'lucide-react'
import { KnowledgeAnswer, useKnowledgeAnalysis } from './KnowledgeAnswer'
import {
  knowledgeRepository,
  knowledgeRequest,
  retrieveKnowledge,
  type KnowledgeDocument,
} from './knowledgeLibrary'
import type { LibraryTurn } from './knowledgeStorage'
import { conversationSession } from './conversationSession'
import { ErrorBanner, Loading } from './components'
import { CitedReport, EvidenceList } from './EvidenceView'
import { errorMessage } from './api'

export function LibraryChat({
  documents,
  loading,
  failed,
  manage,
}: {
  documents: KnowledgeDocument[]
  loading: boolean
  failed: boolean
  manage: () => void
}) {
  const chat = useKnowledgeAnalysis()
  const [turns, setTurns] = useState<LibraryTurn[]>([])
  const [sync, setSync] = useState('同步中…')
  const [ready, setReady] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [scope, setScope] = useState('')
  const [draft, setDraft] = useState('')
  const [parent, setParent] = useState('')
  const input = useRef<HTMLTextAreaElement>(null)
  const flow = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  const repositories = [
    ...new Set(
      documents
        .map((d) => knowledgeRepository(d)?.toLowerCase())
        .filter((r): r is string => !!r),
    ),
  ]
  const selected = documents.filter(
    (d) =>
      !scope ||
      scope === 'doc:' + d.id ||
      scope === 'repo:' + knowledgeRepository(d)?.toLowerCase(),
  )
  const label = scope.startsWith('doc:') ? selected[0]?.title : scope.slice(5)
  const disabled = loading || failed || !ready || saving || chat.busy
  useEffect(() => {
    let active = true
    conversationSession
      .load()
      .then(({ rows, status }) => {
        if (active) {
          setSync(status)
          setTurns(rows)
          setReady(true)
        }
      })
      .catch((e) => {
        if (active) setError(errorMessage(e))
      })
    return () => {
      active = false
    }
  }, [])
  useEffect(() => {
    const panel = flow.current
    if (!panel || !ready) return
    const scroll = () => {
      if (follow.current)
        panel.scrollTo({
          top: panel.scrollHeight,
          behavior: window.matchMedia('(prefers-reduced-motion: reduce)')
            .matches
            ? 'instant'
            : 'smooth',
        })
    }
    const observer = new ResizeObserver(scroll)
    if (panel.firstElementChild) observer.observe(panel.firstElementChild)
    scroll()
    return () => observer.disconnect()
  }, [ready, turns.length])
  const refreshSession = useCallback(() => {
    void conversationSession
      .load()
      .then(({ rows, status }) => {
        setTurns(rows)
        setSync(status)
        setReady(true)
      })
      .catch((e) => setError(errorMessage(e)))
  }, [])
  useEffect(() => {
    window.addEventListener('online', refreshSession)
    const timer =
      sync === conversationSession.pending
        ? window.setInterval(refreshSession, 15000)
        : undefined
    return () => {
      window.removeEventListener('online', refreshSession)
      window.clearInterval(timer)
    }
  }, [refreshSession, sync])
  const complete = useCallback(
    (id: string, answer: string, failure?: string) => {
      setTurns((old) =>
        old.map((t) => (t.id === id ? { ...t, answer, failure } : t)),
      )
      setSync('同步中…')
      void conversationSession
        .finish(id, answer, failure)
        .then(({ rows, status }) => {
          setTurns(rows)
          setSync(status)
        })
        .catch((e) => setError(errorMessage(e)))
    },
    [],
  )
  function edit(text: string, previous = '') {
    chat.clearError()
    setDraft(text)
    setParent(previous)
    input.current?.focus()
  }
  async function clear() {
    setSaving(true)
    try {
      const { rows, status } = await conversationSession.clear()
      setSync(status)
      setTurns(rows)
      setError('')
      edit('')
      follow.current = true
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setSaving(false)
    }
  }
  async function ask() {
    const question = draft.trim()
    if (!question || disabled) return
    chat.clearError()
    const matches = retrieveKnowledge(
      selected,
      question + (parent ? ' ' + parent : ''),
    )
    const result = matches.length
      ? await chat.start(
          () =>
            knowledgeRequest(
              parent
                ? '上轮问题：' + parent + '\n当前问题：' + question
                : question,
              matches,
              { libraryOnly: true },
            ),
          question,
        )
      : { id: crypto.randomUUID(), sources: [] }
    if (!result) return
    const turn: LibraryTurn = {
      id: result.id,
      question,
      created: Date.now(),
      scope: label || '全部资料',
      sources: result.sources,
      answer: matches.length
        ? undefined
        : '现有知识库资料未涵盖。' +
          (scope
            ? '可放宽检索范围或更换关键词。'
            : '请补充相关笔记或收录项目资料。'),
    }
    setSaving(true)
    try {
      setSync('同步中…')
      const { rows, status } = await conversationSession.append(turn)
      setSync(status)
      setTurns(rows)
    } catch (e) {
      setTurns((old) => [...old, turn])
      setSync('本地写入失败')
      setError(errorMessage(e))
    } finally {
      setSaving(false)
    }
    follow.current = true

    setDraft((value) => (value === draft ? '' : value))
    setParent('')
    input.current?.focus()
  }
  return (
    <>
      <header className="knowledge-bar chat-toolbar">
        <div className="knowledge-actions">
          <h1>我的知识库</h1>
          <select
            aria-label="检索范围"
            title={label || '全部资料'}
            value={scope}
            onChange={(e) => {
              setScope(e.target.value)
              setParent('')
            }}
          >
            <option value="">全部资料</option>
            {scope && !loading && !selected.length && (
              <option value={scope}>范围已失效，请重选</option>
            )}
            {!!repositories.length && (
              <optgroup label="按仓库">
                {repositories.map((r) => (
                  <option key={r} value={'repo:' + r}>
                    {r}
                  </option>
                ))}
              </optgroup>
            )}
            {!!documents.length && (
              <optgroup label="单份资料">
                {documents.map((d) => (
                  <option key={d.id} value={'doc:' + d.id}>
                    {d.title}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
          <span className="muted">
            {loading
              ? '读取中…'
              : failed
                ? '资料读取失败'
                : selected.length + ' 份'}{' '}
            · 不联网检索 · {sync}
          </span>
        </div>
        <div className="knowledge-actions">
          {(sync === conversationSession.pending || (!ready && error)) && (
            <button
              type="button"
              className="text-button"
              onClick={refreshSession}
            >
              重新同步
            </button>
          )}
          <button
            type="button"
            className="text-button"
            disabled={!turns.length || saving || chat.busy}
            onClick={clear}
          >
            <Trash2 size={14} />
            清空对话
          </button>
          <button className="button secondary small" onClick={manage}>
            <BookOpen size={15} />
            我的资料与笔记
          </button>
        </div>
      </header>
      <div
        className="chat-flow"
        ref={flow}
        role="log"
        aria-label="知识库对话"
        onScroll={(e) => {
          const el = e.currentTarget
          follow.current = el.scrollHeight - el.clientHeight - el.scrollTop < 90
        }}
      >
        <div className="chat-column">
          {!ready && !error ? (
            <Loading label="读取对话…" />
          ) : !turns.length ? (
            <div className="chat-start">
              <MessagesSquare size={28} />
              <h2>想从资料里了解什么？</h2>
              <p className="muted">
                {selected.length
                  ? '回答会附上可核对的原文片段。'
                  : scope
                    ? '当前范围暂无资料，请重新选择。'
                    : '打开「我的资料与笔记」收录资料或添加笔记。'}
              </p>
              <div className="knowledge-actions">
                {['有哪些兼容性风险？', '哪些结论需要进一步验证？'].map((q) => (
                  <button
                    key={q}
                    className="button secondary small"
                    onClick={() => edit(q)}
                  >
                    {q}
                  </button>
                ))}
              </div>
            </div>
          ) : (
            turns.map((turn) => (
              <article key={turn.id}>
                <div className="chat-question">{turn.question}</div>
                <div className="chat-response" data-answer-id={turn.id}>
                  <small className="muted">{turn.scope}</small>
                  {turn.answer === undefined ? (
                    <KnowledgeAnswer
                      compact
                      id={turn.id}
                      sources={turn.sources}
                      title={turn.question}
                      onComplete={complete}
                    />
                  ) : (
                    <>
                      {turn.failure && <ErrorBanner message={turn.failure} />}
                      {turn.answer &&
                        (turn.sources.length ? (
                          <CitedReport
                            text={turn.answer}
                            sources={turn.sources}
                          />
                        ) : (
                          <p>{turn.answer}</p>
                        ))}
                      {!!turn.sources.length && (
                        <details className="knowledge-answer-sources">
                          <summary>参考资料 · {turn.sources.length} 项</summary>
                          <EvidenceList
                            sources={turn.sources}
                            prefix={turn.id}
                          />
                        </details>
                      )}
                    </>
                  )}
                  <div className="knowledge-actions">
                    <button
                      className="text-button"
                      onClick={() => edit(turn.question)}
                    >
                      回填修改
                    </button>
                    {!!turn.sources.length && (
                      <button
                        className="text-button"
                        onClick={() => edit('', turn.question)}
                      >
                        追问
                      </button>
                    )}
                  </div>
                </div>
              </article>
            ))
          )}
        </div>
      </div>
      <form
        className="chat-compose chat-column"
        onSubmit={(e) => {
          e.preventDefault()
          void ask()
        }}
      >
        <ErrorBanner message={error || chat.error} />
        {parent && (
          <div className="knowledge-bar">
            <span title={parent}>追问 · {parent}</span>
            <button
              type="button"
              className="text-button"
              onClick={() => setParent('')}
            >
              取消追问
            </button>
          </div>
        )}
        <div className="chat-input">
          <textarea
            ref={input}
            rows={2}
            maxLength={4000}
            aria-label="知识库问题"
            placeholder={parent ? '继续问这件事…' : '向知识库提问…'}
            value={draft}
            onChange={(e) => {
              chat.clearError()
              setDraft(e.target.value)
            }}
            onKeyDown={(e) => {
              if (
                e.key === 'Enter' &&
                !e.shiftKey &&
                !e.nativeEvent.isComposing &&
                e.keyCode !== 229
              ) {
                e.preventDefault()
                e.currentTarget.form?.requestSubmit()
              }
            }}
          />
          <button
            type="submit"
            className="button primary"
            aria-label="发送"
            title={chat.busy ? '提交中…' : '发送'}
            disabled={disabled || !draft.trim()}
          >
            <ArrowUp size={18} />
          </button>
        </div>
        <p className="knowledge-privacy">
          仅将问题和命中片段发送给模型 · Enter 发送，Shift + Enter 换行
        </p>
      </form>
    </>
  )
}
