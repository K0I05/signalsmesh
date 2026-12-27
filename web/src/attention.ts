import { ref } from 'vue'
import { api } from './api'
import { current } from './workspace'

// Open alarms in the picked workspace and what is inside it, for the menu.
export const openAlarms = ref(0)
export async function countAlarms() {
  const ws = current.value
  const n = ws ? await api.alarms(ws, { open: true, below: true, limit: 1000 }).then((l) => l.filter((a) => !a.shelved).length).catch(() => 0) : 0
  if (ws === current.value) openAlarms.value = n
}

// Commands that wait for a person's approval there.
export const waitingApprovals = ref(0)
export async function countApprovals() {
  const ws = current.value
  const n = ws ? await api.approvals(ws, { pending: true, below: true, limit: 500 }).then((l) => l.length).catch(() => 0) : 0
  if (ws === current.value) waitingApprovals.value = n
}

// Open incidents there.
export const openIncidents = ref(0)
export async function countIncidents() {
  const ws = current.value
  const n = ws ? await api.incidents(ws, false, 1000).then((l) => l.length).catch(() => 0) : 0
  if (ws === current.value) openIncidents.value = n
}
export const badge = (n: number) => (n >= 1000 ? '999+' : String(n))

// A device is quiet when it has not sent anything for longer than usual: an
// hour, or what its label quiet_after says, like 10m, 26h or 2d.
const QUIET_MS = 3600_000
const UNIT_MS: Record<string, number> = { s: 1000, m: 60_000, h: 3600_000, d: 86400_000 }
export function quietAfter(d: { labels?: Record<string, string> }): number {
  const m = /^\s*(\d+(?:\.\d+)?)\s*([smhd])\s*$/.exec(d.labels?.quiet_after ?? '')
  return (m && Number(m[1]) * UNIT_MS[m[2]!]!) || QUIET_MS
}
export type Pulse = 'live' | 'quiet' | 'never'
export const pulseOf = (d: { lastSeen?: string; labels?: Record<string, string> }): Pulse =>
  !d.lastSeen ? 'never' : Date.now() - new Date(d.lastSeen).getTime() > quietAfter(d) ? 'quiet' : 'live'
export const PULSE: Record<Pulse, string> = { live: 'Sending data', quiet: 'Quiet: no data for longer than usual', never: 'Never sent data' }

// Dashboards starred in this browser.
const KEY = 'signalsmesh.starred'
export const starred = ref<string[]>(JSON.parse(localStorage.getItem(KEY) ?? '[]'))
export function star(id: string) {
  starred.value = starred.value.includes(id) ? starred.value.filter((x) => x !== id) : [...starred.value, id]
  localStorage.setItem(KEY, JSON.stringify(starred.value))
}
