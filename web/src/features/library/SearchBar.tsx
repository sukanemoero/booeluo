// Native tag search box (include/exclude chips + autocomplete). Used in the
// top bar (global search) and kept in sync with the gallery URL.
import { useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import { parseQuery, serializeQuery, type Term } from '../../core/tags/tagQuery'
import { TagInput } from '../../core/ui'
import { useTagSuggest } from './api'
import { useDebounced } from './useDebounced'

export function GlobalSearch() {
  const [params] = useSearchParams()
  const loc = useLocation()
  const nav = useNavigate()
  const onGallery = loc.pathname === '/posts'
  const urlTags = onGallery ? params.get('tags') ?? '' : ''
  const [terms, setTerms] = useState<Term[]>(() => parseQuery(urlTags))
  const [prefix, setPrefix] = useState('')
  const debounced = useDebounced(prefix, 150)
  const sug = useTagSuggest(debounced)

  // Follow URL changes (back/forward, tag links) without an effect.
  const [synced, setSynced] = useState(urlTags)
  if (synced !== urlTags) {
    setSynced(urlTags)
    setTerms(parseQuery(urlTags))
  }

  const submit = (t: Term[]) => {
    const next = new URLSearchParams(onGallery ? params : undefined)
    const q = serializeQuery(t)
    if (q) next.set('tags', q)
    else next.delete('tags')
    next.delete('page')
    nav(`/posts${next.toString() ? `?${next}` : ''}`)
  }

  return (
    <form
      role="search"
      aria-label="Tag search"
      className="search"
      onSubmit={(e) => {
        e.preventDefault()
        submit(terms)
      }}
    >
      <TagInput
        label="Search tags"
        terms={terms}
        onTermsChange={(t) => {
          setTerms(t)
          if (onGallery || t.length === 0) submit(t)
        }}
        onSubmit={submit}
        suggestions={sug.data?.tags ?? []}
        onPrefixChange={setPrefix}
      />
    </form>
  )
}
