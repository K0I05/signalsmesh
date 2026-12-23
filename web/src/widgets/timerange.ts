// Time ranges: rolling (24h, 7d), calendar (today, last-week) and fixed
// dates, worked out in a chosen time zone.

export interface TimeWindow {
  key: string // the range it came from
  from: number
  to: number
  live: boolean // follows the clock; false for fixed dates and past periods
}

export const ROLLING = ['1h', '6h', '24h', '7d', '30d', '90d']
export const CALENDAR: Record<string, string> = {
  today: 'Today',
  yesterday: 'Yesterday',
  'this-week': 'This week',
  'last-week': 'Last week',
  'this-month': 'This month',
  'last-month': 'Last month',
  'this-year': 'This year',
}
const FIXED = /^(\d{10,14})-(\d{10,14})$/ // a zoomed or picked range, as Unix milliseconds

export const fixedRange = (from: number, to: number) => `${Math.round(from)}-${Math.round(to)}`
export const isFixed = (r: string) => FIXED.test(r)
export const isRange = (r: string) => {
  const m = FIXED.exec(r)
  return m ? Number(m[1]) < Number(m[2]) : r in CALENDAR || /^[1-9]\d{0,3}(m|h|d)$/.test(r)
}

export const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

const formats = new Map<string, Intl.DateTimeFormat>()
interface Wall {
  y: number
  m: number // 1 to 12
  d: number
  h: number
  mi: number
  s: number
}
// The wall clock in tz at an instant.
export function wall(ts: number, tz: string): Wall {
  let f = formats.get(tz)
  if (!f) {
    f = new Intl.DateTimeFormat('en-US', {
      timeZone: tz, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric',
    })
    formats.set(tz, f)
  }
  const p: Record<string, number> = {}
  for (const x of f.formatToParts(ts)) p[x.type] = Number(x.value)
  return { y: p.year!, m: p.month!, d: p.day!, h: p.hour!, mi: p.minute!, s: p.second! }
}
const offset = (ts: number, tz: string) => {
  const w = wall(ts, tz)
  return Date.UTC(w.y, w.m - 1, w.d, w.h, w.mi, w.s) - Math.floor(ts / 1000) * 1000
}
// The instant a wall clock time happens in tz. Out-of-range parts carry
// over, so day 0 is the last day of the month before.
export function instant(tz: string, y: number, m: number, d: number, h = 0, mi = 0): number {
  const guess = Date.UTC(y, m - 1, d, h, mi)
  const first = guess - offset(guess, tz)
  return guess - offset(first, tz)
}

export function startOfDay(ts: number, tz: string, days = 0): number {
  const w = wall(ts, tz)
  return instant(tz, w.y, w.m, w.d + days)
}

export const resolveRange = (r: string, tz: string, now = Date.now()): TimeWindow => ({ key: r, ...bounds(r, tz, now) })

function bounds(r: string, tz: string, now: number): Omit<TimeWindow, 'key'> {
  const fixed = FIXED.exec(r)
  if (fixed) return { from: Number(fixed[1]), to: Number(fixed[2]), live: false }
  const w = wall(now, tz)
  const monday = (new Date(Date.UTC(w.y, w.m - 1, w.d)).getUTCDay() + 6) % 7 // days since Monday
  const day = (d: number) => instant(tz, w.y, w.m, d)
  switch (r) {
    case 'today':
      return { from: day(w.d), to: now, live: true }
    case 'yesterday':
      return { from: day(w.d - 1), to: day(w.d), live: false }
    case 'this-week':
      return { from: day(w.d - monday), to: now, live: true }
    case 'last-week':
      return { from: day(w.d - monday - 7), to: day(w.d - monday), live: false }
    case 'this-month':
      return { from: day(1), to: now, live: true }
    case 'last-month':
      return { from: instant(tz, w.y, w.m - 1, 1), to: day(1), live: false }
    case 'this-year':
      return { from: instant(tz, w.y, 1, 1), to: now, live: true }
  }
  const n = parseInt(r, 10) || 24
  const unit = r.slice(-1)
  return { from: now - n * (unit === 'm' ? 60e3 : unit === 'd' ? 86400e3 : 3600e3), to: now, live: true }
}

export type Compare = '' | 'previous' | 'day' | 'week' | 'month' | 'year'
export const COMPARE: Record<Compare, string> = {
  '': 'Nothing',
  previous: 'The period before',
  day: 'The day before',
  week: 'A week earlier',
  month: 'A month earlier',
  year: 'A year earlier',
}

