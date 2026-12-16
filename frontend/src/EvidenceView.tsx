import { TextReader } from './features/citations/TextReader'
import { type Evidence } from './analysisEvidence'

export function CitedReport({
  text,
  sources,
}: {
  text: string
  sources: Evidence[]
}) {
  return <TextReader text={text} fallback="md" sources={sources} />
}

export function EvidenceList({
  sources,
  prefix,
}: {
  sources: Evidence[]
  prefix?: string
}) {
  return (
    <ul className="evidence-list">
      {sources.map((source) => (
        <li
          id={prefix ? prefix + '-' + source.id : source.id}
          key={source.id}
          tabIndex={-1}
        >
          <strong>[{source.id}] </strong>
          {source.url ? (
            <a href={source.url} target="_blank" rel="noreferrer">
              {source.title}
            </a>
          ) : (
            source.title
          )}
          <details>
            <summary>资料正文</summary>
            <TextReader text={source.text} name={source.title} />
          </details>
        </li>
      ))}
    </ul>
  )
}
