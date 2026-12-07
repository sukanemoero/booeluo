// Feature module contract. Each area (Library, Upload, Explore, Processing,
// System) is a folder under src/features exporting one FeatureModule. The
// app composes them (src/app/modules.ts); core never imports a feature.
import type { ComponentType } from 'react'
import type { RouteObject } from 'react-router'
import type { Session } from '../api/types'
import type { IconName } from '../ui/Icon'

export interface FeatureModule {
  id: 'library' | 'upload' | 'explore' | 'processing' | 'system' | (string & {})
  /** Nav rail label and icon. */
  label: string
  icon: IconName
  /** Nav target (absolute path). */
  path: string
  /** Child routes rendered inside the app shell (absolute paths). */
  routes: RouteObject[]
  /** Whether the nav item is shown for this session (role / server features). */
  visible?: (s: Session) => boolean
  /** Optional pieces the shell renders globally. */
  slots?: {
    /** Top bar search box (one module owns global search). */
    search?: ComponentType
    /** Top bar actions (e.g. upload button + queue indicator). */
    actions?: ComponentType
    /** Persistent overlay across routes (e.g. the upload queue panel). */
    overlay?: ComponentType
    /** Mounted once while signed in (background work, e.g. the upload runner). */
    runtime?: ComponentType
  }
}
