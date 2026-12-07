import { createElement } from 'react'
import type { FeatureModule } from '../../core/routing/module'
import { AssetPage } from './AssetPage'
import { AtlasPage } from './AtlasPage'
import { GraphPage } from './GraphPage'
import { ImagesPage } from './ImagesPage'
import { SearchPage } from './SearchPage'

// Text/image/region/hybrid search, image detail with evidence and
// comparisons, the bounded graph (entity detail) and the Atlas.
export const exploreModule: FeatureModule = {
  id: 'explore',
  label: 'Explore',
  icon: 'explore',
  path: '/explore',
  visible: (s) => s.features.knowledge,
  routes: [
    { path: '/explore', element: createElement(SearchPage) },
    { path: '/explore/images', element: createElement(ImagesPage) },
    { path: '/explore/assets/:id', element: createElement(AssetPage) },
    { path: '/explore/nodes/:id', element: createElement(GraphPage) },
    { path: '/explore/atlas', element: createElement(AtlasPage) },
  ],
}
