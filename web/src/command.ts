import { api, type Command, type DeviceControl, type Tag } from './api'
import { stop } from './road'
import { toNumber } from './widgets/format'

// What controls on dashboards share: saying what stands in the way, following
// a command until the device answers, and checking that it did what it says.

export type Say = (note: string, bad?: boolean) => void

export const stopTag = (c?: DeviceControl): Tag | undefined => c?.tags.find((t) => t.kind === 'stop')
export const cautionTag = (c?: DeviceControl): Tag | undefined => c?.tags.find((t) => t.kind === 'caution')

// Why a command cannot be sent now, as far as is known before it is tried.
export function inTheWay(c: DeviceControl | undefined, command?: string): string {
  const stop = stopTag(c)
  if (stop) return `Do not operate: ${stop.note} (${stop.setBy})`
  return c?.interlocks.find((l) => l.command === command && !l.depends && !l.ok)?.why ?? ''
}

export const isOn = (v: unknown) => v === 'on' || v === 'true' || toNumber(v) === 1

// Whether a reading says what was asked for. Equipment rarely reads back a
// setpoint to the last digit.
export function agrees(want: unknown, got: unknown): boolean {
  if (typeof want === 'boolean') return got !== undefined && isOn(got) === want
  const [a, b] = [toNumber(want), toNumber(got)]
  if (a !== null && b !== null) return Math.abs(a - b) <= Math.max(Math.abs(a) * 0.01, 1e-6)
  return String(want) === String(got)
}

const sleep = (s: number) => new Promise((r) => setTimeout(r, s * 1000))

// answer waits for the device, for about a minute.
export async function answer(device: string, sent: Command, alive: () => boolean, say: Say): Promise<boolean> {
  say('Sent, waiting for the device')
  for (const wait of [1, 1, 2, 2, 4, 5, 10, 15, 20]) {
    await sleep(wait)
    if (!alive()) return false
    const cmd = await api.commands(device).then((l) => l.find((x) => x.id === sent.id)).catch(() => undefined)
    if (cmd?.status === 'succeeded') return true
    if (cmd?.status === 'expired') return say('The device did not answer in time', true), false
    if (cmd && ['failed', 'cancelled'].includes(cmd.status)) return say(cmd.error || `The command ${cmd.status}`, true), false
  }
  say(stop(`No answer yet. It is given up at ${new Date(sent.expiresAt).toLocaleTimeString()}`), true)
  return false
}

// settle looks at the reading that shows the state, for half a minute, until
// it says what was asked for. A device can answer and still not have moved.
export async function settle(o: { device: string; stream: string; want: unknown; show: (v: unknown) => string; alive: () => boolean; say: Say; seen: () => unknown }) {
  o.say('The device answered, waiting to see it happen')
  let got: unknown
  for (const wait of [0, 1, 2, 3, 4, 5, 7, 8]) {
    await sleep(wait)
    if (!o.alive()) return
    got = await api.latestMany({ devices: [o.device], streams: [o.stream] }).then((r) => r[0]?.streams[o.stream]?.value).catch(() => undefined)
    if (!o.alive()) return
    if (agrees(o.want, got)) {
      await o.seen()
      return o.say(`Done, it reads ${o.show(got)}`)
    }
  }
  o.say(got === undefined ? 'The device answered, but nothing shows its state' : `The device answered, but it still reads ${o.show(got)}`, true)
}
