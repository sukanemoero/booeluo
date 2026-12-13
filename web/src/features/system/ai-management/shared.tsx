import { useQuery, useQueryClient, type UseQueryResult } from '@tanstack/react-query'
import { useRef, useState, type ReactNode } from 'react'
import { Button, Select, Spinner, TextField } from '../../../core/ui'
import { qk } from '../../../core/query/keys'
import { managed, managedError, managedKey } from './api'
import { refLabel, toRef, validID, validRef, type Kind, type Ref } from './contract'

export function useRead<T>(key: readonly unknown[], read: (signal: AbortSignal) => Promise<T>, enabled = true, poll: number | false = false) {
  return useQuery({queryKey: [...managedKey, ...key], queryFn: ({signal}) => read(signal), enabled,
    retry: false, staleTime: 30_000, refetchInterval: poll, refetchOnWindowFocus: true})
}
export function ready<T>(q: UseQueryResult<T>): boolean {
  return q.isSuccess && !q.isFetching && !q.isStale
}
export function reason<T>(q: UseQueryResult<T>): string {
  return q.isError ? managedError(q.error) : q.isPending || q.isFetching ? 'Checking server availability.' : q.isStale ? 'Server evidence is stale. Refresh before submitting.' : ''
}
export function Notice({q}: {q: UseQueryResult<unknown>}) {
  if (q.isPending) return <Spinner />
  const why = reason(q)
  if (!why) return null
  return <div className="stack" role={q.isError ? 'alert' : 'status'}><p className="small">{why}</p><Button disabled={q.isFetching} onClick={() => void q.refetch()}>Refresh server state</Button></div>
}

export function useAction() {
  const client = useQueryClient()
  const lock = useRef(false)
  const [busy, setBusy] = useState(false)
  const [blocked, setBlocked] = useState(false)
  const [message, setMessage] = useState('')
  const [failed, setFailed] = useState(false)
  async function refresh() {
    await Promise.all([
      client.invalidateQueries({queryKey: managedKey}),
      client.invalidateQueries({queryKey: qk.system.ai}),
      client.invalidateQueries({queryKey: qk.knowledge.catalog}),
    ])
  }
  async function run(task: () => Promise<string>, options: {readOnly?: boolean} = {}): Promise<boolean> {
    if (lock.current || blocked) return false
    lock.current = true
    setBusy(true)
    setFailed(false)
    setMessage('')
    try {
      const result = await task()
      if (!options.readOnly) await refresh()
      setMessage(result)
      return true
    } catch (error) {
      setMessage(managedError(error, !options.readOnly))
      setFailed(true)
      if (!options.readOnly) {
        setBlocked(true)
        await refresh()
      }
      return false
    } finally {
      lock.current = false
      setBusy(false)
    }
  }
  async function review() {
    if (lock.current) return
    lock.current = true
    setBusy(true)
    try {
      await refresh()
      setBlocked(false)
      setMessage('Server state refreshed. Review revisions and history before any new submission.')
      setFailed(false)
    } finally {
      lock.current = false
      setBusy(false)
    }
  }
  return {busy, blocked, message, failed, run, review}
}
export type Action = ReturnType<typeof useAction>
export function ActionNotice({action}: {action: Action}) {
  return <div className="stack">
    {action.busy && <p role="status">Request in progress; checking server state.</p>}
    {action.message && <p role={action.failed ? 'alert' : 'status'} className="break">{action.message}</p>}
    {action.blocked && <Button disabled={action.busy} onClick={() => void action.review()}>Refresh and review before retrying</Button>}
  </div>
}

export function GuardedButton({why, children, onClick, danger = false}: {why: string; children: ReactNode; onClick: () => void; danger?: boolean}) {
  return <div className="managed-action"><Button variant={danger ? 'danger' : 'secondary'} disabled={!!why} onClick={onClick}>{children}</Button>{why && <small className="muted">{why}</small>}</div>
}
export function Confirm({title, children, disabled, onConfirm, onClose}: {title: string; children: ReactNode; disabled?: boolean; onConfirm: () => void; onClose: () => void}) {
  // Inline confirmation remains accessible even when a browser does not implement modal dialog.
  return <section className="panel stack" role="group" aria-label={title}>
    <h3>{title}</h3>{children}<div className="row"><Button variant="danger" disabled={disabled} onClick={onConfirm}>Confirm {title.toLowerCase()}</Button><Button onClick={onClose}>Back</Button></div>
  </section>
}
export function useCursor<T extends string | number>() {
  const [trail, setTrail] = useState<(T | undefined)[]>([undefined])
  return {cursor: trail[trail.length-1], index: trail.length-1,
    next: (value: T) => setTrail(t => [...t, value]),
    prev: () => setTrail(t => t.length > 1 ? t.slice(0,-1) : t),
    reset: () => setTrail([undefined])}
}
export function Paging<T extends string | number>({page, next, disabled}: {page: ReturnType<typeof useCursor<T>>; next?: T; disabled?: boolean}) {
  return <nav className="row" aria-label="Server pages"><Button disabled={disabled || page.index === 0} onClick={page.prev}>Previous</Button><span>Page {page.index+1}</span><Button disabled={disabled || !next} onClick={() => {if (next) page.next(next)}}>Next</Button></nav>
}
export function options<T extends string>(values: readonly T[]) {return values.map(value => ({value, label: value}))}

export function RefPicker({kind, label, value, onChange, disabled = false}: {kind: Kind; label: string; value: Ref; onChange: (ref: Ref) => void; disabled?: boolean}) {
  const page = useCursor<string>()
  const list = useRead(['ref-list',kind,page.cursor], s => managed.list(kind,page.cursor,s))
  const exact = useRead(['exact',kind,value.id,value.revision], s => managed.draft(kind,value,s), validRef(value) && validID(kind,value.id))
  return <fieldset className="stack managed-fieldset" disabled={disabled}>
    <legend>{label} (exact revision)</legend>
    <Select label={'Choose '+label} value="" options={[{value:'',label:'Choose a saved draft…'},...(list.data?.items ?? []).map(d=>({value:d.id,label:refLabel(d)}))]} disabled={!ready(list)} onChange={e => {
      const selected = list.data?.items.find(d => d.id === e.target.value)
      if (selected) onChange(toRef(selected))
    }}/>
    <Paging page={page} next={list.data?.next_after} disabled={!ready(list)}/>
    {list.isError && <Notice q={list}/>}
    <div className="form-row"><TextField label={label+' ID'} value={value.id} onChange={e=>onChange({id:e.target.value,revision:value.revision})}/>
    <TextField label={label+' revision'} type="number" min={1} step={1} value={value.revision || ''} onChange={e=>onChange({...value,revision:Number(e.target.value)})}/></div>
    {validRef(value) && validID(kind,value.id) ? <p className="small" role="status">{ready(exact) ? 'Exact saved revision found: '+refLabel(value) : reason(exact)}</p> : <p className="small muted">Select a saved draft or enter a historical ID and revision.</p>}
    {validRef(value) && validID(kind,value.id) && (exact.isError || exact.isStale) && <Notice q={exact}/>}
  </fieldset>
}

export function JsonView({value}: {value: unknown}) {
  return <pre className="managed-json mono">{JSON.stringify(value,null,2)}</pre>
}
