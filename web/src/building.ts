import type { Building, BuildingFinding, BuildingMeter, BuildingReport, BuildingSettings, Device, RoomNow } from './api'
import { stop, upper } from './road'
import { instant, wall } from './widgets/timerange'

// Words and numbers about buildings. All times are those of the building.

export const KIND: Record<string, string> = { ventilation: 'Ventilation', heating: 'Heating', cooling: 'Cooling', lighting: 'Lighting', other: 'Other equipment' }
export const DAYS = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday']

export const amount = (v: number) => new Intl.NumberFormat(undefined, { maximumFractionDigits: v < 10 ? 1 : 0 }).format(v)
export const kwh = (v: number) => `${amount(v)} kWh`
export function money(v: number, currency = 'CAD') {
  try {
    return new Intl.NumberFormat(undefined, { style: 'currency', currency, currencyDisplay: 'narrowSymbol', maximumFractionDigits: v < 10 ? 2 : 0 }).format(v)
  } catch {
    return `${amount(v)} ${currency}` // not a currency that the browser knows
  }
}
// carbon is in kg of CO₂ equivalent, or tonnes.
export const carbon = (kg: number) => (kg < 1000 ? `${amount(kg)} kg` : `${(kg / 1000).toFixed(1)} t`)
export const spelled = (list: string[]) => (list.length < 2 ? (list[0] ?? '') : `${list.slice(0, -1).join(', ')} and ${list.at(-1)}`)

export const clock = (t: string, tz: string) => {
  const w = wall(Date.parse(t), tz)
  return `${String(w.h).padStart(2, '0')}:${String(w.mi).padStart(2, '0')}`
}
const date = (t: string, tz: string, o: Intl.DateTimeFormatOptions) => new Date(t).toLocaleDateString(undefined, { ...o, timeZone: tz })
// moment is a time as short as it can be: only the clock on the same day.
export function moment(t: string, tz: string, now = Date.now()) {
  const [a, b] = [wall(Date.parse(t), tz), wall(now, tz)]
  if (a.y === b.y && a.m === b.m && a.d === b.d) return clock(t, tz)
  const near = Math.abs(Date.parse(t) - now) < 6 * 864e5
  return `${date(t, tz, near ? { weekday: 'long' } : { month: 'short', day: 'numeric' })} ${clock(t, tz)}`
}
// day writes 2026-12-24 as people do.
export const dayName = (d: string, o: Intl.DateTimeFormatOptions = { weekday: 'short', month: 'short', day: 'numeric' }) => new Date(`${d}T12:00:00Z`).toLocaleDateString(undefined, { ...o, timeZone: 'UTC' })
// startOf is when a day of the building begins.
export const startOf = (d: string, tz: string) => {
  const [y, m, n] = d.split('-').map(Number)
  return instant(tz, y!, m!, n!)
}

const onDays = (days: number[]) => {
  const l = [...days].sort((a, b) => a - b)
  if (l.length === 7) return 'every day'
  if (l.length > 2 && l.at(-1)! - l[0]! === l.length - 1) return `from ${DAYS[l[0]! - 1]} to ${DAYS[l.at(-1)! - 1]}`
  return `on ${spelled(l.map((d) => `${DAYS[d - 1]}s`))}`
}
const between = (f: BuildingFinding) => (f.from === '00:00' && f.to === '24:00' ? ', day and night' : f.from && f.to ? `, from about ${f.from} to ${f.to}` : '')

// finds says what is wrong with the schedule of a piece of equipment.
export function finds(f: BuildingFinding, s: BuildingSettings): string {
  switch (f.kind) {
    case 'always': return 'It hardly ever stops, also at night when the building is closed.'
    case 'closed': return `It runs ${onDays(f.days ?? [])}${between(f)}, although the building is closed then.`
    case 'holidays': return `It ran on ${f.times} of ${f.of} ${f.of === 1 ? 'holiday or special day' : 'holidays and special days'} on which the building was closed. Its schedule does not know them.`
    case 'early': return `It starts at about ${f.from} ${onDays(f.days ?? [])}, more than ${s.before} minutes before the building opens.`
    case 'late': return `It stops at about ${f.to} ${onDays(f.days ?? [])}, more than ${s.after} minutes after the building closes.`
  }
}

export interface Says { level: 'bad' | 'warn' | 'good' | ''; title: string; text: string }

