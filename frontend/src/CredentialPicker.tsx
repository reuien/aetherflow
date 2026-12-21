import { ExternalLink, RefreshCw } from 'lucide-react'
import { Field } from './components'
import {
  credentialConflict,
  credentialError,
  typeNames,
  useCredentials,
} from './credentialApi'
import type { WorkflowNode } from './types'
import './credentials.css'

export function CredentialPicker({
  node,
  onChange,
}: {
  node: WorkflowNode
  onChange: (id?: string) => void
}) {
  const list = useCredentials()
  const id = node.credential_id
  const model = node.type === 'llm'
  const current = list.data?.find((c) => c.id === id)
  const conflict = credentialConflict(node)
  const missing = id && list.isSuccess && !current
  const warning =
    credentialError(list.error) ||
    (missing
      ? '原凭据已删除或不可访问，请重新选择。'
      : conflict
        ? '使用凭据前请移除 Authorization、X-API-Key、Cookie 等鉴权头及冲突的幂等头。'
        : id && !model && node.url && !node.url.startsWith('https://')
          ? '凭据仅允许发送到 HTTPS 地址。'
          : '')
  return (
    <section className="credential-picker">
      <Field label="调用凭据">
        <select
          title={current?.name}
          value={id ?? ''}
          disabled={!id && (list.isPending || list.isError || conflict)}
          onChange={(e) => onChange(e.target.value || undefined)}
        >
          <option value="">
            {list.isPending
              ? '正在加载…'
              : model
                ? '使用后端默认密钥'
                : '不使用凭据'}
          </option>
          {id && !current && (
            <option value={id} disabled>
              {missing ? '原凭据不可用' : '原凭据待确认'}
            </option>
          )}
          {list.data?.map((c) => (
            <option key={c.id} value={c.id} disabled={conflict}>
              {c.name} · {typeNames[c.type]}
            </option>
          ))}
        </select>
      </Field>
      <div>
        <a
          className="text-button"
          href="#/credentials"
          target="_blank"
          rel="noopener noreferrer"
        >
          管理凭据
          <ExternalLink size={12} />
        </a>
        <button
          className="text-button"
          type="button"
          disabled={list.isFetching}
          onClick={() => void list.refetch()}
        >
          <RefreshCw size={12} className={list.isFetching ? 'spin' : ''} />
          刷新
        </button>
      </div>
      {warning ? (
        <small role="alert" className="danger">
          {warning}
        </small>
      ) : id ? (
        <small>
          {model
            ? 'Bearer · 完整回答后返回'
            : current?.type === 'token'
              ? 'Authorization · Bearer'
              : 'X-API-Key'}{' '}
          · 须与创建时的 HTTPS 端点完全一致。
        </small>
      ) : list.data?.length === 0 ? (
        <small>暂无凭据，在管理页创建后返回选择。</small>
      ) : null}
    </section>
  )
}
