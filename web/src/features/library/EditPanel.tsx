// Edits are offered only for operations the backend reports supported for
// this post and caller; everything else is listed with its reason.
import { useState, type FormEvent } from 'react'
import type { BooruOperation, BooruPostDetail, BooruPostEdit } from '../../core/api/types'
import { ApiError, toApiError } from '../../core/api/errors'
import { parseEditTags } from '../../core/tags/tagQuery'
import { Button, Dialog, ErrorState, Select, StatusBadge, TextField, toast, Unsupported } from '../../core/ui'
import { useDeletePost, useEditPost, usePost } from './api'

const OPS: Array<[string, string]> = [
  ['edit_tags', 'Tag edits'],
  ['edit_rating', 'Rating edits'],
  ['edit_source', 'Source edits'],
  ['delete', 'Delete'],
]

export function EditPanel({ post }: { post: BooruPostDetail }) {
  const op = (k: string): BooruOperation | undefined => post.edit[k]
  const tagsOk = !!op('edit_tags')?.supported
  const ratingOk = !!op('edit_rating')?.supported
  const sourceOk = !!op('edit_source')?.supported
  const deleteOk = !!op('delete')?.supported
  const unsupported = OPS.filter(([k]) => !op(k)?.supported)

  return (
    <div className="stack">
      {(tagsOk || ratingOk || sourceOk) && post.status !== 'deleted' ? (
        <EditForm post={post} tagsOk={tagsOk} ratingOk={ratingOk} sourceOk={sourceOk} concurrency={op('edit_tags')?.concurrency} />
      ) : (
        <p className="muted">Editing is not available for this post.</p>
      )}
      {unsupported.length > 0 && (
        <section aria-labelledby="unsup-h">
          <h2 id="unsup-h" className="h-sub">
            Not available
          </h2>
          {unsupported.map(([k, label]) => (
            <Unsupported key={k} what={label} reason={op(k)?.reason ?? 'not_reported'} />
          ))}
        </section>
      )}
      {deleteOk && post.status !== 'deleted' && <DeleteButton post={post} />}
    </div>
  )
}

function EditForm({ post, tagsOk, ratingOk, sourceOk, concurrency }: { post: BooruPostDetail; tagsOk: boolean; ratingOk: boolean; sourceOk: boolean; concurrency?: string | undefined }) {
  const m = useEditPost(post.id)
  const refetch = usePost(post.id).refetch
  const [add, setAdd] = useState('')
  const [remove, setRemove] = useState('')
  const [rating, setRating] = useState(post.rating)
  const [source, setSource] = useState(post.source ?? '')
  const [local, setLocal] = useState<string | null>(null)

  const submit = (e: FormEvent) => {
    e.preventDefault()
    setLocal(null)
    const a = parseEditTags(add)
    const r = parseEditTags(remove)
    if (a.bad.length || r.bad.length) {
      setLocal(`Not plain tag names: ${[...a.bad, ...r.bad].join(' ')}`)
      return
    }
    const body: BooruPostEdit = { expected_change: post.change }
    if (tagsOk && a.ok.length) body.add_tags = a.ok
    if (tagsOk && r.ok.length) body.remove_tags = r.ok
    if (ratingOk && rating !== post.rating) body.rating = rating
    if (sourceOk && source !== (post.source ?? '')) body.source = source
    if (Object.keys(body).length === 1) {
      setLocal('Nothing to change.')
      return
    }
    m.mutate(body, {
      onSuccess: () => {
        setAdd('')
        setRemove('')
        toast(`Post ${post.id} updated`, 'ok')
      },
    })
  }
  const err = m.error ? toApiError(m.error) : null

  return (
    <form className="stack" onSubmit={submit} aria-labelledby="edit-h">
      <h2 id="edit-h" className="h-sub">
        Edit post
      </h2>
      {concurrency === 'best_effort_change_check' && (
        <StatusBadge tone="warn" label="Unguarded mode: the stale check is best effort" />
      )}
      {tagsOk && (
        <>
          <TextField label="Add tags" value={add} onChange={(e) => setAdd(e.target.value)} hint="Space-separated plain names" autoComplete="off" spellCheck={false} />
          <TextField label="Remove tags" value={remove} onChange={(e) => setRemove(e.target.value)} autoComplete="off" spellCheck={false} />
        </>
      )}
      {ratingOk && (
        <Select
          label="Rating"
          value={rating}
          disabled={post.is_rating_locked}
          hint={post.is_rating_locked ? 'Rating is locked on this post.' : undefined}
          onChange={(e) => setRating(e.target.value as BooruPostDetail['rating'])}
          options={[
            { value: 's', label: 'Safe' },
            { value: 'q', label: 'Questionable' },
            { value: 'e', label: 'Explicit' },
          ]}
        />
      )}
      {sourceOk && <TextField label="Source" value={source} maxLength={1024} onChange={(e) => setSource(e.target.value)} />}
      {local && <p className="field-error">{local}</p>}
      <div className="row-actions">
        <Button variant="primary" type="submit" disabled={m.isPending}>
          {m.isPending ? 'Saving…' : 'Save changes'}
        </Button>
      </div>
      {err && (
        <>
          <ErrorState compact title={err.code === 'stale' ? 'The post changed meanwhile' : 'Edit failed'} error={err} />
          {(err.code === 'stale' || err.code === 'outcome_uncertain') && (
            <Button icon="retry" onClick={() => void refetch().then(() => m.reset())}>
              Reload post
            </Button>
          )}
        </>
      )}
    </form>
  )
}

function DeleteButton({ post }: { post: BooruPostDetail }) {
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const m = useDeletePost(post.id)
  const err: ApiError | null = m.error ? toApiError(m.error) : null
  return (
    <>
      <Button variant="danger" icon="trash" onClick={() => setOpen(true)}>
        Delete post…
      </Button>
      <Dialog
        open={open}
        onClose={() => setOpen(false)}
        title={`Delete post ${post.id}`}
        footer={
          <>
            <Button onClick={() => setOpen(false)}>Cancel</Button>
            <Button
              variant="danger"
              disabled={!reason.trim() || m.isPending}
              onClick={() =>
                m.mutate(reason.trim(), {
                  onSuccess: () => {
                    setOpen(false)
                    toast(`Post ${post.id} deleted (soft delete)`, 'ok')
                  },
                })
              }
            >
              Delete
            </Button>
          </>
        }
      >
        <p>This is a soft delete: the Booru marks the post deleted and a moderator can restore it. Nothing is destroyed.</p>
        <TextField label="Reason" value={reason} maxLength={200} required onChange={(e) => setReason(e.target.value)} />
        {err && <ErrorState compact title={err.code === 'deletion_intent_required' ? 'Open a deletion intent for the linked asset first' : 'Delete failed'} error={err} />}
      </Dialog>
    </>
  )
}
