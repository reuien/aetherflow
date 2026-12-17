import { ApiError, request } from './api'
import {
  appendTurn,
  clearTurns,
  finishTurn,
  listTurns,
  restoreTurns,
  type LibraryTurn,
} from './knowledgeStorage'

type Snapshot = { version: number; generation: number; turns: LibraryTurn[] }
type SyncResult = { rows: LibraryTurn[]; status: string }
const prefix = 'aetherflow:chat:v1:'
const lock = prefix + 'sync'
const pending = '待同步'
let queue = Promise.resolve()
function exclusive<T>(task: () => Promise<T>): Promise<T> {
  if (navigator.locks) return navigator.locks.request(lock, task)
  const result = queue.then(task)
  queue = result.then(
    () => undefined,
    () => undefined,
  )
  return result
}
function identity() {
  let token = localStorage.getItem(prefix + 'key')
  if (!token) {
    token = Array.from(crypto.getRandomValues(new Uint8Array(32)), (n) =>
      n.toString(16).padStart(2, '0'),
    ).join('')
    localStorage.setItem(prefix + 'key', token)
  }
  let id = localStorage.getItem(prefix + 'id')
  if (!id) {
    id = crypto.randomUUID()
    localStorage.setItem(prefix + 'id', id)
  }
  return {
    path: '/v1/sessions/chat/' + encodeURIComponent(id),
    headers: { 'X-Session-Key': token },
  }
}
function merge(remote: LibraryTurn[], local: LibraryTurn[]) {
  const rows = new Map(remote.map((row) => [row.id, row]))
  for (const row of local) {
    const existing = rows.get(row.id)
    if (
      !existing ||
      (existing.answer === undefined && row.answer !== undefined)
    )
      rows.set(row.id, row)
  }
  return [...rows.values()].sort(
    (a, b) => a.created - b.created || a.id.localeCompare(b.id),
  )
}
async function synchronize(clear = false): Promise<SyncResult> {
  const local = await listTurns()
  try {
    const { path, headers } = identity()
    const generation = Number(localStorage.getItem(prefix + 'generation') || 0)
    for (let i = 0; i < 3; i++) {
      const remote = await request<Snapshot>(
        path,
        { headers, cache: 'no-store' },
        5000,
      )
      if (remote.generation > generation) {
        await restoreTurns(remote.turns)
        localStorage.setItem(prefix + 'generation', String(remote.generation))
        return { rows: remote.turns, status: '已同步' }
      }
      const rows = clear ? [] : merge(remote.turns, local)
      const changed =
        clear ||
        rows.length !== remote.turns.length ||
        rows.some((row, n) => row !== remote.turns[n])
      let saved = remote
      if (changed) {
        try {
          saved = await request<Snapshot>(
            path,
            {
              method: clear ? 'DELETE' : 'PUT',
              headers,
              body: JSON.stringify({ ...remote, turns: rows }),
            },
            8000,
          )
        } catch (e) {
          if (e instanceof ApiError && e.status === 409 && !clear) continue
          throw e
        }
      }
      await restoreTurns(saved.turns)
      localStorage.setItem(prefix + 'generation', String(saved.generation))
      return { rows: saved.turns, status: '已同步' }
    }
  } catch (e) {
    if (e instanceof ApiError && e.code === 'sessions_disabled') {
      if (clear) {
        if (localStorage.getItem(prefix + 'generation') !== null)
          throw Error('Redis 未启用，无法确认清空，请恢复连接后重试。')
        await clearTurns()
      }
      return { rows: clear ? [] : local, status: '仅本地' }
    }
    if (clear) throw Error('清空未确认，请同步后重试。')
    if (e instanceof ApiError && e.code === 'invalid_session')
      return { rows: local, status: '同步受限，请检查对话大小或格式' }
  }
  return { rows: local, status: pending }
}

export const conversationSession = {
  load: () => exclusive(() => synchronize()),
  append: (turn: LibraryTurn) =>
    exclusive(async () => {
      await appendTurn(turn)
      return synchronize()
    }),
  finish: (id: string, answer: string, failure?: string) =>
    exclusive(async () => {
      await finishTurn(id, answer, failure)
      return synchronize()
    }),
  clear: () => exclusive(() => synchronize(true)),
  pending,
}
