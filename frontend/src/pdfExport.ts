export async function makePDF(report: string): Promise<Blob> {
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
