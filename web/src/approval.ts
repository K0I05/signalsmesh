// Words for commands that wait for approval, and for how they ended.
import type { Approval } from './api'
import { patternCommand } from './signal'
import { summary } from './sign'

export interface SignValue {
  text?: string
  multi?: string
  minutes?: number
  [k: string]: unknown
}
type Params = Record<string, unknown> | null | undefined
const written = (command: string, params: Params, stream: string) => command === 'write' && params?.stream === stream

// signValue is the message in a command for a sign, undefined for others.
export function signValue(command: string, params: Params): SignValue | undefined {
  if (!written(command, params, 'message')) return
  const v = params!.value
  return typeof v === 'string' ? { text: v } : v && typeof v === 'object' ? (v as SignValue) : {}
}

// beaconWords says what a command does to a flashing beacon.
export function beaconWords(value: unknown): string {
  const v = (value !== null && typeof value === 'object' ? value : { on: value }) as { on?: unknown; minutes?: unknown; reason?: unknown }
  const why = v.reason ? `: ${v.reason}` : ''
  return v.on === true ? `Flash for ${v.minutes ?? 60} min${why}` : `Stop flashing${why}`
}
export const isBeacon = (command: string, params: Params) => written(command, params, 'beacon')

// says is a command in a few words.
export function says(command: string, params: Params): string {
  const sign = signValue(command, params)
  if (sign) {
    const text = sign.text?.replace(/\s*\n\s*/g, ' ') || (sign.multi && summary(sign.multi))
    return text ? `Show “${text}”` : 'Clear the sign'
  }
  if (written(command, params, 'pattern')) return patternCommand(params!.value)
  if (isBeacon(command, params)) return beaconWords(params!.value)
  if (command === 'write' && typeof params?.stream === 'string' && typeof params.value === 'number') return `Set ${params.stream.replace(/_/g, ' ')} to ${params.value}`
  if (command === 'ptz' && typeof params?.preset === 'string') return `Turn to ${params.preset}`
  return params && Object.keys(params).length ? `${command} ${JSON.stringify(params)}` : command
}

// asks is what a person proposed for a setpoint.
export function asks(a: Pick<Approval, 'command' | 'params' | 'backAt' | 'undo'>) {
  const to = says(a.command, a.params)
  if (!a.backAt) return `${to} °C`
  return `${to} °C until ${clock(a.backAt)}${typeof a.undo?.value === 'number' ? `, then back to ${a.undo.value} °C` : ''}`
}

export const STATUS: Record<Approval['status'], string> = {
  pending: 'waiting', approved: 'approved', rejected: 'turned down', withdrawn: 'no longer needed', expired: 'not answered in time', sent: 'sent automatically',
}

// timeLeft says how long there is to answer.
export function timeLeft(a: Pick<Approval, 'expiresAt'>, now: number) {
  const s = Math.max(0, Math.round((new Date(a.expiresAt).getTime() - now) / 1000))
  return s >= 5400 ? `${Math.round(s / 3600)} h left` : s >= 90 ? `${Math.round(s / 60)} min left` : s ? `${s} s left` : 'time is up'
}

// How long an operator can keep automatic commands off a device.
export const HOLDS: [string, string][] = [['30m', '30 minutes'], ['1h', '1 hour'], ['2h', '2 hours'], ['4h', '4 hours'], ['8h', '8 hours'], ['24h', '24 hours']]

// clock is a time today, with the date on other days.
export function clock(s: string) {
  const d = new Date(s)
  const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  return d.toDateString() === new Date().toDateString() ? time : `${d.toLocaleDateString([], { month: 'short', day: 'numeric' })}, ${time}`
}

// readings writes the values that led to it, as "temperature -4.2".
export const readings = (values: Approval['values']) =>
  Object.entries(values ?? {})
    .filter(([, v]) => v !== null && typeof v !== 'object')
    .map(([k, v]) => `${k.replace(/_/g, ' ')} ${typeof v === 'number' ? Math.round(v * 100) / 100 : typeof v === 'boolean' ? (v ? 'yes' : 'no') : v}`)
