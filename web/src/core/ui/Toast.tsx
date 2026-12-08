// Toasts: polite live region, dismissible, no timed critical information
// (errors stay until dismissed).
import { useSyncExternalStore } from 'react'
import { IconButton } from './Button'
import { StatusBadge, type Tone } from './Status'

interface ToastItem {
  id: number
  tone: Tone
  text: string
}
let items: ToastItem[] = []
let seq = 0
const subs = new Set<() => void>()
const emit = () => subs.forEach((f) => f())

export function toast(text: string, tone: Tone = 'info'): void {
  const id = ++seq
  items = [...items.slice(-3), { id, tone, text }]
  emit()
  if (tone !== 'error') setTimeout(() => dismiss(id), 6000)
}
function dismiss(id: number) {
  items = items.filter((t) => t.id !== id)
  emit()
}

export function Toaster() {
  const list = useSyncExternalStore(
    (f) => {
      subs.add(f)
      return () => subs.delete(f)
    },
    () => items,
  )
  return (
    <div className="toaster" aria-live="polite" aria-relevant="additions">
      {list.map((t) => (
        <div key={t.id} className="toast">
          <StatusBadge tone={t.tone} label={t.tone === 'error' ? 'Error' : t.tone === 'ok' ? 'Done' : 'Note'} />
          <span>{t.text}</span>
          <IconButton icon="x" label="Dismiss" onClick={() => dismiss(t.id)} />
        </div>
      ))}
    </div>
  )
}
