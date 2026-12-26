import type * as Leaflet from 'leaflet'

// What the dashboard map and the position editor share.

// The attribute that holds the line an asset is drawn as, as the server
// knows it (model.PathAttribute).
export const PATH = 'path'
export type LatLon = [number, number]

export const onEarth = (lat: unknown, lon: unknown) =>
  typeof lat === 'number' && typeof lon === 'number' && Math.abs(lat) <= 90 && Math.abs(lon) <= 180

// parsePath reads a list of [latitude, longitude] corners, or null when the
// value is something else.
export function parsePath(v: unknown): LatLon[] | null {
  if (!Array.isArray(v) || v.length < 2) return null
  return v.every((p) => Array.isArray(p) && p.length === 2 && onEarth(p[0], p[1])) ? (v as LatLon[]) : null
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
