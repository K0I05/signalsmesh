import type { WinterAct, WinterOption, WinterPart, WinterRoute, WinterSetup } from './api'
import { CONDITION, dayTime, km, stop, upper } from './road'

// Words of the advice for winter maintenance.

export const KIND: Record<string, string> = {
  frost: 'Frost, or a wet road that freezes', light_snow: 'Light snow', snow: 'Snow, more than 1.3 mm of water an hour', mixed: 'Rain and snow mixed', freezing_rain: 'Freezing rain', ice: 'Ice that lies on the road',
}
export const TARGET: Record<NonNullable<WinterSetup['target']>, string> = {
  bare: 'Free of snow and ice', wheels: 'At most a little loose snow, no ice', snow: 'Snow may lie, up to about 5 cm',
}
export const DECISION = { follow: 'Followed', change: 'Done differently', decline: 'Declined' }

const t = (kg: number) => (kg >= 1000 ? `${(kg / 1000).toFixed(1)}\u00a0t` : `${Math.round(kg)}\u00a0kg`)
export const weight = t

// doing is the work of a round at a place.
export function doing(a: WinterAct, place: string) {
  const other = a.material === 'brine' ? 'spread brine' : a.material === 'sand' ? 'spread sand' : ''
  if (a.plow) return a.material === 'salt' ? `Plow and salt ${place}` : `Plow ${place}${other ? ` and ${other}` : ''}`
  return a.material === 'salt' ? `Salt ${place}` : `${upper(other || 'drive')} on ${place}`
}
// where says which parts of the route it is for.
export function where(a: WinterAct, names: Record<string, string>) {
  if (a.whole || !a.parts?.length) return 'the whole route'
  const roads = [...new Set(a.parts.map((p) => p.road))]
  const one = (road: string) => {
    const parts = a.parts!.filter((p) => p.road === road)
    const more = parts.length - 3
    return `${names[road] ?? 'a road'}, km ${parts.slice(0, 3).map((p) => `${km(p.from)} to ${km(p.to)}`).join(', ')}${more > 0 ? ` and ${more} more ${more === 1 ? 'part' : 'parts'}` : ''}`
  }
  const more = roads.length - 3
  return roads.slice(0, 3).map(one).join('; ') + (more > 0 ? ` and ${more} more ${more === 1 ? 'road' : 'roads'}` : '')
}
export function amount(a: WinterAct) {
  if (!a.material) return ''
  const rate = a.material === 'brine' ? `${Math.round(a.litres ?? 0)} L of brine` : `${Math.round(a.rate ?? 0)} kg`
  const kg = a.kg ?? 0
  return `${rate} on each km of lane, ${a.material === 'brine' ? `${Math.round(((a.litres ?? 0) * a.laneKm) / 100) * 100} L` : t(kg)} in all`
}

const WHAT: Record<string, string> = { frost: 'Moisture freezes on the road', light_snow: 'Light snow', snow: 'Snow', mixed: 'Rain and snow mixed', freezing_rain: 'Rain on a road below freezing', ice: 'Ice lies on the road' }
// because says why.
export function because(a: WinterAct) {
  const w = a.why
  const out = [`${w.kind === 'freezing_rain' && w.temp > 0 ? 'Rain' : (WHAT[w.kind] ?? w.kind)}${w.water >= 0.1 ? `, ${w.water.toFixed(1)} mm of water until the next round` : ''}. The road goes to ${w.temp.toFixed(1)} °C.`]
  const what = CONDITION[w.condition] ?? w.condition
  out.push(Date.parse(w.from) <= Date.parse(a.at) ? `There is ${what} on it already.` : stop(`Without this round there would be ${what} on it from ${dayTime(w.from)}`))
  if (w.most) out.push(a.material === 'salt' || a.material === 'brine' ? `The guide says ${w.least} to ${w.most} kg of salt.` : '')
  if (w.cold) out.push('By the guide it is too cold for salt.')
  if (w.noHelp) out.push('Salt would hardly change anything.')
  return out.filter(Boolean).join(' ')
}

export interface Says { level: 'bad' | 'warn' | 'good'; title: string; text: string }
const spread = (o: WinterOption) => [o.salt ? `${t(o.salt * 1000)} of salt` : '', o.sand ? `${t(o.sand * 1000)} of sand` : ''].filter(Boolean).join(' and ')
const hoursOf = (n: number) => `${n.toFixed(1)} hours`
// says sums up the advice for a route.
export function says(r: WinterRoute, names: Record<string, string> = {}): Says | undefined {
  const best = r.options?.find((o) => o.key === 'advised')
  const none = r.options?.find((o) => o.key === 'nothing')
  if (!best || !none) return undefined
  const a = best.acts[0]
  if (!a) {
    if (none.bad >= 0.1) return { level: 'warn', title: 'No round would help', text: `The route is not as it should be for ${hoursOf(none.bad)} in the next 24, but a round allowed here would not shorten that. Often the road clears by itself just as soon as it would with salt.` }
    return r.risk
      ? { level: 'warn', title: 'No round needed, but keep an eye on it', text: `${stop(`Something frozen is possible around ${dayTime(r.risk.at)}`)} The chance is ${Math.round(r.risk.chance * 100)} %.` }
      : { level: 'good', title: 'No round needed in the next 24 hours', text: 'The route is expected to stay as it should be.' }
  }
  const hard = best.bad >= 3 && best.bad > 0.75 * none.bad
  const soon = Date.parse(a.at) <= Date.now()
  return {
    level: soon ? 'bad' : 'warn',
    title: `${doing(a, a.whole ? 'the whole route' : 'parts of the route')} ${soon ? 'now' : `at ${dayTime(a.at)}`}`,
    text: `${a.whole || !Object.keys(names).length ? '' : `${where(a, names)}. `}${best.acts.length > 1 ? `${best.acts.length} rounds in the next 24 hours` : 'One round in the next 24 hours'}${spread(best) ? ` with ${spread(best)}` : ''}.${hard ? ` The weather is stronger than the trucks: even so the route is in a bad state for ${best.bad.toFixed(1)} of 24 hours, against ${none.bad.toFixed(1)} if nothing is done.` : !a.whole && none.bad >= 0.1 && none.bad - best.bad < 0.1 ? ' It helps the parts it is for, which are too short to change the hours of the whole route.' : ''}`,
  }
}

export const CHOICE = (o: WinterOption) =>
  ({ advised: 'As advised', now: 'Go now', wait: `Wait ${o.wait} ${o.wait === 1 ? 'hour' : 'hours'}`, plow: 'Only plow, no salt or sand', nothing: 'Do nothing' })[o.key]
