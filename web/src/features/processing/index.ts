import { createElement } from 'react'
import type { FeatureModule } from '../../core/routing/module'
import { PlannedArea } from '../planned'

// Part 2: jobs/steps/attempts, review, writeback audit, reprocessing, usage.
export const processingModule: FeatureModule = {
  id: 'processing',
  label: 'Processing',
  icon: 'processing',
  path: '/processing',
  routes: [{ path: '/processing/*', element: createElement(PlannedArea, { title: 'Processing', text: 'Jobs, steps, review and writeback views arrive in the next part.' }) }],
}
