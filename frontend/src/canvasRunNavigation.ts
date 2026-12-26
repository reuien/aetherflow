// Navigation metadata only: never store DAG definitions, inputs, results or credentials.
const storageKey = 'aetherflow:canvas-run-origins'
const limit = 32
const origins = new Map<string, string>()
// One-shot in-memory intent cannot survive as a stale automatic-open request after refresh.
let pending: { runId: string; workflowId: string } | undefined
let loaded = false
const validId = (value: unknown): value is string =>
  typeof value === 'string' && /^[A-Za-z0-9_-]{1,200}$/.test(value)

function load() {
  if (loaded) return
  loaded = true
  try {
    const stored: unknown = JSON.parse(
      sessionStorage.getItem(storageKey) || 'null',
    )
    if (!stored || typeof stored !== 'object') return
    if ('entries' in stored && Array.isArray(stored.entries))
      for (const entry of stored.entries.slice(-limit))
        if (Array.isArray(entry) && validId(entry[0]) && validId(entry[1]))
          origins.set(entry[0], entry[1])
  } catch {
    /* Storage restrictions must not block navigation or execution. */
  }
}
function save() {
  try {
    sessionStorage.setItem(
      storageKey,
      JSON.stringify({ entries: [...origins] }),
    )
  } catch {
    /* Keep metadata in memory for this app session. */
  }
}

export function rememberCanvasRun(runId: string, workflowId: string) {
  load()
  if (!validId(runId) || !validId(workflowId)) return
  origins.delete(runId)
  origins.set(runId, workflowId)
  while (origins.size > limit) origins.delete(origins.keys().next().value!)
  save()
}
export function canvasRunPath(runId: string) {
  load()
  const workflowId = origins.get(runId)
  return workflowId ? `/workflows/${encodeURIComponent(workflowId)}` : undefined
}
export function requestCanvasReturn(runId: string) {
  load()
  const workflowId = origins.get(runId)
  if (!workflowId) return undefined
  rememberCanvasRun(runId, workflowId)
  pending = { runId, workflowId }
  return canvasRunPath(runId)
}
export function takeCanvasReturn(workflowId: string) {
  load()
  if (pending?.workflowId !== workflowId) return undefined
  const runId = pending.runId
  pending = undefined
  return origins.get(runId) === workflowId ? runId : undefined
}
export function lastCanvasRun(workflowId: string) {
  load()
  return [...origins].reverse().find(([, id]) => id === workflowId)?.[0]
}
