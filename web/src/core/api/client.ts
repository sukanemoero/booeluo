// Minimal typed fetch client for the Go API/BFF. Same origin only: the
// session cookie is HttpOnly (never readable here) and every unsafe method
// carries X-CSRF-Token from the session response, which is held in memory.
import { ApiError, errorFromResponse, networkError } from './errors'

let csrfToken: string | null = null
const unauthorizedListeners = new Set<() => void>()

export function setCsrfToken(token: string | null | undefined): void {
  csrfToken = token ?? null
}
export function getCsrfToken(): string | null {
  return csrfToken
}
/** Called on any 401 so the session layer can show the sign-in page. */
export function onUnauthorized(fn: () => void): () => void {
  unauthorizedListeners.add(fn)
  return () => unauthorizedListeners.delete(fn)
}
function notifyUnauthorized(): void {
  for (const fn of unauthorizedListeners) fn()
}

export type Query = Record<string, string | number | boolean | null | undefined>

export function buildUrl(path: string, query?: Query): string {
  if (!path.startsWith('/v1/')) throw new Error('API paths must start with /v1/')
  const qs = new URLSearchParams()
  if (query) {
    for (const [k, v] of Object.entries(query)) {
      if (v === undefined || v === null || v === '') continue
      qs.set(k, String(v))
    }
  }
  const s = qs.toString()
  return s ? `${path}?${s}` : path
}

export interface RequestOptions {
  query?: Query
  body?: unknown
  headers?: Record<string, string>
  signal?: AbortSignal
  /** Do not broadcast a 401 (used by the session probe itself). */
  silent401?: boolean
}

const UNSAFE = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])

export function csrfHeaders(method: string): Record<string, string> {
  return UNSAFE.has(method.toUpperCase()) && csrfToken ? { 'X-CSRF-Token': csrfToken } : {}
}

export interface ApiResponse<T> {
  data: T
  status: number
  headers: Headers
}

export async function request<T>(method: string, path: string, opts: RequestOptions = {}): Promise<ApiResponse<T>> {
  const headers: Record<string, string> = { Accept: 'application/json', ...csrfHeaders(method), ...opts.headers }
  let body: BodyInit | undefined
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(opts.body)
  }
  let res: Response
  try {
    res = await fetch(buildUrl(path, opts.query), {
      method,
      headers,
      body,
      credentials: 'same-origin',
      signal: opts.signal,
      cache: 'no-store',
    })
  } catch (e) {
    throw networkError(e)
  }
  const text = await res.text().catch(() => '')
  let parsed: unknown = undefined
  if (text) {
    try {
      parsed = JSON.parse(text)
    } catch {
      parsed = undefined
    }
  }
  if (!res.ok) {
    const err = errorFromResponse(res.status, parsed, res.headers)
    if (res.status === 401 && !opts.silent401) notifyUnauthorized()
    throw err
  }
  if (res.status !== 204 && parsed === undefined && text) {
    throw new ApiError({ status: res.status, code: 'invalid_response', message: 'The server sent an unreadable response.', kind: 'parse' })
  }
  return { data: parsed as T, status: res.status, headers: res.headers }
}

export const api = {
  get: <T>(path: string, opts?: RequestOptions) => request<T>('GET', path, opts).then((r) => r.data),
  post: <T>(path: string, opts?: RequestOptions) => request<T>('POST', path, opts).then((r) => r.data),
  patch: <T>(path: string, opts?: RequestOptions) => request<T>('PATCH', path, opts).then((r) => r.data),
  del: <T>(path: string, opts?: RequestOptions) => request<T>('DELETE', path, opts).then((r) => r.data),
  raw: request,
}

/** Media URLs are API paths returned by the server; accept only those. */
export function safeMediaPath(p: string | undefined | null): string | undefined {
  if (!p) return undefined
  return /^\/v1\/[A-Za-z0-9/_.-]+$/.test(p) ? p : undefined
}
