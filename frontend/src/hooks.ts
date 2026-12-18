import { useCallback, useEffect, useRef, useState } from 'react'
import { api, errorMessage, request, terminal } from './api'
import type { Page, Run, RuntimeEvent } from './types'

export function useResource<T>(
  key: string,
  loader: (signal: AbortSignal) => Promise<T>,
) {
  const loaderRef = useRef(loader)
  loaderRef.current = loader
  const [revision, setRevision] = useState(0)
  const [data, setData] = useState<T>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    loaderRef
      .current(controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) setData(value)
      })
      .catch((error) => {
        if (!controller.signal.aborted) setError(errorMessage(error))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [key, revision])
  const reload = useCallback(() => setRevision((value) => value + 1), [])
  return { data, error, loading, reload }
}

export function usePages<T>(path: string) {
  const [items, setItems] = useState<T[]>([])
  const [cursor, setCursor] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [revision, setRevision] = useState(0)
  const generation = useRef(0)
  const controller = useRef<AbortController | null>(null)
  const busy = useRef(false)
  useEffect(() => {
    const version = ++generation.current
    const abort = new AbortController()
    controller.current = abort
    busy.current = true
    setLoading(true)
    setItems([])
    setError('')
    setCursor('')
    request<Page<T>>(path, { signal: abort.signal })
      .then((page) => {
        if (version !== generation.current || abort.signal.aborted) return
        setItems(page.items)
        setCursor(page.next_cursor || '')
      })
      .catch((error) => {
        if (!abort.signal.aborted) setError(errorMessage(error))
      })
      .finally(() => {
        if (!abort.signal.aborted) {
          setLoading(false)
          busy.current = false
        }
      })
    return () => {
      controller.current?.abort()
      generation.current++
    }
  }, [path, revision])
  async function more() {
    if (!cursor || busy.current) return
    busy.current = true
    setLoading(true)
    setError('')
    const version = generation.current
    const abort = new AbortController()
    controller.current = abort
    try {
      const page = await request<Page<T>>(
        `${path}${path.includes('?') ? '&' : '?'}cursor=${encodeURIComponent(cursor)}`,
        { signal: abort.signal },
      )
      if (version !== generation.current || abort.signal.aborted) return
      setItems((items) => [...items, ...page.items])
      setCursor(page.next_cursor || '')
    } catch (error) {
      if (!abort.signal.aborted) setError(errorMessage(error))
    } finally {
      if (version === generation.current) {
        setLoading(false)
        busy.current = false
      }
    }
  }
  return {
    items,
    cursor,
    error,
    loading,
    more,
    reload: () => setRevision((value) => value + 1),
  }
}

export function useLiveRun(id: string) {
  const [run, setRun] = useState<Run>()
  const [error, setError] = useState('')
  const [connection, setConnection] = useState('连接中')
  const [events, setEvents] = useState<RuntimeEvent[]>([])
  const [text, setText] = useState<Record<string, string>>({})
  const [revision, setRevision] = useState(0)
  const stream = useRef({ id, fragments: {} as Record<string, string> })
  useEffect(() => {
    if (stream.current.id !== id) stream.current = { id, fragments: {} }
    const abort = new AbortController()
    let source: EventSource | undefined
    let poll: ReturnType<typeof setTimeout> | undefined
    let flush: ReturnType<typeof setTimeout> | undefined
    const pending: RuntimeEvent[] = []
    const fragments = stream.current.fragments
    let total = Object.values(fragments).reduce(
      (sum, value) => sum + value.length,
      0,
    )
    let finished = false
    setEvents([])
    setText({ ...fragments })
    setError('')
    const commit = () => {
      if (abort.signal.aborted) return
      if (pending.length)
        setEvents((previous) => [...previous, ...pending.splice(0)].slice(-100))
      setText({ ...fragments })
      flush = undefined
    }
    const receive = (event: MessageEvent) => {
      if (abort.signal.aborted) return
      try {
        const payload = JSON.parse(event.data) as RuntimeEvent
        payload.type = event.type
        if (payload.type === 'text_delta') {
          const key = `${payload.node_id} · attempt ${payload.attempt || 1}`
          const delta = (payload.delta || '').slice(
            0,
            Math.max(0, 256_000 - total),
          )
          if (Object.keys(fragments).length < 32 || key in fragments) {
            fragments[key] = (fragments[key] || '') + delta
            total += delta.length
          }
        } else if (
          payload.type !== 'heartbeat' &&
          payload.type !== 'snapshot'
        ) {
          pending.push(payload)
          if (pending.length > 100) pending.shift()
        }
        if (!flush) flush = setTimeout(commit, 60)
        if (payload.type === 'run_terminal') void refresh()
        if (payload.type === 'subscription_closed') {
          source?.close()
          setConnection('订阅已关闭，正在查询状态')
          void refresh()
        }
      } catch {
        source?.close()
        setConnection('事件格式异常，正在查询状态')
      }
    }
    const open = () => {
      source = new EventSource(`/v1/runs/${encodeURIComponent(id)}/events`)
      source.onopen = () => !abort.signal.aborted && setConnection('实时连接')
      source.onerror = () => {
        source?.close()
        if (!abort.signal.aborted) setConnection('实时连接中断，状态仍会刷新')
      }
      for (const name of [
        'snapshot',
        'text_delta',
        'ATTEMPT_STARTED',
        'ATTEMPT_FAILED',
        'NODE_SKIPPED',
        'NODE_SUCCEEDED',
        'NODE_FAILED',
        'NODE_CANCELLED',
        'QUOTA_DEFERRED',
        'QUOTA_EXPIRED',
        'run_terminal',
        'subscription_closed',
        'heartbeat',
      ]) {
        source.addEventListener(name, receive as EventListener)
      }
    }
    const refresh = async () => {
      try {
        const next = await api.run(id, abort.signal)
        if (abort.signal.aborted || finished) return
        setRun(next)
        setError('')
        if (terminal(next.status)) {
          finished = true
          source?.close()
          setConnection('运行已结束')
          if (poll) clearTimeout(poll)
        }
      } catch (error) {
        if (!abort.signal.aborted) setError(errorMessage(error))
      }
    }
    const start = async () => {
      try {
        const next = await api.run(id, abort.signal)
        if (abort.signal.aborted || finished) return
        setRun(next)
        if (terminal(next.status)) {
          finished = true
          setConnection('运行已结束')
          return
        }
        open()
      } catch (error) {
        if (!abort.signal.aborted) setError(errorMessage(error))
      }
      const tick = async () => {
        await refresh()
        if (!abort.signal.aborted && !finished) poll = setTimeout(tick, 2000)
      }
      if (!abort.signal.aborted && !finished) poll = setTimeout(tick, 2000)
    }
    void start()
    return () => {
      abort.abort()
      source?.close()
      if (poll) clearTimeout(poll)
      if (flush) clearTimeout(flush)
    }
  }, [id, revision])
  return {
    run,
    error,
    connection,
    events,
    text,
    reload: () => setRevision((value) => value + 1),
  }
}
