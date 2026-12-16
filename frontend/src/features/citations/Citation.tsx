import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ArrowUpRight, Quote, X } from 'lucide-react'
import { resolveCitation, type CitationData } from './citationRange'
import { contentFormat, FormatPreview } from './TextReader'
import { OriginalSource } from './OriginalSource'
import { KnowledgeAnswer, useKnowledgeAnalysis } from '../../KnowledgeAnswer'
import { knowledgeRequest } from '../../knowledgeLibrary'
import { saveKnowledge } from '../../knowledgeStorage'
import { ErrorBanner, Loading, useDialogBackdrop } from '../../components'
import { errorMessage } from '../../api'
import './citationReader.css'

export type CitationDocument = {
  id: string
  name: string
  text: string
  url?: string
}
export type CitationLoader = (
  id: string,
  signal: AbortSignal,
) => Promise<CitationDocument | null>

export function Citation({
  data,
  onOpen,
  children,
}: {
  data: CitationData
  onOpen: () => void
  children?: ReactNode
}) {
  return (
    <button
      type="button"
      className="compare-citation"
      onClick={onOpen}
      aria-label={`查看${data.doc_name}的原文证据`}
    >
      <Quote size={12} aria-hidden />
      {children || '证据'}
    </button>
  )
}

export function CitationDrawer({
  citation,
  scope,
  load,
  onClose,
  repo,
}: {
  citation: CitationData
  scope: string
  load: CitationLoader
  onClose: () => void
  repo?: string
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const [view, setView] = useState<'raw' | 'preview' | 'analysis'>('raw')
  const analysis = useKnowledgeAnalysis()
  const [archive, setArchive] = useState<'saving' | 'saved'>()
  const [archiveError, setArchiveError] = useState('')
  const document = useQuery({
    queryKey: [
      'citation-original',
      scope,
      citation.doc_id,
      citation.line_start,
      citation.line_end,
      citation.char_start,
      citation.char_end,
    ],
    retry: false,
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const source = await load(citation.doc_id, signal)
      if (!source?.text) return null
      if (source.id !== citation.doc_id)
        throw new Error('来源文档与引用不匹配。')
      try {
        const [start, end] = resolveCitation(source.text, citation)
        return { source, start, end, located: true }
      } catch {
        return { source, start: 0, end: 0, located: false }
      }
    },
  })
  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])
  const source = document.data
  const startLine = citation.line_start
  const endLine = citation.line_end
  const location =
    startLine !== undefined && endLine !== undefined
      ? startLine === endLine
        ? `第 ${startLine} 行`
        : `第 ${startLine}–${endLine} 行`
      : undefined
  let url: URL | undefined
  try {
    const candidate = new URL(source?.source.url || '')
    if (
      candidate.protocol === 'https:' &&
      !candidate.username &&
      !candidate.password
    )
      url = candidate
  } catch {
    /* No verified external link. */
  }
  if (
    url &&
    source?.located &&
    citation.line_start !== undefined &&
    citation.line_end !== undefined &&
    /^\/[^/]+\/[^/]+\/blob\//.test(url.pathname)
  )
    url.hash =
      citation.line_start === citation.line_end
        ? `L${citation.line_start}`
        : `L${citation.line_start}-L${citation.line_end}`
  const excerpt = source?.located
    ? source.source.text.slice(source.start, source.end)
    : citation.chunk_text || ''
  const documentTitle = [
    citation.doc_name,
    source?.located ? location : '位置未验证',
    source?.located && citation.char_start !== undefined
      ? `字符 [${citation.char_start}, ${citation.char_end})`
      : undefined,
  ]
    .filter(Boolean)
    .join(' · ')
  function switchView(next: typeof view) {
    body.current?.scrollTo(0, 0)
    setView(next)
  }
  function analyzeExcerpt() {
    switchView('analysis')
    void analysis.start(
      () =>
        knowledgeRequest(
          '根据当前引用分析升级影响、适用条件和迁移验证步骤。若片段不足以判断，请说明还需要哪些证据。',
          [],
          {
            evidence: [
              {
                id: 'S1',
                title:
                  documentTitle +
                  (excerpt.length > 4000 ? ' · 前 4000 字符' : ''),
                text: excerpt,
                url: url?.href,
              },
            ],
          },
        ),
      `升级影响 · ${documentTitle}`,
      repo,
    )
  }
  const locked = archive === 'saving' || analysis.busy
  const backdrop = useDialogBackdrop(() => {
    if (!locked) onClose()
  })
  return (
    <dialog
      className="compare-drawer"
      aria-label="原文证据"
      ref={dialog}
      {...backdrop}
    >
      <header className="compare-panel-header">
        <h2>原文证据</h2>
        <button
          type="button"
          className="compare-button"
          aria-label="关闭原文"
          disabled={locked}
          onClick={onClose}
        >
          <X size={16} />
        </button>
      </header>
      <div className="source-doc-heading">
        <p className="compare-document-name" title={citation.doc_name}>
          {citation.doc_name}
        </p>
        <div className="source-location">
          {source && !source.located && (
            <span>引用位置不可验证，仅展示来源与已有片段</span>
          )}
          {source?.located && location && <span>{location}</span>}
          {source?.located &&
            citation.char_start !== undefined &&
            citation.char_end !== undefined && (
              <span>
                字符区间 [{citation.char_start}, {citation.char_end})
              </span>
            )}
          {url && (
            <a
              href={url.href}
              target="_blank"
              rel="noreferrer"
              className="compare-text-link"
            >
              在 GitHub 查看 <ArrowUpRight size={14} />
            </a>
          )}
        </div>
        {source && (
          <div className="source-controls">
            <div
              role="group"
              aria-label="证据视图"
              className="source-view-toggle"
            >
              <button
                type="button"
                className="compare-filter"
                aria-pressed={view === 'preview'}
                onClick={() => switchView('preview')}
              >
                排版预览
              </button>
              <button
                type="button"
                className="compare-filter"
                aria-pressed={view === 'raw'}
                onClick={() => switchView('raw')}
              >
                原文定位
              </button>
              {(analysis.busy || analysis.error || analysis.answer) && (
                <button
                  type="button"
                  className="compare-filter"
                  aria-pressed={view === 'analysis'}
                  onClick={() => switchView('analysis')}
                >
                  分析结果
                </button>
              )}
            </div>
            <div className="source-actions">
              <button
                type="button"
                className="text-button"
                disabled={!!archive || !excerpt.trim()}
                onClick={async () => {
                  setArchive('saving')
                  setArchiveError('')
                  try {
                    await saveKnowledge([
                      {
                        id: source.located
                          ? `citation:${source.source.id}:${source.start}:${source.end}`
                          : `citation:${source.source.id}:excerpt:${crypto.randomUUID()}`,
                        title: documentTitle,
                        text: excerpt,
                        date: new Date().toISOString(),
                        url: url?.href,
                        kind: 'source',
                        repo,
                      },
                    ])
                    setArchive('saved')
                  } catch (error) {
                    setArchiveError(errorMessage(error))
                    setArchive(undefined)
                  }
                }}
              >
                {archive === 'saved'
                  ? '已收录'
                  : archive === 'saving'
                    ? '收录中…'
                    : '收录片段'}
              </button>
              <button
                type="button"
                className="button primary small"
                disabled={analysis.busy || !excerpt.trim()}
                title="将当前引用片段发送给后端和模型"
                onClick={analyzeExcerpt}
              >
                分析升级影响
              </button>
            </div>
          </div>
        )}
      </div>
      <div className="compare-drawer-body" ref={body}>
        <ErrorBanner message={archiveError} />
        {document.isPending ? (
          <div
            className="compare-skeleton"
            role="status"
            aria-label="正在加载原文"
          />
        ) : document.isError ? (
          <div role="alert" className="compare-empty">
            <p>{document.error.message}</p>
            <button
              type="button"
              className="compare-button"
              onClick={() => void document.refetch()}
            >
              重试
            </button>
          </div>
        ) : source ? (
          view === 'preview' ? (
            <FormatPreview
              text={source.source.text}
              format={contentFormat(source.source.name, url?.href)}
              start={source.start}
              end={source.end}
            />
          ) : view === 'raw' ? (
            <OriginalSource
              text={source.source.text}
              start={source.start}
              end={source.end}
            />
          ) : analysis.busy ? (
            <Loading label="正在提交证据分析" />
          ) : analysis.error ? (
            <ErrorBanner message={analysis.error} onRetry={analyzeExcerpt} />
          ) : analysis.answer ? (
            <KnowledgeAnswer key={analysis.answer.id} {...analysis.answer} />
          ) : null
        ) : (
          <div className="compare-empty">
            当前来源未返回可查看的原文。
            <button type="button" className="text-button" onClick={onClose}>
              返回重选
            </button>
          </div>
        )}
      </div>
    </dialog>
  )
}
