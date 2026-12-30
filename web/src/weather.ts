import type { AlertSource, AlertWords, MapAlert, WeatherAlert } from './api'
import { stop } from './road'

// Our own steps, so that alerts of different services compare. What the
// issuer calls it is always shown next to them.
export const LEVELS = ['None', 'Minor', 'Moderate', 'Severe', 'Extreme']

const at = (t: string) => new Date(t).toLocaleString(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit', day: 'numeric', month: 'short' })
// spell says from when until when an alert is in force.
export function spell(a: { begins?: string; until?: string }, now = Date.now()) {
  const later = a.begins && Date.parse(a.begins) > now
  return [later ? `from ${at(a.begins!)}` : '', a.until ? `until ${at(a.until)}` : later ? '' : 'until further notice'].filter(Boolean).join(' ')
}
export const wordsOf = (a: WeatherAlert, language: string): AlertWords => a.words[language] ?? a.words.en!
export const keyOf = (a: { source: string; id: string }) => `${a.source}|${a.id}`

// troubles says which services cannot be relied on now.
export const troubles = (list: AlertSource[]) =>
  list.filter((s) => s.late || s.problem || s.pending).map((s) => {
    const last = s.readAt ? ` ${stop(`The last list is from ${at(s.readAt)}`)}` : ''
    if (s.late) return s.readAt || s.problem ? `Alerts of ${s.name} may be missing${s.problem ? `: ${s.problem}` : ''}.${last}` : `The alerts of ${s.name} are read in about a minute.`
    if (!s.problem) return `${s.pending === 1 ? 'The area of 1 alert' : `The areas of ${s.pending} alerts`} of ${s.name} ${s.pending === 1 ? 'is' : 'are'} still being read. Until then the map and the list of places may miss some.`
    return `${s.name} did not answer just now: ${s.problem}. It is asked again in a minute.`
  })

// Elements, never HTML text: the words come from outside.
export function alertTip(a: MapAlert) {
  const box = document.createElement('div')
  box.className = 'work-tip'
  const say = (tag: string, text?: string) => {
    if (!text) return
    const e = document.createElement(tag)
    e.textContent = text
    box.append(e)
  }
  say('b', a.words.name)
  say('div', a.words.area.length > 140 ? `${a.words.area.slice(0, 140)}…` : a.words.area)
  say('div', spell(a))
  if (a.places) say('div', `Touches ${a.places} of your places`)
  say('small', a.words.issuer)
  return box
}
