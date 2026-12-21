import { useQuery } from '@tanstack/react-query'
import { ApiError, request } from './api'
import type { WorkflowNode } from './types'

export type Credential = {
  id: string
  name: string
  type: 'api_key' | 'token'
  updated_at: string
}

export const typeNames = { api_key: 'API Key', token: 'Token' }
export const credentialPath = '/v1/credentials'

export function useCredentials() {
  return useQuery({
    queryKey: [credentialPath],
    queryFn: async ({ signal }) => {
      const rows = await request<Credential[]>(credentialPath, {
        signal,
        cache: 'no-store',
      })
      // Keep only display metadata in the query cache.
      return rows.map(({ id, name, type, updated_at }) => {
        if (
          typeof id !== 'string' ||
          !/^cred_[a-f0-9]{32}$/.test(id) ||
          typeof name !== 'string' ||
          (type !== 'api_key' && type !== 'token') ||
          typeof updated_at !== 'string' ||
          Number.isNaN(Date.parse(updated_at))
        )
          throw new Error('Invalid credential metadata')
        return { id, name, type, updated_at }
      })
    },
    retry: false,
    refetchOnWindowFocus: 'always',
    gcTime: 0,
  })
}

// Never render arbitrary upstream text or echo a failed request body.
export function credentialError(error: unknown) {
  if (!error) return ''
  if (error instanceof ApiError) {
    if (error.code === 'credential_not_found')
      return '凭据已删除，请刷新列表后重选。'
    switch (error.status) {
      case 400:
        return '请检查名称、HTTPS 端点与密钥格式。'
      case 401:
        return '身份验证失败，请检查工作空间访问令牌。'
      case 403:
        return '当前身份无权访问此工作空间的凭据。'
      case 404:
        return '凭据服务未启用，请确认后端已配置 PostgreSQL 和凭据主密钥。'
      case 409:
        return '当前工作空间已有同名凭据，请更换名称。'
      case 429:
        return '操作过于频繁，请稍后重试。'
      case 503:
        return '凭据存储暂时不可用，请稍后重试。'
    }
  }
  return '请求未完成，请刷新列表确认结果后再试。'
}

export function credentialConflict(node: WorkflowNode) {
  return [
    ...Object.keys(node.headers ?? {}),
    node.idempotency_header ?? '',
  ].some((name) =>
    /^(authorization|x-api-key|proxy-authorization|cookie)$/i.test(name),
  )
}
