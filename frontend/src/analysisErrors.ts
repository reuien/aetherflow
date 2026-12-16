import type { Run } from './types'

const stages: Record<string, string> = {
  project: '获取仓库信息',
  readme: '获取 README',
  release: '获取 Release 发布说明',
  baseline: '获取起始版本资料',
  report: '生成分析报告',
}

export function analysisFailure(run: Run): string {
  if (run.status !== 'FAILED') return ''
  const failed = Object.entries(run.state?.nodes || {}).find(
    ([, node]) => node.status === 'FAILED',
  )
  const id = failed?.[0]
  const stage = (id && stages[id]) || '执行分析'
  const error = `${run.error || ''} ${failed?.[1].attempts?.at(-1)?.error || ''}`
  let advice = '请检查输入和服务状态后重新尝试。'
  if (/fake_ip_|trusted_dns_/.test(error)) {
    const reason = /trusted_dns_timeout/.test(error)
      ? '可信 DNS 查询超时'
      : /trusted_dns_blocked/.test(error)
        ? '可信 DNS 返回受限地址，已拒绝连接'
        : /trusted_dns_empty/.test(error)
          ? '可信 DNS 未返回地址'
          : /trusted_dns_failed/.test(error)
            ? '可信 DNS 解析失败'
            : /fake_ip_domain_denied|fake_ip_invalid_host/.test(error)
              ? '目标不符合重解析策略'
              : '可信 DNS 兜底未启用'
    advice = `检测到 Fake-IP（198.18.0.0/15）。${reason}，请检查代理分流和可信 DNS 配置。`
  } else if (/outside the allowed public network range/i.test(error))
    advice = '目标地址被网络安全检查拦截。请检查本机代理或 DNS 设置后重试。'
  else if (/status (403|429)\b/i.test(error))
    advice =
      id === 'report'
        ? '模型服务拒绝请求或触发限流，请检查模型配置并稍后重试。'
        : 'GitHub 拒绝请求或触发限流，请确认仓库公开并稍后重试。'
  else if (/status 404\b/i.test(error))
    advice =
      id === 'readme'
        ? '仓库可能没有 README，或无法公开访问。请检查仓库资料。'
        : id === 'release'
          ? '未找到指定 Release，请确认版本链接及仓库公开状态。'
          : '未找到所需资料，请检查链接和访问权限。'
  else if (/status (401|402)\b/i.test(error) && id === 'report')
    advice = '模型服务未接受请求，请检查 API 配置和账户状态。'
  else if (/status 5\d\d\b/i.test(error))
    advice = '上游服务暂时不可用，请稍后重新提交。'
  else if (/timeout|deadline exceeded/i.test(error))
    advice = '请求超时，请检查网络或服务状态后重试。'
  else if (/resolve|dns|network|connection|http request/i.test(error))
    advice = '网络请求未完成，请检查网络连接和代理设置。'
  return `${stage}失败。${advice}`
}
