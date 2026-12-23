import type { Binding } from './diagram'

// SignalsMesh's own library of process symbols, drawn for this project from
// plain shapes. A placed symbol is a <g> in the diagram's SVG that carries
// how it was placed in data- attributes, so the drawing board can pick it up
// again; the parts that react to readings have the ids <name>-<part>.

export interface Part {
  part: string
  name: string // what the reading does, as the drawing board asks for it
  action: Binding['action']
  rules?: string
  min?: number
  max?: number
  unit?: string
}
export interface SymbolDef {
  id: string
  name: string
  group: string
  w: number
  h: number
  // Markup inside 0 0 w h; id(part) gives the id attribute of a part.
  draw: (id: (part: string) => string) => string
  parts: Part[]
}

const INK = '#334e68'
const line = `stroke="${INK}" stroke-width="3" stroke-linejoin="round" stroke-linecap="round"`
const shell = `fill="#ffffff" ${line}`
const metal = `fill="#d9e2ec" ${line}`
const thin = `fill="none" stroke="${INK}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"`
const WATER = '#4098d7'

const ON = '= true #27ab83, = false #9fb3c8'
const state = (part = 'body', name = 'Running (colour)'): Part => ({ part, name, action: 'fill', rules: ON })
const spin: Part = { part: 'rotor', name: 'Turning', action: 'spin' }
const level: Part = { part: 'level', name: 'Level', action: 'level', min: 0, max: 100 }
const value = (name: string, unit: string): Part => ({ part: 'value', name, action: 'text', unit })
const text = (id: string, x: number, y: number, size = 14, fill = '#102a43') =>
  `<text ${id} x="${x}" y="${y}" text-anchor="middle" font-family="sans-serif" font-size="${size}" font-weight="600" fill="${fill}">–</text>`
// Blades around a centre, the same on all sides so they turn in place.
const blades = (cx: number, cy: number, r: number, n: number, width = 0.42) =>
  Array.from({ length: n }, (_, i) => {
    const at = (a: number, d: number) => `${(cx + d * Math.cos(a)).toFixed(1)},${(cy + d * Math.sin(a)).toFixed(1)}`
    const a = (i * 2 * Math.PI) / n
    return `M${cx},${cy}L${at(a - width, r * 0.72)}Q${at(a, r * 1.08)} ${at(a + width, r * 0.72)}Z`
  }).join('')
const rotor = (id: string, cx: number, cy: number, r: number, n = 4) =>
  // The unseen circle keeps the turning point in the middle.
  `<g ${id}><circle cx="${cx}" cy="${cy}" r="${r}" fill="none"/><path d="${blades(cx, cy, r, n)}" fill="${INK}"/></g>`

