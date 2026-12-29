// Words and defaults for the warning of a system, see internal/warning.
import type { ConditionOp, WarningAction, WarningCondition, WarningInput, WarningLevel, WarningNow, WarningResponse, WarningSpec } from './api'

export const OPS: Record<ConditionOp, string> = {
  lt: 'is below', lte: 'is at most', gt: 'is above', gte: 'is at least', eq: 'is', ne: 'is not', in: 'is one of', contains: 'contains',
}
export const LIMITS: ConditionOp[] = ['lt', 'lte', 'gt', 'gte']
export const ACTIONS: Record<WarningAction, string> = {
  message: 'Show a message on signs', beacon: 'Flash beacons', camera: 'Turn cameras to a saved position', snapshot: 'Take a picture',
  command: 'Send another command', email: 'Send an email',
}
export const COMBINE: Record<string, string> = { max: 'the highest', min: 'the lowest', avg: 'the average', median: 'the middle one', sum: 'the sum' }
export const PERIOD: Record<string, string> = { avg: 'average', max: 'highest', min: 'lowest', median: 'middle value', sum: 'sum', change: 'change' }
export const LOST: Record<string, string> = { keep: 'stay as they were for a while', yes: 'count as met', no: 'count as not met' }

// minutesOf reads a time such as "1h30m0s", and timeOf writes one.
export const minutesOf = (d?: string) =>
  [...(d ?? '').matchAll(/([\d.]+)(h|ms|m|s)/g)].reduce((sum, [, n, u]) => sum + Number(n) * ({ h: 60, m: 1, s: 1 / 60, ms: 1 / 60000 }[u!] ?? 0), 0)
export const timeOf = (minutes: number) => `${Math.round(minutes * 60)}s`
export function span(d?: string): string {
  const m = minutesOf(d)
  if (m < 1) return `${Math.round(m * 60)} s`
  return m % 60 === 0 ? `${m / 60} h` : `${Math.round(m * 10) / 10} min`
}

const nameOf = (s: WarningSpec, key?: string) => s.inputs.find((i) => i.key === key)?.name || key || ''
const words = (v: unknown) => String(v).replace(/_/g, ' ')
const list = (v: WarningCondition['value']) => (Array.isArray(v) ? v.map(words).join(', ') : v === undefined ? '…' : words(v))
// conditionText says a condition in words, such as "Visibility is below 200 m".
export function conditionText(s: WarningSpec, c: WarningCondition): string {
  if (c.expr !== undefined) return c.expr || '…'
  const unit = s.inputs.find((i) => i.key === c.input)?.unit
  const u = unit && c.op && LIMITS.includes(c.op) ? ` ${unit}` : ''
  const end = c.end !== undefined ? `, until it is ${c.op?.startsWith('l') ? 'above' : 'below'} ${c.end}${u}` : ''
  return `${nameOf(s, c.input)} ${OPS[c.op ?? 'eq']} ${list(c.value)}${u}${end}`
}
export const needText = (need: number | undefined, of: number) => (of < 2 ? '' : !need || need === of ? 'all of' : need === 1 ? 'any of' : `at least ${need} of`)
export function valueText(i: WarningInput | undefined, v: unknown): string {
  if (v === null || v === undefined) return 'no reading'
  return `${typeof v === 'number' ? Math.round(v * 100) / 100 : words(v)}${i?.unit && typeof v === 'number' ? ` ${i.unit}` : ''}`
}
// textOf shows a message with the names of its live values, such as
// "VISIBILITY [Visibility] M".
export const textOf = (r: WarningResponse, inputs: WarningInput[] = []) => (r.text ?? '')
  .replace(/\{\{(.*?)\}\}/gs, (_, e: string) => `[${inputs.filter((i) => new RegExp(`\\b${i.key}\\b`).test(e)).map((i) => i.name || i.key).join(', ') || e.trim()}]`)
  .replace(/\s*\n\s*/g, ' ')
export function doesText(r: WarningResponse, inputs: WarningInput[] = []): string {
  if (r.name) return r.name
  switch (r.action) {
    case 'message': return `Show “${textOf(r, inputs)}”`
    case 'beacon': return 'Flash the beacons'
    case 'camera': return `Turn to ${r.preset}`
    case 'snapshot': return 'Take a picture'
    case 'email': return `Email ${r.emails?.join(', ')}`
  }
  return `Send ${r.command}`
}
export const colorOf = (l?: WarningLevel) => (!l ? 'var(--st-ok)' : l.severity === 'warning' ? 'var(--st-urgent)' : 'var(--st-attention)')
export const stateOf = (n: WarningNow | undefined, level: number) => n?.levels?.[level]

export const slug = (s: string, or: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^[^a-z]+|_+$/g, '').slice(0, 28) || or
// keyFor makes a key of a name that no other uses.
export function keyFor(name: string, or: string, others: string[]): string {
  const base = slug(name, or)
  let key = base
  for (let n = 2; others.includes(key) || ['level', 'hour', 'weekday', 'month', 'none', 'device', 'event', 'ts', 'true', 'false', 'null', 'and', 'or', 'not'].includes(key) || key.startsWith('warning_'); n++) key = `${base.replace(/^warning_/, 'w_')}_${n}`
  return key
}
export const isNew = (key: string) => key.startsWith('new_')
const fresh = () => `new_${Math.random().toString(36).slice(2, 8)}`

export const newInput = (part: string): WarningInput => ({ key: fresh(), name: '', part, stream: '' })
export const newCondition = (input = ''): WarningCondition => ({ input, op: 'gt', value: 0 })
export const newLevel = (input: string, name = '', severity: 'advisory' | 'warning' = 'warning'): WarningLevel => ({ key: fresh(), name, severity, any: [{ of: [newCondition(input)] }] })
export const newResponse = (levels: string[], part: string): WarningResponse => ({ key: fresh(), levels, action: 'message', part, text: '' })
export function newSpec(parts: { key: string }[]): WarningSpec {
  const input = newInput(parts[0]?.key ?? '')
  const level = { ...newLevel(input.key, 'Warning'), key: 'warning' }
  return { inputs: [input], levels: [level], responses: [], timezone: Intl.DateTimeFormat().resolvedOptions().timeZone }
}
