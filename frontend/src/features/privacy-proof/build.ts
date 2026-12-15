import { buildApiUrl } from '@/api/url'

export function isCommit(value: unknown): value is string {
  return typeof value === 'string' && /^[a-f0-9]{40}$/.test(value)
}

export function isSha256(value: unknown): value is string {
  return typeof value === 'string' && /^[a-f0-9]{64}$/.test(value)
}

export function isTestTime(value: unknown): value is string {
  if (typeof value !== 'string') return false
  const match = /^(\d{4}-\d{2}-\d{2})T(?:[01]\d|2[0-3]):\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/i.exec(value)
  // Date.parse alone accepts date-only strings and rolls invalid days into the next month.
  return !!match && Number.isFinite(Date.parse(value)) && new Date(match[1]).toISOString().startsWith(match[1])
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export async function readPublicBuild(signal: AbortSignal) {
  // This public check needs neither session cookies nor the authenticated client's bearer token.
  const response = await fetch(buildApiUrl('/privacy/build'), {
    signal,
    credentials: 'omit',
    cache: 'no-store',
    redirect: 'error',
    referrerPolicy: 'no-referrer'
  })
  if (!response.ok) return null
  const body: unknown = await response.json()
  if (!isRecord(body) || body.code !== 0 || !isRecord(body.data)) return null
  const { commit, binary_sha256: digest, receipt_match: match, tested_utc: tested } = body.data
  if ((commit !== '' && !isCommit(commit)) || (digest !== '' && !isSha256(digest)) ||
      (tested !== '' && !isTestTime(tested)) || typeof match !== 'boolean') return null

  return {
    commit,
    digest,
    // The server checks its own receipt at startup. The bundled RC9 sample is unrelated.
    matchedAt: match && digest && tested ? tested : ''
  }
}
