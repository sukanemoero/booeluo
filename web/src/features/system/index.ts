import { createElement } from 'react'
import type { FeatureModule } from '../../core/routing/module'
import { AIPage, ConfigPage, EventsPage, HealthPage, MessagingPage, ProvidersPage, SettingsPage, StoragePage } from './SystemPages'

// Admin views: health/workers, AI status, providers, messaging, storage, events,
// effective configuration; settings for every session.
export const systemModule: FeatureModule = {
  id: 'system',
  label: 'System',
  icon: 'system',
  path: '/system',
  visible: (s) => s.role === 'admin',
  routes: [
    { path: '/system', element: createElement(HealthPage) },
    { path: '/system/ai', element: createElement(AIPage) },
    { path: '/system/providers', element: createElement(ProvidersPage) },
    { path: '/system/messaging', element: createElement(MessagingPage) },
    { path: '/system/storage', element: createElement(StoragePage) },
    { path: '/system/events', element: createElement(EventsPage) },
    { path: '/system/config', element: createElement(ConfigPage) },
    { path: '/system/settings', element: createElement(SettingsPage) },
  ],
}