export const SYMBOLS: SymbolDef[] = [
  // ---- Tanks ----
  {
    id: 'tank', name: 'Tank', group: 'Tanks', w: 90, h: 130, parts: [level],
    draw: (id) => `<rect x="5" y="5" width="80" height="120" rx="10" ${shell}/><rect ${id('level')} x="9" y="9" width="72" height="112" rx="7" fill="${WATER}"/><path d="M85 35H75M85 65H75M85 95H75" ${thin}/>`,
  },
  {
    id: 'open-tank', name: 'Open basin', group: 'Tanks', w: 150, h: 80, parts: [level],
    draw: (id) => `<rect ${id('level')} x="8" y="10" width="134" height="60" fill="${WATER}"/><path d="M6 5V73H144V5" fill="none" ${line}/>`,
  },
  {
    id: 'silo', name: 'Silo', group: 'Tanks', w: 80, h: 150, parts: [level],
    draw: (id) => `<path d="M6 28L40 6L74 28V108L48 144H32L6 108Z" ${shell}/><rect ${id('level')} x="10" y="32" width="60" height="74" fill="#e0b15c"/><path d="M6 108H74" ${thin}/>`,
  },
  {
    id: 'pressure-vessel', name: 'Pressure vessel', group: 'Tanks', w: 160, h: 80, parts: [value('Pressure', 'bar')],
    draw: (id) => `<rect x="6" y="8" width="148" height="54" rx="27" ${shell}/><path d="M36 62V76M124 62V76M32 9V61M128 9V61" ${thin}/>${text(id('value'), 80, 41, 16)}`,
  },
  {
    id: 'reactor', name: 'Mixer tank', group: 'Tanks', w: 100, h: 140, parts: [level, { ...spin, name: 'Mixing' }],
    draw: (id) => `<path d="M8 34H92V104Q92 134 50 134Q8 134 8 104Z" ${shell}/><rect ${id('level')} x="12" y="38" width="76" height="68" fill="${WATER}" opacity="0.8"/><rect x="38" y="4" width="24" height="20" rx="4" ${metal}/><path d="M50 24V92" ${thin}/>${rotor(id('rotor'), 50, 92, 20, 2)}`,
  },
  // ---- Moving things ----
  {
    id: 'pump', name: 'Pump', group: 'Pumps and motors', w: 80, h: 80, parts: [state(), spin],
    draw: (id) => `<path d="M18 74H62L54 60H26Z" ${metal}/><path d="M40 10H76V26H62" ${metal}/><circle ${id('body')} cx="38" cy="38" r="28" ${shell}/>${rotor(id('rotor'), 38, 38, 20)}`,
  },
  {
    id: 'motor', name: 'Motor', group: 'Pumps and motors', w: 100, h: 66, parts: [state()],
    draw: (id) => `<rect x="70" y="27" width="26" height="10" ${metal}/><path d="M16 60H64V52H16Z" ${metal}/><rect ${id('body')} x="6" y="8" width="66" height="46" rx="8" ${shell}/><path d="M22 18H58M22 26H58M22 34H58M22 42H58" ${thin}/>`,
  },
  {
    id: 'fan', name: 'Fan', group: 'Pumps and motors', w: 80, h: 80, parts: [state(), spin],
    draw: (id) => `<rect x="4" y="4" width="72" height="72" rx="8" ${metal}/><circle ${id('body')} cx="40" cy="40" r="31" ${shell}/>${rotor(id('rotor'), 40, 40, 27, 5)}<circle cx="40" cy="40" r="5" fill="#fff" stroke="${INK}" stroke-width="2"/>`,
  },
  {
    id: 'compressor', name: 'Compressor', group: 'Pumps and motors', w: 100, h: 80, parts: [state()],
    draw: (id) => `<path ${id('body')} d="M8 8L92 26V54L8 72Z" ${shell}/><path d="M30 28V52M46 31V49M62 34V46" ${thin}/>`,
  },
  {
    id: 'conveyor', name: 'Conveyor', group: 'Pumps and motors', w: 180, h: 56, parts: [{ part: 'belt', name: 'Moving', action: 'flow' }, state('body')],
    draw: (id) => `<rect ${id('body')} x="6" y="10" width="168" height="32" rx="16" ${shell}/><circle cx="22" cy="26" r="9" ${metal}/><circle cx="158" cy="26" r="9" ${metal}/><circle cx="90" cy="26" r="6" ${metal}/><path ${id('belt')} d="M22 10H158" stroke="#f0b429" stroke-width="5" stroke-dasharray="12 12" fill="none"/><path d="M40 42V54M140 42V54" ${thin}/>`,
  },
  // ---- Valves and pipes ----
  {
    id: 'valve', name: 'Valve', group: 'Valves and flow', w: 70, h: 60, parts: [{ part: 'body', name: 'Open (colour)', action: 'fill', rules: '= true #27ab83, = false #e12d39' }],
    draw: (id) => `<path d="M35 40V14M22 12H48" ${thin}/><path ${id('body')} d="M6 24L64 56V24L6 56Z" ${shell}/>`,
  },
  {
    id: 'control-valve', name: 'Control valve', group: 'Valves and flow', w: 70, h: 84, parts: [{ part: 'body', name: 'Opening (colour)', action: 'fill', rules: '> 0 #27ab83, default #ffffff' }, value('Opening', '%')],
    draw: (id) => `<path d="M35 60V30" ${thin}/><path d="M13 30Q13 6 35 6Q57 6 57 30Z" ${metal}/>${text(id('value'), 35, 25, 12)}<path ${id('body')} d="M6 44L64 76V44L6 76Z" ${shell}/>`,
  },
  {
    id: 'check-valve', name: 'Check valve', group: 'Valves and flow', w: 70, h: 44, parts: [],
    draw: () => `<path d="M8 6V38M62 6V38M8 38L62 6" ${thin}/><path d="M8 6L62 6V38" fill="none" ${thin}/><path d="M50 6H62V16Z" fill="${INK}"/>`,
  },
  {
    id: 'filter', name: 'Filter', group: 'Valves and flow', w: 70, h: 90, parts: [{ part: 'body', name: 'Clogged (colour)', action: 'fill', rules: '= true #e12d39, default #ffffff' }],
    draw: (id) => `<path ${id('body')} d="M8 6H62V56L35 84L8 56Z" ${shell}/><path d="M16 22L54 40M16 40L54 22M16 52H54" ${thin}/>`,
  },
  {
    id: 'flow-meter', name: 'Flow meter', group: 'Valves and flow', w: 80, h: 80, parts: [value('Flow', 'm³/h')],
    draw: (id) => `<path d="M4 60H76" stroke="${INK}" stroke-width="8"/><circle cx="40" cy="34" r="28" ${shell}/><path d="M26 22Q33 14 40 22T54 22" ${thin}/>${text(id('value'), 40, 44, 12)}`,
  },
  // ---- Heat ----
  {
    id: 'boiler', name: 'Boiler', group: 'Heat and cold', w: 100, h: 120, parts: [{ part: 'flame', name: 'Burning', action: 'visible' }, value('Temperature', '°C')],
    draw: (id) => `<path d="M70 8H86V26H70Z" ${metal}/><rect x="6" y="22" width="88" height="92" rx="8" ${shell}/>${text(id('value'), 50, 50, 15)}<rect x="24" y="64" width="52" height="38" rx="6" ${metal}/><path ${id('flame')} d="M50 68Q64 82 60 92Q57 99 50 99Q43 99 40 92Q36 84 46 80Q50 76 50 68Z" fill="#f0661a"/>`,
  },
  {
    id: 'heat-exchanger', name: 'Heat exchanger', group: 'Heat and cold', w: 110, h: 80, parts: [],
    draw: () => `<circle cx="55" cy="40" r="33" ${shell}/><path d="M4 40H26L38 22L54 58L70 22L84 40H106" fill="none" stroke="#e12d39" stroke-width="4" stroke-linejoin="round"/>`,
  },
  {
    id: 'cooling-tower', name: 'Cooling tower', group: 'Heat and cold', w: 110, h: 120, parts: [{ part: 'plume', name: 'Working', action: 'visible' }],
    draw: (id) => `<path d="M22 40Q38 72 10 114H100Q72 72 88 40Z" ${shell}/><path d="M26 92H84M18 103H92" ${thin}/><path ${id('plume')} d="M36 32Q28 20 42 18Q46 4 60 12Q76 8 74 22Q82 30 70 32Z" fill="#bcccdc"/>`,
  },
  {
    id: 'chiller', name: 'Chiller', group: 'Heat and cold', w: 120, h: 80, parts: [state('light', 'Running (light)'), value('Temperature', '°C')],
    draw: (id) => `<rect x="5" y="6" width="110" height="62" rx="6" ${shell}/><path d="M34 20V54M19.3 28.5L48.7 45.5M19.3 45.5L48.7 28.5" stroke="${WATER}" stroke-width="4" stroke-linecap="round"/>${text(id('value'), 82, 48, 15)}<circle ${id('light')} cx="104" cy="17" r="5" fill="#9fb3c8" stroke="${INK}" stroke-width="1.5"/><path d="M16 68V76M104 68V76" ${thin}/>`,
  },
  {
    id: 'heater', name: 'Electric heater', group: 'Heat and cold', w: 90, h: 60, parts: [{ part: 'coil', name: 'Heating (colour)', action: 'stroke', rules: '= true #e12d39, = false #9fb3c8' }],
    draw: (id) => `<rect x="5" y="6" width="80" height="48" rx="6" ${shell}/><path ${id('coil')} d="M12 30H20L26 16L36 44L46 16L56 44L64 30H78" fill="none" stroke="#9fb3c8" stroke-width="4" stroke-linejoin="round"/>`,
  },
  // ---- Power ----
  {
    id: 'breaker', name: 'Breaker', group: 'Power', w: 50, h: 80, parts: [{ part: 'body', name: 'Closed (colour)', action: 'fill', rules: '= true #e12d39, = false #27ab83' }],
    draw: (id) => `<path d="M25 4V20M25 60V76" ${thin}/><rect ${id('body')} x="7" y="20" width="36" height="40" rx="3" ${shell}/><path d="M15 28L35 52M35 28L15 52" ${thin}/>`,
  },
  {
    id: 'transformer', name: 'Transformer', group: 'Power', w: 60, h: 110, parts: [value('Load', 'kW')],
    draw: (id) => `<path d="M30 4V18M30 80V88" ${thin}/><circle cx="30" cy="36" r="18" ${shell}/><circle cx="30" cy="62" r="18" fill="none" ${line}/>${text(id('value'), 30, 104, 12)}`,
  },
  {
    id: 'generator', name: 'Generator', group: 'Power', w: 80, h: 80, parts: [state()],
    draw: (id) => `<circle ${id('body')} cx="40" cy="40" r="33" ${shell}/><path d="M20 42Q30 20 40 40T60 38" ${thin}/>`,
  },
  {
    id: 'battery', name: 'Battery', group: 'Power', w: 60, h: 100, parts: [{ ...level, name: 'Charge', rules: '< 20 #e12d39, default #27ab83' }],
    draw: (id) => `<rect x="20" y="4" width="20" height="10" rx="2" ${metal}/><rect x="6" y="14" width="48" height="80" rx="7" ${shell}/><rect ${id('level')} x="11" y="19" width="38" height="70" rx="4" fill="#27ab83"/>`,
  },
  {
    id: 'solar', name: 'Solar panel', group: 'Power', w: 120, h: 90, parts: [value('Power', 'kW')],
    draw: (id) => `<path d="M26 8H94L112 56H8Z" fill="#1f4e79" ${line}/><path d="M48 8L42 56M72 8L78 56M20 24H100M14 40H106" stroke="#9fc5e8" stroke-width="1.5" fill="none"/><path d="M60 56V66" ${thin}/>${text(id('value'), 60, 83, 14)}`,
  },
  {
    id: 'wind-turbine', name: 'Wind turbine', group: 'Power', w: 100, h: 150, parts: [spin, value('Power', 'kW')],
    draw: (id) => `<path d="M46 50L42 126H58L54 50Z" ${metal}/><g ${id('rotor')}><circle cx="50" cy="46" r="42" fill="none"/><path d="${blades(50, 46, 42, 3, 0.13)}" fill="#fff" stroke="${INK}" stroke-width="2" stroke-linejoin="round"/></g><circle cx="50" cy="46" r="5" fill="${INK}"/>${text(id('value'), 50, 145, 14)}`,
  },
  // ---- Readouts ----
  {
    id: 'readout', name: 'Number', group: 'Readouts', w: 100, h: 36, parts: [value('Value', '')],
    draw: (id) => `<rect x="1" y="1" width="98" height="34" rx="6" fill="#102a43"/>${text(id('value'), 50, 24, 16, '#ffffff')}`,
  },
  {
    id: 'lamp', name: 'Light', group: 'Readouts', w: 40, h: 40, parts: [state('body', 'On (colour)')],
    draw: (id) => `<circle ${id('body')} cx="20" cy="20" r="14" fill="#9fb3c8" ${line}/><path d="M12 16Q15 11 21 11" fill="none" stroke="#fff" stroke-width="2.5" stroke-linecap="round" opacity="0.8"/>`,
  },
  {
    id: 'thermometer', name: 'Thermometer', group: 'Readouts', w: 70, h: 120, parts: [{ ...level, name: 'Temperature (column)', max: 50 }, value('Temperature', '°C')],
    draw: (id) => `<path d="M16 82V16A10 10 0 0 1 36 16V82A17 17 0 1 1 16 82Z" ${shell}/><rect ${id('level')} x="21" y="14" width="10" height="76" fill="#e12d39"/><circle cx="26" cy="96" r="11" fill="#e12d39"/><path d="M42 22H48M42 38H48M42 54H48M42 70H48" ${thin}/>${text(id('value'), 54, 114, 12)}`,
  },
  {
    id: 'bar', name: 'Bar', group: 'Readouts', w: 36, h: 120, parts: [level],
    draw: (id) => `<rect x="4" y="4" width="28" height="112" rx="4" fill="#e4e7eb" stroke="${INK}" stroke-width="2"/><rect ${id('level')} x="6" y="6" width="24" height="108" rx="3" fill="${WATER}"/>`,
  },
  // ---- Places ----
  {
    id: 'building', name: 'Building', group: 'Places', w: 120, h: 110, parts: [{ part: 'body', name: 'State (colour)', action: 'fill', rules: '= true #27ab83, = false #e12d39' }],
    draw: (id) => `<rect ${id('body')} x="10" y="14" width="100" height="90" ${shell}/><path d="M4 14H116" ${line}/><path d="M24 28H40V42H24ZM52 28H68V42H52ZM80 28H96V42H80ZM24 54H40V68H24ZM80 54H96V68H80ZM52 68H68V104H52Z" fill="#bcdcf5" stroke="${INK}" stroke-width="2"/>`,
  },
  {
    id: 'plant', name: 'Factory', group: 'Places', w: 150, h: 110, parts: [{ part: 'body', name: 'State (colour)', action: 'fill', rules: '= true #27ab83, = false #e12d39' }],
    draw: (id) => `<path d="M112 46L116 6H132L136 46Z" ${metal}/><path ${id('body')} d="M8 104V54L40 34V54L72 34V54L104 34V46H142V104Z" ${shell}/><path d="M22 72H40V86H22ZM56 72H74V86H56ZM90 72H108V86H90Z" fill="#bcdcf5" stroke="${INK}" stroke-width="2"/>`,
  },
  {
    id: 'greenhouse', name: 'Greenhouse', group: 'Places', w: 140, h: 90, parts: [value('Temperature', '°C')],
    draw: (id) => `<path d="M8 84V40Q70 -14 132 40V84Z" fill="#e3f9ee" ${line}/><path d="M40 20V84M100 20V84M8 44H132" ${thin}/>${text(id('value'), 70, 70, 15)}`,
  },
]
const byId = new Map(SYMBOLS.map((s) => [s.id, s]))
export const symbolOf = (id: string) => byId.get(id)

