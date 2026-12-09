import { Fragment } from 'react'
import { citedText, type Evidence } from './analysisEvidence'

export function CitedReport({
  text,
  sources,
}: {
  text: string
  sources: Evidence[]
}) {
  return (
    <div className="analysis-report">
      {citedText(text, sources).map((part, index) => {
        if (part.source)
          return (
            <a
              key={index}
              href={`#${part.source.id}`}
              onClick={(event) => {
                event.preventDefault()
                document.getElementById(part.source!.id)?.focus()
              }}
            >
              {part.text}
            </a>
          )
        return (
          <Fragment key={index}>
            {part.text}
            {part.unverified && '（未找到来源）'}
          </Fragment>
        )
      })}
    </div>
  )
}

export function EvidenceList({ sources }: { sources: Evidence[] }) {
  return (
    <ul className="evidence-list">
      {sources.map((source) => (
        <li id={source.id} key={source.id} tabIndex={-1}>
          <strong>[{source.id}] </strong>
          {source.url ? (
            <a href={source.url} target="_blank" rel="noreferrer">
              {source.title}
            </a>
          ) : (
            source.title
          )}
          <pre>
            {source.text.length > 800
              ? source.text.slice(0, 800) + '…'
              : source.text}
          </pre>
        </li>
      ))}
    </ul>
  )
}
