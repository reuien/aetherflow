import { Component, Suspense, lazy, useState, type ReactNode } from 'react'
import type { Evidence } from '../../analysisEvidence'
import DOMPurify from 'dompurify'
import { OriginalSource } from './OriginalSource'
const SourcePreview = lazy(() =>
  import('./SourceReader').then((m) => ({ default: m.SourcePreview })),
)
import './citationReader.css'

type Format = 'md' | 'mdx' | 'html' | 'text'
export function contentFormat(
  name = '',
  url = '',
  fallback: Format = 'text',
  mime = '',
): Format {
  const type = mime.split(';')[0].toLowerCase().trim()
  if (type === 'text/html' || type === 'application/xhtml+xml') return 'html'
  if (type === 'text/markdown') return 'md'
  if (type === 'text/mdx') return 'mdx'
  if (/^(?:application\/(?:.*\+)?(?:json|xml)|text\/(?:csv|xml))$/.test(type))
    return 'text'
  for (const value of [name, url.split(/[?#]/)[0]]) {
    const file = value.split('/').pop()?.trim() ?? ''
    const ext = file.match(/\.([a-z][a-z0-9]*)(?:$|\s+·)/i)?.[1]?.toLowerCase()
    if (ext === 'mdx') return 'mdx'
    if (ext && ['md', 'markdown', 'mdown'].includes(ext)) return 'md'
    if (ext === 'html' || ext === 'htm') return 'html'
    if (ext) return 'text'
  }
  return /\/releases\/tag\//.test(url) || /(?:^| · )README\b/i.test(name)
    ? 'md'
    : fallback
}

class PreviewBoundary extends Component<
  { children: ReactNode; fallback: ReactNode },
  { failed: boolean }
> {
  state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  render() {
    return this.state.failed ? this.props.fallback : this.props.children
  }
}

function HtmlPreview({ text }: { text: string }) {
  const safe = DOMPurify.sanitize(text, {
    ALLOWED_TAGS: [
      'main',
      'section',
      'article',
      'div',
      'span',
      'h1',
      'h2',
      'h3',
      'h4',
      'h5',
      'h6',
      'p',
      'ul',
      'ol',
      'li',
      'table',
      'thead',
      'tbody',
      'tfoot',
      'th',
      'td',
      'tr',
      'blockquote',
      'pre',
      'code',
      'strong',
      'em',
      'b',
      'i',
      'br',
      'hr',
      'details',
      'summary',
    ],
    ALLOWED_ATTR: [],
    ALLOW_DATA_ATTR: false,
    ALLOW_ARIA_ATTR: false,
  })
  const doc =
    "<meta charset=\"utf-8\"><meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'\"><style>:root{color-scheme:dark}body{font:14px/1.55 system-ui;overflow-wrap:anywhere}pre{white-space:pre-wrap}table{border-collapse:collapse}td,th{border:1px solid gray;padding:.3em}</style>" +
    safe
  return safe.trim() ? (
    <iframe
      className="safe-document"
      title="HTML 安全预览"
      sandbox=""
      referrerPolicy="no-referrer"
      srcDoc={doc}
    />
  ) : (
    <p className="muted">过滤后没有可预览的正文，可切换到源码。</p>
  )
}

export function FormatPreview({
  format,
  text,
  sources,
  start = 0,
  end = 0,
}: {
  format: Format
  text: string
  sources?: Evidence[]
  start?: number
  end?: number
}) {
  const raw = <OriginalSource text={text} start={start} end={end} />
  if (!text.trim()) return <p className="muted">没有文本内容。</p>
  if (format === 'text') return raw
  if (text.length > 200_000)
    return (
      <>
        <p className="muted">正文较长，已切换为分页原文。</p>
        {raw}
      </>
    )
  return (
    <PreviewBoundary
      key={format + text}
      fallback={
        <>
          <p role="status">无法安全解析预览，已显示原文。</p>
          {raw}
        </>
      }
    >
      {format === 'html' ? (
        <HtmlPreview text={text} />
      ) : (
        <Suspense fallback={<p role="status">正在加载排版预览…</p>}>
          <SourcePreview
            sources={sources}
            text={text}
            mdx={format === 'mdx'}
            start={start}
            end={end}
          />
        </Suspense>
      )}
    </PreviewBoundary>
  )
}

export function TextReader({
  text,
  name,
  url,
  fallback,
  mime,
  sources,
}: {
  text: string
  name?: string
  url?: string
  mime?: string
  fallback?: Format
  sources?: Evidence[]
}) {
  const format = contentFormat(name, url, fallback, mime)
  const [raw, setRaw] = useState(false)
  return (
    <div className="document-reader">
      {format !== 'text' && !!text.trim() && (
        <button
          type="button"
          className="text-button"
          aria-pressed={raw}
          onClick={() => setRaw(!raw)}
        >
          {raw ? '返回预览' : '查看源码'}
        </button>
      )}
      <FormatPreview
        format={raw ? 'text' : format}
        text={text}
        sources={sources}
      />
    </div>
  )
}

export function ReaderDetails({
  summary,
  children,
}: {
  summary: ReactNode
  children: ReactNode
}) {
  const [open, setOpen] = useState(false)
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>{summary}</summary>
      {open && children}
    </details>
  )
}

export function responseMime(value: unknown): string {
  if (
    !value ||
    typeof value !== 'object' ||
    !('header' in value) ||
    !value.header ||
    typeof value.header !== 'object'
  )
    return ''
  const header: unknown = Object.entries(value.header).find(
    ([name]) => name.toLowerCase() === 'content-type',
  )?.[1]
  const first: unknown = Array.isArray(header) ? header[0] : header
  return typeof first === 'string' ? first : ''
}
