import { useEffect, useRef, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ArrowUpRight, Quote, X } from 'lucide-react'
import { resolveCitation, type CitationData } from './citationRange'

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
}: {
  citation: CitationData
  scope: string
  load: CitationLoader
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const mark = useRef<HTMLElement>(null)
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
      const [start, end] = resolveCitation(source.text, citation)
      return { source, start, end }
    },
  })
  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])
  const source = document.data
  useEffect(() => {
    if (source)
      mark.current?.scrollIntoView({ block: 'center', inline: 'nearest' })
  }, [source])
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
    citation.line_start !== undefined &&
    citation.line_end !== undefined &&
    /^\/[^/]+\/[^/]+\/blob\//.test(url.pathname)
  )
    url.hash = `L${citation.line_start}-L${citation.line_end}`
  return (
    <dialog
      className="compare-drawer"
      aria-label="原文证据"
      ref={dialog}
      onCancel={(event) => {
        event.preventDefault()
        onClose()
      }}
    >
      <header className="compare-panel-header">
        <h2>原文证据</h2>
        <button
          type="button"
          className="compare-button"
          aria-label="关闭原文"
          onClick={onClose}
        >
          <X size={16} />
        </button>
      </header>
      <div className="compare-drawer-body">
        <p className="compare-document-name">{citation.doc_name}</p>
        {citation.line_start !== undefined &&
          citation.line_end !== undefined && (
            <p>
              第 {citation.line_start}–{citation.line_end} 行
            </p>
          )}
        {citation.char_start !== undefined &&
          citation.char_end !== undefined && (
            <p>
              字符区间 [{citation.char_start}, {citation.char_end})
            </p>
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
          <pre className="compare-original">
            {source.source.text.slice(0, source.start)}
            <mark ref={mark}>
              {source.source.text.slice(source.start, source.end)}
            </mark>
            {source.source.text.slice(source.end)}
          </pre>
        ) : (
          <div className="compare-empty">当前来源未返回可查看的原文。</div>
        )}
      </div>
    </dialog>
  )
}
