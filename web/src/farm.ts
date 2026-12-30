import type { Crop, CropStage, Field, WaterAdvice, Watering, WaterSettings } from './api'
import { dayTime, stop } from './road'

// Words and colours of fields.

export const LEVEL_NAME = ['No frost', 'Advisory', 'Warning', 'Severe']
// On the map, which is light in both themes.
export const LEVEL_COLOR = ['#2e9e5b', '#f2c200', '#e8701a', '#c4252b']
export const UNKNOWN_COLOR = '#829ab1'
export const levelColor = (f: Field) => (f.outlook || f.now ? LEVEL_COLOR[f.level]! : UNKNOWN_COLOR)
export const METHOD: Record<string, string> = {
  average: 'Average of lowest and highest, less the base',
  limited: 'The same within base and cap, as for corn',
  sine: 'Sine wave, for days that begin below the base',
  chu: 'Corn heat units (Ontario and Atlantic Canada)',
}
export const WEATHER: Record<string, string> = { public: 'Environment Canada', nws: 'National Weather Service', own: 'Your own source' }

export const deg = (v: number) => `${v.toFixed(1).replace(/^-(0\.0)$/, '$1')} °C`
export const unit = (method?: string) => (method === 'chu' ? 'heat units' : 'degree days')

// grows says what is on a field and how far it is.
export function grows(f: Field, crops: Crop[]): { crop: string; stage?: CropStage } {
  const c = crops.find((c) => c.id === f.setup?.crop)
  return { crop: f.setup?.cropName || c?.name || 'Other crop', stage: c?.stages.find((s) => s.id === f.setup?.stage) }
}

export interface FieldSays { level: 'bad' | 'warn' | 'good' | ''; title: string; text: string }

// says puts the outlook of a field in a few words.
export function says(f: Field): FieldSays {
  const o = f.outlook
  const n = f.now
  const some = f.limits.some
  if (!f.setup?.enabled) return { level: '', title: 'Switched off', text: '' }
  if (!o && !n) return { level: '', title: f.problem ? 'No outlook' : 'The first outlook is on its way', text: f.problem ? stop(f.problem) : '' }
  const low = o ? `The lowest spot gets down to ${deg(o.low)} about ${dayTime(o.lowAt)}` : ''
  if (some === undefined) return { level: '', title: 'No frost watch at this stage', text: low && stop(low) }
  const span = o?.from ? ` It is at or below ${deg(some)} from ${dayTime(o.from)}${o.until && o.under >= 0.2 ? ` to ${stop(dayTime(o.until))}` : '.'}` : ''
  if (n && n.level >= 2) {
    const colder = o && o.low < n.low - 0.2
    return { level: 'bad', title: n.level > 2 ? 'Heavy frost damage is likely now' : 'Frost damage is starting now', text: `It is ${deg(n.low)} at the lowest spot, and the crop stands ${deg(some)}.${colder ? ` ${stop(low)}` : ''}${o?.until ? ` It warms up past the limit about ${stop(dayTime(o.until))}` : ''}` }
  }
  const level = f.level
  if (level >= 2) return { level: 'bad', title: level > 2 ? 'Heavy frost damage is likely' : 'Frost damage is likely', text: `${stop(low)}${span}` }
  if (level === 1) return { level: 'warn', title: 'Frost is possible', text: `${low ? stop(low) : `It is ${deg(n!.low)} at the lowest spot.`} The crop stands ${deg(some)}, so it may be close.` }
  return { level: 'good', title: 'No frost expected', text: `${low ? stop(low) : ''} The crop stands ${deg(some)}.`.trim() }
}

// localDay is today in the way of 2026-05-14.
export const localDay = (d = new Date()) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
export const dayName = (day: string) => new Date(`${day}T12:00`).toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short' })

// ---- water in the soil ----

export const mm = (v: number) => `${v < 9.95 ? v.toFixed(1).replace('.0', '') : Math.round(v)} mm`
export function long(minutes: number) {
  const m = Math.round(minutes)
  return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h${m % 60 ? ` ${m % 60} min` : ''}`
}
const later = (day: string) => {
  const d = new Date()
  d.setDate(d.getDate() + 1)
  return day <= localDay() ? 'tonight' : day === localDay(d) ? 'tomorrow evening' : `on ${new Date(`${day}T12:00`).toLocaleDateString(undefined, { weekday: 'long' })} evening`
}

// needs puts the advice for a field in a few words.
export function needs(a: WaterAdvice, w: WaterSettings): FieldSays {
  if (a.need < 0) return { level: '', title: 'The season is over', text: 'The crop needs no more water. Change its first day in the water settings when the next one starts.' }
  const now = `${mm(a.short)} will be missing from the soil this evening. The crop suffers from about ${mm(a.limit)} on.`
  if (!a.need) return { level: 'good', title: 'Enough water', text: `${now} ${a.until ? `That lasts until ${dayName(a.until)}, as far as the forecast goes.` : 'There is no forecast for the days ahead yet.'}${a.dry ? ` Without the ${mm(a.rain!)} of rain that are expected, it needs water ${later(a.dry)}.` : ''}` }
  const time = a.minutes ? `, which takes ${long(a.minutes)}` : ''
  const lost = w.use && w.use < 100 && a.net && !a.capped ? ` ${mm(a.net)} of that get to the roots.` : ''
  const cap = a.capped ? ` That is the longest its valve may stay open; the field needs more, so water it again the day after.` : ''
  const next = a.next && a.next >= 1 ? ` The ${mm(a.next)} of rain expected on the day after are taken off.` : ''
  const amount = `${mm(a.give!)}${time}.${lost}${cap}${next}`
  if (a.need >= 3) return { level: 'bad', title: `Water is overdue: give ${mm(a.give!)}`, text: `The crop uses less than it could already. ${now} Give ${amount}` }
  if (a.need === 2) return { level: 'warn', title: `Water ${mm(a.give!)} tonight`, text: `${now} ${a.short > a.limit ? 'It gets there tonight' : 'Tomorrow it would get there'}. Give ${amount}` }
  return { level: 'good', title: `Next water ${later(a.on!)}`, text: `${now} About ${amount}${a.dry && a.dry < a.on! ? ` Without the ${mm(a.rain!)} of rain that are expected, it is ${later(a.dry)} already.` : ''}` }
}

export const ORDER: Record<Watering['status'], string> = {
  planned: 'Ordered', sent: 'Sent to the valve', running: 'Running', done: 'Done', failed: 'Failed', missed: 'Missed', skipped: 'Skipped, it rained', cancelled: 'Called off',
}
export const openOrder = (w: Watering) => ['planned', 'sent', 'running'].includes(w.status)
