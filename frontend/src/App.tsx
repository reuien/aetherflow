import type { Definition } from './types'
import { lazy, Suspense, useCallback, useEffect, useState } from 'react'
import { ErrorBanner, Loading } from './components'
import { WorkspaceHeader } from './WorkspaceHeader'
import {
  compareRoute,
  comparisonPath,
  readCompare,
  rememberContext,
  storedContext,
  type RepositoryContext,
} from './repositoryContext'
const Credentials = lazy(() => import('./Credentials'))
const Editor = lazy(() =>
  import('./Editor').then((m) => ({ default: m.Editor })),
)
import { Analysis } from './Analysis'
const Knowledge = lazy(() =>
  import('./Knowledge').then((m) => ({ default: m.Knowledge })),
)
import { canLeave } from './navigation'
import { api } from './api'
import { useResource } from './hooks'
const RunDetail = lazy(() =>
  import('./Pages').then((m) => ({ default: m.RunDetail })),
)
const Runs = lazy(() => import('./Pages').then((m) => ({ default: m.Runs })))
const ServiceStatus = lazy(() =>
  import('./Pages').then((m) => ({ default: m.ServiceStatus })),
)
const Workflows = lazy(() =>
  import('./Pages').then((m) => ({ default: m.Workflows })),
)
const ComponentCompare = lazy(
  () => import('./features/components/pages/ComponentCompare'),
)

function currentPath() {
  const direct = location.pathname + location.search
  return (
    location.hash.slice(1).replace(/\/+(?=\?|$)/, '') ||
    (compareRoute.test(direct) ? direct : '/analysis')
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
  if (!resource.data)
    return (
      <div className="editor-route-status">
        <a className="text-button" href="#/workflows">
          返回工作流
        </a>
        {resource.loading ? (
          <Loading label="正在加载草稿" />
        ) : (
          <ErrorBanner message={resource.error} onRetry={resource.reload} />
        )}
      </div>
    )
  return <Editor draft={resource.data} navigate={navigate} />
}
export default function App() {
  const [seed, setSeed] = useState<Definition>()
  const [path, setPath] = useState(currentPath)
  useEffect(() => {
    if (path !== '/workflows/new') setSeed(undefined)
  }, [path])
  const [selected, setSelected] = useState(
    () => readCompare(currentPath()) || storedContext(),
  )
  const [versionsOpen, setVersionsOpen] = useState(false)
  const updateContext = useCallback((context: RepositoryContext) => {
    setSelected(context)
    rememberContext(context)
  }, [])
  useEffect(() => {
    const context = readCompare(path)
    if (context) updateContext(context)
  }, [path, updateContext])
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
  const navigate = useCallback((next: string, replace = false) => {
    if (replace) {
      window.history.replaceState(window.history.state, '', `#${next}`)
      setPath(next)
    } else location.hash = next
  }, [])
  const context = readCompare(path) || selected
  function selectRepository(repo: string) {
    if (repo.toLowerCase() === context?.repo.toLowerCase()) return
    if (path === '/analysis') updateContext({ repo })
    else {
      setVersionsOpen(true)
      navigate(comparisonPath({ repo }))
    }
  }
  const compare = path.match(compareRoute)
  const editing = path.startsWith('/workflows/')
  const section = compare
    ? '/components/compare'
    : path === '/analysis' || path === '/knowledge' || path === '/credentials'
      ? path
      : path.startsWith('/runs')
        ? '/runs'
        : path === '/status'
          ? '/status'
          : '/workflows'
  return (
    <div className="app-shell">
      {!editing && (
        <WorkspaceHeader
          context={context}
          active={section}
          onRepository={selectRepository}
          onVersions={() => {
            if (compare && readCompare(path)?.repo === context?.repo)
              setVersionsOpen((open) => !open)
            else {
              setVersionsOpen(true)
              navigate(comparisonPath(context))
            }
          }}
        />
      )}
      <main
        key={compare ? path.split('?')[0] : path}
        className={
          compare ? 'main compare-route' : editing ? 'editor-main' : 'main'
        }
      >
        <Suspense fallback={<Loading label="正在加载视图" />}>
          {compare ? (
            <Suspense fallback={<Loading label="正在加载版本对比" />}>
              <ComponentCompare
                repo={
                  compare[1] ? decodeComponent(compare[1]) : context?.repo || ''
                }
                search={
                  compare[1]
                    ? compare[2] || ''
                    : comparisonPath(context).split('?')[1] || ''
                }
                versionsOpen={versionsOpen}
                onVersionsOpen={setVersionsOpen}
                navigate={navigate}
              />
            </Suspense>
          ) : path === '/analysis' ? (
            <Analysis
              navigate={navigate}
              repository={context}
              onRepository={selectRepository}
              onEdit={(definition) => {
                setSeed(definition)
                navigate('/workflows/new')
              }}
            />
          ) : path === '/credentials' ? (
            <Credentials />
          ) : path === '/knowledge' ? (
            <Knowledge repository={context} />
          ) : path === '/workflows/new' ? (
            <Editor seed={seed} navigate={navigate} />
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
        </Suspense>
      </main>
    </div>
  )
}
