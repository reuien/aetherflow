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
    const { makePDF } = await import('./pdfExport')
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
