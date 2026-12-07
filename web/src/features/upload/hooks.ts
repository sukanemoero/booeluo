import { useSyncExternalStore } from 'react'
import { counts, type QueueState } from './queue'
import { uploadRunner } from './runner'

export function useQueue(): QueueState {
  return useSyncExternalStore(uploadRunner.subscribe, uploadRunner.getState)
}

export function useQueueCounts() {
  return counts(useQueue())
}
