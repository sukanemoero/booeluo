import { QueryClient } from '@tanstack/react-query'
import { ApiError } from '../api/errors'

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 15_000,
        refetchOnWindowFocus: false,
        retry: (count, err) => {
          if (err instanceof ApiError) {
            if (err.status >= 400 && err.status < 500 && err.status !== 429) return false
            if (!err.retryable) return false
          }
          return count < 2
        },
      },
      mutations: { retry: false },
    },
  })
}
