import { useEffect, useRef } from 'react'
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

const previewComponents: Components = {
  img: ({ alt }) => (alt ? <span>{alt}</span> : null),
  a: ({ href, children }) =>
    href && /^#S\d+$/.test(href) ? (
      <a
        href={href}
        onClick={(e) => {
          e.preventDefault()
          const owner =
            e.currentTarget.closest<HTMLElement>('[data-answer-id]')?.dataset
              .answerId
          const item = document.getElementById(
            (owner ? owner + '-' : '') + href.slice(1),
          )
          const panel = item?.closest('details')
          if (panel) panel.open = true
          item?.focus()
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