// How far back the compared period starts, in ms. Days, weeks, months and
// years go by the calendar, so 9:00 is compared with 9:00.
export function compareShift(w: TimeWindow, c: Compare, tz: string): number {
  if (c === '') return 0
  if (c === 'previous') return w.to - w.from
  const a = wall(w.from, tz)
  const back = { day: [0, 0, 1], week: [0, 0, 7], month: [0, 1, 0], year: [1, 0, 0] }[c] as [number, number, number]
  const y = a.y - back[0]
  const m = a.m - back[1]
  // 31 March a month earlier is the last day of February, not 3 March.
  const last = new Date(Date.UTC(y, m, 0)).getUTCDate()
  const d = back[2] ? a.d - back[2] : Math.min(a.d, last)
  const whole = instant(tz, a.y, a.m, a.d, a.h, a.mi)
  return whole - instant(tz, y, m, d, a.h, a.mi)
}

const STEPS = [1, 5, 10, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 14400, 21600, 43200, 86400, 604800]

// A bucket size in seconds giving at most about `points` over the window.
export const autoBucket = (ms: number, points: number) => STEPS.find((s) => s >= ms / 1000 / points) ?? 604800

export function bucketSeconds(text: string | undefined, ms: number, points: number): number {
  const m = /^(\d+)(s|m|h)$/.exec(text ?? '')
  const s = m ? Number(m[1]) * { s: 1, m: 60, h: 3600 }[m[2] as 's' | 'm' | 'h'] : 0
  // Fall back when a fixed size would draw far too many points.
  return s && ms / 1000 / s <= 2000 ? s : autoBucket(ms, points)
}

// The start of the bucket ts falls in, as the server cuts them.
export function bucketStart(ts: number, seconds: number, tz: string): number {
  const day = startOfDay(ts, tz)
  if (seconds < 86400) return day + Math.floor((ts - day) / (seconds * 1000)) * seconds * 1000
  if (seconds !== 604800) return day
  const w = wall(ts, tz)
  return instant(tz, w.y, w.m, w.d - ((new Date(Date.UTC(w.y, w.m - 1, w.d)).getUTCDay() + 6) % 7))
}

export const fmtTime = (ts: number, tz: string, o: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat(undefined, { timeZone: tz, ...o }).format(ts)

// Axis marks on round local times, at most `max` of them.
export function timeTicks(w: TimeWindow, tz: string, max: number): { t: number; label: string }[] {
  const span = w.to - w.from
  const H = 3600e3
  const step = [1e3, 5e3, 15e3, 30e3, 60e3, 300e3, 600e3, 900e3, 1800e3, H, 2 * H, 3 * H, 6 * H, 12 * H].find((s) => span / s <= max)
  const out: { t: number; label: string }[] = []
  if (step) {
    const day = startOfDay(w.from, tz)
    for (let t = day + Math.ceil((w.from - day) / step) * step; t <= w.to; t += step) {
      const c = wall(t, tz)
      const label =
        c.h === 0 && c.mi === 0 && c.s === 0
          ? fmtTime(t, tz, { month: 'short', day: 'numeric' })
          : fmtTime(t, tz, { hour: '2-digit', minute: '2-digit', ...(step < 60e3 ? { second: '2-digit' } : {}) })
      out.push({ t, label })
    }
    return out
  }
  const days = [1, 2, 7, 14, 30, 61, 91, 182, 365].find((d) => span / (d * 86400e3) <= max) ?? 730
  const a = wall(w.from, tz)
  for (let i = 0; i < 400; i++) {
    const t = days >= 30 ? instant(tz, a.y, a.m + i * Math.round(days / 30.4), 1) : instant(tz, a.y, a.m, a.d + i * days)
    if (t > w.to) break
    if (t >= w.from) out.push({ t, label: fmtTime(t, tz, days >= 365 ? { year: 'numeric' } : days >= 30 ? { month: 'short', year: 'numeric' } : { month: 'short', day: 'numeric' }) })
  }
  return out
}

// "2026-12-24T09:30" from a date field, read in tz; NaN if incomplete.
export function parseLocal(text: string, tz: string): number {
  const m = /^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d)/.exec(text)
  return m ? instant(tz, +m[1]!, +m[2]!, +m[3]!, +m[4]!, +m[5]!) : NaN
}
export function toLocal(ts: number, tz: string): string {
  const w = wall(ts, tz)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${w.y}-${p(w.m)}-${p(w.d)}T${p(w.h)}:${p(w.mi)}`
}
