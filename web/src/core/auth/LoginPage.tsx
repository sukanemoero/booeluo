// Sign-in: exchanges the principal token for an HttpOnly cookie session.
// The token lives only in this uncontrolled input until submit and is
// cleared immediately afterwards; it is never stored.
import { useRef, useState, type FormEvent } from 'react'
import { Navigate, useNavigate, useSearchParams } from 'react-router'
import { ApiError, toApiError } from '../api/errors'
import { Button, ErrorState } from '../ui'
import { useSession } from './session'

export function LoginPage() {
  const { session, login } = useSession()
  const nav = useNavigate()
  const [params] = useSearchParams()
  const input = useRef<HTMLInputElement>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const next = safeNext(params.get('next'))

  if (session) return <Navigate to={next} replace />

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    const el = input.current
    const token = el?.value ?? ''
    if (!token) return
    setBusy(true)
    setError(null)
    try {
      await login(token)
      if (el) el.value = ''
      nav(next, { replace: true })
    } catch (err) {
      if (el) el.value = ''
      setError(toApiError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <main className="login" id="main">
      <form className="login-card" onSubmit={submit} aria-labelledby="login-title">
        <div className="wordmark login-wordmark">
          <span aria-hidden="true" className="wordmark-mark" />
          <span className="wordmark-text">booeluo</span>
        </div>
        <h1 id="login-title">Sign in</h1>
        <p className="muted">
          Paste your API token once. It is exchanged for a browser session cookie and is not stored in this browser.
        </p>
        <div className="field">
          <label htmlFor="token">API token</label>
          <input
            ref={input}
            id="token"
            name="token"
            className="input mono"
            type="password"
            autoComplete="off"
            spellCheck={false}
            required
            minLength={1}
            maxLength={1024}
          />
        </div>
        <Button variant="primary" type="submit" disabled={busy}>
          {busy ? 'Signing in…' : 'Sign in'}
        </Button>
        {error && <ErrorState compact title={loginTitle(error)} error={error} />}
      </form>
    </main>
  )
}

function loginTitle(e: ApiError): string {
  if (e.status === 401) return 'Token not accepted'
  if (e.code === 'admin_session_disabled') return 'Administrator sessions are disabled on this server'
  if (e.status === 429) return 'Too many attempts'
  if (e.code === 'sessions_disabled') return 'Browser sessions are disabled on this server'
  return 'Sign-in failed'
}

function safeNext(n: string | null): string {
  return n && n.startsWith('/') && !n.startsWith('//') && !n.startsWith('/login') ? n : '/posts'
}
