// Explore search: four explicit modes. The form never searches on its own;
// "Search" sends one request and the URL then holds only the result set ID,
// so Back, reload and revisits read the stored set (no new model request).
import { useMemo, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { Button, EmptyState, ErrorState, Select, Spinner, StatusBadge, Tabs, TextField, Thumbnail, Unsupported } from '../../core/ui'
import { shortId } from '../../core/format'
import { useAiStatus } from '../../core/ai/useAiStatus'
import { AdaptiveSearch } from './AdaptiveSearch'
import { previewPath, useCandidateSet, useCatalog, useMyAssets, useSearch } from './api'
import { ExplorePage } from './Nav'
import { ResultSet } from './ResultSet'
import { MODES, availability, buildRequest, spaceHasScope, textProfiles, type Form, type Mode } from './searchModel'

function isMode(m: string | null): m is Mode {
  return m === 'text' || m === 'image' || m === 'region' || m === 'hybrid'
}

function OriginPicker({ value, onChange }: { value: string; onChange: (id: string) => void }) {
  const mine = useMyAssets()
  const assets = useMemo(() => {
    const seen = new Set<string>()
    return (mine.data?.receipts ?? []).filter((r) => r.asset_id && r.storage_state === 'stored' && !seen.has(r.asset_id) && seen.add(r.asset_id))
  }, [mine.data])
  return (
    <fieldset className="stack origin-picker">
      <legend className="h-sub">Origin image</legend>
      {mine.isPending ? (
        <Spinner />
      ) : assets.length === 0 ? (
        <p className="small muted">You have no stored uploads yet. Paste an asset ID you can see.</p>
      ) : (
        <ul className="pick-strip" aria-label="Your stored images">
          {assets.map((r) => (
            <li key={r.asset_id}>
              <button type="button" className="pick" aria-pressed={value === r.asset_id} aria-label={`Use image ${shortId(r.asset_id)} as origin`} onClick={() => onChange(r.asset_id ?? '')}>
                <Thumbnail src={previewPath(r.asset_id)} alt={`image ${shortId(r.asset_id)}`} />
              </button>
            </li>
          ))}
        </ul>
      )}
      <TextField label="Origin asset ID" value={value} onChange={(e) => onChange(e.target.value.trim())} />
      <Unsupported
        what="Uploading a new query image here"
        reason="the search API takes only the stored vector of an image you can already see; a new image must go through Upload and become a stored post"
      />
    </fieldset>
  )
}

export function SearchPage() {
  const [sp, setSp] = useSearchParams()
  const nav = useNavigate()
  const cat = useCatalog()
  const ai = useAiStatus()
  const adaptive = sp.get('mode') === 'adaptive'
  const setAdaptive = (enabled: boolean) => { const next = new URLSearchParams(sp); next.set('mode', enabled ? 'adaptive' : 'text'); next.delete('set'); setSp(next) }
  const search = useSearch()
  const setId = sp.get('set') ?? ''
  const set = useCandidateSet(setId)
  const mode: Mode = isMode(sp.get('mode')) ? (sp.get('mode') as Mode) : 'text'
  const defaultSearch = ai.isSuccess && !ai.isStale && !ai.isError ? ai.data.search : undefined
  const firstSpace = cat.data?.spaces.find(s => s.id === defaultSearch?.space_id) ?? cat.data?.spaces[0]
  const [form, setForm] = useState<Omit<Form, 'mode'>>({
    spaceId: '',
    profileId: '',
    text: '',
    originAssetId: sp.get('origin') ?? '',
    regionOrigin: 'text',
    topK: 20,
    rerank: 'none',
    rerankProfile: '',
    rerankQuery: '',
    rerankRequired: false,
  })
  // Defaults come from the catalog once it is loaded (derived, not stored).
  const spaceId = form.spaceId || firstSpace?.id || ''
  const space = cat.data?.spaces.find((s) => s.id === spaceId)
  const profileId = form.profileId || textProfiles(space).find(p => p.profile_id === defaultSearch?.query_profile_id)?.profile_id || textProfiles(space)[0]?.profile_id || ''
  const rerankProfile = form.rerankProfile || cat.data?.rerank_profiles.find(p => p.id === defaultSearch?.rerank_profile_id)?.id || cat.data?.rerank_profiles[0]?.id || ''
  const full: Form = { ...form, mode, spaceId, profileId, rerankProfile }
  const av = availability(full, cat.isSuccess && !cat.isStale ? cat.data : undefined)
  const needsProvider = mode==='text'||mode==='hybrid'||(mode==='region'&&form.regionOrigin==='text')||form.rerank!=='none'
  if(needsProvider&&(!ai.isSuccess||ai.isStale||ai.data.enabled!==true)){av.ok=false;av.reasons.push('Provider availability is disabled, stale or unknown. Refresh AI status before searching.')}
  const set$ = (p: Partial<typeof form>) => setForm((f) => ({ ...f, ...p }))
  const needsText = mode === 'text' || mode === 'hybrid' || (mode === 'region' && form.regionOrigin === 'text')
  const needsOrigin = mode === 'image' || mode === 'hybrid' || (mode === 'region' && form.regionOrigin === 'image')

  const submit = () => {
    if (!av.ok) return
    search.mutate(buildRequest(full), {
      onSuccess: (r) => {
        if (r.candidate_set?.id) {
          const n = new URLSearchParams(sp)
          n.set('set', r.candidate_set.id)
          n.set('mode', mode)
          nav({ search: n.toString() })
        }
      },
    })
  }

  if (adaptive) return <ExplorePage title="Explore"><div className="stack"><Button onClick={() => setAdaptive(false)}>Return to text / image / hybrid search</Button><AdaptiveSearch /></div></ExplorePage>

  if (cat.isError) {
    return (
      <ExplorePage title="Explore">
        <ErrorState title="Search is not available" error={cat.error} onRetry={() => void cat.refetch()} />
      </ExplorePage>
    )
  }
  return (
    <ExplorePage title="Explore">
      <div className="stack"><div className="row"><Button onClick={() => setAdaptive(true)}>Adaptive search</Button><span className="small muted">Query profiles and vector spaces come from the current server catalog. Accepted results retain their original provenance.</span></div>
      <div className="cols-2">
        <form
          className="panel"
          aria-label="Search"
          onSubmit={(e) => {
            e.preventDefault()
            submit()
          }}
        >
          <Tabs
            label="Search mode"
            value={mode}
            onChange={(m) => {
              const n = new URLSearchParams(sp)
              n.set('mode', m)
              setSp(n, { replace: true })
            }}
            tabs={MODES.map((m) => ({ id: m.id, label: m.label }))}
          >
            <div className="stack">
              <p className="small muted">{MODES.find((m) => m.id === mode)?.hint}</p>
              {cat.isPending ? (
                <Spinner label="Loading spaces" />
              ) : (
                <div className="form-row">
                  <Select
                    label="Vector space"
                    value={spaceId}
                    onChange={(e) => set$({ spaceId: e.target.value, profileId: '' })}
                    options={(cat.data?.spaces ?? []).map((s) => ({ value: s.id, label: `${s.id} (${s.metric}, ${s.dimension}d)` }))}
                  />
                  {needsText && (
                    <Select
                      label="Query profile"
                      value={profileId}
                      onChange={(e) => set$({ profileId: e.target.value })}
                      options={textProfiles(space).map((m) => ({ value: m.profile_id, label: `${m.profile_id} (${m.role})` }))}
                    />
                  )}
                  <TextField label="Results" type="number" min={1} max={100} value={form.topK} onChange={(e) => set$({ topK: Number(e.target.value) })} />
                </div>
              )}
              {space && (
                <p className="small muted" data-testid="space-scopes">
                  Scopes in this space: {[...new Set(space.members.flatMap((m) => m.input_scopes))].join(', ')}
                  {!spaceHasScope(space, 'region') && ' · no region scope'}
                </p>
              )}
              {mode === 'region' && (
                <Select
                  label="Region query from"
                  value={form.regionOrigin}
                  onChange={(e) => set$({ regionOrigin: e.target.value as 'text' | 'image' })}
                  options={[
                    { value: 'text', label: 'Text' },
                    { value: 'image', label: 'An origin image' },
                  ]}
                />
              )}
              {needsText && <TextField label="Search text" value={form.text} maxLength={2048} onChange={(e) => set$({ text: e.target.value })} />}
              {needsOrigin && <OriginPicker value={form.originAssetId} onChange={(id) => set$({ originAssetId: id })} />}
              <fieldset className="stack">
                <legend className="h-sub">Rerank</legend>
                <div className="form-row">
                  <Select
                    label="Strategy"
                    value={form.rerank}
                    onChange={(e) => set$({ rerank: e.target.value as Form['rerank'] })}
                    options={[
                      { value: 'none', label: 'None (retrieval order)' },
                      { value: 'text_query', label: 'Text query' },
                      { value: 'caption_assisted', label: "Caption-assisted (origin's caption)" },
                    ]}
                  />
                  {form.rerank !== 'none' && (
                    <Select
                      label="Rerank profile"
                      value={rerankProfile}
                      onChange={(e) => set$({ rerankProfile: e.target.value })}
                      options={(cat.data?.rerank_profiles ?? []).map((p) => ({ value: p.id, label: p.id }))}
                    />
                  )}
                </div>
                {form.rerank === 'text_query' && !needsText && <TextField label="Rerank query" value={form.rerankQuery} onChange={(e) => set$({ rerankQuery: e.target.value })} />}
                {form.rerank !== 'none' && (
                  <label className="check">
                    <input type="checkbox" checked={form.rerankRequired} onChange={(e) => set$({ rerankRequired: e.target.checked })} />
                    <span>Required: fail instead of falling back to retrieval order</span>
                  </label>
                )}
                {(cat.data?.rerank_profiles ?? []).length === 0 && <StatusBadge tone="neutral" label="Rerank unavailable: no rerank profile is registered" />}
                <p className="small muted">Rerank sends text only; candidate images are never sent from here.</p>
              </fieldset>
              {av.warnings.map((w) => (
                <p key={w} className="notice" role="note">
                  <StatusBadge tone="warn" label="region scope unavailable" /> {w}
                </p>
              ))}
              {!av.ok && (
                <ul className="small muted" aria-label="Before you can search">
                  {av.reasons.map((r) => (
                    <li key={r}>{r}</li>
                  ))}
                </ul>
              )}
              <div className="row-actions">
                <Button type="submit" variant="primary" icon="search" disabled={!av.ok || search.isPending}>
                  {search.isPending ? 'Searching…' : 'Search'}
                </Button>
                <span className="small muted">One search is one embedding request (plus one rerank request if chosen).</span>
              </div>
              {search.isError && <ErrorState title="Search failed" error={search.error} />}
            </div>
          </Tabs>
        </form>
        <div className="stack">
          {!setId ? (
            <EmptyState title="No search yet" icon="search">
              Choose a mode and search. Results stay addressable by their link, and opening that link again does not search again.
            </EmptyState>
          ) : set.isPending ? (
            <Spinner label="Loading results" />
          ) : set.isError ? (
            <ErrorState error={set.error} onRetry={() => void set.refetch()} />
          ) : (
            <ResultSet set={set.data} />
          )}
        </div>
      </div></div>
    </ExplorePage>
  )
}
