import { useId, useState, useEffect, useRef } from 'react'
import {
  Activity,
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  ChevronDown,
  ChevronsUpDown,
  GitBranch,
  GitCompare,
  History,
  KeyRound,
  ScanSearch,
} from 'lucide-react'
import { Logo } from './components'
import {
  comparisonPath,
  normalizeRepository,
  type RepositoryContext,
} from './repositoryContext'

const tools = [
  { href: '/workflows', label: '工作流', Icon: GitBranch },
  { href: '/knowledge', label: '知识库', Icon: BookOpen },
  { href: '/runs', label: '执行记录', Icon: History },
  { href: '/credentials', label: '凭据', Icon: KeyRound },
  { href: '/status', label: '服务状态', Icon: Activity },
]

function RepositorySwitch({
  repo,
  onSelect,
}: {
  repo?: string
  onSelect: (repo: string) => void
}) {
  const inputId = useId()
  const [visible, setVisible] = useState(false)
  const [input, setInput] = useState('')
  const root = useRef<HTMLDivElement>(null)
  const selected = normalizeRepository(input)
  const invalid = !!input.trim() && !selected
  useEffect(() => {
    if (!visible) return
    function outside(event: PointerEvent) {
      if (root.current && !event.composedPath().includes(root.current))
        setVisible(false)
    }
    function escape(event: KeyboardEvent) {
      if (event.key !== 'Escape' || document.querySelector('dialog[open]'))
        return
      event.preventDefault()
      root.current?.querySelector('button')?.focus()
      setVisible(false)
    }
    document.addEventListener('pointerdown', outside, true)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('pointerdown', outside, true)
      document.removeEventListener('keydown', escape)
    }
  }, [visible])
  return (
    <div
      className="workspace-switch"
      ref={root}
      onBlur={(event) => {
        if (
          event.relatedTarget &&
          !event.currentTarget.contains(event.relatedTarget)
        )
          setVisible(false)
      }}
    >
      <button
        className="workspace-action"
        type="button"
        aria-expanded={visible}
        onClick={() => {
          setInput(repo || '')

          setVisible(!visible)
        }}
      >
        <ChevronsUpDown size={14} />
        {repo ? '切换仓库' : '选择仓库'}
      </button>
      {visible && (
        <form
          className="workspace-picker"
          onSubmit={(event) => {
            event.preventDefault()
            if (!selected) return
            onSelect(selected)
            event.currentTarget.parentElement?.querySelector('button')?.focus()
            setVisible(false)
          }}
        >
          <label htmlFor={inputId}>GitHub 仓库</label>
          <div>
            <input
              id={inputId}
              aria-describedby={inputId + '-hint'}
              aria-invalid={invalid}
              spellCheck={false}
              autoComplete="off"
              autoFocus
              value={input}
              onChange={(event) => {
                setInput(event.target.value)
              }}
              placeholder="owner/repo"
              required
            />
            <button className="button primary" disabled={!selected}>
              打开
            </button>
          </div>
          <p
            id={inputId + '-hint'}
            aria-live="polite"
            className={invalid ? 'invalid' : 'hint'}
          >
            {invalid
              ? '请检查仓库格式，例如 owner/repo。'
              : selected
                ? '按 Enter 打开 ' + selected
                : '输入 owner/repo 或粘贴 GitHub 仓库链接。'}
          </p>
        </form>
      )}
    </div>
  )
}

export function WorkspaceHeader({
  context,
  active,
  onRepository,
  onVersions,
}: {
  context?: RepositoryContext
  active: string
  onRepository: (repo: string) => void
  onVersions: () => void
}) {
  const compare = comparisonPath(context)
  const activeTool = tools.find((item) => active === item.href)
  return (
    <header className="workspace-header">
      <div className="workspace-bar">
        <a
          className="workspace-brand"
          aria-label="AetherFlow 研发情报工作台"
          href="#/analysis"
        >
          <Logo />
          <span>AetherFlow</span>
        </a>
        <nav className="workspace-tools" aria-label="工作台工具">
          {tools.map(({ href, label, Icon }) => (
            <a
              key={href}
              href={`#${href}`}
              aria-current={active === href ? 'page' : undefined}
            >
              <Icon size={15} aria-hidden />
              <span>{label}</span>
            </a>
          ))}
        </nav>
      </div>
      {!activeTool && (
        <>
          <div className="workspace-context">
            <div className="workspace-repository">
              <GitBranch size={16} aria-hidden />
              {context ? (
                <a
                  href={`https://github.com/${context.repo}`}
                  target="_blank"
                  rel="noreferrer"
                  className="workspace-repo-link"
                >
                  <span title={context.repo}>{context.repo}</span>
                  <ArrowUpRight size={13} aria-hidden />
                </a>
              ) : (
                <span className="workspace-no-repo">仓库工作区</span>
              )}
              <RepositorySwitch
                key={context?.repo || ''}
                repo={context?.repo}
                onSelect={onRepository}
              />
            </div>
            {context && (
              <button
                type="button"
                className="workspace-action workspace-versions"
                onClick={onVersions}
                aria-label="选择对比版本"
              >
                {context.from && context.to ? (
                  <>
                    <code title={context.from}>{context.from}</code>
                    <ArrowRight size={13} aria-hidden />
                    <code title={context.to}>{context.to}</code>
                  </>
                ) : (
                  '选择对比版本'
                )}
                <ChevronDown size={14} aria-hidden />
              </button>
            )}
          </div>
          <nav className="workspace-tabs" aria-label="仓库视图">
            <a
              href="#/analysis"
              aria-current={active === '/analysis' ? 'page' : undefined}
            >
              <ScanSearch size={15} aria-hidden />
              技术分析
            </a>
            <a
              href={`#${compare}`}
              aria-current={
                active === '/components/compare' ? 'page' : undefined
              }
            >
              <GitCompare size={15} aria-hidden />
              版本对比
            </a>
          </nav>
        </>
      )}
    </header>
  )
}
