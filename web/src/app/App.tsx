import { QueryClientProvider } from '@tanstack/react-query'
import { useState } from 'react'
import { createBrowserRouter, RouterProvider } from 'react-router'
import { LoginPage } from '../core/auth/LoginPage'
import { RequireSession } from '../core/auth/RequireSession'
import { SessionProvider } from '../core/auth/session'
import { createQueryClient } from '../core/query/client'
import { AppShell } from '../core/shell/AppShell'
import { EmptyState } from '../core/ui'
import { modules } from './modules'

function NotFound() {
  return <EmptyState title="Page not found" icon="info" />
}

const router = createBrowserRouter([
  { path: '/login', element: <LoginPage /> },
  {
    element: (
      <RequireSession>
        <AppShell modules={modules} />
      </RequireSession>
    ),
    children: [...modules.flatMap((m) => m.routes), { path: '*', element: <NotFound /> }],
  },
])

export function App() {
  const [qc] = useState(createQueryClient)
  return (
    <QueryClientProvider client={qc}>
      <SessionProvider>
        <RouterProvider router={router} />
      </SessionProvider>
    </QueryClientProvider>
  )
}
