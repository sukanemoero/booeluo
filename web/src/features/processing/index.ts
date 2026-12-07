import { createElement } from 'react'
import { Navigate } from 'react-router'
import type { FeatureModule } from '../../core/routing/module'
import { JobDetailPage } from './JobDetailPage'
import { JobsPage } from './JobsPage'
import { ReviewPage } from './ReviewPage'
import { TransfersPage } from './TransfersPage'
import { UsagePage } from './UsagePage'
import { WritebackPage } from './WritebackPage'

// Jobs, steps and live events; review, writeback, transfer approvals and
// usage (admin).
export const processingModule: FeatureModule = {
  id: 'processing',
  label: 'Processing',
  icon: 'processing',
  path: '/processing',
  routes: [
    { path: '/processing', element: createElement(Navigate, { to: '/processing/jobs', replace: true }) },
    { path: '/processing/jobs', element: createElement(JobsPage) },
    { path: '/processing/jobs/:id', element: createElement(JobDetailPage) },
    { path: '/processing/review', element: createElement(ReviewPage) },
    { path: '/processing/writeback', element: createElement(WritebackPage) },
    { path: '/processing/transfers', element: createElement(TransfersPage) },
    { path: '/processing/usage', element: createElement(UsagePage) },
  ],
}
