import type { Flood, FloodEvent } from './api'
import { stop } from './road'
import { ago } from './widgets/format'

// Words and colours of places where water may reach a road.

export const FLOOD_NAME = ['Normal', 'High water', 'Road at risk', 'Water on the road']
// On the map, which is light in both themes.
export const FLOOD_COLOR = ['#2e9e5b', '#f2c200', '#e8701a', '#c4252b']
const UNKNOWN = '#829ab1'
export const floodColor = (f: Flood) => (f.setup?.enabled && f.state && !(f.lost && !f.state.level) ? FLOOD_COLOR[f.state.level]! : UNKNOWN)

export const UNITS: Record<string, number> = { m: 1, cm: 0.01, mm: 0.001, ft: 0.3048, in: 0.0254 }
// height is that of the water in metres, for a reading of the sensor.
export const height = (s: { reads?: string; unit?: string; zero?: number }, v: number) => (s.zero ?? 0) + (s.reads === 'distance' ? -v : v) * (UNITS[s.unit ?? 'm'] ?? 1)
export const metres = (v: number) => (Math.abs(v) < 0.995 ? `${Math.round(v * 100) + 0} cm` : `${v.toFixed(2)} m`)
export const time = (at: string | number) => new Date(at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
export const moment = (at: string) => new Date(at).toLocaleString([], { day: 'numeric', month: 'short', year: 'numeric', hour: 'numeric', minute: '2-digit' })
export function minutes(n: number): string {
  if (n < 60) return `${n} min`
  return n % 60 ? `${Math.floor(n / 60)} h ${n % 60} min` : `${n / 60} h`
}

export interface FloodSays { level: 'bad' | 'warn' | 'good' | ''; title: string; text: string }

// says puts the state of a place in a few words.
export function says(f: Flood): FloodSays {
  const s = f.state
  if (!f.setup?.enabled) return { level: '', title: f.problem ? 'Not watched' : 'Switched off', text: f.problem ? stop(f.problem) : '' }
  if (!s) return { level: '', title: f.problem ? 'Not watched' : 'No readings yet', text: f.problem ? stop(f.problem) : '' }
  const where = s.below > 0 ? `The water is ${metres(s.below)} below the road` : `The water stands ${metres(-s.below)} over the edge of the road`
  if (f.lost) return { level: s.level > 1 ? 'bad' : 'warn', title: s.level ? `${FLOOD_NAME[s.level]} when last seen` : 'No readings', text: `The sensor sent nothing since ${ago(s.time)}. ${s.level ? 'Nobody knows whether the water went down. ' : ''}${where.replace('The water is', 'The water was').replace('stands', 'stood')} then.` }
  const goes = s.rise > 0.05 ? `, and rises ${metres(s.rise)} an hour` : s.rise < -0.05 ? `, and falls ${metres(-s.rise)} an hour` : ''
  const when = s.until ? ` At this pace it reaches the road about ${stop(time(s.until))}` : ''
  return { level: (['good', 'warn', 'bad', 'bad'] as const)[s.level]!, title: FLOOD_NAME[s.level]!, text: `${where}${goes}.${when}` }
}

// ahead is how many minutes before the water it was said, if it was.
export const ahead = (e: FloodEvent) => (e.reached && e.warned ? Math.round((Date.parse(e.reached) - Date.parse(e.warned)) / 60_000) : undefined)
