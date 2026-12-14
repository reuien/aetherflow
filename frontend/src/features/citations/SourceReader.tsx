import { useEffect, useMemo, useRef, useState } from 'react'
import type { Plugin } from 'unified'
import type { Root, Element } from 'hast'
import type { Root as MarkdownRoot } from 'mdast'
import { visit } from 'unist-util-visit'
import remarkMdx from 'remark-mdx'
import remarkGfm from 'remark-gfm'
import { citedText, type Evidence } from '../../analysisEvidence'

const safeMdx: Plugin<[], MarkdownRoot> = () => (tree) => {
  visit(tree, (node) => {
    if (!node.type.startsWith('mdx')) return
    if (
      (node.type !== 'mdxJsxFlowElement' &&
        node.type !== 'mdxJsxTextElement') ||
      !['Note', 'Tip', 'Warning'].includes(node.name ?? '') ||
      node.attributes.length
    ) {
      throw new Error('不支持的 MDX 节点')
    }
    node.data = {
      ...node.data,
      hName: 'aside',
      hProperties: { className: ['mdx-callout'], 'data-label': node.name },
    }
  })
}

const reportLinks: Plugin<[Evidence[]], Root> = (sources) => (tree) => {
  function walk(parent: Root | Element) {
    parent.children = parent.children.flatMap(
      (child): typeof parent.children => {
        if (
          child.type === 'element' &&
          !['code', 'pre', 'a'].includes(child.tagName)
        )
          walk(child)
        if (child.type !== 'text') return [child]
        return citedText(child.value, sources).map((part) =>
          part.source
            ? {
                type: 'element',
                tagName: 'a',
                properties: { href: '#' + part.source.id },
                children: [{ type: 'text', value: part.text }],
              }
            : {
                type: 'text',
                value: part.text + (part.unverified ? '（未找到来源）' : ''),
              },
        )
      },
    )
  }
  walk(tree)
}
import ReactMarkdown, { type Components } from 'react-markdown'
import { sourceLines } from './citationRange'

const PAGE_LINES = 160
const previewComponents: Components = {
  img: ({ alt }) => (alt ? <span>{alt}</span> : null),
  a: ({ href, children }) =>
    href && /^#S\d+$/.test(href) ? (
      <a
        href={href}
        onClick={(e) => {
          e.preventDefault()
          document.getElementById(href.slice(1))?.focus()
        }}
      >
        {children}
      </a>
    ) : href && /^https?:\/\//i.test(href) ? (
      <a href={href} target="_blank" rel="noreferrer">
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
}

// Markdown AST offsets use the same UTF-16 units as the original reader.
const locateBlock: Plugin<[number, number], Root> = (start, end) => (tree) => {
  let found = false
  function visit(parent: Root | import('hast').Element) {
    for (const child of parent.children) {
      if (found || child.type !== 'element') continue
      visit(child)
      const pos = child.position
      if (
        !found &&
        /^(p|h[1-6]|li|pre|blockquote|table)$/.test(child.tagName) &&
        pos &&
        (pos.start.offset ?? Infinity) < end &&
        (pos.end.offset ?? -1) > start
      ) {
        child.properties['data-citation-focus'] = 'true'
        found = true
      }
    }
  }
  visit(tree)
}

export function SourcePreview({
  text,
  mdx,
  sources,
  start,
  end,
}: {
  text: string
  start: number
  end: number
  mdx: boolean
  sources?: Evidence[]
}) {
  const preview = useRef<HTMLDivElement>(null)
  useEffect(() => {
    preview.current
      ?.querySelector('[data-citation-focus]')
      ?.scrollIntoView({ block: 'nearest' })
  }, [text, start, end])
  return (
    <div ref={preview} className="source-preview">
      <ReactMarkdown
        skipHtml
        remarkPlugins={mdx ? [remarkGfm, remarkMdx, safeMdx] : [remarkGfm]}
        rehypePlugins={
          sources
            ? [
                [locateBlock, start, end],
                [reportLinks, sources],
              ]
            : [[locateBlock, start, end]]
        }
        components={previewComponents}
      >
        {text}
      </ReactMarkdown>
    </div>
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

  if (!text.trim()) return <p className="muted">没有文本内容。</p>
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
