// Review (admin): the entity review queue (approve/reject with a note),
// explicit entity merge and split, and human corrections. Every action is
// what the API offers; nothing is merged automatically.
import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import type { ReviewItem } from '../../core/api/types'
import { formatTime, shortId } from '../../core/format'
import { Button, Dialog, ErrorState, Select, Spinner, StateBadge, Table, TextField, toast, type Column } from '../../core/ui'
import { useCorrection, useMergeEntities, useReviewDecision, useReviewItems, useSplitEntity } from './api'
import { AdminOnly, ProcessingPage } from './Nav'

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

function Decide({ item, onClose }: { item: ReviewItem | null; onClose: () => void }) {
  const [note, setNote] = useState('')
  const d = useReviewDecision()
  if (!item) return null
  const go = (approve: boolean) =>
    d.mutate(
      { id: item.id ?? '', approve, note },
      {
        onSuccess: (r) => {
          toast(approve ? (r.entity_change ? 'Approved: the entities were merged.' : 'Approved.') : 'Rejected: this proposal will not be raised again.')
          onClose()
        },
      },
    )
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Review ${item.kind?.replace(/_/g, ' ')}`}
      footer={
        <>
          <Button variant="danger" onClick={() => go(false)} disabled={d.isPending}>
            Reject
          </Button>
          <Button variant="primary" onClick={() => go(true)} disabled={d.isPending}>
            Approve
          </Button>
        </>
      }
    >
      <dl className="kv">
        <dt>Node A</dt>
        <dd>
          <Link to={`/explore/nodes/${item.node_a}`} className="mono">
            {shortId(item.node_a)}
          </Link>
        </dd>
        <dt>Node B</dt>
        <dd>
          <Link to={`/explore/nodes/${item.node_b}`} className="mono">
            {shortId(item.node_b)}
          </Link>
        </dd>
        {item.asset_id && (
          <>
            <dt>Evidence image</dt>
            <dd>
              <Link to={`/explore/assets/${item.asset_id}`} className="mono">
                {shortId(item.asset_id)}
              </Link>
            </dd>
          </>
        )}
      </dl>
      {item.payload && <pre className="code">{JSON.stringify(item.payload, null, 2)}</pre>}
      <p className="small">Approving an entity merge merges node B into node A and is recorded in entity history. Rejecting suppresses this proposal.</p>
      <TextField label="Note (optional)" value={note} maxLength={512} onChange={(e) => setNote(e.target.value)} />
      {d.isError && <ErrorState compact error={d.error} />}
    </Dialog>
  )
}

function MergeForm() {
  const [from, setFrom] = useState('')
  const [into, setInto] = useState('')
  const [note, setNote] = useState('')
  const m = useMergeEntities()
  const ok = UUID.test(from) && UUID.test(into) && from !== into
  return (
    <form
      className="panel"
      onSubmit={(e) => {
        e.preventDefault()
        if (ok) m.mutate({ from: from.toLowerCase(), into: into.toLowerCase(), note }, { onSuccess: (c) => toast(`Merged; ${c.moved_edges?.length ?? 0} edge(s) moved.`) })
      }}
    >
      <h2>Merge entities</h2>
      <p className="small muted">Moves one entity into another. Recorded in entity history; never transitive.</p>
      <div className="form-row">
        <TextField label="Merge entity (from)" value={from} onChange={(e) => setFrom(e.target.value.trim())} className="grow" />
        <TextField label="Into entity" value={into} onChange={(e) => setInto(e.target.value.trim())} className="grow" />
      </div>
      <TextField label="Note" value={note} maxLength={512} onChange={(e) => setNote(e.target.value)} />
      <div>
        <Button type="submit" disabled={!ok || m.isPending}>
          Merge
        </Button>
      </div>
      {m.isError && <ErrorState compact title="Merge refused" error={m.error} />}
    </form>
  )
}

function SplitForm() {
  const [id, setId] = useState('')
  const [name, setName] = useState('')
  const [edges, setEdges] = useState('')
  const [note, setNote] = useState('')
  const s = useSplitEntity()
  const edgeIds = edges.split(/[\s,]+/).filter(Boolean)
  const ok = UUID.test(id) && name.trim().length > 0 && edgeIds.every((x) => UUID.test(x))
  return (
    <form
      className="panel"
      onSubmit={(e) => {
        e.preventDefault()
        if (ok) s.mutate({ id: id.toLowerCase(), display_name: name.trim(), edge_ids: edgeIds, note }, { onSuccess: (c) => toast(`Split into a new entity ${shortId(c.other_node_id)}.`) })
      }}
    >
      <h2>Split an entity</h2>
      <p className="small muted">Moves the listed edges (and aliases) to a new confirmed entity.</p>
      <div className="form-row">
        <TextField label="Entity" value={id} onChange={(e) => setId(e.target.value.trim())} className="grow" />
        <TextField label="New entity name" value={name} maxLength={256} onChange={(e) => setName(e.target.value)} className="grow" />
      </div>
      <TextField label="Edge IDs to move (comma or space separated)" value={edges} onChange={(e) => setEdges(e.target.value)} />
      <TextField label="Note" value={note} maxLength={512} onChange={(e) => setNote(e.target.value)} />
      <div>
        <Button type="submit" disabled={!ok || s.isPending}>
          Split
        </Button>
      </div>
      {s.isError && <ErrorState compact title="Split refused" error={s.error} />}
    </form>
  )
}

/** Human correction: a tag/caption/entity observation that prevails in fusion. */
export function CorrectionForm({ assetId }: { assetId: string }) {
  const [kind, setKind] = useState<'tag' | 'caption' | 'entity_candidate'>('tag')
  const [action, setAction] = useState<'assert' | 'reject'>('assert')
  const [a, setA] = useState('')
  const [b, setB] = useState('')
  const [etype, setEtype] = useState('character')
  const c = useCorrection(assetId)
  const value: Record<string, string> =
    kind === 'tag' ? { tag: a.trim(), namespace: b.trim() || 'general', action } : kind === 'caption' ? { text: a.trim() } : { entity_type: etype, namespace: b.trim(), name: a.trim(), action }
  const ok = a.trim().length > 0 && (kind !== 'entity_candidate' || b.trim().length > 0)
  return (
    <form
      className="panel"
      onSubmit={(e) => {
        e.preventDefault()
        if (ok)
          c.mutate(
            { kind, value },
            {
              onSuccess: (r) =>
                toast(r.status === 202 ? 'Correction stored; the snapshot rebuild failed and can be retried.' : r.data.rebuild?.changed ? `Correction stored; snapshot version ${r.data.rebuild.snapshot?.version ?? '?'}.` : 'Correction stored; the snapshot did not change.'),
            },
          )
      }}
    >
      <h2>Correct</h2>
      <p className="small muted">A human observation. It prevails in fusion and rebuilds the snapshot without any model call.</p>
      <div className="form-row">
        <Select
          label="Kind"
          value={kind}
          onChange={(e) => setKind(e.target.value as typeof kind)}
          options={[
            { value: 'tag', label: 'Tag' },
            { value: 'caption', label: 'Caption' },
            { value: 'entity_candidate', label: 'Entity' },
          ]}
        />
        {kind !== 'caption' && (
          <Select
            label="Action"
            value={action}
            onChange={(e) => setAction(e.target.value as typeof action)}
            options={[
              { value: 'assert', label: 'Assert' },
              { value: 'reject', label: 'Reject' },
            ]}
          />
        )}
        {kind === 'entity_candidate' && (
          <Select
            label="Entity type"
            value={etype}
            onChange={(e) => setEtype(e.target.value)}
            options={['character', 'work', 'artist', 'style', 'concept'].map((t) => ({ value: t, label: t }))}
          />
        )}
      </div>
      <div className="form-row">
        <TextField label={kind === 'tag' ? 'Tag' : kind === 'caption' ? 'Caption text' : 'Entity name'} value={a} onChange={(e) => setA(e.target.value)} className="grow" />
        {kind !== 'caption' && <TextField label={kind === 'tag' ? 'Namespace' : 'Namespace (e.g. work:title)'} value={b} onChange={(e) => setB(e.target.value)} className="grow" />}
      </div>
      <div>
        <Button type="submit" disabled={!ok || c.isPending}>
          Record correction
        </Button>
      </div>
      {c.isError && <ErrorState compact title="Correction refused" error={c.error} />}
    </form>
  )
}

function CorrectionSection() {
  const [sp] = useSearchParams()
  const [asset, setAsset] = useState(sp.get('asset') ?? '')
  const id = asset.trim().toLowerCase()
  return (
    <div className="stack">
      <TextField label="Asset to correct" value={asset} onChange={(e) => setAsset(e.target.value)} hint={UUID.test(id) ? <Link to={`/explore/assets/${id}`}>open the image</Link> : 'an asset ID'} />
      {UUID.test(id) && <CorrectionForm key={id} assetId={id} />}
    </div>
  )
}

export function ReviewPage() {
  const [state, setState] = useState('open')
  const [sel, setSel] = useState<ReviewItem | null>(null)
  return (
    <ProcessingPage title="Review">
      <AdminOnly what="The review queue">
        <ReviewBody state={state} setState={setState} onPick={setSel} />
        <Decide key={sel?.id} item={sel} onClose={() => setSel(null)} />
        <div className="cols">
          <MergeForm />
          <SplitForm />
          <CorrectionSection />
        </div>
      </AdminOnly>
    </ProcessingPage>
  )
}

function ReviewBody({ state, setState, onPick }: { state: string; setState: (s: string) => void; onPick: (i: ReviewItem) => void }) {
  const q = useReviewItems(state)
  const columns: Column<ReviewItem>[] = [
    { id: 'kind', header: 'Kind', rowHeader: true, cell: (i) => i.kind?.replace(/_/g, ' '), sortValue: (i) => i.kind },
    { id: 'a', header: 'Node A', cell: (i) => <Link to={`/explore/nodes/${i.node_a}`} className="mono">{shortId(i.node_a)}</Link> },
    { id: 'b', header: 'Node B', cell: (i) => <Link to={`/explore/nodes/${i.node_b}`} className="mono">{shortId(i.node_b)}</Link> },
    { id: 'state', header: 'State', cell: (i) => <StateBadge state={i.state === 'approved' ? 'succeeded' : i.state === 'rejected' ? 'canceled' : 'pending'} label={i.state} />, sortValue: (i) => i.state },
    { id: 'created', header: 'Created', cell: (i) => <span className="num">{formatTime(i.created_at)}</span>, sortValue: (i) => i.created_at },
    { id: 'decided', header: 'Decided', cell: (i) => (i.decided_at ? `${i.decided_by ?? ''} ${formatTime(i.decided_at)}` : '—') },
    {
      id: 'act',
      header: <span className="sr-only">Actions</span>,
      cell: (i) => (i.state === 'open' ? <Button onClick={() => onPick(i)}>Decide…</Button> : null),
    },
  ]
  return (
    <div className="stack">
      <div className="toolbar">
        <Select
          label="Queue"
          value={state}
          onChange={(e) => setState(e.target.value)}
          options={[
            { value: 'open', label: 'Open' },
            { value: 'approved', label: 'Approved' },
            { value: 'rejected', label: 'Rejected' },
          ]}
        />
      </div>
      {q.isPending ? (
        <Spinner />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <Table
          caption={`Review items (${state}), oldest first`}
          rows={q.data.items ?? []}
          columns={columns}
          rowKey={(i) => i.id ?? ''}
          pageSize={25}
          empty={state === 'open' ? 'The review queue is empty. Same-entity judgments only propose items here; nothing is merged automatically.' : `No ${state} items.`}
        />
      )}
    </div>
  )
}
