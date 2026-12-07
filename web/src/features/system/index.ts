import { createElement } from 'react'
import type { FeatureModule } from '../../core/routing/module'
import { PlannedArea } from '../planned'

// Part 2: workers, providers, messaging, storage, events (admin views).
export const systemModule: FeatureModule = {
  id: 'system',
  label: 'System',
  icon: 'system',
  path: '/system',
  visible: (s) => s.role === 'admin',
  routes: [{ path: '/system/*', element: createElement(PlannedArea, { title: 'System', text: 'Worker, provider, messaging and storage views arrive in the next part.' }) }],
}
