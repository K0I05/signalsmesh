// Words and small sums for incidents.
import type { Alarm, Incident, IncidentAction, IncidentSeverity, IncidentTime } from './api'

export const KINDS: [string, string][] = [
  ['crash', 'Crash'], ['stopped-vehicle', 'Stopped vehicle'], ['wrong-way', 'Wrong-way driver'], ['debris', 'Debris on the road'], ['fire', 'Fire'],
  ['spill', 'Spill'], ['weather', 'Weather'], ['flooding', 'Flooding'], ['roadwork', 'Road work'], ['event', 'Planned event'], ['other', 'Other'],
]
export const kindName = (k: string) => KINDS.find(([v]) => v === k)?.[1] ?? k.charAt(0).toUpperCase() + k.slice(1).replace(/-/g, ' ')

// Agencies tell them apart by how long lanes will be blocked.
export const SEVERITIES: [IncidentSeverity, string][] = [['minor', 'Minor, up to 30 minutes'], ['intermediate', 'Intermediate, up to 2 hours'], ['major', 'Major, longer than 2 hours']]
export const severityClass = (s: IncidentSeverity) => ({ minor: 'sev-info', intermediate: 'sev-warning', major: 'sev-major' })[s]
export const OUTCOMES: [NonNullable<Incident['outcome']>, string][] = [['resolved', 'Resolved'], ['false-alarm', 'False alarm'], ['duplicate', 'Duplicate of another incident']]

export const TIMES: { key: IncidentTime; at: 'confirmedAt' | 'respondedAt' | 'lanesOpenAt' | 'clearedAt'; name: string }[] = [
  { key: 'confirmed', at: 'confirmedAt', name: 'Confirmed' },
  { key: 'responded', at: 'respondedAt', name: 'Responders on scene' },
  { key: 'lanesOpen', at: 'lanesOpenAt', name: 'All lanes open' },
  { key: 'cleared', at: 'clearedAt', name: 'Scene cleared' },
]

// lasted says how long it took from one time to another, as "1 h 5 min".
export function lasted(from: string, to: string | number) {
  const min = Math.max(0, Math.round((new Date(to).getTime() - new Date(from).getTime()) / 60000))
  if (min < 60) return `${min} min`
  const h = Math.floor(min / 60)
  return h < 48 ? `${h} h${min % 60 ? ` ${min % 60} min` : ''}` : `${Math.floor(h / 24)} days`
}

// fromAlarm guesses the kind of incident from the alarm it is opened from.
export function fromAlarm(a: Pick<Alarm, 'ruleName'>) {
  const name = a.ruleName.toLowerCase()
  const found = ([['wrong-way', /wrong.?way/], ['stopped-vehicle', /stopped/], ['debris', /debris/], ['fire', /fire|smoke/], ['crash', /crash|collision|accident/], ['flooding', /flood|water/], ['weather', /ice|snow|fog|wind/]] as const).find(([, re]) => re.test(name))
  return found?.[0] ?? 'other'
}

// A time for an <input type="datetime-local">, and back.
export function toInput(s: string | number = Date.now()) {
  const d = new Date(s)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
export const fromInput = (s: string) => new Date(s).toISOString()

// How something that was sent is doing, and the look of its pill.
export function stateOf(a: IncidentAction): { text: string; pill: string; problem?: string } {
  const said = (c: IncidentAction['sent']) => c?.error || (c?.result as { error?: string } | null)?.error
  const s = a.sent?.status
  if (a.endedAt) {
    const refused = s === 'failed' && !a.renewals
    const back = a.end && ['failed', 'expired'].includes(a.end.status)
    return {
      text: refused ? 'refused' : back ? 'not taken back' : a.end && ['queued', 'sent'].includes(a.end.status) ? 'being taken back' : !a.endedBy ? 'ended' : a.end ? 'taken back' : 'replaced',
      pill: refused || back ? 'failed' : '',
      problem: refused ? said(a.sent) : back ? said(a.end) || 'The device did not answer in time. Check what it does now.' : undefined,
    }
  }
  if (!a.renewals && (s === 'queued' || s === 'sent')) return { text: 'on its way', pill: 'queued' }
  if (!a.renewals && (s === 'failed' || s === 'expired' || s === 'cancelled'))
    return { text: s === 'failed' ? 'refused' : 'no answer', pill: 'failed', problem: said(a.sent) || 'The device did not answer in time.' }
  if (a.showing === false) return { text: 'shows something else', pill: 'paused', problem: 'Something more urgent may have taken its place.' }
  return { text: a.showing ? 'showing' : a.active ? 'in effect' : 'done', pill: 'done' }
}
