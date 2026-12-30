import type * as Leaflet from 'leaflet'
import { toNumber } from './widgets/format'

// What the dashboard map and the position editor share.

// The attribute that holds the line an asset is drawn as, as the server
// knows it (model.PathAttribute).
export const PATH = 'path'
// The attribute with the corners of an area, such as a field (model.AreaAttribute).
export const AREA = 'area'
export type LatLon = [number, number]

export const onEarth = (lat: unknown, lon: unknown) =>
  typeof lat === 'number' && typeof lon === 'number' && Math.abs(lat) <= 90 && Math.abs(lon) <= 180

// parsePath reads a list of [latitude, longitude] corners, or null when the
// value is something else.
export function parsePath(v: unknown): LatLon[] | null {
  if (!Array.isArray(v) || v.length < 2) return null
  return v.every((p) => Array.isArray(p) && p.length === 2 && onEarth(p[0], p[1])) ? (v as LatLon[]) : null
}

// parseArea does the same for the corners of an area, of which there are three
// or more.
export const parseArea = (v: unknown) => (Array.isArray(v) && v.length >= 3 ? parsePath(v) : null)

// The streams or attributes that say where something is.
export const PAIRS = [['latitude', 'longitude'], ['lat', 'lon'], ['lat', 'lng']] as const
export const PLACE_STREAMS = [...new Set(PAIRS.flat())].flatMap((k) => [k, `attr:${k}`])

// placeOf reads where something is, as the server does (overview.place): a
// position that people set counts before the one a device reports. A trail
// follows what the device reports.
export function placeOf(streams: Record<string, { value: unknown; scope?: string }>, trail = false) {
  const read = (attr: string, fits: (scope?: string) => boolean) => {
    for (const [a, b] of PAIRS) {
      const [x, y] = [streams[attr + a], streams[attr + b]]
      if (!x || !y || !fits(x.scope) || !fits(y.scope)) continue
      const [lat, lon] = [toNumber(x.value), toNumber(y.value)] // some devices send text
      if (lat !== null && lon !== null && onEarth(lat, lon)) return { lat, lon, by: [attr + a, attr + b] as [string, string] }
    }
    return null
  }
  const set = () => read('attr:', (s) => s !== 'client')
  const sent = () => read('', () => true)
  return (trail ? (sent() ?? set()) : (set() ?? sent())) ?? read('attr:', () => true)
}

// startMap puts an empty map in el, or returns null when el is gone because the
// page moved on while the library loaded.
export async function startMap(el: () => HTMLElement | null, settings: Promise<{ tiles: string; attribution: string }>) {
  const [mod, set] = await Promise.all([import('leaflet'), settings, import('leaflet/dist/leaflet.css')])
  const box = el()
  if (!box) return null
  const lib = ((mod as { default?: typeof Leaflet }).default ?? mod) as typeof Leaflet
  const map = lib.map(box, { zoomSnap: 0.5, worldCopyJump: true }).setView([20, 0], 1.5)
  map.attributionControl.setPrefix('<a href="https://leafletjs.com">Leaflet</a>')
  // The credit may hold a link: it comes from the server's own settings.
  if (set.tiles.includes('openstreetmap.org')) box.classList.add('streets')
  if (set.tiles) lib.tileLayer(set.tiles, { maxZoom: 19, attribution: set.attribution }).addTo(map)
  const watcher = new ResizeObserver(() => map.invalidateSize())
  watcher.observe(box)
  map.on('unload', () => watcher.disconnect())
  return { lib, map }
}