// Something placed on the board: a symbol, a pipe through points, or words.
export interface Item {
  id: string
  kind: string // a symbol's id, "pipe" or "label"
  x: number
  y: number
  scale: number
  turn: number // degrees, by quarter turns
  points?: [number, number][] // pipe
  text?: string // label, or the caption under a symbol
}
export const PIPE_PARTS: Part[] = [
  { part: 'flow', name: 'Flowing', action: 'flow' },
  { part: 'pipe', name: 'Colour', action: 'stroke', rules: '> 60 #e12d39, default #829ab1' },
]
export const partsOf = (i: Item) => (i.kind === 'pipe' ? PIPE_PARTS : (symbolOf(i.kind)?.parts ?? []))
export const elementOf = (i: Item, part: string) => `${i.id}-${part}`

const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
const n = (v: number) => String(Math.round(v * 100) / 100)

// The size an item takes up, turned as it is.
export function sizeOf(i: Item): { w: number; h: number } {
  if (i.kind === 'label') return { w: Math.max(20, (i.text ?? '').length * 9.6) * i.scale, h: 22 * i.scale }
  const s = symbolOf(i.kind)
  if (!s) return { w: 0, h: 0 }
  const [w, h] = i.turn % 180 ? [s.h, s.w] : [s.w, s.h]
  return { w: w * i.scale, h: h * i.scale }
}