// says is what a list tells about a building now.
export function says(b: Building): Says {
  const tz = b.setup?.tz ?? 'UTC'
  if (b.setup && !b.setup.enabled) return { level: '', title: 'Switched off', text: 'Nothing is worked out for it.' }
  const next = b.next ? ` ${b.open ? 'until' : 'until it opens'} ${b.open ? '' : 'at '}${moment(b.next, tz)}`.replace('  ', ' ') : ''
  if (b.running.length) {
    const cost = b.runningCost.reduce<number>((a, c) => a + (c ?? 0), 0)
    const first = b.running[0]!
    return {
      level: first.hours >= 2 ? 'bad' : 'warn', title: 'Closed, but equipment runs',
      text: stop(`${spelled(b.running.map((r) => r.name))}, since ${first.longer ? 'before ' : ''}${moment(first.start, tz)}${cost >= 0.01 ? `, for about ${money(cost, b.setup?.currency)} so far` : ''}`),
    }
  }
  return { level: b.problem ? 'warn' : 'good', title: b.open ? 'Open' : 'Closed', text: b.problem ?? (b.next ? stop(upper(next.trim())) : 'Its hours do not change in the next two weeks.') }
}

// verdict sums one building up.
export function verdict(r: BuildingReport): Says {
  const now = says(r)
  if (!r.setup?.enabled || !r.setup) return now
  const wrong = r.equipment.filter((e) => e.findings.length)
  if (!wrong.length) {
    if (!r.setup.equipment?.length) return { level: '', title: r.open ? 'Open' : 'Closed', text: 'Add its equipment in the settings, and this page says what runs although it is closed.' }
    if (!r.equipment.some((e) => e.week.some((d) => d.some((c) => c)))) return { level: '', title: r.open ? 'Open' : 'Closed', text: r.pending ? 'Its past is being worked out.' : 'There are no readings of its equipment yet.' }
    return r.running.length ? now : { level: 'good', title: 'Its equipment keeps to the opening hours', text: 'In the last four weeks nothing ran again and again while the building was closed.' }
  }
  const lost = wrong.reduce((a, e) => a + e.lost, 0)
  const cost = wrong.every((e) => e.lostCost !== undefined || !e.lost) ? wrong.reduce((a, e) => a + (e.lostCost ?? 0), 0) : undefined
  const since = wrong.map((e) => e.since).filter((d): d is string => !!d).sort()[0]
  const first = wrong.some((e) => e.since === since && e.sinceFirst)
  const parts = [
    `${spelled(wrong.map((e) => e.name))} ${wrong.length === 1 ? 'does' : 'do'} not keep to the opening hours`,
    since ? (first ? ', for as long as there are readings' : `, since ${dayName(since, { weekday: 'long', month: 'long', day: 'numeric' })}`) : '',
    '.', lost > 0 ? ` In the last four weeks that took ${kwh(lost)}${cost === undefined ? '' : `, about ${money(cost, r.setup.currency)}`}.` : '',
  ]
  return { level: 'bad', title: 'Equipment runs while the building is closed', text: parts.join('') }
}

// against compares with what is usual, in percent.
export const against = (b: Building) => (b.change && b.change.usual > 0 ? (b.change.used / b.change.usual - 1) * 100 : undefined)
export const signed = (p: number) => {
  const n = Math.round(p)
  return `${n > 0 ? '+' : n < 0 ? '−' : ''}${Math.abs(n)} %`
}

// openIn says which hours of the usual week the building is open for the most
// part, Monday first.
export function openWeek(s: BuildingSettings): boolean[][] {
  const out = Array.from({ length: 7 }, () => Array<number>(24).fill(0))
  const min = (t: string) => Number(t.slice(0, 2)) * 60 + Number(t.slice(3))
  for (const h of s.hours ?? []) {
    const from = min(h.from)
    const to = min(h.to) + (min(h.to) <= from ? 1440 : 0)
    for (const d of h.days) for (let m = from; m < to; m++) out[(d - 1 + Math.floor(m / 1440)) % 7]![Math.floor((m % 1440) / 60)]!++
  }
  return out.map((d) => d.map((m) => m >= 30))
}

// A room is judged only while the building is in use: nobody minds a cold
// office at night.
export const COOL = 20
export const WARM = 25
// STUFFY is the carbon dioxide, ppm, above which a room needs fresh air.
export const STUFFY = 1000
export const stuffy = (r: RoomNow) => r.co2 !== undefined && r.co2 > (r.airMax ?? STUFFY)
export type Comfort = 'cold' | 'good' | 'warm' | 'rest' | 'none'
export function comfort(r: RoomNow, inUse: boolean): Comfort {
  if (r.temperature === undefined || r.old) return 'none'
  if (!inUse) return 'rest'
  return r.temperature < (r.low ?? COOL) ? 'cold' : r.temperature > (r.high ?? WARM) ? 'warm' : 'good'
}
export const COMFORT: Record<Comfort, string> = { cold: 'Too cold', good: 'Comfortable', warm: 'Too warm', rest: 'Not in use', none: 'No reading' }

