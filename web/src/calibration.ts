import type { Calibration } from './api'

// The words and colours for how the calibration of an instrument stands.
export const CAL_STATE: Record<string, { name: string; mark: string }> = {
  failed: { name: 'Failed', mark: 'bad' },
  overdue: { name: 'Overdue', mark: 'bad' },
  soon: { name: 'Due soon', mark: 'suspect' },
  ok: { name: 'In date', mark: 'good' },
  none: { name: 'No date set', mark: '' },
}
export const CAL_RESULT: Record<Calibration['result'], string> = { passed: 'Passed', adjusted: 'Adjusted', failed: 'Failed' }

// Days have no time zone: 2026-05-01 is that day everywhere.
export const day = (d?: string) =>
  d ? new Date(`${d}T00:00:00Z`).toLocaleDateString(undefined, { timeZone: 'UTC', day: 'numeric', month: 'short', year: 'numeric' }) : ''
export const today = () => {
  const d = new Date()
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 10)
}
// addMonths keeps to the last day of a shorter month.
export function addMonths(d: string, months: number): string {
  const [y, m, n] = d.split('-').map(Number)
  const last = new Date(Date.UTC(y, m + months, 0)).getUTCDate()
  return new Date(Date.UTC(y, m - 1 + months, Math.min(n, last))).toISOString().slice(0, 10)
}
export const errorsOf = (c: Calibration, unit = '') => {
  const show = (v: number) => `${v > 0 ? '+' : ''}${v}${unit ? ` ${unit}` : ''}`
  return [c.foundError !== undefined && `found ${show(c.foundError)} off`, c.leftError !== undefined && `left ${show(c.leftError)} off`].filter(Boolean).join(', ')
}
