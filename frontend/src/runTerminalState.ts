// Bounded session-local UI preferences; never persist workflow inputs or outputs.
const storageKey = 'aetherflow:run-terminal'
const limit = 32
const preferences = new Map<string, boolean>()
let loaded = false
const listeners = new Set<() => void>()

function readPreferences() {
  if (loaded) return
  loaded = true
  try {
    const stored: unknown = JSON.parse(
      sessionStorage.getItem(storageKey) || 'null',
    )
    if (!stored || typeof stored !== 'object') return
    // Keep the previous single-run UI preference when upgrading this surface.
    if (
      'runId' in stored &&
      typeof stored.runId === 'string' &&
      'open' in stored &&
      typeof stored.open === 'boolean'
    )
      preferences.set(stored.runId, stored.open)
    if ('entries' in stored && Array.isArray(stored.entries))
      for (const entry of stored.entries.slice(-limit))
        if (
          Array.isArray(entry) &&
          typeof entry[0] === 'string' &&
          typeof entry[1] === 'boolean'
        )
          preferences.set(entry[0], entry[1])
  } catch {
    // A blocked or unavailable session store must not block execution.
  }
}

export function isRunTerminalOpen(runId: string) {
  readPreferences()
  return preferences.get(runId) ?? false
}

export function setRunTerminalOpen(runId: string, open: boolean) {
  if (!runId) return
  readPreferences()
  preferences.delete(runId)
  preferences.set(runId, open)
  while (preferences.size > limit)
    preferences.delete(preferences.keys().next().value!)
  try {
    sessionStorage.setItem(
      storageKey,
      JSON.stringify({ entries: [...preferences] }),
    )
  } catch {
    // Keep the in-memory preference when browser storage is unavailable.
  }
  for (const listener of listeners) listener()
}

export function subscribeRunTerminal(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}
