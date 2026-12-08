// Session layer: cookie session from POST /v1/session. The principal token
// is sent once and never kept (not in state, storage or the query cache);
// only the CSRF token returned by the server is held in memory.
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { createContext, useCallback, useContext, useEffect, useMemo, type ReactNode } from 'react'
import { api, onUnauthorized, setCsrfToken } from '../api/client'
import { ApiError } from '../api/errors'
import type { Session } from '../api/types'
import { qk } from '../query/keys'

export type Role = Session['role']
export type Features = Session['features']

interface SessionCtx {
  session: Session | null
  loading: boolean
  error: ApiError | null
  login: (token: string) => Promise<Session>
  logout: () => Promise<void>
  refresh: () => Promise<unknown>
}

const Ctx = createContext<SessionCtx | null>(null)

async function fetchSession(): Promise<Session | null> {
  try {
    const s = await api.get<Session>('/v1/session', { silent401: true })
    setCsrfToken(s.csrf_token)
    return s
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      setCsrfToken(null)
      return null
    }
    throw e
  }
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient()
  const q = useQuery({ queryKey: qk.session, queryFn: fetchSession, staleTime: 60_000, retry: 1 })

  useEffect(
    () =>
      onUnauthorized(() => {
        setCsrfToken(null)
        qc.setQueryData(qk.session, null)
      }),
    [qc],
  )

  const login = useCallback(
    async (token: string) => {
      const s = await api.post<Session>('/v1/session', { body: { token }, silent401: true })
      setCsrfToken(s.csrf_token)
      // Drop anything cached under a previous principal.
      qc.removeQueries({ predicate: (query) => query.queryKey[0] !== 'session' })
      qc.setQueryData(qk.session, s)
      return s
    },
    [qc],
  )

  const logout = useCallback(async () => {
    try {
      await api.del('/v1/session', { silent401: true })
    } finally {
      setCsrfToken(null)
      // Keep the session query itself (its observer stays attached); drop
      // every other cached response of this principal.
      qc.setQueryData(qk.session, null)
      qc.removeQueries({ predicate: (query) => query.queryKey[0] !== 'session' })
    }
  }, [qc])

  const value = useMemo<SessionCtx>(
    () => ({
      session: q.data ?? null,
      loading: q.isPending,
      error: q.error instanceof ApiError ? q.error : null,
      login,
      logout,
      refresh: () => q.refetch(),
    }),
    [q, login, logout],
  )
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export function useSession(): SessionCtx {
  const v = useContext(Ctx)
  if (!v) throw new Error('useSession outside SessionProvider')
  return v
}

/** The signed-in session; only use below <RequireSession>. */
export function useCurrentSession(): Session {
  const { session } = useSession()
  if (!session) throw new Error('no session')
  return session
}

export function isAdmin(s: Session | null | undefined): boolean {
  return s?.role === 'admin'
}
