import { useEffect, useMemo, useRef, useState } from 'react'
import ReactMarkdown, { type Components } from 'react-markdown'
import { sourceLines } from './citationRange'

const PAGE_LINES = 160
const previewComponents: Components = {
  img: ({ alt }) => (alt ? <span>{alt}</span> : null),
  a: ({ href, children }) =>
    href?.startsWith('https://') ? (
      <a href={href} target="_blank" rel="noreferrer">
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
}

export function SourcePreview({
  text,
  markdown,
}: {
  text: string
  markdown: boolean
}) {
  return markdown ? (
    <div className="source-preview">
      <ReactMarkdown skipHtml components={previewComponents}>
        {text}
      </ReactMarkdown>
    </div>
  ) : (
    <pre className="source-preview">{text}</pre>
  )
}

export function OriginalSource({
  text,
  start,
  end,
}: {
  text: string
  start: number
  end: number
}) {
  const lines = useMemo(() => sourceLines(text), [text])
  const focusLine = lines.findIndex(
    (_, index) => start < (lines[index + 1]?.start ?? Infinity),
  )
  const quoteWindow =
    lines.length > PAGE_LINES ? Math.max(0, focusLine - 20) : 0
  const [offset, setOffset] = useState(quoteWindow)
  const container = useRef<HTMLDivElement>(null)

  useEffect(() => {
    container.current
      ?.querySelector('mark')
      ?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [])

  return (
    <div ref={container}>
      {lines.length > PAGE_LINES && (
        <div className="source-lines-tools">
          <button
            type="button"
            className="compare-button"
            disabled={!offset}
            onClick={() => setOffset(Math.max(0, offset - PAGE_LINES))}
          >
            上一段
          </button>
          <span>
            第 {offset + 1}–{Math.min(offset + PAGE_LINES, lines.length)} 行
          </span>
          <button
            type="button"
            className="compare-button"
            disabled={offset + PAGE_LINES >= lines.length}
            onClick={() => setOffset(offset + PAGE_LINES)}
          >
            下一段
          </button>
          {offset !== quoteWindow && (
            <button
              type="button"
              className="text-button"
              onClick={() => {
                setOffset(quoteWindow)
                requestAnimationFrame(() =>
                  container.current
                    ?.querySelector('mark')
                    ?.scrollIntoView({ block: 'nearest' }),
                )
              }}
            >
              返回引用
            </button>
          )}
        </div>
      )}
      <div className="source-lines" aria-label="带行号的原文">
        {lines.slice(offset, offset + PAGE_LINES).map((line, index) => {
          const lineNo = offset + index + 1
          const first = Math.max(start, line.start)
          const last = Math.min(end, line.end)
          return (
            <div className="source-line" key={lineNo}>
              <span aria-hidden>{lineNo}</span>
              <code>
                {first < last ? (
                  <>
                    {text.slice(line.start, first)}
                    <mark>{text.slice(first, last)}</mark>
                    {text.slice(last, line.end)}
                  </>
                ) : (
                  text.slice(line.start, line.end)
                )}
              </code>
            </div>
          )
        })}
      </div>
    </div>
  )
}
