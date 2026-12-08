// Atlas: compute (admin) or open a projection of one space. The projection
// ID lives in the URL; opening it again reads it (no recomputation).
import { useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { isAdmin, useCurrentSession } from '../../core/auth/session'
import { shortId } from '../../core/format'
import { AtlasLabels, AtlasScatter, Button, EmptyState, ErrorState, Select, Spinner, TextField } from '../../core/ui'
import { useCatalog, useCreateProjection, useProjection } from './api'
import { ExplorePage } from './Nav'

const SCOPES = ['full', 'region', 'text', 'enriched'] as const

export function AtlasPage() {
  const [sp, setSp] = useSearchParams()
  const nav = useNavigate()
  const s = useCurrentSession()
  const admin = isAdmin(s)
  const id = sp.get('projection') ?? ''
  const pr = useProjection(id)
  const cat = useCatalog()
  const create = useCreateProjection()
  const [space, setSpace] = useState('')
  const [scopes, setScopes] = useState<string[]>(['full'])
  const [openId, setOpenId] = useState('')
  const spaceId = space || cat.data?.spaces[0]?.id || ''
  return (
    <ExplorePage title="Atlas">
      <div className="cols-2">
        <div className="stack">
          {!id ? (
            <EmptyState title="No projection open" icon="explore">
              {admin ? 'Compute a projection of a space, or open one by ID.' : 'Open a projection by ID. Computing one needs an administrator.'}
            </EmptyState>
          ) : pr.isPending ? (
            <Spinner />
          ) : pr.isError ? (
            <ErrorState error={pr.error} />
          ) : (
            <AtlasScatter pr={pr.data} onSelect={(p) => p.asset_id && nav(`/explore/assets/${p.asset_id}`)} />
          )}
        </div>
        <div className="stack">
          {pr.data && (
            <div className="panel">
              <h2>Projection {shortId(pr.data.id)}</h2>
              <AtlasLabels pr={pr.data} />
            </div>
          )}
          <form
            className="panel"
            onSubmit={(e) => {
              e.preventDefault()
              create.mutate({ space_id: spaceId, scopes }, { onSuccess: (p) => p.id && setSp({ projection: p.id }) })
            }}
          >
            <h2>Compute</h2>
            {!admin ? (
              <p className="muted">Administrators only: the API refuses projection computation for your role.</p>
            ) : (
              <>
                <Select label="Space" value={spaceId} onChange={(e) => setSpace(e.target.value)} options={(cat.data?.spaces ?? []).map((x) => ({ value: x.id, label: x.id }))} />
                <fieldset className="row">
                  <legend className="h-sub">Scopes</legend>
                  {SCOPES.map((sc) => (
                    <label key={sc} className="check">
                      <input type="checkbox" checked={scopes.includes(sc)} onChange={(e) => setScopes((x) => (e.target.checked ? [...x, sc] : x.filter((y) => y !== sc)))} />
                      <span>{sc}</span>
                    </label>
                  ))}
                </fieldset>
                <p className="small muted">Deterministic PCA (no model call). Below the minimum number of vectors the result is &quot;insufficient data&quot;.</p>
                <div>
                  <Button type="submit" variant="primary" disabled={!spaceId || scopes.length === 0 || create.isPending}>
                    Compute projection
                  </Button>
                </div>
                {create.isError && <ErrorState compact error={create.error} />}
              </>
            )}
          </form>
          <form
            className="panel"
            onSubmit={(e) => {
              e.preventDefault()
              if (/^[0-9a-f-]{36}$/i.test(openId.trim())) setSp({ projection: openId.trim().toLowerCase() })
            }}
          >
            <h2>Open by ID</h2>
            <div className="form-row">
              <TextField label="Projection ID" value={openId} onChange={(e) => setOpenId(e.target.value)} className="grow" />
              <Button type="submit">Open</Button>
            </div>
          </form>
        </div>
      </div>
    </ExplorePage>
  )
}
