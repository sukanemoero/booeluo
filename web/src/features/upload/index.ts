import { createElement } from 'react'
import type { FeatureModule } from '../../core/routing/module'
import { QueuePanel, UploadActions, UploadRuntime } from './QueuePanel'
import { UploadPage } from './UploadPage'

export const uploadModule: FeatureModule = {
  id: 'upload',
  label: 'Upload',
  icon: 'upload',
  path: '/upload',
  visible: (s) => s.features.uploads,
  routes: [{ path: '/upload', element: createElement(UploadPage) }],
  slots: { actions: UploadActions, overlay: QueuePanel, runtime: UploadRuntime },
}
