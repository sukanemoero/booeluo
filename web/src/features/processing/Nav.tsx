import { NavLink } from 'react-router'
import { isAdmin, useCurrentSession } from '../../core/auth/session'
import { EmptyState } from '../../core/ui'
import type { ReactNode } from 'react'

const ITEMS = [
  { to: '/processing/jobs', label: 'Jobs', admin: false },
  { to: '/processing/review', label: 'Review', admin: true },
  { to: '/processing/writeback', label: 'Writeback', admin: true },
  { to: '/processing/transfers', label: 'Transfer approvals', admin: true },
  { to: '/processing/usage', label: 'Usage', admin: true },
]

export function ProcessingNav() {
  const s = useCurrentSession()
  return (
    <nav className="subnav" aria-label="Processing sections">
      {ITEMS.filter((i) => !i.admin || isAdmin(s)).map((i) => (
        <NavLink key={i.to} to={i.to} className={({ isActive }) => (isActive ? 'active' : undefined)}>
          {i.label}
        </NavLink>
      ))}
    </nav>
  )
}

/** Admin-only views: a client session is refused without calling the API. */
export function AdminOnly({ what, children }: { what: string; children: ReactNode }) {
  const s = useCurrentSession()
  if (!isAdmin(s)) {
    return (
      <EmptyState title="Administrators only" icon="ban">
        {what} is an administrator view. Your session ({s.principal}, role {s.role}) cannot open it; the API answers 403 for it.
      </EmptyState>
    )
  }
  return <>{children}</>
}

export function ProcessingPage({ title, children, actions }: { title: string; children: ReactNode; actions?: ReactNode }) {
  return (
    <section className="page" aria-labelledby="proc-h">
      <div className="page-head">
        <h1 id="proc-h">{title}</h1>
        {actions}
      </div>
      <ProcessingNav />
      {children}
    </section>
  )
}
