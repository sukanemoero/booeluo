// App shell: skip link, slim top bar, collapsible left rail (bottom tab bar
// under 768px), main landmark, global overlays from feature slots.
import { useState } from 'react'
import { NavLink, Outlet } from 'react-router'
import { useCurrentSession, useSession } from '../auth/session'
import type { FeatureModule } from '../routing/module'
import { Icon, IconButton, Toaster } from '../ui'
import { effectiveTheme, setTheme, useTheme } from './theme'

const RAIL_KEY = 'booeluo.rail'

export function AppShell({ modules }: { modules: FeatureModule[] }) {
  const session = useCurrentSession()
  const { logout } = useSession()
  const theme = useTheme()
  const [collapsed, setCollapsed] = useState(() => localStorage.getItem(RAIL_KEY) === 'collapsed')
  const nav = modules.filter((m) => !m.visible || m.visible(session))
  const Search = modules.find((m) => m.slots?.search)?.slots?.search
  const eff = effectiveTheme(theme)

  const toggleRail = () => {
    const next = !collapsed
    setCollapsed(next)
    localStorage.setItem(RAIL_KEY, next ? 'collapsed' : 'expanded')
  }

  return (
    <div className={collapsed ? 'shell rail-collapsed' : 'shell'}>
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <header className="topbar">
        <NavLink to="/posts" className="wordmark" aria-label="booeluo home">
          <span aria-hidden="true" className="wordmark-mark" />
          <span className="wordmark-text">booeluo</span>
        </NavLink>
        <div className="topbar-search">{Search && <Search />}</div>
        <div className="topbar-actions">
          {modules.map((m) => {
            const A = m.slots?.actions
            return A ? <A key={m.id} /> : null
          })}
          <IconButton
            icon={eff === 'dark' ? 'sun' : 'moon'}
            label={eff === 'dark' ? 'Use light theme' : 'Use dark theme'}
            onClick={() => setTheme(eff === 'dark' ? 'light' : 'dark')}
          />
          <details className="session-menu">
            <summary aria-label={`Session: ${session.principal} (${session.role})`}>
              <Icon name="user" />
              <span className="session-name">{session.principal}</span>
              <span className={`role role-${session.role}`}>{session.role}</span>
            </summary>
            <div className="menu" role="group" aria-label="Session">
              <p className="muted">
                Signed in as <strong>{session.principal}</strong> ({session.role}, {session.auth})
              </p>
              {session.expires_at && <p className="muted small">Session ends {new Date(session.expires_at).toLocaleTimeString()}</p>}
              <p className="small">
                Theme:{' '}
                <button type="button" className="linkish" onClick={() => setTheme('system')} aria-pressed={theme === 'system'}>
                  system
                </button>{' '}
                ·{' '}
                <button type="button" className="linkish" onClick={() => setTheme('light')} aria-pressed={theme === 'light'}>
                  light
                </button>{' '}
                ·{' '}
                <button type="button" className="linkish" onClick={() => setTheme('dark')} aria-pressed={theme === 'dark'}>
                  dark
                </button>
              </p>
              <button type="button" className="btn btn-secondary" onClick={() => void logout()}>
                <Icon name="logout" />
                <span>Sign out</span>
              </button>
            </div>
          </details>
        </div>
      </header>
      <nav className="rail" aria-label="Main">
        <ul>
          {nav.map((m) => (
            <li key={m.id}>
              <NavLink to={m.path} className="rail-link">
                <Icon name={m.icon} size={18} />
                <span className="rail-label">{m.label}</span>
              </NavLink>
            </li>
          ))}
        </ul>
        <button type="button" className="rail-toggle" onClick={toggleRail} aria-label={collapsed ? 'Expand navigation' : 'Collapse navigation'} aria-expanded={!collapsed}>
          <Icon name={collapsed ? 'expand' : 'collapse'} />
        </button>
      </nav>
      <main id="main" className="main" tabIndex={-1}>
        <Outlet />
      </main>
      {modules.map((m) => {
        const O = m.slots?.overlay
        return O ? <O key={`o-${m.id}`} /> : null
      })}
      {modules.map((m) => {
        const R = m.slots?.runtime
        return R ? <R key={`r-${m.id}`} /> : null
      })}
      <Toaster />
    </div>
  )
}
