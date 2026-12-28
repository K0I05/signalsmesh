import type { QualityLimits, Point } from './api'
import { shortDuration } from './flows/spec'

// The words for what the quality checks say.
export type Mark = 'good' | 'suspect' | 'bad'
export const MARK: Record<Mark, string> = { good: 'Good', suspect: 'Suspect', bad: 'Bad' }

const WHY: Record<string, string> = {
  range: 'Not a possible value',
  usual: 'Unusual for the time of year',
  jump: 'Changed too fast',
  stuck: 'Has not moved for too long',
  neighbours: 'Far from what the stations around it measure',
  operator: 'Taken out of use by a person',
  derived: 'Worked out from readings that are not good',
  input: 'Worked out from a reading that is suspect',
}
// A check that is not one of the above has the name of its rule.
export const why = (checks?: string[]) => (checks ?? []).map((c) => WHY[c] ?? c).join('. ')
export const doubt = (p?: Point): Mark | undefined => (p?.mark === 'bad' || p?.mark === 'suspect' ? p.mark : undefined)
export const doubtful = (p?: Point) => (doubt(p) ? `${MARK[doubt(p)!]}: ${why(p!.checks) || 'see the Quality tab of the device'}` : '')

const between = (lo: number | undefined, hi: number | undefined, u: string) =>
  lo !== undefined && hi !== undefined ? `${lo} to ${hi}${u}` : lo !== undefined ? `${lo}${u} or more` : `${hi}${u} or less`
// limitsInWords says what a stream has to keep to, one line for each check.
export function limitsInWords(l: QualityLimits | undefined, unit = ''): string[] {
  if (!l) return []
  if (l.off) return ['Not checked.']
  const u = unit ? ` ${unit}` : ''
  const months = (ms: number[]) => ms.map((m) => new Date(2001, m - 1, 1).toLocaleString(undefined, { month: 'short' })).join(', ')
  return [
    ...(l.min !== undefined || l.max !== undefined ? [`Possible: ${between(l.min, l.max, u)}. Anything else is bad.`] : []),
    ...(l.usual ?? []).map((x) => `Usual in ${months(x.months)}: ${between(x.min, x.max, u)}.`),
    ...(l.jump?.length ? [`Changes by at most ${l.jump.map((j) => `${j.by}${u} in ${shortDuration(j.in)}`).join(', ')}.`] : []),
    ...(l.stuck
      ? [`Moves${l.stuck.by ? ` by at least ${l.stuck.by}${u}` : ''} within ${shortDuration(l.stuck.for)}` +
          (l.stuck.while ? ` while ${l.stuck.while.stream} is above ${l.stuck.while.above}` : '') +
          (l.stuck.except ? `, except at ${between(l.stuck.except.min, l.stuck.except.max, u)}` : '') + '.']
      : []),
    ...(l.near !== undefined ? [`Within ${l.near}${u} of the stations around it.`] : []),
  ]
}

// share says how many of the readings were good, rounded down so that 100 %
// means all.
export const share = (s?: { readings: number; suspect: number; bad: number }) => {
  if (!s?.readings) return '–'
  return `${Math.floor((1000 * (s.readings - s.suspect - s.bad)) / s.readings) / 10} %`
}
