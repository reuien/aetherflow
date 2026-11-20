export function repoParts(raw: string): [string, string] {
  const url = new URL(raw.trim())
  if (
    url.protocol !== 'https:' ||
    url.hostname !== 'github.com' ||
    url.port ||
    url.username ||
    url.password ||
    url.search ||
    url.hash
  )
    throw new Error('请输入公开 GitHub 仓库的 HTTPS 地址。')
  const parts = url.pathname.split('/').filter(Boolean)
  if (
    parts.length !== 2 ||
    !parts.every((part) => /^[A-Za-z0-9_.-]+$/.test(part))
  )
    throw new Error('仓库地址应为 https://github.com/组织名/仓库名。')
  return [parts[0], parts[1].replace(/\.git$/, '')]
}
export function releaseParts(raw: string): [string, string, string] {
  const url = new URL(raw.trim())
  if (
    url.protocol !== 'https:' ||
    url.hostname !== 'github.com' ||
    url.port ||
    url.username ||
    url.password ||
    url.search ||
    url.hash
  )
    throw new Error('请输入公开 GitHub Release 的 HTTPS 地址。')
  const parts = url.pathname.split('/').filter(Boolean)
  if (
    parts.length < 5 ||
    parts[2] !== 'releases' ||
    parts[3] !== 'tag' ||
    !parts.slice(0, 2).every((part) => /^[A-Za-z0-9_.-]+$/.test(part))
  )
    throw new Error(
      'Release 地址应为 https://github.com/组织名/仓库名/releases/tag/版本。',
    )
  const tag = decodeURIComponent(parts.slice(4).join('/'))
  if (!tag || tag.length > 200 || /[\u0000-\u001f]/.test(tag))
    throw new Error('Release 版本无效。')
  return [parts[0], parts[1], tag]
}

export function githubSource(
  output: unknown,
): { url: string; title: string } | undefined {
  if (
    !output ||
    typeof output !== 'object' ||
    !('body' in output) ||
    typeof output.body !== 'string'
  )
    return undefined
  try {
    const data: unknown = JSON.parse(output.body)
    if (
      !data ||
      typeof data !== 'object' ||
      !('html_url' in data) ||
      typeof data.html_url !== 'string'
    )
      return undefined
    const url = new URL(data.html_url)
    if (
      url.protocol !== 'https:' ||
      url.hostname !== 'github.com' ||
      url.username ||
      url.password ||
      url.port
    )
      return undefined
    return {
      url: url.href,
      title:
        'name' in data && typeof data.name === 'string'
          ? data.name
          : url.pathname,
    }
  } catch {
    return undefined
  }
}
