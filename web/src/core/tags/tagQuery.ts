// Native Booru tag query parsing (Moebooru syntax, passed upstream
// unchanged by GET /v1/booru/posts). Used by the TagInput chips and to
// pre-check the API's documented limits before sending.

export type TermKind = 'include' | 'exclude' | 'or' | 'meta'

export interface Term {
  kind: TermKind
  /** Tag name or metatag body, without the leading '-' / '~'. */
  value: string
  /** Metatag name (e.g. 'rating', 'order', 'id') when the term is a metatag. */
  meta?: string
  negated?: boolean
}

export const MAX_TERMS = 32
export const MAX_QUERY_BYTES = 1024

// Moebooru metatags (fc5b4e2); anything else with ':' is treated as a tag
// name (tags may contain ':' as in `re:zero`).
const METATAGS = new Set([
  'rating', 'order', 'id', 'width', 'height', 'score', 'mpixels', 'date', 'user', 'pool', 'parent', 'source',
  'md5', 'limit', 'vote', 'fav', 'sub', 'gentags', 'arttags', 'chartags', 'copytags', 'holds', 'pending',
  'shown', 'deleted', 'status', 'ext', 'filesize', 'change', 'unlocked',
])

export function parseTerm(raw: string): Term | null {
  let s = raw.trim()
  if (!s) return null
  let negated = false
  let or = false
  if (s.startsWith('-') && s.length > 1) {
    negated = true
    s = s.slice(1)
  } else if (s.startsWith('~') && s.length > 1) {
    or = true
    s = s.slice(1)
  }
  const colon = s.indexOf(':')
  if (colon > 0) {
    const name = s.slice(0, colon).toLowerCase()
    if (METATAGS.has(name)) {
      return negated ? { kind: 'meta', value: s, meta: name, negated: true } : { kind: 'meta', value: s, meta: name }
    }
  }
  if (negated) return { kind: 'exclude', value: s }
  if (or) return { kind: 'or', value: s }
  return { kind: 'include', value: s }
}

export function parseQuery(q: string): Term[] {
  return q
    .split(/\s+/)
    .map(parseTerm)
    .filter((t): t is Term => t !== null)
}

export function formatTerm(t: Term): string {
  if (t.kind === 'exclude') return `-${t.value}`
  if (t.kind === 'or') return `~${t.value}`
  if (t.kind === 'meta' && t.negated) return `-${t.value}`
  return t.value
}

export function serializeQuery(terms: Term[]): string {
  const seen = new Set<string>()
  const out: string[] = []
  for (const t of terms) {
    const s = formatTerm(t)
    if (seen.has(s)) continue
    seen.add(s)
    out.push(s)
  }
  return out.join(' ')
}

/** The word currently being typed, without its '-' / '~' prefix (for autocomplete). */
export function autocompletePrefix(word: string): { prefix: string; sigil: '' | '-' | '~' } {
  const w = word.trim()
  if (w.startsWith('-')) return { prefix: w.slice(1), sigil: '-' }
  if (w.startsWith('~')) return { prefix: w.slice(1), sigil: '~' }
  return { prefix: w, sigil: '' }
}

export interface QueryIssue {
  code: 'too_many_terms' | 'too_long' | 'limit_metatag' | 'order_with_sort' | 'md5_admin_only'
  message: string
}

/** Mirrors the API's documented checks so the user sees them before a 400. */
export function validateQuery(q: string, opts: { sort?: string | null; admin?: boolean } = {}): QueryIssue[] {
  const terms = parseQuery(q)
  const issues: QueryIssue[] = []
  if (terms.length > MAX_TERMS) issues.push({ code: 'too_many_terms', message: `At most ${MAX_TERMS} terms.` })
  if (new TextEncoder().encode(q).length > MAX_QUERY_BYTES) issues.push({ code: 'too_long', message: `At most ${MAX_QUERY_BYTES} bytes.` })
  if (terms.some((t) => t.meta === 'limit')) issues.push({ code: 'limit_metatag', message: 'Use the page size control instead of limit:.' })
  if (opts.sort && terms.some((t) => t.meta === 'order')) issues.push({ code: 'order_with_sort', message: 'Remove order: or clear the sort selector.' })
  if (!opts.admin && terms.some((t) => t.meta === 'md5')) issues.push({ code: 'md5_admin_only', message: 'md5: search is limited to administrators.' })
  return issues
}

/** Tag names as accepted by PATCH /v1/booru/posts/{id} (plain names only). */
export const EDIT_TAG_RE = /^[a-z0-9_()!?'.][a-z0-9_()!?'.-]{0,99}$/

export function parseEditTags(s: string): { ok: string[]; bad: string[] } {
  const ok: string[] = []
  const bad: string[] = []
  for (const w of s.split(/\s+/).filter(Boolean)) {
    const t = w.toLowerCase()
    if (EDIT_TAG_RE.test(t) && !t.includes(':')) ok.push(t)
    else bad.push(w)
  }
  return { ok: [...new Set(ok)], bad }
}
