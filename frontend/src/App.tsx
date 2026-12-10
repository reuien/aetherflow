import { lazy, Suspense, useEffect, useState } from 'react'
import {
  Activity,
  BookOpen,
  ArrowUpRight,
  GitBranch,
  GitCompare,
  History,
  ScanSearch,
} from 'lucide-react'
import { Logo, ErrorBanner, Loading } from './components'
import { Editor } from './Editor'
import { Analysis } from './Analysis'
import { Knowledge } from './Knowledge'
import { canLeave } from './navigation'
import { api } from './api'
import { useResource } from './hooks'
import { RunDetail, Runs, ServiceStatus, Workflows } from './Pages'
const ComponentCompare = lazy(
  () => import('./features/components/pages/ComponentCompare'),
)
const compareRoute = /^\/components(?:\/([^/?]+))?\/compare(?:\?(.*))?$/

function currentPath() {
  const direct = location.pathname + location.search
  return (
    location.hash.slice(1) ||
    (compareRoute.test(direct) ? direct : '/workflows')
  )
}

function decodeComponent(value: string) {
  try {
    return decodeURIComponent(value)
  } catch {
    return ''
  }
}

function DraftEditor({
  id,
  navigate,
}: {
  id: string
  navigate: (path: string) => void
}) {
  const resource = useResource(id, (signal) => api.draft(id, signal))
  if (resource.loading) return <Loading />
  if (!resource.data)
    return <ErrorBanner message={resource.error} onRetry={resource.reload} />
  return <Editor draft={resource.data} navigate={navigate} />
}
export default function App() {
  const [path, setPath] = useState(currentPath)
  useEffect(() => {
    const change = () => {
      const next = currentPath()
      if (next !== path && !canLeave()) {
        history.replaceState(null, '', `#${path}`)
        return
      }
      setPath(next)
    }
    window.addEventListener('hashchange', change)
    window.addEventListener('popstate', change)
    return () => {
      window.removeEventListener('hashchange', change)
      window.removeEventListener('popstate', change)
    }
  }, [path])
  const navigate = (next: string) => {
    location.hash = next
  }
  const compare = path.match(compareRoute)
  const section = compare
    ? '/components/compare'
    : path === '/analysis' || path === '/knowledge'
      ? path
      : path.startsWith('/runs')
        ? '/runs'
        : path === '/status'
          ? '/status'
          : '/workflows'
  return (
    <div className="app-shell">
      <aside className="sidebar">
        <a
          className="brand"
          aria-label="AetherFlow 工作流控制台"
          href="#/workflows"
        >
          <Logo />
          <span>
            AetherFlow<small>工作流控制台</small>
          </span>
        </a>
        <div className="nav-label">工作空间</div>
        <nav>
          {[
            { path: '/analysis', label: '技术分析', Icon: ScanSearch },
            {
              path: '/components/compare',
              label: '版本对比',
              Icon: GitCompare,
            },
            { path: '/knowledge', label: '我的知识库', Icon: BookOpen },
            { path: '/workflows', label: '工作流', Icon: GitBranch },
            { path: '/runs', label: '执行记录', Icon: History },
            { path: '/status', label: '服务状态', Icon: Activity },
          ].map((item) => (
            <a
              key={item.path}
              aria-label={item.label}
              href={`#${item.path}`}
              className={section === item.path ? 'active' : ''}
              aria-current={section === item.path ? 'page' : undefined}
            >
              <item.Icon size={18} />
              <span>{item.label}</span>
              {section === item.path && <span className="nav-active-dot" />}
            </a>
          ))}
        </nav>
        <div className="sidebar-bottom">
          <span className="environment-label">
            <span className="live-dot" />
            本地工作空间
          </span>
          <a href="/healthz" target="_blank" rel="noreferrer">
            检查后端连接
            <ArrowUpRight size={13} />
          </a>
          <small>AETHERFLOW / CONSOLE 01</small>
        </div>
      </aside>
      <main
        key={compare ? path.split('?')[0] : path}
        className={
          compare
            ? 'main compare-route'
            : path.startsWith('/workflows/')
              ? 'main editor-main'
              : 'main'
        }
      >
        {compare ? (
          <Suspense fallback={<Loading label="正在加载版本对比" />}>
            <ComponentCompare
              repo={decodeComponent(compare[1] || '')}
              search={compare[2] || ''}
              navigate={navigate}
            />
          </Suspense>
        ) : path === '/analysis' ? (
          <Analysis navigate={navigate} />
        ) : path === '/knowledge' ? (
          <Knowledge />
        ) : path === '/workflows/new' ? (
          <Editor navigate={navigate} />
        ) : path.startsWith('/workflows/') ? (
          <DraftEditor
            id={decodeURIComponent(path.slice(11))}
            navigate={navigate}
          />
        ) : path.startsWith('/runs/') ? (
          <RunDetail id={decodeURIComponent(path.slice(6))} />
        ) : path === '/runs' ? (
          <Runs navigate={navigate} />
        ) : path === '/status' ? (
          <ServiceStatus />
        ) : (
          <Workflows navigate={navigate} />
        )}
      </main>
    </div>
  )
}
