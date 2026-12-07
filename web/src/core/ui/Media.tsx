// Thumbnail and RegionOverlay. Images come only from authorized same-origin
// API media paths; until the bytes load (or when there is no authorized
// preview) a neutral placeholder is shown, never a locally decoded file.
import { useState } from 'react'
import { safeMediaPath } from '../api/client'
import type { Region } from '../api/types'
import { Icon } from './Icon'

export function Thumbnail({ src, alt, restricted }: { src?: string | undefined; alt: string; restricted?: string | undefined }) {
  const path = safeMediaPath(src)
  const [state, setState] = useState<'loading' | 'loaded' | 'error'>('loading')
  if (!path || restricted) {
    return (
      <div className="thumb thumb-placeholder" role="img" aria-label={`${alt} (${restricted ? `media ${restricted}` : 'no preview'})`}>
        <Icon name={restricted ? 'ban' : 'image'} size={20} />
        {restricted && <span className="thumb-note">{restricted}</span>}
      </div>
    )
  }
  return (
    <div className={`thumb thumb-${state}`}>
      {state === 'error' && (
        <div className="thumb-fallback" aria-hidden="true">
          <Icon name="alert" size={20} />
        </div>
      )}
      <img src={path} alt={alt} loading="lazy" decoding="async" onLoad={() => setState('loaded')} onError={() => setState('error')} />
    </div>
  )
}

/** Region boxes over an image, in the region set's source pixel space. */
export function RegionOverlay({ regions, width, height }: { regions: Region[]; width: number; height: number }) {
  if (!width || !height) return null
  return (
    <svg className="region-overlay" viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" role="group" aria-label={`${regions.length} regions`}>
      {regions.map((r) => (
        <g key={r.id}>
          <rect x={r.box.x} y={r.box.y} width={r.box.w} height={r.box.h} className={r.synthetic ? 'rbox rbox-synthetic' : 'rbox'} vectorEffect="non-scaling-stroke" />
          <text x={r.box.x + 4} y={r.box.y + 4} className="rlabel" dominantBaseline="hanging" fontSize={Math.max(12, Math.round(width / 45))}>
            {r.key} {r.label}
          </text>
        </g>
      ))}
    </svg>
  )
}
