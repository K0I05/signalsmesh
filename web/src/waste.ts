import type { WasteArea, WasteBin } from './api'
import { stop } from './road'

// Words and colours of waste bins.

export const BRIM = 95 // % full, from where a bin may run over
export const BIN_COLOR = { room: '#2e9e5b', due: '#b86e00', brim: '#c4252b', none: '#61788f' }
export const binColor = (b: WasteBin, limit = 80) => (!b.known ? BIN_COLOR.none : b.fill >= BRIM ? BIN_COLOR.brim : b.fill >= limit ? BIN_COLOR.due : BIN_COLOR.room)

const bins = (n: number) => `${n.toLocaleString()} ${n === 1 ? 'bin' : 'bins'}`
export const kilometres = (m: number) => `${(m / 1000).toFixed(m < 9950 ? 1 : 0)} km`

export interface WasteSays { level: 'bad' | 'warn' | 'good' | ''; title: string; text: string }
export function says(a: WasteArea): WasteSays {
  const s = a.setup?.enabled ? a.state : undefined
  if (!s) return { level: '', title: a.setup && !a.setup.enabled ? 'Switched off' : a.problem ? 'Not watched' : 'No readings yet', text: a.problem ? stop(a.problem) : '' }
  const text = s.full ? [`${s.due.toLocaleString()} of ${bins(s.bins)} ${s.due === 1 ? 'is' : 'are'} at ${a.setup!.limit} % or more.`] : []
  if (s.silent) text.push(`Nothing is known of ${bins(s.silent)}.`)
  const title = s.full ? `${bins(s.full)} ${s.full === 1 ? 'is' : 'are'} full to the brim` : s.due ? `${bins(s.due)} ${s.due === 1 ? 'needs' : 'need'} to be emptied` : 'No bin needs to be emptied now'
  return { level: s.full ? 'bad' : s.due ? 'warn' : 'good', title, text: text.join(' ') }
}

// when names the time at which a bin is at the limit, as far as anybody can say.
export function when(b: WasteBin, s?: { limit?: number }): string {
  if (!b.known) return ''
  if (b.fill >= (s?.limit ?? 80)) return 'now'
  if (!b.due) return b.pace === undefined ? 'not known yet' : 'not for a long time'
  const t = Date.parse(b.due), days = (t - Date.now()) / 864e5
  if (days <= 0) return 'about now'
  if (days < 7) return new Date(t).toLocaleString([], { weekday: 'short', hour: 'numeric' })
  return days < 90 ? new Date(t).toLocaleDateString([], { month: 'short', day: 'numeric' }) : 'not for a long time'
}
