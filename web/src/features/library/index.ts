import { Navigate } from 'react-router'
import { createElement } from 'react'
import type { FeatureModule } from '../../core/routing/module'
import { GalleryPage } from './GalleryPage'
import { PoolPage, PoolsPage } from './PoolsPage'
import { PostDetailPage } from './PostDetailPage'
import { GlobalSearch } from './SearchBar'

export const libraryModule: FeatureModule = {
  id: 'library',
  label: 'Library',
  icon: 'library',
  path: '/posts',
  visible: (s) => s.features.booru,
  routes: [
    { path: '/', element: createElement(Navigate, { to: '/posts', replace: true }) },
    { path: '/posts', element: createElement(GalleryPage) },
    { path: '/posts/:id', element: createElement(PostDetailPage) },
    { path: '/pools', element: createElement(PoolsPage) },
    { path: '/pools/:id', element: createElement(PoolPage) },
  ],
  slots: { search: GlobalSearch },
}