// middle is a point inside a room where its name goes: the middle of the
// widest gap between its walls, halfway down.
export function middle(corners: [number, number][]): [number, number] {
  const ys = corners.map((c) => c[1])
  const y = (Math.min(...ys) + Math.max(...ys)) / 2 + 1e-6
  const cuts: number[] = []
  corners.forEach(([x0, y0], i) => {
    const [x1, y1] = corners[(i + 1) % corners.length]!
    if (y0 > y !== y1 > y) cuts.push(x0 + ((y - y0) / (y1 - y0)) * (x1 - x0))
  })
  cuts.sort((a, b) => a - b)
  let best: [number, number] = [corners.reduce((a, c) => a + c[0], 0) / corners.length, y]
  let wide = 0
  for (let i = 0; i + 1 < cuts.length; i += 2) if (cuts[i + 1]! - cuts[i]! > wide) (wide = cuts[i + 1]! - cuts[i]!), (best = [(cuts[i]! + cuts[i + 1]!) / 2, y])
  return best
}

// drawing turns a picture of any kind that the browser can show into a PNG,
// or a JPEG where that would be too large to keep.
export async function drawing(file: Blob): Promise<Blob> {
  const url = URL.createObjectURL(file)
  try {
    const img = new Image()
    img.src = url
    await img.decode().catch(() => {
      throw new Error('This file is not a picture that the browser can show. Save a PDF or CAD drawing as SVG, PNG or JPEG first.')
    })
    const w = img.naturalWidth || 1600
    const h = img.naturalHeight || 1000
    // A drawing made of lines is sharp at any size.
    const by = file.type.includes('svg') ? 2400 / Math.max(w, h) : Math.min(1, 3000 / Math.max(w, h))
    const canvas = Object.assign(document.createElement('canvas'), { width: Math.max(1, Math.round(w * by)), height: Math.max(1, Math.round(h * by)) })
    const c = canvas.getContext('2d')!
    c.fillStyle = '#fff'
    c.fillRect(0, 0, canvas.width, canvas.height)
    c.drawImage(img, 0, 0, canvas.width, canvas.height)
    const as = (type: string) => new Promise<Blob>((ok, no) => canvas.toBlob((b) => (b ? ok(b) : no(new Error('The picture could not be read.'))), type, 0.85))
    const png = await as('image/png')
    return png.size <= 4 << 20 ? png : as('image/jpeg')
  } finally {
    URL.revokeObjectURL(url)
  }
}

// saveCsv hands a file to the browser that spreadsheets read as UTF-8.
export function saveCsv(text: string, name: string) {
  const url = URL.createObjectURL(new Blob(['\ufeff', text], { type: 'text/csv;charset=utf-8' }))
  Object.assign(document.createElement('a'), { href: url, download: name }).click()
  setTimeout(() => URL.revokeObjectURL(url), 10000)
}

export const FOOT = 0.09290304 // m² in ft²

// A line of a form about a meter.
export interface MeterRow extends BuildingMeter { key: number; now: boolean }
let row = 0
export const meterRow = (m?: BuildingMeter): MeterRow => ({ device: m?.device ?? '', stream: m?.stream ?? '', fuel: m?.fuel ?? 'electricity', unit: m?.unit ?? 'kWh', now: m?.now ?? false, key: ++row })
export const metersOf = (rows: MeterRow[]): BuildingMeter[] => rows.map((x) => ({ device: x.device, stream: x.stream.trim(), fuel: x.fuel, unit: x.unit, now: x.now || undefined }))

// inBuilding sorts devices for a list: those that a building contains first.
export function inBuilding(devices: Device[], inside: Set<string>) {
  const mine = devices.filter((d) => inside.has(d.id))
  return mine.length ? [{ name: 'In this building', list: mine }, { name: 'Other devices', list: devices.filter((d) => !inside.has(d.id)) }] : [{ name: 'Devices', list: devices }]
}

// pickStream is the first stream that looks like what is meant.
export function pickStream(all: string[], like: RegExp[]) {
  for (const r of like) {
    const hit = all.find((x) => r.test(x))
    if (hit) return hit
  }
  return ''
}
