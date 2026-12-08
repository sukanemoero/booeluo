import type { ReactNode } from 'react'
import { NavLink } from 'react-router'

const ITEMS = [
  { to: '/explore', label: 'Search', end: true },
  { to: '/explore/images', label: 'Your images', end: false },
  { to: '/explore/atlas', label: 'Atlas', end: false },
]

export function ExplorePage({ title, children, actions }: { title: string; children: ReactNode; actions?: ReactNode }) {
  return (
    <section className="page" aria-labelledby="exp-h">
      <div className="page-head">
        <h1 id="exp-h">{title}</h1>
        {actions}
      </div>
      <nav className="subnav" aria-label="Explore sections">
        {ITEMS.map((i) => (
          <NavLink key={i.to} to={i.to} end={i.end} className={({ isActive }) => (isActive ? 'active' : undefined)}>
            {i.label}
          </NavLink>
        ))}
      </nav>
      {children}
    </section>
  )
}
