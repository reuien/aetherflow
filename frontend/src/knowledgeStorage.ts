import {
  MAX_DOCUMENT_LENGTH,
  MAX_DOCUMENTS,
  type KnowledgeDocument,
} from './knowledgeLibrary'

import type { Evidence } from './analysisEvidence'
const STORE = 'documents'
const CHAT = 'conversation'
export interface LibraryTurn {
  id: string
  question: string
  created: number
  scope: string
  sources: Evidence[]
  answer?: string
  failure?: string
}

function openLibrary(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open('aetherflow-personal-knowledge', 2)
    request.onupgradeneeded = () => {
      for (const name of [STORE, CHAT]) {
        if (!request.result.objectStoreNames.contains(name))
          request.result.createObjectStore(name, { keyPath: 'id' })
      }
    }
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(new Error('无法打开浏览器知识库。'))
  })
}

async function transaction<T>(
  mode: IDBTransactionMode,
  operation: (
    store: IDBObjectStore,
    finish: (result: T) => void,
    abort: (message: string) => void,
  ) => void,
  name = STORE,
): Promise<T> {
  const db = await openLibrary()
  try {
    return await new Promise((resolve, reject) => {
      const tx = db.transaction(name, mode)
      let result: T
      let failure = '知识库操作失败，请检查浏览器存储空间或权限。'
      tx.oncomplete = () => resolve(result)
      tx.onabort = () => reject(new Error(failure))
      operation(
        tx.objectStore(name),
        (value) => {
          result = value
        },
        (message) => {
          failure = message
          tx.abort()
        },
      )
    })
  } finally {
    db.close()
  }
}

export function listKnowledge() {
  return transaction<KnowledgeDocument[]>('readonly', (store, finish) => {
    const request = store.getAll()
    request.onsuccess = () =>
      finish(request.result.sort((a, b) => b.date.localeCompare(a.date)))
  })
}

export function saveKnowledge(documents: KnowledgeDocument[]) {
  return transaction<void>('readwrite', (store, finish, abort) => {
    const request = store.getAllKeys()
    request.onsuccess = () => {
      const ids = new Set([...request.result, ...documents.map(({ id }) => id)])
      if (ids.size > MAX_DOCUMENTS) {
        abort(`知识库最多保存 ${MAX_DOCUMENTS} 份资料，请先删除不需要的资料。`)
        return
      }
      for (const document of documents) {
        const next = {
          ...document,
          text:
            document.kind === 'answer'
              ? document.text
              : document.text.slice(0, MAX_DOCUMENT_LENGTH),
        }
        if (document.kind !== 'answer') {
          store.put(next)
          continue
        }
        const previous = store.get(document.id)
        previous.onsuccess = () => {
          const existing = previous.result as KnowledgeDocument | undefined
          const sources = new Map(
            existing?.sources?.map((source) => [source.id, source]),
          )
          for (const source of next.sources ?? []) {
            sources.set(source.id, { ...sources.get(source.id), ...source })
          }
          store.put({ ...existing, ...next, sources: [...sources.values()] })
        }
      }
      finish(undefined)
    }
  })
}

export function removeKnowledge(id: string) {
  return transaction<void>('readwrite', (store, finish) => {
    store.delete(id)
    finish(undefined)
  })
}

export function listTurns() {
  return transaction<LibraryTurn[]>(
    'readonly',
    (store, finish) => {
      const request = store.getAll()
      request.onsuccess = () =>
        finish(
          (request.result as LibraryTurn[]).sort(
            (a, b) => a.created - b.created,
          ),
        )
    },
    CHAT,
  )
}

export function appendTurn(turn: LibraryTurn) {
  return transaction<void>(
    'readwrite',
    (store, finish) => {
      store.add(turn)
      finish(undefined)
    },
    CHAT,
  )
}

// A late reply must never recreate a conversation cleared while it was running.
export function finishTurn(id: string, answer: string, failure?: string) {
  return transaction<void>(
    'readwrite',
    (store, finish) => {
      const request = store.get(id)
      request.onsuccess = () => {
        if (request.result) store.put({ ...request.result, answer, failure })
        finish(undefined)
      }
    },
    CHAT,
  )
}

export function clearTurns() {
  return transaction<void>(
    'readwrite',
    (store, finish) => {
      store.clear()
      finish(undefined)
    },
    CHAT,
  )
}

// Only the session synchronizer writes remote snapshots, under its browser lock.
export function restoreTurns(rows: LibraryTurn[]) {
  return transaction<void>(
    'readwrite',
    (store, finish) => {
      store.clear()
      for (const row of rows) store.put(row)
      finish(undefined)
    },
    CHAT,
  )
}
