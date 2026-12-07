// Tag query input with include/exclude chips and autocomplete
// (WAI-ARIA combobox + listbox). Typing `-tag` makes an exclusion chip.
import { useId, useState, type KeyboardEvent } from 'react'
import { autocompletePrefix, formatTerm, parseTerm, type Term } from '../tags/tagQuery'
import { Icon } from './Icon'

export interface Suggestion {
  name: string
  count: number
  type: string
}

export function TagInput({
  terms,
  onTermsChange,
  onSubmit,
  suggestions,
  onPrefixChange,
  label = 'Tags',
  placeholder = 'Tags, -exclude, rating:s',
}: {
  terms: Term[]
  onTermsChange: (t: Term[]) => void
  onSubmit: (t: Term[]) => void
  suggestions: Suggestion[]
  onPrefixChange: (prefix: string) => void
  label?: string
  placeholder?: string
}) {
  const id = useId()
  const [text, setText] = useState('')
  const [active, setActive] = useState(-1)
  const [open, setOpen] = useState(false)
  const { sigil } = autocompletePrefix(text)
  const showList = open && text.trim().length > 0 && suggestions.length > 0

  const commit = (raw: string): Term[] => {
    const t = parseTerm(raw)
    if (!t) return terms
    const next = [...terms.filter((x) => formatTerm(x) !== formatTerm(t)), t]
    onTermsChange(next)
    setText('')
    onPrefixChange('')
    setActive(-1)
    return next
  }

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (showList && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault()
      const n = suggestions.length
      setActive((a) => (e.key === 'ArrowDown' ? (a + 1) % n : (a - 1 + n) % n))
      return
    }
    if (e.key === 'Escape') {
      setOpen(false)
      return
    }
    if ((e.key === 'Enter' || e.key === 'Tab') && showList && active >= 0) {
      const s = suggestions[active]
      if (s) {
        e.preventDefault()
        commit(sigil + s.name)
        return
      }
    }
    if (e.key === ' ' && text.trim()) {
      e.preventDefault()
      commit(text)
      return
    }
    if (e.key === 'Enter') {
      e.preventDefault()
      const next = text.trim() ? commit(text) : terms
      setOpen(false)
      onSubmit(next)
      return
    }
    if (e.key === 'Backspace' && text === '' && terms.length > 0) {
      onTermsChange(terms.slice(0, -1))
    }
  }

  const toggle = (i: number) => {
    const t = terms[i]
    if (!t) return
    let n: Term
    if (t.kind === 'include' || t.kind === 'or') n = { kind: 'exclude', value: t.value }
    else if (t.kind === 'exclude') n = { kind: 'include', value: t.value }
    else n = t.negated ? { ...t, negated: false } : { ...t, negated: true }
    onTermsChange(terms.map((x, j) => (j === i ? n : x)))
  }

  return (
    <div className="taginput">
      <label htmlFor={`${id}-input`} className="sr-only">
        {label}
      </label>
      <ul className="chips" aria-label="Search terms">
        {terms.map((t, i) => {
          const excluded = t.kind === 'exclude' || (t.kind === 'meta' && t.negated)
          return (
            <li key={formatTerm(t)} className={`chip chip-${t.kind}${excluded ? ' chip-excluded' : ''}`}>
              <button
                type="button"
                className="chip-toggle"
                onClick={() => toggle(i)}
                aria-label={`${formatTerm(t)}: ${excluded ? 'excluded' : t.kind === 'or' ? 'any of' : t.kind === 'meta' ? 'metatag' : 'included'}. Toggle include or exclude`}
              >
                <span aria-hidden="true" className="chip-sigil">
                  {excluded ? '−' : t.kind === 'or' ? '~' : t.kind === 'meta' ? ':' : '+'}
                </span>
                <span className="mono">{t.value}</span>
              </button>
              <button type="button" className="chip-remove" aria-label={`Remove ${formatTerm(t)}`} onClick={() => onTermsChange(terms.filter((_, j) => j !== i))}>
                <Icon name="x" size={12} />
              </button>
            </li>
          )
        })}
      </ul>
      <input
        id={`${id}-input`}
        className="taginput-field"
        role="combobox"
        aria-expanded={showList}
        aria-controls={`${id}-list`}
        aria-autocomplete="list"
        aria-activedescendant={showList && active >= 0 ? `${id}-opt-${active}` : undefined}
        autoComplete="off"
        autoCapitalize="off"
        spellCheck={false}
        placeholder={terms.length ? '' : placeholder}
        value={text}
        onChange={(e) => {
          const v = e.target.value
          setText(v)
          setOpen(true)
          setActive(-1)
          onPrefixChange(autocompletePrefix(v).prefix)
        }}
        onKeyDown={onKey}
        onBlur={() => setTimeout(() => setOpen(false), 120)}
      />
      {showList && (
        <ul id={`${id}-list`} role="listbox" className="suggest" aria-label="Tag suggestions">
          {suggestions.map((s, i) => (
            <li
              key={s.name}
              id={`${id}-opt-${i}`}
              role="option"
              aria-selected={i === active}
              className="suggest-item"
              onMouseDown={(e) => {
                e.preventDefault()
                commit(sigil + s.name)
              }}
            >
              <span className={`tagtype tagtype-${s.type}`}>{s.name}</span>
              <span className="muted num">{s.count}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
