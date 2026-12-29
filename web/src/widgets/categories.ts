import type { SortRule, StateTime } from '../api'
import type { Rule } from './diagram'
import { fmtAxis, niceTicks, PALETTE } from './format'

// Sorting readings into categories, each with a name and a colour.
export interface Category {
  key: string
  label: string
  color: string
}
export interface Sorter {
  rules: SortRule[] // what the server sorts by; none: each value by itself
  list: Category[]
  of: (s: StateTime) => Category
}
export const OTHER: Category = { key: 'other', label: 'Other', color: 'var(--off)' }

const WORDS: Record<string, string> = { '>': 'Over ', '>=': 'From ', '<': 'Under ', '<=': 'Up to ', '=': '', '!=': 'Not ' }

// byRules has a category for each rule. Rules with the same words and colour
// make one together. The order is the one written, but limits that count
// down, the way they have to be written, are shown from low to high.
export function byRules(rules: Rule[], unit = ''): Sorter {
  const u = unit ? ` ${unit}` : ''
  const all = rules.map((r, i): Category => {
    const label = r.label ?? (r.op === 'default' ? 'Other' : `${WORDS[r.op]}${r.value}${typeof r.value === 'number' ? u : ''}`)
    const color = r.color ?? (r.op === 'default' ? OTHER.color : PALETTE[i % PALETTE.length]!)
    return { key: `${label}/${color}`, label, color }
  })
  const list = all.filter((c, i) => all.findIndex((x) => x.key === c.key) === i)
  const down = rules.filter((r) => r.op !== 'default')
  if (down.length && down.every((r) => r.op === '>' || r.op === '>=')) list.reverse()
  if (!rules.some((r) => r.op === 'default')) list.push(OTHER)
  return { rules, list, of: (s) => (s.rule === undefined ? OTHER : all[s.rule]!) }
}

// byRange sorts numbers into about five even ranges, light for low and
// strong for high.
export function byRange(lo: number, hi: number, unit = ''): Sorter {
  const edges = niceTicks(lo, hi === lo ? lo + 1 : hi, 5).filter((e) => e > lo && e <= hi)
  const u = unit ? ` ${unit}` : ''
  const n = edges.length
  const list = [...edges, null].map((_, i): Category => ({
    key: `range ${i}`,
    label: !n ? 'All' : i === 0 ? `Under ${fmtAxis(edges[0]!)}${u}` : i === n ? `From ${fmtAxis(edges[n - 1]!)}${u}` : `${fmtAxis(edges[i - 1]!)} to ${fmtAxis(edges[i]!)}${u}`,
    color: `color-mix(in oklab, #257de0 ${n ? Math.round(30 + (70 * i) / n) : 100}%, var(--range-low))`,
  }))
  const rules = [...edges].reverse().map((value): SortRule => ({ op: '>=', value }))
  return { rules, list, of: (s) => (s.rule === undefined ? list[0]! : list[n - s.rule]!) }
}

// byValue gives each value a category, and those that took the least time
// one together when there are more than there are colours.
export function byValue(states: StateTime[]): Sorter {
  const time = new Map<string, number>()
  for (const s of states) if (s.value !== undefined) time.set(String(s.value), (time.get(String(s.value)) ?? 0) + s.seconds)
  const most = [...time].sort((a, b) => b[1] - a[1]).slice(0, PALETTE.length).map(([v]) => v)
  const list = most
    .sort((a, b) => a.localeCompare(b, undefined, { numeric: true }))
    .map((v, i): Category => ({ key: `value ${v}`, label: v === '' ? '(empty)' : v, color: PALETTE[i]! }))
  const by = new Map(list.map((c) => [c.key, c]))
  const rest = states.some((s) => !by.has(`value ${s.value}`))
  return { rules: [], list: rest ? [...list, OTHER] : list, of: (s) => by.get(`value ${s.value}`) ?? OTHER }
}

// Whether the values are measurements rather than a few codes or words.
export const measured = (states: StateTime[]) => {
  const values = new Set(states.map((s) => s.value))
  return values.size > PALETTE.length && [...values].every((v) => v === undefined || typeof v === 'number')
}
