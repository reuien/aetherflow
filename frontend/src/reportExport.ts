import type { Run } from './types'
import { collectedEvidence } from './analysisEvidence'

export type ReportFormat = 'md' | 'json' | 'html' | 'pdf' | 'docx'

function escapeHTML(value: string) {
  return value.replace(
    /[&<>"']/g,
    (c) =>
      ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[
        c
      ]!,
  )
}

export function reportDocument(run: Run, report: string) {
  return {
    version: 1,
    workflow: run.workflow,
    run_id: run.id,
    completed_at: run.completed_at || null,
    sources: collectedEvidence(run).map(({ id, title, url }) => ({
      id,
      title,
      url,
    })),
    report,
  }
}

export function reportHTML(report: string) {
  return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>技术分析报告</title><meta name="viewport" content="width=device-width,initial-scale=1"><style>body{font-family:system-ui,sans-serif;color:#1c3027;max-width:820px;margin:3rem auto;padding:0 1.5rem}pre{white-space:pre-wrap;overflow-wrap:anywhere;font:inherit;line-height:1.8}@media print{body{margin:0;max-width:none}}</style></head><body><pre>${escapeHTML(report)}</pre></body></html>`
}

type SaveTarget = {
  createWritable: () => Promise<{
    write: (blob: Blob) => Promise<void>
    close: () => Promise<void>
  }>
}

async function download(blob: Blob, name: string, target?: SaveTarget) {
  if (target) {
    const writable = await target.createWritable()
    await writable.write(blob)
    await writable.close()
    return
  }
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = name
  document.body.appendChild(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 60_000)
}

async function makePDF(report: string): Promise<Blob> {
  const [{ PDFDocument }, fontkit, response] = await Promise.all([
    import('pdf-lib'),
    import('@pdf-lib/fontkit'),
    fetch(`${import.meta.env.BASE_URL}fonts/NotoSansSC.ttf`),
  ])
  if (!response.ok) throw new Error('无法加载中文字体，请检查网络后重试。')
  const pdf = await PDFDocument.create()
  pdf.registerFontkit(fontkit.default)
  const font = await pdf.embedFont(await response.arrayBuffer(), {
    subset: true,
  })
  const supported = new Set(font.getCharacterSet())
  const size = 10
  const margin = 42
  const lineHeight = 16
  let page = pdf.addPage([595.28, 841.89])
  let y = page.getHeight() - margin
  const maxWidth = page.getWidth() - margin * 2
  const writeLine = (line: string) => {
    if (y < margin) {
      page = pdf.addPage([595.28, 841.89])
      y = page.getHeight() - margin
    }
    if (line) page.drawText(line, { x: margin, y, size, font })
    y -= lineHeight
  }
  for (const sourceLine of report.replace(/\r\n?/g, '\n').split('\n')) {
    let line = ''
    let width = 0
    for (const char of sourceLine.replace(/\t/g, '    ')) {
      if (!supported.has(char.codePointAt(0)!))
        throw new Error(
          '报告包含当前 PDF 字体不支持的字符，请选择 Markdown 或 Word 导出。',
        )
      const charWidth = font.widthOfTextAtSize(char, size)
      if (width + charWidth > maxWidth && line) {
        writeLine(line)
        line = ''
        width = 0
      }
      line += char
      width += charWidth
    }
    writeLine(line)
  }
  const bytes = await pdf.save()
  return new Blob([new Uint8Array(bytes)], { type: 'application/pdf' })
}

export async function exportReport(
  run: Run,
  report: string,
  format: ReportFormat,
) {
  const evidence = collectedEvidence(run)
  const appendix = evidence.length
    ? '\n\n## 资料来源\n' +
      evidence
        .map(
          ({ id, title, url }) => `[${id}] ${title}${url ? ' · ' + url : ''}`,
        )
        .join('\n')
    : ''
  const reportWithSources = report + appendix
  const filename = `aetherflow-report-${run.id.replace(/[^a-zA-Z0-9_-]/g, '_')}`
  const savePicker = (
    window as Window & {
      showSaveFilePicker?: (options: {
        suggestedName: string
      }) => Promise<SaveTarget>
    }
  ).showSaveFilePicker
  const target = savePicker
    ? await savePicker.call(window, { suggestedName: `${filename}.${format}` })
    : undefined
  if (format === 'pdf') {
    await download(await makePDF(reportWithSources), `${filename}.pdf`, target)
    return
  }
  if (format === 'docx') {
    const { Document, Packer, Paragraph } = await import('docx')
    const doc = new Document({
      sections: [
        {
          children: reportWithSources
            .split(/\r?\n/)
            .map((line) => new Paragraph({ text: line })),
        },
      ],
    })
    await download(await Packer.toBlob(doc), `${filename}.docx`, target)
    return
  }
  const content =
    format === 'json'
      ? JSON.stringify(reportDocument(run, report), null, 2)
      : format === 'html'
        ? reportHTML(reportWithSources)
        : reportWithSources
  const mime =
    format === 'json'
      ? 'application/json'
      : format === 'html'
        ? 'text/html'
        : 'text/markdown'
  await download(
    new Blob([content], { type: `${mime};charset=utf-8` }),
    `${filename}.${format}`,
    target,
  )
}
