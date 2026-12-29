import type { ProfileApplied } from './api'
import { say } from './dialogs'

// applied tells what a connection profile did to the devices of its type.
export function applied(r?: ProfileApplied) {
  if (!r) return say('Saved')
  const n = r.changed === 1 ? '1 device has it now' : `${r.changed} devices have it now`
  if (!r.skipped.length) return say(r.changed ? `Saved. ${n}.` : 'Saved. No device had to change.')
  const s = r.skipped[0]!
  const more = r.skipped.length > 1 ? `, and ${r.skipped.length - 1} more were not changed` : ''
  say(`${n}. ${s.name} was not changed: ${s.why}${more}.`)
}
