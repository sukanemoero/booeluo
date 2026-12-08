// Safe error model. The UI shows only the stable `code`, the server's safe
// `message` and the `request_id` (for support); raw bodies, stack traces
// and URLs are never rendered.

export type ErrorKind = 'http' | 'network' | 'aborted' | 'parse'

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly requestId: string | null
  readonly kind: ErrorKind
  readonly retryAfter: number | null

  constructor(init: {
    status: number
    code: string
    message: string
    requestId?: string | null
    kind?: ErrorKind
    retryAfter?: number | null
  }) {
    super(init.message)
    this.name = 'ApiError'
    this.status = init.status
    this.code = init.code
    this.requestId = init.requestId ?? null
    this.kind = init.kind ?? 'http'
    this.retryAfter = init.retryAfter ?? null
  }

  /** Transient failures that may succeed when sent again unchanged. */
  get retryable(): boolean {
    if (this.kind === 'network') return true
    if (this.kind === 'aborted' || this.kind === 'parse') return false
    return this.status === 408 || this.status === 429 || this.status === 502 || this.status === 503 ||
      this.status === 504 || this.status === 507 || this.status >= 500
  }
}

const SAFE_CODE = /^[a-z0-9_]{1,64}$/
const UUIDISH = /^[0-9a-fA-F-]{8,64}$/

/** Turns a failed HTTP response body into an ApiError without trusting it. */
export function errorFromResponse(status: number, body: unknown, headers?: Headers | null): ApiError {
  const headerReq = headers?.get('X-Request-Id') ?? null
  const retryAfterRaw = headers?.get('Retry-After') ?? null
  const retryAfter = retryAfterRaw && /^\d{1,6}$/.test(retryAfterRaw) ? Number(retryAfterRaw) : null
  let code = `http_${status}`
  let message = defaultMessage(status)
  let requestId: string | null = headerReq && UUIDISH.test(headerReq) ? headerReq : null
  if (body && typeof body === 'object' && 'error' in body) {
    const e = (body as { error: unknown }).error
    if (e && typeof e === 'object') {
      const r = e as Record<string, unknown>
      if (typeof r.code === 'string' && SAFE_CODE.test(r.code)) code = r.code
      if (typeof r.message === 'string' && r.message.length > 0) message = r.message.slice(0, 300)
      if (typeof r.request_id === 'string' && UUIDISH.test(r.request_id)) requestId = r.request_id
    }
  }
  return new ApiError({ status, code, message, requestId, retryAfter })
}

export function networkError(cause?: unknown): ApiError {
  const aborted = cause instanceof DOMException && cause.name === 'AbortError'
  return new ApiError({
    status: 0,
    code: aborted ? 'aborted' : 'network_error',
    message: aborted ? 'The request was canceled.' : 'The server could not be reached.',
    kind: aborted ? 'aborted' : 'network',
  })
}

function defaultMessage(status: number): string {
  if (status === 401) return 'Your session has ended. Sign in again.'
  if (status === 403) return 'You do not have permission for this.'
  if (status === 404) return 'Not found.'
  if (status === 429) return 'Too many requests. Wait a moment.'
  if (status >= 500) return 'The server could not complete the request.'
  return 'The request failed.'
}

export function toApiError(err: unknown): ApiError {
  if (err instanceof ApiError) return err
  return new ApiError({ status: 0, code: 'client_error', message: 'Something went wrong in the page.', kind: 'parse' })
}

/** What the user can do next, by error code (shown under the message). */
export function nextAction(err: ApiError): string {
  switch (err.code) {
    case 'unauthorized':
    case 'http_401':
      return 'Sign in again.'
    case 'forbidden':
    case 'http_403':
    case 'csrf_failed':
    case 'origin_not_allowed':
      return 'Reload the page; if it persists, your role does not allow this.'
    case 'booru_unavailable':
    case 'booru_throttled':
    case 'unavailable':
    case 'timeout':
    case 'not_enabled':
      return err.code === 'not_enabled' ? 'This feature is not enabled on the server.' : 'Try again in a moment.'
    case 'outcome_uncertain':
      return 'Reload the post before trying again; the change may already be applied.'
    case 'stale':
      return 'The post changed since you opened it. Reload and reapply your edit.'
    case 'network_error':
      return 'Check the connection and try again.'
    case 'too_many_attempts':
      return err.retryAfter ? `Wait ${err.retryAfter}s before trying again.` : 'Wait a minute before trying again.'
    default:
      return err.retryable ? 'Try again.' : ''
  }
}
