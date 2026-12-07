import { createElement } from 'react'
import type { FeatureModule } from '../../core/routing/module'
import { PlannedArea } from '../planned'

// Part 2: text/image/region/hybrid search, graph, Atlas, entities, discovery.
export const exploreModule: FeatureModule = {
  id: 'explore',
  label: 'Explore',
  icon: 'explore',
  path: '/explore',
  visible: (s) => s.features.knowledge,
  routes: [{ path: '/explore/*', element: createElement(PlannedArea, { title: 'Explore', text: 'Semantic, region and hybrid search, graph and Atlas arrive in the next part. Native tag search is in Library.' }) }],
}
