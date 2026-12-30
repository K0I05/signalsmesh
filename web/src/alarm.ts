import { SEVERITIES } from './flows/alarm'

// What needs somebody first: not acknowledged, then the worst, then the newest.
const rank = (s: string) => SEVERITIES.indexOf(s as (typeof SEVERITIES)[number])
export const byUrgency = <T extends { severity: string; raisedAt: string; ackedAt?: string | null }>(list: T[]): T[] =>
  [...list].sort((a, b) => Number(!!a.ackedAt) - Number(!!b.ackedAt) || rank(b.severity) - rank(a.severity) || Date.parse(b.raisedAt) - Date.parse(a.raisedAt))

// byCause puts alarms that another one explains right below that one. None is
// left out, and a group stands where its most urgent alarm would.
export function byCause<T extends { id: string; cause?: { id: string } }>(list: T[]): T[] {
  const here = new Set(list.map((a) => a.id))
  const head = (a: T) => (a.cause && here.has(a.cause.id) ? a.cause.id : a.id)
  const groups = new Map<string, T[]>()
  for (const a of list) groups.set(head(a), [...(groups.get(head(a)) ?? []), a])
  return [...groups].flatMap(([id, g]) => [...g.filter((a) => a.id === id), ...g.filter((a) => a.id !== id)])
}

export const SHELF_TIMES: [string, string][] = [
  ['30m', '30 minutes'], ['1h', '1 hour'], ['4h', '4 hours'], ['8h', '8 hours'], ['24h', '1 day'], ['72h', '3 days'], ['168h', '1 week'],
]
