import type { RoadHour, RoadSource } from './api'

// Words and colours of road forecasts.

export const CONDITION: Record<string, string> = { dry: 'dry', moist: 'damp', wet: 'wet', slush: 'slush', snow: 'snow', frost: 'frost', ice: 'ice' }
export const CONDITION_COLOR: Record<string, string> = {
  dry: 'light-dark(#c9d3dc, #40505f)', moist: 'light-dark(#8cc0ea, #35618a)', wet: '#257de0', slush: '#00a3a3', snow: '#7a5cf0', frost: '#f2a600', ice: '#d0453f',
}
export const slippery = (c: string) => ['slush', 'snow', 'frost', 'ice'].includes(c)

// WHY says why the road is or becomes slippery.
export const WHY: Record<string, string> = {
  now: 'the station sees it now',
  stays: 'what is there now does not melt',
  snow: 'snow falls',
  freezing_rain: 'rain falls on a road that is below freezing',
  frost: 'moisture from the air settles on a road that is below freezing',
  freezes: 'the water on the road cools down until it freezes',
}

// gripWord sorts grip like road authorities do: from 0.82, a dry road, down
// to 0.1, wet ice.
export const gripWord = (g: number) => (g >= 0.6 ? 'good' : g >= 0.45 ? 'fair' : g >= 0.3 ? 'poor' : 'very poor')

// until says how far off a time is. The forecast may be an hour old.
function until(t: string) {
  const h = Math.round((Date.parse(t) - Date.now()) / 3600_000)
  return h < 1 ? 'within the hour' : h === 1 ? 'in about 1 hour' : `in about ${h} hours`
}

export interface Outlook { level: 'bad' | 'warn' | 'good'; title: string; text: string; salt?: string }

// outlook puts a forecast in a sentence or two. at says a time of the day.
export function outlook(hours: RoadHour[], at: (t: string) => string): Outlook {
  const look = ahead(hours, at)
  // The forecast counts on the crew. Say from when it has to be out.
  const first = hours.findIndex((h) => h.unsalted)
  if (first < 0 || hours.slice(0, first).some((h) => slippery(h.condition))) return look
  const h = hours[first]!
  return { ...look, level: look.level === 'good' ? 'warn' : look.level, title: look.level === 'good' ? 'Open if it is salted' : look.title,
    salt: `Without salt, ${CONDITION[h.unsalted!]} is likely from ${stop(at(h.time))}` }
}

function ahead(hours: RoadHour[], at: (t: string) => string): Outlook {
  const now = hours[0]!
  const why = (h: RoadHour) => (h.reason ? ` because ${WHY[h.reason]}` : '')
  if (slippery(now.condition)) {
    const end = hours.findIndex((h) => !slippery(h.condition))
    const back = end < 0 ? undefined : hours.slice(end).find((h) => slippery(h.condition))
    return {
      level: 'bad', title: `${upper(CONDITION[now.condition]!)} on the road now`,
      text: end < 0 ? 'It is likely to stay for the next 24 hours.'
        : stop(`It is likely gone by ${at(hours[end]!.time)}${back ? `, but ${CONDITION[back.condition]} is likely again from ${at(back.time)}${why(back)}` : ''}`),
    }
  }
  const i = hours.findIndex((h) => slippery(h.condition))
  if (i > 0) {
    const h = hours[i]!
    return { level: i <= 6 ? 'bad' : 'warn', title: `${upper(CONDITION[h.condition]!)} likely from ${at(h.time)}, ${until(h.time)}`, text: `Expected${why(h)}. The chance of something frozen on the road is then ${Math.round(h.ice * 100)} %.` }
  }
  const most = hours.reduce((a, b) => (b.ice > a.ice ? b : a))
  if (most.ice >= 0.2)
    return { level: 'warn', title: 'Ice is possible, but not likely', text: `The chance is highest around ${at(most.time)}, at ${Math.round(most.ice * 100)} %.` }
  const low = hours.reduce((a, b) => (b.road < a.road ? b : a))
  return { level: 'good', title: 'No ice expected in the next 24 hours', text: `The road is coldest around ${at(low.time)}, at ${low.road.toFixed(1)} °C.` }
}
export const upper = (s: string) => s[0]!.toUpperCase() + s.slice(1)

// stop ends a sentence. In some languages a time already ends in one: "10:00 a.m."
const stop = (s: string) => (s.endsWith('.') ? s : `${s}.`)

// Where the weather of a road forecast comes from.
export const FORECASTS: Record<RoadSource, string> = {
  public: 'Environment Canada',
  nws: 'National Weather Service',
  own: 'Your own source',
  airport: 'Airport near by',
  station: 'This station alone',
}
