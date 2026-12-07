// Live job updates over the core SSE helper (followJobEvents): events are
// applied once (seq cursor), a reconnect resumes with Last-Event-ID, a
// `reset` refetches the snapshot. The snapshot in the query cache stays the
// single truth; events only invalidate it.
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { JobEvent } from '../../core/api/types'
import { followJobEvents, type JobEventSubscription } from '../../core/events/jobEvents'
import { qk } from '../../core/query/keys'

export type LiveStatus = 'connecting' | 'live' | 'reconnecting' | 'ended' | 'closed'

export interface LiveState {
  status: LiveStatus
  events: JobEvent[]
  lastSeq: number
  resets: number
  reconnects: number
  reconnect: () => void
}

const MAX_EVENTS = 200

export function useJobLive(id: string, enabled: boolean): LiveState {
  const qc = useQueryClient()
  const [status, setStatus] = useState<LiveStatus>('connecting')
  const [events, setEvents] = useState<JobEvent[]>([])
  const [resets, setResets] = useState(0)
  const [reconnects, setReconnects] = useState(0)
  const [gen, setGen] = useState(0)
  const seqRef = useRef(0)
  const subRef = useRef<JobEventSubscription | null>(null)

  useEffect(() => {
    if (!enabled) return
    let timer: ReturnType<typeof setTimeout> | null = null
    const refresh = () => {
      if (timer) return
      timer = setTimeout(() => {
        timer = null
        void qc.invalidateQueries({ queryKey: qk.jobs.detail(id) })
        void qc.invalidateQueries({ queryKey: qk.jobs.failures(id) })
      }, 250)
    }
    let ended = false
    const sub = followJobEvents(id, {
      after: seqRef.current,
      onEvent: (ev) => {
        seqRef.current = ev.seq
        setEvents((prev) => [...prev, ev].slice(-MAX_EVENTS))
        refresh()
      },
      onReset: () => {
        setResets((n) => n + 1)
        refresh()
      },
      onEnd: () => {
        ended = true
        setStatus('ended')
        refresh()
      },
      onStatus: (s) => {
        if (s === 'live') setStatus('live')
        else if (s === 'reconnecting') {
          setStatus('reconnecting')
          setReconnects((n) => n + 1)
        } else if (!ended) setStatus('closed')
      },
    })
    subRef.current = sub
    return () => {
      seqRef.current = Math.max(seqRef.current, sub.lastSeq)
      sub.close()
      if (timer) clearTimeout(timer)
    }
  }, [id, enabled, gen, qc])

  const reconnect = useCallback(() => {
    setStatus('connecting')
    setGen((g) => g + 1)
  }, [])
  const lastSeq = events.length ? events[events.length - 1]!.seq : 0
  return { status, events, lastSeq, resets, reconnects, reconnect }
}
