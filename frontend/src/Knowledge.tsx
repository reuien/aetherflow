import { useRef, useState } from 'react'
import { api, errorMessage, formatDate, terminal } from './api'
import { analysisFailure } from './analysisErrors'
import {
  analysisSubmissionKey,
  clearAnalysisSubmission,
} from './analysisSubmission'
import type { Evidence } from './analysisEvidence'
import { ErrorBanner, Field, Loading, StatusBadge } from './components'
import { CitedReport, EvidenceList } from './EvidenceView'
import { useLiveRun, useResource } from './hooks'
import {
  knowledgeEvidence,
  knowledgeRequest,
  MAX_DOCUMENT_LENGTH,
  retrieveKnowledge,
} from './knowledgeLibrary'
import {
  listKnowledge,
  removeKnowledge,
  saveKnowledge,
} from './knowledgeStorage'

function KnowledgeAnswer({ id, sources }: { id: string; sources: Evidence[] }) {
  const live = useLiveRun(id)
  const run = live.run
  const report = run?.status === 'SUCCESS' ? run.outputs?.report : undefined
  return (
    <section className="panel">
      <div className="section-header">
        <h2>知识库回答 {run && <StatusBadge status={run.status} />}</h2>
        <a className="text-button" href={`#/runs/${encodeURIComponent(id)}`}>
          查看执行记录
        </a>
      </div>
      <div className="analysis-sources">
        <ErrorBanner
          message={live.error || (run ? analysisFailure(run) : '')}
          onRetry={live.error ? live.reload : undefined}
        />
        {typeof report === 'string' && report.trim() ? (
          <CitedReport text={report} sources={sources} />
        ) : (!run || !terminal(run.status)) && !live.error ? (
          <Loading label="正在生成回答" />
        ) : (
          run?.status === 'SUCCESS' && <p>这次运行没有返回回答。</p>
        )}
        <h3>本次引用范围</h3>
        <EvidenceList sources={sources} />
      </div>
    </section>
  )
}

export function Knowledge() {
  const library = useResource('personal-knowledge', listKnowledge)
  const [question, setQuestion] = useState('')
  const [title, setTitle] = useState('')
  const [note, setNote] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)
  const [answer, setAnswer] = useState<{ id: string; sources: Evidence[] }>()
  const pending = useRef<
    Awaited<ReturnType<typeof analysisSubmissionKey>> | undefined
  >(undefined)
  const documents = library.data || []

  async function changeLibrary(operation: () => Promise<void>) {
    if (busy) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await operation()
      library.reload()
    } catch (error) {
      setError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }

  async function ask() {
    if (busy || !question.trim()) return
    setError('')
    setNotice('')
    setAnswer(undefined)
    const matches = retrieveKnowledge(documents, question)
    if (!matches.length) {
      setNotice(
        '知识库未检索到相关资料。可以调整问题中的关键词，或先补充资料。',
      )
      return
    }
    setBusy(true)
    try {
      const { definition, input } = knowledgeRequest(question, matches)
      pending.current = await analysisSubmissionKey(
        JSON.stringify({ definition, input }),
        pending.current,
      )
      const result = await api.submit(definition, input, pending.current.key)
      if (!result?.run?.id)
        throw new Error('服务未确认执行结果，请查看执行记录后重试。')
      clearAnalysisSubmission(pending.current.digest)
      pending.current = undefined
      setAnswer({ id: result.run.id, sources: knowledgeEvidence(matches) })
    } catch (error) {
      setError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <header className="page-header">
        <div>
          <h1>我的知识库</h1>
          <p>在已收录的历史资料和个人笔记中查找答案。</p>
        </div>
      </header>
      <ErrorBanner
        message={error || library.error}
        onRetry={library.error ? library.reload : undefined}
      />
      <section className="panel">
        <div className="section-header">
          <h2>向知识库提问</h2>
        </div>
        <form
          className="analysis-form"
          onSubmit={(event) => {
            event.preventDefault()
            void ask()
          }}
        >
          <Field
            label="问题"
            help="资料保存在此浏览器。问题与命中片段会发往后端和模型，并可能留在执行记录。"
          >
            <textarea
              rows={3}
              value={question}
              onChange={(event) => setQuestion(event.target.value)}
              required
              maxLength={4000}
            />
          </Field>
          <button
            className="button primary"
            disabled={
              busy || library.loading || !documents.length || !!library.error
            }
          >
            检索并提问
          </button>
          {notice && <p role="status">{notice}</p>}
        </form>
      </section>
      {answer && <KnowledgeAnswer key={answer.id} {...answer} />}
      <section className="panel">
        <div className="section-header">
          <h2>我的资料 · {documents.length} 份</h2>
          <button
            type="button"
            className="button secondary small"
            disabled={!documents.length || library.loading || !!library.error}
            onClick={() => {
              const backup = new Blob(
                [JSON.stringify({ version: 1, documents }, null, 2)],
                { type: 'application/json' },
              )
              const url = URL.createObjectURL(backup)
              const link = document.createElement('a')
              link.href = url
              link.download = 'aetherflow-knowledge.json'
              link.click()
              setTimeout(() => URL.revokeObjectURL(url), 30_000)
            }}
          >
            下载知识库备份
          </button>
        </div>
        <div className="analysis-sources">
          {library.loading ? (
            <Loading />
          ) : !documents.length ? (
            <p>
              可以从<a href="#/runs">执行记录</a>
              收录已获取的资料，也可以添加自己的笔记。
            </p>
          ) : (
            <ul className="evidence-list">
              {documents.map((document) => (
                <li key={document.id}>
                  <details>
                    <summary>
                      {document.title}
                      <time dateTime={document.date}>
                        {formatDate(document.date)}
                      </time>
                    </summary>
                    <pre>{document.text}</pre>
                    {document.url && (
                      <p>
                        <a href={document.url} target="_blank" rel="noreferrer">
                          打开原始资料
                        </a>
                      </p>
                    )}
                    <button
                      type="button"
                      className="button secondary small"
                      disabled={busy}
                      onClick={() => {
                        if (confirm('从知识库删除这份资料？'))
                          void changeLibrary(() => removeKnowledge(document.id))
                      }}
                    >
                      删除资料
                    </button>
                  </details>
                </li>
              ))}
            </ul>
          )}
        </div>
      </section>
      <section className="panel">
        <div className="section-header">
          <h2>添加个人笔记</h2>
        </div>
        <form
          className="analysis-form"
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
                },
              ])
              setTitle('')
              setNote('')
            })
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
              value={note}
              onChange={(event) => setNote(event.target.value)}
              rows={5}
              required
              maxLength={MAX_DOCUMENT_LENGTH}
            />
          </Field>
          <button className="button secondary" disabled={busy}>
            保存笔记
          </button>
        </form>
      </section>
    </>
  )
}
