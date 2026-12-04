const STORAGE_KEY = 'aetherflow:pending-analysis-v1'
const MAX_PENDING = 20

type Pending = { digest: string; key: string }

function readPending(): Pending[] {
  try {
    const data: unknown = JSON.parse(
      sessionStorage.getItem(STORAGE_KEY) || '[]',
    )
    if (!Array.isArray(data)) return []
    return data
      .filter(
        (item): item is Pending =>
          item &&
          typeof item.digest === 'string' &&
          /^[a-f0-9]{64}$/.test(item.digest) &&
          typeof item.key === 'string' &&
          /^[a-f0-9-]{36}$/i.test(item.key),
      )
      .slice(-MAX_PENDING)
  } catch {
    return []
  }
}

async function digestBody(body: string): Promise<string | undefined> {
  if (!globalThis.crypto?.subtle) return undefined
  const bytes = await crypto.subtle.digest(
    'SHA-256',
    new TextEncoder().encode(body),
  )
  return Array.from(new Uint8Array(bytes), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('')
}

export async function analysisSubmissionKey(
  body: string,
  previous?: { body: string; key: string },
): Promise<{ body: string; key: string; digest?: string }> {
  const digest = await digestBody(body)
  if (previous?.body === body) return { ...previous, digest }
  const entries = readPending()
  const key =
    (digest && entries.find((entry) => entry.digest === digest)?.key) ||
    crypto.randomUUID()
  if (digest) {
    try {
      sessionStorage.setItem(
        STORAGE_KEY,
        JSON.stringify(
          [
            ...entries.filter((entry) => entry.digest !== digest),
            { digest, key },
          ].slice(-MAX_PENDING),
        ),
      )
    } catch {
      /* Keep in-memory retry available. */
    }
  }
  return { body, key, digest }
}

export function clearAnalysisSubmission(digest?: string) {
  if (!digest) return
  try {
    sessionStorage.setItem(
      STORAGE_KEY,
      JSON.stringify(readPending().filter((entry) => entry.digest !== digest)),
    )
  } catch {
    /* No persistent entry to clear. */
  }
}
