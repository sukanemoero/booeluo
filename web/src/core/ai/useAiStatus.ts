import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'
import { api } from '../api/client'
import type { AIStatus } from '../api/types'
import { qk } from '../query/keys'
import { effectiveDefaultPlan, planOptions, type PlanOption } from './status'

/** GET /v1/system/ai; readable by every signed-in principal. */
export const useAiStatus = () =>
  useQuery({
    queryKey: qk.system.ai,
    queryFn: ({ signal }) => api.get<AIStatus>('/v1/system/ai', { signal }),
    staleTime: 30_000,
    refetchInterval: 20_000,
    refetchOnWindowFocus: true,
  })

export interface AiPlans {
  /** `loading`: first answer pending. `unknown`: no answer (older server, error). */
  state: 'loading' | 'unknown' | 'known'
  status: AIStatus | null
  options: PlanOption[]
  /** Plan to preselect; a storage plan unless the server names an available AI default. */
  defaultPlan: string | null
  error: unknown
  refetch: () => void
}

/** Plan options derived from the AI status; safe (storage only) while unknown. */
export function useAiPlans(): AiPlans {
  const q = useAiStatus()
  // Never treat stale/failed AI availability as permission to dispatch new AI work.
  // Keep the last known storage availability, but hold new AI dispatch until refreshed.
  const status = q.data ?? null
  const known = !!status && !q.isError && !q.isStale
  const { refetch } = q
  return useMemo(() => {
    const options = planOptions(status).map(o => !known && o.ai ? {...o, available: false, reason: 'AI status unknown or stale'} : o)
    return {
      state: known ? 'known' : q.isPending ? 'loading' : 'unknown',
      status: known ? status : null,
      options,
      defaultPlan: effectiveDefaultPlan(options, status?.default_plan),
      error: known ? null : q.error,
      refetch: () => void refetch(),
    }
  }, [status, known, q.isPending, q.error, refetch])
}
