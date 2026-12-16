import { useEffect, useRef, useState } from 'react'
import { api, errorMessage, terminal } from './api'
import { analysisFailure } from './analysisErrors'
import {
  analysisSubmissionKey,
  clearAnalysisSubmission,
} from './analysisSubmission'
import { collectedEvidence, type Evidence } from './analysisEvidence'
import { ErrorBanner, Loading, StatusBadge } from './components'
import { CitedReport, EvidenceList } from './EvidenceView'
import { useLiveRun } from './hooks'
import { saveKnowledge } from './knowledgeStorage'
import type { knowledgeRequest } from './knowledgeLibrary'

export function useKnowledgeAnalysis() {
  const pending = useRef<
    Awaited<ReturnType<typeof analysisSubmissionKey>> | undefined
  >(undefined)
  const submitting = useRef(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [answer, setAnswer] = useState<{
    id: string
    sources: Evidence[]
    title: string
    repo?: string
  }>()

  async function start(
    makeRequest: () => ReturnType<typeof knowledgeRequest>,
    title: string,
    repo?: string,
  ) {
    if (submitting.current) return
    submitting.current = true
    setBusy(true)
    setError('')
    setAnswer(undefined)
    try {
      const { definition, input } = makeRequest()
      pending.current = await analysisSubmissionKey(
        JSON.stringify({ definition, input }),
        pending.current,
      )
      const result = await api.submit(definition, input, pending.current.key)
      if (!result?.run?.id)
        throw new Error('服务未确认执行结果，请查看执行记录后重试。')
      clearAnalysisSubmission(pending.current.digest)
      pending.current = undefined
      const sources = JSON.parse(input.evidence) as Evidence[]
      const accepted = { id: result.run.id, sources, title, repo }
      setAnswer(accepted)
      return accepted
    } catch (error) {
      setError(errorMessage(error))
    } finally {
      submitting.current = false
      setBusy(false)
    }
  }

  return { busy, error, answer, start, clearError: () => setError('') }
}

export function KnowledgeAnswer({
  id,
  sources,
  title,
  repo,
  compact = false,
  onComplete,
  onArchive,
}: {
  id: string
  sources: Evidence[]
  title: string
  repo?: string
  compact?: boolean
  onComplete?: (id: string, answer: string, failure?: string) => void
  onArchive?: () => void
}) {
  const live = useLiveRun(id)
  const run = live.run
  const final = run?.outputs?.report
  const fragment = Object.entries(live.text)
    .filter(([key]) => key.startsWith('report · attempt '))
    .at(-1)?.[1]
  const report = typeof final === 'string' && final.trim() ? final : fragment
  useEffect(() => {
    if (!onComplete || !run || !terminal(run.status)) return
    const failure =
      run.status === 'SUCCESS'
        ? report
          ? undefined
          : '未返回回答。'
        : analysisFailure(run) || '回答已中断。'
    onComplete(id, report ?? '', failure)
  }, [id, run, report, onComplete])
  const partial = !!report && report !== final
  const [saving, setSaving] = useState(false)
  const [savedText, setSavedText] = useState<string>()
  const saved = !!report && savedText === report
  const [saveError, setSaveError] = useState('')
  const evidence = [...(run ? collectedEvidence(run) : []), ...sources]

  return (
    <section className="knowledge-answer" data-answer-id={id}>
      <div className="knowledge-bar">
        <h2>
          {compact ? null : '分析结果'}{' '}
          {run && <StatusBadge status={run.status} />}
        </h2>
        {!compact && (
          <div className="knowledge-actions">
            <a
              className="text-button"
              href={`#/runs/${encodeURIComponent(id)}`}
            >
              执行记录
            </a>
            {typeof report === 'string' &&
              !!report.trim() &&
              run &&
              (terminal(run.status) ||
                live.error ||
                live.connection.includes('中断')) && (
                <button
                  className="button secondary small"
                  type="button"
                  disabled={saving || saved}
                  onClick={async () => {
                    setSaving(true)
                    setSaveError('')
                    try {
                      await saveKnowledge([
                        {
                          id: `${id}:answer`,
                          title: partial ? title + ' · 部分回答' : title,
                          text: report,
                          date: run?.completed_at || new Date().toISOString(),
                          runId: id,
                          repo,
                          kind: 'answer',
                          url: sources[0]?.url ?? evidence[0]?.url,
                          sources: evidence,
                        },
                      ])
                      setSavedText(report)
                      onArchive?.()
                    } catch (error) {
                      setSaveError(errorMessage(error))
                    } finally {
                      setSaving(false)
                    }
                  }}
                >
                  {saved ? '已收录' : saving ? '收录中…' : '收录分析结果'}
                </button>
              )}
          </div>
        )}
      </div>
      <ErrorBanner
        message={live.error || saveError || (run ? analysisFailure(run) : '')}
        onRetry={live.error ? live.reload : undefined}
      />
      {partial && (
        <p role="status" className="muted">
          {run && terminal(run.status)
            ? '未取得完整回答，已保留收到的正文。'
            : live.connection + ' · 显示已收到的正文'}
        </p>
      )}
      {!compact && report && !/\[S\d+\]/.test(report) && (
        <p className="muted">正文未标明引用，随附本次输入资料供核对。</p>
      )}
      {typeof report === 'string' && report.trim() ? (
        <CitedReport text={report} sources={evidence} />
      ) : (!run || !terminal(run.status)) && !live.error ? (
        <Loading label={compact ? '正在回答…' : '正在生成分析结果'} />
      ) : run?.status === 'SUCCESS' ? (
        <p className="muted">本次运行没有返回分析内容。</p>
      ) : run?.status === 'CANCELLED' ? (
        <p className="muted">本次分析已取消。</p>
      ) : null}
      {evidence.length > 0 && (
        <details
          className="knowledge-answer-sources"
          open={compact ? undefined : typeof report === 'string'}
        >
          <summary>参考资料 · {evidence.length} 项</summary>
          <EvidenceList sources={evidence} prefix={id} />
        </details>
      )}
    </section>
  )
}
