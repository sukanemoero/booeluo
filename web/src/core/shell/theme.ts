import { useSyncExternalStore } from 'react'

export type ThemePref = 'system' | 'light' | 'dark'
const KEY = 'booeluo.theme'
const subs = new Set<() => void>()

function read(): ThemePref {
  try {
    const v = localStorage.getItem(KEY)
    return v === 'light' || v === 'dark' ? v : 'system'
  } catch {
    return 'system'
  }
}

let current: ThemePref = typeof localStorage === 'undefined' ? 'system' : read()

export function applyTheme(p: ThemePref = current): void {
  const el = document.documentElement
  if (p === 'system') el.removeAttribute('data-theme')
  else el.setAttribute('data-theme', p)
}

export function setTheme(p: ThemePref): void {
  current = p
  try {
    if (p === 'system') localStorage.removeItem(KEY)
    else localStorage.setItem(KEY, p)
  } catch {
    /* storage unavailable: keep in memory */
  }
  applyTheme(p)
  subs.forEach((f) => f())
}

/** The effective theme (resolving 'system' with prefers-color-scheme). */
export function effectiveTheme(p: ThemePref = current): 'light' | 'dark' {
  if (p !== 'system') return p
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

export function useTheme(): ThemePref {
  return useSyncExternalStore(
    (f) => {
      subs.add(f)
      return () => subs.delete(f)
    },
    () => current,
  )
}
