export interface CitationData {
  doc_id: string
  doc_name: string
  line_start?: number
  line_end?: number
  char_start?: number
  char_end?: number
  chunk_text: string
  score?: number
}

function validRange(start: number, end: number, max: number) {
  return (
    Number.isSafeInteger(start) &&
    Number.isSafeInteger(end) &&
    start >= 0 &&
    end > start &&
    end <= max
  )
}

function splitsSurrogate(text: string, offset: number) {
  const previous = text.charCodeAt(offset - 1)
  const next = text.charCodeAt(offset)
  return (
    previous >= 0xd800 && previous <= 0xdbff && next >= 0xdc00 && next <= 0xdfff
  )
}

export function resolveCitation(
  text: string,
  citation: CitationData,
): [number, number] {
  const { char_start, char_end, line_start, line_end } = citation
  const hasChars = char_start !== undefined || char_end !== undefined
  const hasLines = line_start !== undefined || line_end !== undefined
  let lineRange: [number, number] | undefined
  if (hasLines) {
    const starts = [0]
    const ends: number[] = []
    for (const match of text.matchAll(/\r\n|\r|\n/g)) {
      ends.push(match.index)
      starts.push(match.index + match[0].length)
    }
    ends.push(text.length)
    if (
      line_start === undefined ||
      line_end === undefined ||
      !validRange(line_start - 1, line_end, starts.length)
    )
      throw new Error('引用行号不在原文范围内。')
    lineRange = [starts[line_start - 1], ends[line_end - 1]]
  }
  if (hasChars) {
    if (
      char_start === undefined ||
      char_end === undefined ||
      !validRange(char_start, char_end, text.length) ||
      splitsSurrogate(text, char_start) ||
      splitsSurrogate(text, char_end)
    )
      throw new Error('引用字符区间不在原文范围内。')
    if (lineRange && (char_start < lineRange[0] || char_end > lineRange[1]))
      throw new Error('引用行号与字符区间不一致。')
    return [char_start, char_end]
  }
  if (lineRange && lineRange[0] < lineRange[1]) return lineRange
  throw new Error('来源未提供可用的原文位置。')
}
