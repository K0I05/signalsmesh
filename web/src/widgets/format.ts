import type { Widget } from '../api'

export function fmt(v: unknown, w: Widget): string {
  if (v === undefined || v === null) return '–'
  if (typeof v === 'number') {
    const d = w.options?.decimals
    const s = d === undefined ? String(Math.round(v * 100) / 100) : v.toFixed(d)
    return w.options?.unit ? `${s} ${w.options.unit}` : s
  }
  if (typeof v === 'boolean') return v ? 'on' : 'off'
  return typeof v === 'string' ? v : JSON.stringify(v)
}

// ago says how long ago something was, or how long before a past moment.
export const ago = (ts?: string, moment?: string | number | null) => {
  if (!ts) return ''
  const s = Math.round(((moment ? new Date(moment).getTime() : Date.now()) - new Date(ts).getTime()) / 1000)
  const word = moment ? 'before' : 'ago'
  if (s < 60) return `${Math.max(s, 0)}s ${word}`
  if (s < 3600) return `${Math.round(s / 60)}m ${word}`
  if (s < 86400) return `${Math.round(s / 3600)}h ${word}`
  return new Date(ts).toLocaleDateString()
}

// Series colours, checked in this order for colour-blind readers and to stand
// out on both the light and the dark theme. After
// eight, colours repeat with a dashed line, so two series never look alike.
export const PALETTE = ['#257de0', '#f47230', '#00b894', '#f2a600', '#ee7fac', '#008a17', '#7a5cf0', '#ec4647']
export const colorOf = (i: number) => PALETTE[i % PALETTE.length]!
export const dashOf = (i: number) => (i < PALETTE.length ? undefined : i < 2 * PALETTE.length ? '7 3' : '2 3')

// Round axis marks covering lo to hi.
export function niceTicks(lo: number, hi: number, count: number): number[] {
  const raw = (hi - lo) / Math.max(1, count)
  const mag = 10 ** Math.floor(Math.log10(raw))
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw * 0.999) ?? raw
  const out: number[] = []
  for (let i = Math.ceil(lo / step - 1e-9); i * step <= hi + step * 1e-9; i++) out.push(Number((i * step).toPrecision(12)))
  return out
}
export const fmtAxis = (v: number) =>
  Math.abs(v) >= 10000 ? new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 2 }).format(v) : String(Number(v.toPrecision(6)))

export const toNumber = (v: unknown): number | null => {
  if (typeof v === 'boolean') return v ? 1 : 0
  const n = typeof v === 'number' ? v : typeof v === 'string' && v.trim() ? Number(v) : NaN
  return Number.isFinite(n) ? n : null
}
// How long something lasted: 45 s, 12 min, 3 h 20 min, 2 d 4 h.
export function lasted(seconds: number): string {
  if (seconds < 60) return `${Math.round(seconds)} s`
  const min = Math.round(seconds / 60)
  if (min < 60) return `${min} min`
  if (min < 1440) return `${Math.floor(min / 60)} h${min % 60 ? ` ${min % 60} min` : ''}`
  const h = Math.round(min / 60)
  return `${Math.floor(h / 24)} d${h % 24 ? ` ${h % 24} h` : ''}`
}
export const percent = (part: number, whole: number) => {
  const p = whole ? (part / whole) * 100 : 0
  return p > 0 && p < 1 ? '<1 %' : p > 99 && p < 100 ? '>99 %' : `${Math.round(p)} %`
}
export const readingName = (s: string) => s.replace(/^attr:/, '')
/** What a tile calls a reading. */
export const namedIn = (w: Widget, s: string) => w.options?.names?.[s] || readingName(s)
