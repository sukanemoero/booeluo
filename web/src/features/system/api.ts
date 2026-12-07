import { useQuery } from '@tanstack/react-query'
import { api } from '../../core/api/client'
import type { BooruCapabilities, SystemEvents, SystemHealth, SystemMessaging, SystemProviders, SystemStorage, Workers } from '../../core/api/types'
import { qk } from '../../core/query/keys'

const LIVE = { refetchInterval: 15_000 } as const

export const useHealth = () => useQuery({ queryKey: qk.system.health, queryFn: ({ signal }) => api.get<SystemHealth>('/v1/system/health', { signal }), ...LIVE })
export const useWorkers = () => useQuery({ queryKey: qk.system.workers, queryFn: ({ signal }) => api.get<Workers>('/v1/workers', { signal }), ...LIVE })
export const useProviders = (window: string) =>
  useQuery({ queryKey: qk.system.providers(window), queryFn: ({ signal }) => api.get<SystemProviders>('/v1/system/providers', { query: { window }, signal }) })
export const useMessaging = () => useQuery({ queryKey: qk.system.messaging, queryFn: ({ signal }) => api.get<SystemMessaging>('/v1/system/messaging', { signal }), ...LIVE })
export const useStorage = () => useQuery({ queryKey: qk.system.storage, queryFn: ({ signal }) => api.get<SystemStorage>('/v1/system/storage', { signal }) })
export const useLifecycle = () =>
  useQuery({ queryKey: qk.system.lifecycle, queryFn: ({ signal }) => api.get<Record<string, unknown>>('/v1/lifecycle/status', { signal }), retry: false })
export const useEvents = (limit: number) =>
  useQuery({ queryKey: qk.system.events(limit), queryFn: ({ signal }) => api.get<SystemEvents>('/v1/system/events', { query: { limit }, signal }), ...LIVE })
export const useBooruCaps = () => useQuery({ queryKey: qk.booru.capabilities, queryFn: () => api.get<BooruCapabilities>('/v1/booru'), staleTime: 300_000 })
export const useWritebackMode = () =>
  useQuery({ queryKey: ['writeback', 'status'], queryFn: ({ signal }) => api.get<{ mode?: string; sending_allowed?: boolean; production?: boolean }>('/v1/writeback/status', { signal }), retry: false })
