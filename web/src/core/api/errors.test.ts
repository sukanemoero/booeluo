import { describe, expect, it } from 'vitest'
import { errorFromResponse, networkError, nextAction } from './errors'

describe('api errors', () => {
  it('reads the safe envelope', () => {
    const e = errorFromResponse(409, { error: { code: 'stale', message: 'post changed', request_id: '6e0c8a56-2b8b-4f35-9a63-1d2b0c7f9e10' } })
    expect(e).toMatchObject({ status: 409, code: 'stale', message: 'post changed', requestId: '6e0c8a56-2b8b-4f35-9a63-1d2b0c7f9e10' })
    expect(e.retryable).toBe(false)
    expect(nextAction(e)).toMatch(/Reload/)
  })

  it('falls back to a status code when the body is not an envelope', () => {
    const h = new Headers({ 'X-Request-Id': '11111111-2222-3333-4444-555555555555', 'Retry-After': '7' })
    const e = errorFromResponse(503, '<html>proxy</html>', h)
    expect(e.code).toBe('http_503')
    expect(e.message).not.toContain('<html>')
    expect(e.requestId).toBe('11111111-2222-3333-4444-555555555555')
    expect(e.retryAfter).toBe(7)
    expect(e.retryable).toBe(true)
  })

  it('rejects unsafe codes and request ids', () => {
    const e = errorFromResponse(400, { error: { code: '<script>', message: 'm', request_id: 'javascript:alert(1)' } })
    expect(e.code).toBe('http_400')
    expect(e.requestId).toBeNull()
  })

  it('distinguishes network errors from aborts', () => {
    expect(networkError(new TypeError('fetch failed'))).toMatchObject({ code: 'network_error', kind: 'network', retryable: true })
    const ab = networkError(new DOMException('x', 'AbortError'))
    expect(ab).toMatchObject({ code: 'aborted', kind: 'aborted' })
    expect(ab.retryable).toBe(false)
  })

  it('treats 4xx validation errors as final and 429/5xx/507 as retryable', () => {
    expect(errorFromResponse(415, null).retryable).toBe(false)
    expect(errorFromResponse(422, null).retryable).toBe(false)
    expect(errorFromResponse(429, null).retryable).toBe(true)
    expect(errorFromResponse(507, null).retryable).toBe(true)
  })
})
