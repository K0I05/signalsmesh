import type { ServedRoad, VehicleSetup, VehicleState } from './api'

// What the vehicle page, its map and its forms share.
export const STATE: Record<VehicleState, { name: string; hint: string }> = {
  moving: { name: 'Moving', hint: '' },
  stopped: { name: 'Stopped', hint: 'The engine is on' },
  parked: { name: 'Parked', hint: '' },
  quiet: { name: 'Quiet', hint: 'It sent nothing for longer than usual' },
  none: { name: 'No position yet', hint: '' },
}
export const STATES = Object.keys(STATE) as VehicleState[]
export const KINDS: Record<string, string> = { plow: 'Plow truck', truck: 'Truck', van: 'Van', car: 'Car', bus: 'Bus', trailer: 'Trailer', machine: 'Machine', other: 'Other' }
export const kindOf = (s?: VehicleSetup) => (s?.kind ? (KINDS[s.kind] ?? s.kind) : '')

const LETTERS = ['N', 'NE', 'E', 'SE', 'S', 'SW', 'W', 'NW']
export const compass = (deg: number) => LETTERS[Math.round((((deg % 360) + 360) % 360) / 45) % 8]!

export type Work = 'plowed' | 'treated'
// How a road is doing: served within the hours it should be, longer ago, or
// not at all in the last week.
export type RoadState = 'ok' | 'late' | 'never'
export const servedAt = (r: ServedRoad, work: Work) => (work === 'plowed' ? r.plowedAt : r.treatedAt)
export function roadState(r: ServedRoad, work: Work, hours: number, now = Date.now()): RoadState {
  const at = servedAt(r, work)
  if (!at) return 'never'
  return now - new Date(at).getTime() <= hours * 3600e3 ? 'ok' : 'late'
}
export const ROAD_STATE: Record<RoadState, string> = { ok: 'In time', late: 'Longer ago', never: 'Not in the last 7 days' }

export function since(ts?: string, now = Date.now()) {
  if (!ts) return ''
  const m = Math.max(0, Math.round((now - new Date(ts).getTime()) / 60000))
  if (m < 60) return `${m} min`
  if (m < 48 * 60) return `${Math.floor(m / 60)} h ${String(m % 60).padStart(2, '0')} min`
  return `${Math.round(m / 1440)} days`
}
export const ago = (ts?: string, now = Date.now()) => (!ts ? '' : now - new Date(ts).getTime() < 60000 ? 'just now' : `${since(ts, now)} ago`)
export const long = (from: string, to: string) => since(from, new Date(to).getTime())
export const km = (v: number) => (v >= 100 ? String(Math.round(v)) : v.toFixed(1))
export const kg = (v: number) => (v >= 1000 ? `${(v / 1000).toFixed(1)} t` : `${Math.round(v)} kg`)
export const spread = (s: { kg: number; litres: number }) => [s.kg > 0 ? kg(s.kg) : '', s.litres > 0 ? `${Math.round(s.litres)} L` : ''].filter(Boolean).join(', ')
export const clock = (ts: string) => new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
