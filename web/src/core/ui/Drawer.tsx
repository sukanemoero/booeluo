// Side drawer on a native modal <dialog> (focus trap, Escape, inert page).
import { useEffect, useRef, type ReactNode } from 'react'
import { IconButton } from './Button'

export function Drawer({ open, onClose, title, children, footer }: { open: boolean; onClose: () => void; title: string; children: ReactNode; footer?: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
  }, [open])
  return (
    <dialog ref={ref} className="drawer" aria-label={title} onClose={onClose} onCancel={onClose}>
      <div className="dialog-head">
        <h2>{title}</h2>
        <IconButton icon="x" label="Close" onClick={onClose} />
      </div>
      <div className="drawer-body">{open ? children : null}</div>
      {footer && <div className="dialog-foot">{footer}</div>}
    </dialog>
  )
}
