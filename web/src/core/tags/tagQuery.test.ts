import { describe, expect, it } from 'vitest'
import { autocompletePrefix, parseEditTags, parseQuery, serializeQuery, validateQuery } from './tagQuery'

describe('tag query', () => {
  it('parses includes, exclusions, or-terms and metatags', () => {
    expect(parseQuery('  blue_hair -red_eyes ~cat rating:s -rating:e re:zero ')).toEqual([
      { kind: 'include', value: 'blue_hair' },
      { kind: 'exclude', value: 'red_eyes' },
      { kind: 'or', value: 'cat' },
      { kind: 'meta', value: 'rating:s', meta: 'rating' },
      { kind: 'meta', value: 'rating:e', meta: 'rating', negated: true },
      { kind: 'include', value: 're:zero' },
    ])
  })

  it('round-trips and removes duplicates', () => {
    expect(serializeQuery(parseQuery('a -b a ~c -rating:e'))).toBe('a -b ~c -rating:e')
    expect(serializeQuery(parseQuery(''))).toBe('')
  })

  it('treats a lone "-" as a tag, not an exclusion of nothing', () => {
    expect(parseQuery('-')).toEqual([{ kind: 'include', value: '-' }])
  })

  it('strips the sigil for autocomplete', () => {
    expect(autocompletePrefix('-blu')).toEqual({ prefix: 'blu', sigil: '-' })
    expect(autocompletePrefix('~ca')).toEqual({ prefix: 'ca', sigil: '~' })
    expect(autocompletePrefix('x')).toEqual({ prefix: 'x', sigil: '' })
  })

  it('mirrors the API limits', () => {
    expect(validateQuery('a b')).toEqual([])
    const many = Array.from({ length: 33 }, (_, i) => `t${i}`).join(' ')
    expect(validateQuery(many).map((i) => i.code)).toContain('too_many_terms')
    expect(validateQuery('x'.repeat(1025)).map((i) => i.code)).toContain('too_long')
    expect(validateQuery('limit:5').map((i) => i.code)).toEqual(['limit_metatag'])
    expect(validateQuery('order:score', { sort: 'id' }).map((i) => i.code)).toEqual(['order_with_sort'])
    expect(validateQuery('order:score')).toEqual([])
    expect(validateQuery('md5:abc').map((i) => i.code)).toEqual(['md5_admin_only'])
    expect(validateQuery('md5:abc', { admin: true })).toEqual([])
  })

  it('accepts only plain tag names for edits', () => {
    expect(parseEditTags('Blue_Hair  rating:s -x cat cat')).toEqual({ ok: ['blue_hair', 'cat'], bad: ['rating:s', '-x'] })
  })
})
