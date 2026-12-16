import { useRef, useState } from 'react'
import { MessageSquareText, CornerDownLeft } from 'lucide-react'
import { KnowledgeAnswer, useKnowledgeAnalysis } from './KnowledgeAnswer'
import {
  knowledgeRequest,
  retrieveKnowledge,
  type KnowledgeDocument,
} from './knowledgeLibrary'
import type { Evidence } from './analysisEvidence'
import { ErrorBanner } from './components'

type Turn = { id: string; title: string; sources: Evidence[]; question: string }
export function LibraryChat({
  documents,
  loading,
  failed,
  filtered,
}: {
  documents: KnowledgeDocument[]
  loading: boolean
  failed: boolean
  filtered: boolean
}) {
  const chat = useKnowledgeAnalysis()
  const [turns, setTurns] = useState<Turn[]>([])
  const [draft, setDraft] = useState('')
  const [parent, setParent] = useState('')
  const input = useRef<HTMLTextAreaElement>(null)
  const disabled = loading || failed || chat.busy
  async function ask() {
    const question = draft.trim()
    if (!question || disabled) return
    chat.clearError()
    const matches = retrieveKnowledge(
      documents,
      question + (parent ? ' ' + parent : ''),
    )
    const title = question
    const answer = matches.length
      ? await chat.start(
          () =>
            knowledgeRequest(
              parent
                ? '上轮问题：' + parent + '\n当前问题：' + question
                : question,
              matches,
              { libraryOnly: true },
            ),
          title,
        )
      : { id: crypto.randomUUID(), title, sources: [] }
    if (!answer) return
    setTurns((old) => [{ ...answer, question }, ...old].slice(0, 6))
    setDraft((value) => (value === draft ? '' : value))
    setParent('')
    input.current?.focus()
  }
  return (
    <section className="knowledge-card library-chat" aria-label="知识库提问">
      <div className="knowledge-bar">
        <h2>
          <MessageSquareText size={16} />
          知识库提问
        </h2>
        <span className="muted">
          {loading
            ? '读取中…'
            : failed
              ? '资料读取失败'
              : (filtered ? '当前筛选' : '全部资料') +
                ' · ' +
                documents.length +
                ' 份'}{' '}
          · 不联网检索
        </span>
      </div>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void ask()
        }}
      >
        {parent && (
          <div className="knowledge-bar">
            <span className="muted">追问 · {parent}</span>
            <button
              type="button"
              className="text-button"
              onClick={() => setParent('')}
            >
              取消追问
            </button>
          </div>
        )}
        <div className="knowledge-query">
          <textarea
            ref={input}
            rows={2}
            maxLength={4000}
            aria-label="知识库问题"
            placeholder={
              parent ? '继续问这件事…' : '输入项目名、概念或具体问题…'
            }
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
            className="button primary"
            disabled={disabled || !draft.trim()}
          >
            {chat.busy ? '提交中…' : '提问'}
            <CornerDownLeft size={13} />
          </button>
        </div>
        <div className="knowledge-actions knowledge-suggestions">
          {['有哪些兼容性风险？', '哪些结论需要进一步验证？'].map((q) => (
            <button
              key={q}
              type="button"
              className="text-button"
              disabled={chat.busy}
              onClick={() => {
                chat.clearError()
                setDraft(q)
                setParent('')
                input.current?.focus()
              }}
            >
              {q}
            </button>
          ))}
        </div>
        <p className="knowledge-privacy">
          仅发送问题和命中片段给模型 · Enter 提问，Shift + Enter 换行
        </p>
      </form>
      <ErrorBanner message={chat.error} />
      {turns.length > 0 && (
        <div className="knowledge-bar">
          <span className="muted">本页最近 {turns.length} 轮 · 最新在前</span>
        </div>
      )}
      {turns.map((turn) => (
        <article key={turn.id}>
          {turn.sources.length ? (
            <KnowledgeAnswer compact {...turn} />
          ) : (
            <div role="status">
              <strong>{turn.title}</strong>
              <p>
                现有知识库资料未涵盖。
                {filtered
                  ? '可放宽资料筛选或更换关键词。'
                  : '请补充相关笔记或收录项目资料。'}
              </p>
            </div>
          )}
          <div className="knowledge-actions">
            <button
              type="button"
              className="text-button"
              disabled={chat.busy}
              onClick={() => {
                setParent('')
                chat.clearError()
                setDraft(turn.question)
                input.current?.focus()
              }}
            >
              修改问题
            </button>
            {!!turn.sources.length && (
              <button
                type="button"
                className="text-button"
                disabled={chat.busy}
                onClick={() => {
                  chat.clearError()
                  setParent(turn.question)
                  setDraft('')
                  input.current?.focus()
                }}
              >
                追问
              </button>
            )}
          </div>
        </article>
      ))}
    </section>
  )
}
