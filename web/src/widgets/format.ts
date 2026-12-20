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

export const ago = (ts?: string) => {
  if (!ts) return ''
  const s = Math.round((Date.now() - new Date(ts).getTime()) / 1000)
  if (s < 60) return `${Math.max(s, 0)}s ago`
  if (s < 3600) return `${Math.round(s / 60)}m ago`
  if (s < 86400) return `${Math.round(s / 3600)}h ago`
  return new Date(ts).toLocaleDateString()
}

// Range text (30m, 24h, 7d) to milliseconds.
export function rangeMs(r: string): number {
  const n = parseInt(r, 10)
  const unit = r.slice(-1)
  return n * (unit === 'm' ? 60e3 : unit === 'h' ? 3600e3 : 86400e3)
}

// A bucket size giving about 200 points over the range.
export function bucketFor(ms: number): string {
  const steps = [10, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 14400, 43200, 86400]
  const want = ms / 1000 / 200
  const s = steps.find((x) => x >= want) ?? 86400
  return `${s}s`
}

export const PALETTE = ['#2680c2', '#e12d39', '#27ab83', '#f0b429', '#8662c7', '#3ebd93', '#d64545', '#0b69a3', '#9e7c0c', '#5a6a7a']
