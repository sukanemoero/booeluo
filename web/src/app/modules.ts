// The only place that knows every feature module. Add part 2 modules here.
import type { FeatureModule } from '../core/routing/module'
import { exploreModule } from '../features/explore'
import { libraryModule } from '../features/library'
import { processingModule } from '../features/processing'
import { systemModule } from '../features/system'
import { uploadModule } from '../features/upload'

export const modules: FeatureModule[] = [libraryModule, uploadModule, exploreModule, processingModule, systemModule]
