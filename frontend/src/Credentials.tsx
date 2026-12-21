import { useState, type FormEvent } from 'react'
import {
  KeyRound,
  Pencil,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
} from 'lucide-react'
import { request } from './api'
import { ErrorBanner, Field, Loading, Modal } from './components'
import {
  credentialError,
  credentialPath,
  typeNames,
  useCredentials,
  type Credential,
} from './credentialApi'
import './credentials.css'

type Action = { mode: 'create' } | { mode: 'edit' | 'delete'; item: Credential }
const titles = { create: '新建凭据', edit: '编辑凭据', delete: '删除凭据' }
const success = {
  create: '凭据已创建',
  edit: '凭据已更新',
  delete: '凭据已删除',
}

function CredentialDialog({
  action,
  close,
  done,
}: {
  action: Action
  close: () => void
  done: () => void
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const item = action.mode === 'create' ? undefined : action.item
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (busy) return
    const form = e.currentTarget
    const data = new FormData(form)
    const path = item
      ? credentialPath + '/' + encodeURIComponent(item.id)
      : credentialPath
    const name = String(data.get('name') ?? '').trim()
    const secret = String(data.get('secret') ?? '')
    const endpoint = String(data.get('endpoint') ?? '').trim()
    if (action.mode !== 'delete') {
      if (
        !name ||
        new TextEncoder().encode(name).length > 128 ||
        /[\x00-\x1f\x7f]/.test(name)
      )
        return setError('名称不能为空，最多 128 字节。')
      if ((!item || secret) && !/^[!-~]{8,4096}$/.test(secret))
        return setError('密钥需要 8～4096 个可见 ASCII 字符，不能包含空格。')
      if (secret && (name.includes(secret) || endpoint.includes(secret)))
        return setError('请勿在名称或端点中包含密钥。')
      if (!item) {
        const url = URL.parse(endpoint)
        if (
          !url ||
          !endpoint.startsWith('https://') ||
          url.username ||
          url.password ||
          /[?#\s\\]/.test(endpoint) ||
          new TextEncoder().encode(endpoint).length > 2048
        )
          return setError('请填写完整 HTTPS 端点，不含账号、查询参数或片段。')
      } else if (name === item.name && !secret)
        return setError('请修改名称或填写新密钥。')
    }
    setBusy(true)
    setError('')
    try {
      if (action.mode === 'delete')
        await request<void>(path, { method: 'DELETE' })
      else
        await request<Credential>(path, {
          method: item ? 'PATCH' : 'POST',
          body: JSON.stringify(
            item
              ? {
                  ...(name === item.name ? {} : { name }),
                  ...(secret ? { secret } : {}),
                }
              : { name, type: data.get('type'), endpoint, secret },
          ),
        })
      done()
    } catch (err) {
      setError(credentialError(err))
      setBusy(false)
    }
  }
  return (
    <Modal
      title={titles[action.mode]}
      onClose={() => {
        if (!busy) close()
      }}
    >
      <form className="vault-form" autoComplete="off" onSubmit={submit}>
        {action.mode === 'delete' ? (
          <p>
            确认删除「{action.item.name}
            」？引用它的节点下次执行将失败。此操作无法撤销。
          </p>
        ) : (
          <>
            <Field label="凭据名称">
              <input
                required
                name="name"
                maxLength={128}
                defaultValue={item?.name}
                disabled={busy}
                placeholder="按服务与用途命名"
              />
            </Field>
            {!item ? (
              <>
                <Field label="凭据类型">
                  <select name="type" disabled={busy}>
                    <option value="api_key">API Key · X-API-Key</option>
                    <option value="token">Token · Bearer</option>
                  </select>
                </Field>
                <Field
                  label="HTTPS 端点"
                  help="须与实际请求地址完全一致，不含查询参数。创建后不可修改。"
                >
                  <input
                    name="endpoint"
                    type="url"
                    required
                    disabled={busy}
                    spellCheck={false}
                  />
                </Field>
                <button
                  type="button"
                  disabled={busy}
                  className="text-button"
                  onClick={(e) => {
                    const input =
                      e.currentTarget.form?.elements.namedItem('endpoint')
                    if (input instanceof HTMLInputElement)
                      input.value = 'https://api.deepseek.com/chat/completions'
                  }}
                >
                  填入 DeepSeek 默认端点
                </button>
              </>
            ) : (
              <small>{typeNames[item.type]} · 类型和端点保持不变</small>
            )}
            <Field
              label={item ? '新密钥（留空则不更换）' : '密钥'}
              help="仅填写密钥本身，无需 Bearer 前缀。保存后不可回显。"
            >
              <input
                name="secret"
                type="password"
                autoComplete="new-password"
                required={!item}
                disabled={busy}
                spellCheck={false}
              />
            </Field>
          </>
        )}
        <ErrorBanner message={error} />
        <div className="modal-actions">
          <button
            type="button"
            className="button secondary"
            disabled={busy}
            onClick={close}
          >
            取消
          </button>
          <button
            type="submit"
            disabled={busy}
            className={
              action.mode === 'delete'
                ? 'button secondary danger'
                : 'button primary'
            }
          >
            {busy
              ? '提交中…'
              : action.mode === 'delete'
                ? '确认删除'
                : '保存凭据'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

export default function Credentials() {
  const list = useCredentials()
  const [action, setAction] = useState<Action>()
  const [notice, setNotice] = useState('')
  const [filter, setFilter] = useState('')
  const rows = list.data?.filter((c) =>
    [c.name, c.id, typeNames[c.type]].some((s) =>
      s.toLowerCase().includes(filter.trim().toLowerCase()),
    ),
  )
  return (
    <section className="vault">
      <header className="page-header">
        <div>
          <h1>凭据管理</h1>
          <p>当前工作空间 · HTTP 与模型节点共享，密钥仅在执行时注入</p>
        </div>
        <div className="actions">
          <button
            className="button secondary"
            disabled={list.isFetching}
            onClick={() => void list.refetch()}
          >
            <RefreshCw size={14} className={list.isFetching ? 'spin' : ''} />
            刷新
          </button>
          <button
            className="button primary"
            disabled={!list.data || list.isError}
            onClick={() => setAction({ mode: 'create' })}
          >
            <Plus size={15} />
            新建凭据
          </button>
        </div>
      </header>
      {notice && (
        <p role="status" className="vault-notice">
          <ShieldCheck size={15} />
          {notice}
        </p>
      )}
      {list.isPending ? (
        <Loading label="正在加载凭据" />
      ) : list.isError ? (
        <ErrorBanner
          message={credentialError(list.error)}
          onRetry={() => void list.refetch()}
        />
      ) : (
        <div className="panel">
          <div className="vault-tools">
            <strong>已收录 · {list.data.length}</strong>
            <input
              type="search"
              aria-label="筛选凭据"
              placeholder="按名称、类型或 ID 筛选"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
          </div>
          {rows?.length ? (
            rows.map((item) => (
              <article key={item.id} className="vault-row">
                <div className="vault-identity">
                  <KeyRound size={17} />
                  <div>
                    <strong>{item.name}</strong>
                    <code title={item.id}>{item.id}</code>
                  </div>
                </div>
                <span>{typeNames[item.type]}</span>
                <span className="vault-mask" aria-label="密钥已隐藏">
                  ••••••••
                </span>
                <time dateTime={item.updated_at}>
                  更新于{' '}
                  {new Date(item.updated_at).toLocaleString('zh-CN', {
                    dateStyle: 'short',
                    timeStyle: 'short',
                  })}
                </time>
                <div className="actions">
                  <button
                    className="text-button"
                    onClick={() => setAction({ mode: 'edit', item })}
                  >
                    <Pencil size={13} />
                    编辑
                  </button>
                  <button
                    className="text-button danger"
                    onClick={() => setAction({ mode: 'delete', item })}
                  >
                    <Trash2 size={13} />
                    删除
                  </button>
                </div>
              </article>
            ))
          ) : (
            <div className="vault-empty">
              {list.data.length ? (
                <>
                  没有匹配的凭据
                  <button className="text-button" onClick={() => setFilter('')}>
                    清空筛选
                  </button>
                </>
              ) : (
                <>
                  暂无凭据。创建后即可在节点属性中按名称选择。
                  <button
                    className="text-button"
                    onClick={() => setAction({ mode: 'create' })}
                  >
                    创建第一条凭据
                  </button>
                </>
              )}
            </div>
          )}
        </div>
      )}
      {action && (
        <CredentialDialog
          action={action}
          close={() => setAction(undefined)}
          done={() => {
            setNotice(success[action.mode])
            setAction(undefined)
            setFilter('')
            void list.refetch()
          }}
        />
      )}
    </section>
  )
}
