import type * as Leaflet from 'leaflet'
import { ApiError, type RadarFrame, type RadarInfo, type RadarPicture } from './api'

export const FALLS: Record<string, string> = { none: 'Nothing', rain: 'Rain', snow: 'Snow', mixed: 'Rain and snow mixed', freezing_rain: 'Freezing rain', hail: 'Hail' }
export const STRENGTHS = ['None', 'Very light', 'Light', 'Moderate', 'Heavy']
export const PICTURES: Record<RadarPicture, { name: string; unit: string }> = {
  rain: { name: 'Rain', unit: 'mm/h' },
  snow: { name: 'Snow', unit: 'cm/h' },
  type: { name: 'Rain or snow?', unit: '' },
  reflectivity: { name: 'Strength of the echo', unit: 'dBZ' },
}

// Where the radar has anything, so that maps of other places ask for nothing.
const SIDES: [number, number][] = [[17, -172], [73, -48]]
const TILE = 512

// Seconds after which a square that did not come is asked for again.
const AGAIN = [4, 10, 20, 30, 60]

type Load = (picture: RadarPicture, frame: string, z: number, x: number, y: number, signal: AbortSignal) => Promise<Blob>

// radarLayer draws one radar picture. Its tiles come with the token of the
// one who looks, so plain image addresses would not do. Squares that do not
// come are asked for again; gaps gets how many are missing and why.
export function radarLayer(lib: typeof Leaflet, picture: RadarPicture, frame: RadarFrame, info: RadarInfo, load: Load, gaps: (missing: number, why: string) => void): Leaflet.GridLayer {
  const missing = new Set<HTMLElement>()
  const Layer = lib.GridLayer.extend({
    createTile(at: Leaflet.Coords, done: Leaflet.DoneCallback) {
      const img = document.createElement('img')
      const stop = new AbortController()
      img.alt = ''
      ;(img as unknown as { stop: AbortController }).stop = stop
      const ask = (tried: number) => load(picture, frame.id, at.z - 1, at.x, at.y, stop.signal).then(
        (b) => {
          if (stop.signal.aborted) return
          if (missing.delete(img)) gaps(missing.size, '')
          const url = URL.createObjectURL(b)
          img.onload = img.onerror = () => {
            URL.revokeObjectURL(url)
            if (!tried) done(undefined, img)
          }
          img.src = url
        },
        (e: Error) => {
          if (stop.signal.aborted) return
          missing.add(img)
          gaps(missing.size, e.message)
          // The rest is shown meanwhile, and playing goes on.
          if (!tried) done(undefined, img)
          const status = e instanceof ApiError ? e.status : 0
          if (tried >= AGAIN.length || (status && status < 500)) return
          const timer = window.setTimeout(() => ask(tried + 1), AGAIN[tried]! * 1000)
          stop.signal.addEventListener('abort', () => clearTimeout(timer))
        },
      )
      ask(0)
      return img
    },
  }) as unknown as new (o: Leaflet.GridLayerOptions) => Leaflet.GridLayer
  // The licence asks to name the source wherever its data is seen.
  const credit = document.createElement('a')
  credit.href = info.creditUrl
  credit.title = info.credit
  credit.textContent = info.source === 'nexrad' ? 'Radar: Iowa Environmental Mesonet, NWS' : 'Radar: Environment and Climate Change Canada'
  const layer = new Layer({ attribution: credit.outerHTML, tileSize: TILE, minZoom: 2, maxZoom: 22, maxNativeZoom: info.maxZoom, bounds: SIDES, opacity: 0, zIndex: 5, className: 'radar-tiles', updateWhenZooming: false })
  layer.on('tileunload', (e) => {
    ;(e.tile as unknown as { stop?: AbortController }).stop?.abort()
    if (missing.delete(e.tile)) gaps(missing.size, '')
  })
  return layer
}

// thin keeps every second picture, always with the newest that was seen.
export function thin(frames: RadarFrame[]): RadarFrame[] {
  const now = frames.filter((f) => !f.ahead).length - 1
  return frames.filter((_, i) => (i - now) % 2 === 0)
}