// drawItem writes one item as SVG text.
export function drawItem(i: Item): string {
  const data = `id="${esc(i.id)}" data-symbol="${esc(i.kind)}" data-at="${[i.x, i.y, i.scale, i.turn].map(n).join(' ')}"${i.text ? ` data-text="${esc(i.text)}"` : ''}`
  if (i.kind === 'pipe') {
    const d = (i.points ?? []).map(([x, y], k) => `${k ? 'L' : 'M'}${n(x)} ${n(y)}`).join('')
    const w = 10 * i.scale
    return (
      `<g ${data} data-points="${(i.points ?? []).map((p) => p.map(n).join(',')).join(' ')}">` +
      `<path id="${esc(i.id)}-pipe" d="${d}" fill="none" stroke="#829ab1" stroke-width="${n(w)}" stroke-linejoin="round" stroke-linecap="round"/>` +
      `<path id="${esc(i.id)}-flow" d="${d}" fill="none" stroke="#ffffff" stroke-width="${n(w * 0.35)}" stroke-dasharray="12 12" stroke-linejoin="round" opacity="0"/></g>`
    )
  }
  if (i.kind === 'label') {
    return `<g ${data}><text x="${n(i.x)}" y="${n(i.y + 17 * i.scale)}" font-family="sans-serif" font-size="${n(17 * i.scale)}" font-weight="600" fill="#102a43">${esc(i.text ?? '')}</text></g>`
  }
  const s = symbolOf(i.kind)
  if (!s) return ''
  const box = sizeOf(i)
  // Turn around the middle, then put the turned box where the item is.
  const turn = i.turn ? ` translate(${n(box.w / i.scale / 2)} ${n(box.h / i.scale / 2)}) rotate(${i.turn}) translate(${n(-s.w / 2)} ${n(-s.h / 2)})` : ''
  const caption = i.text
    ? `<text x="${n(i.x + box.w / 2)}" y="${n(i.y + box.h + 15 * i.scale)}" text-anchor="middle" font-family="sans-serif" font-size="${n(13 * i.scale)}" fill="#486581">${esc(i.text)}</text>`
    : ''
  return `<g ${data}><g transform="translate(${n(i.x)} ${n(i.y)}) scale(${n(i.scale)})${turn}">${s.draw((part) => `id="${esc(i.id)}-${part}"`)}</g>${caption}</g>`
}

// readItem recovers a placed item from its element, or null if the element
// was drawn elsewhere.
export function readItem(el: Element): Item | null {
  const kind = el.getAttribute('data-symbol') ?? ''
  const at = (el.getAttribute('data-at') ?? '').split(' ').map(Number)
  if (!el.id || at.length !== 4 || at.some((v) => !Number.isFinite(v)) || !(at[2]! > 0)) return null
  const item: Item = { id: el.id, kind, x: at[0]!, y: at[1]!, scale: at[2]!, turn: at[3]! }
  const words = el.getAttribute('data-text')
  if (words) item.text = words
  if (kind === 'pipe') {
    item.points = (el.getAttribute('data-points') ?? '').split(' ').map((p) => p.split(',').map(Number) as [number, number])
    return item.points.length > 1 && item.points.flat().every(Number.isFinite) ? item : null
  }
  return kind === 'label' || symbolOf(kind) ? item : null
}
