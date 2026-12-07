import type { ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router'
import { ErrorState, Spinner } from '../ui'
import { useSession } from './session'

export function RequireSession({ children }: { children: ReactNode }) {
  const { session, loading, error, refresh } = useSession()
  const loc = useLocation()
  if (loading) return <Spinner label="Checking session" />
  if (error) {
    return (
      <main className="login" id="main">
        <ErrorState title="The server is not reachable" error={error} onRetry={() => void refresh()} />
      </main>
    )
  }
  if (!session) {
    const next = loc.pathname + loc.search
    return <Navigate to={`/login?next=${encodeURIComponent(next)}`} replace />
  }
  return <>{children}</>
}
