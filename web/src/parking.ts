import type { Parking, ParkingUsual } from './api'
import { DAYS, spelled } from './building'
import { stop } from './road'
import { lasted } from './widgets/format'

// Words and colours of places to park.

export const PARK_NAME = ['Free spaces', 'Almost full', 'Full']
// On the map, which is light in both themes.
export const PARK_COLOR = ['#2e9e5b', '#b86e00', '#c4252b']
const UNKNOWN = '#61788f'
const now = (p: Parking) => (p.setup?.enabled ? p.state : undefined)
export const parkColor = (p: Parking) => (now(p) ? PARK_COLOR[p.state!.level]! : UNKNOWN)

export const COUNTS = {
  spaces: 'a sensor in each space', gates: 'counters at the ways in and out',
  taken: 'something that sends how many are taken', free: 'something that sends how many are free',
}
export const KINDS: Record<string, string> = { accessible: 'Accessible', charging: 'Charging', loading: 'Loading' }
export const kindName = (k: string) => KINDS[k] ?? k

const count = (n: number, one: string, many: string) => `${n.toLocaleString()} ${n === 1 ? one : many}`

export interface ParkSays { level: 'bad' | 'warn' | 'good' | ''; title: string; text: string }

// says puts the state of a place in a few words.
export function says(p: Parking): ParkSays {
  const s = now(p)
  if (!s) return { level: '', title: p.setup && !p.setup.enabled ? 'Switched off' : p.problem ? 'Not counted' : 'No readings yet', text: p.problem ? stop(p.problem) : '' }
  const text = [`${s.free.toLocaleString()} of ${count(s.known, 'space', 'spaces')} ${s.free === 1 ? 'is' : 'are'} free.`]
  if (s.level === 2) text.push(`Full for ${lasted(Math.max(60, (Date.now() - Date.parse(s.since)) / 1000))}.`)
  if (s.over) text.push(`${count(s.over, 'car stays', 'cars stay')} longer than allowed.`)
  if (s.silent) text.push(`${count(s.silent, 'sensor is', 'sensors are')} silent.`)
  return { level: (['good', 'warn', 'bad'] as const)[s.level]!, title: PARK_NAME[s.level]!, text: text.join(' ') }
}

// free is whether somebody can be sent there.
export const hasRoom = (p: Parking) => !!now(p) && p.state!.level === 0

const hour = (h: number) => `${String(h).padStart(2, '0')}:00`
const dayNames = (l: number[]) => (l.length === 7 ? 'every day' : l.length > 2 && l.at(-1)! - l[0]! === l.length - 1 ? `${DAYS[l[0]!]} to ${DAYS[l.at(-1)!]}` : `on ${spelled(l.map((d) => `${DAYS[d]}s`))}`)

// usually says when a place is full in most weeks, and how full it gets.
export function usually(week: (ParkingUsual | null)[][]): string {
  const cells = week.flatMap((day, d) => (day ?? []).map((c, h) => ({ c, d, h }))).filter((x): x is { c: ParkingUsual; d: number; h: number } => !!x.c)
  if (!cells.length) return ''
  const spans = new Map<string, number[]>()
  week.forEach((day, d) => {
    let from = -1
    for (let h = 0; h <= 24; h++) {
      const full = (day?.[h]?.full ?? 0) >= 50
      if (full && from < 0) from = h
      if (!full && from >= 0) {
        const key = `${hour(from)} to ${hour(h)}`
        spans.set(key, [...(spans.get(key) ?? []), d])
        from = -1
      }
    }
  })
  if (spans.size) return `Usually full ${[...spans].slice(0, 4).map(([k, d]) => `${dayNames(d)} from ${k}`).join('; ')}.`
  const top = cells.reduce((a, b) => (b.c.used > a.c.used ? b : a))
  return `Usually never full. The busiest hour is ${DAYS[top.d]} at ${hour(top.h)}, with ${Math.round(top.c.used)} % taken.`
}

// away is the distance in metres.
export function away(a: [number, number], b: [number, number]): number {
  const r = Math.PI / 180
  const h = Math.sin(((b[0] - a[0]) * r) / 2) ** 2 + Math.cos(a[0] * r) * Math.cos(b[0] * r) * Math.sin(((b[1] - a[1]) * r) / 2) ** 2
  return 12_742_000 * Math.asin(Math.sqrt(h))
}
export const far = (m: number) => (m < 1000 ? `${Math.round(m / 10) * 10} m` : `${(m / 1000).toFixed(1)} km`)
