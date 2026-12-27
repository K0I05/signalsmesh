import { SEVERITIES } from './flows/alarm'

// What needs somebody first: not acknowledged, then the worst, then the newest.
const rank = (s: string) => SEVERITIES.indexOf(s as (typeof SEVERITIES)[number])
export const byUrgency = <T extends { severity: string; raisedAt: string; ackedAt?: string | null }>(list: T[]): T[] =>
  [...list].sort((a, b) => Number(!!a.ackedAt) - Number(!!b.ackedAt) || rank(b.severity) - rank(a.severity) || Date.parse(b.raisedAt) - Date.parse(a.raisedAt))

export const SHELF_TIMES: [string, string][] = [
  ['30m', '30 minutes'], ['1h', '1 hour'], ['4h', '4 hours'], ['8h', '8 hours'], ['24h', '1 day'], ['72h', '3 days'], ['168h', '1 week'],
]
