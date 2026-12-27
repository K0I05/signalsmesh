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

// A device is quiet when it has not sent anything for this long.
export const QUIET_MS = 3600_000
export type Pulse = 'live' | 'quiet' | 'never'
export const pulseOf = (d: { lastSeen?: string }): Pulse =>
  !d.lastSeen ? 'never' : Date.now() - new Date(d.lastSeen).getTime() > QUIET_MS ? 'quiet' : 'live'
export const PULSE: Record<Pulse, string> = { live: 'Sent data in the last hour', quiet: 'No data for over an hour', never: 'Never sent data' }

// Dashboards starred in this browser.
const KEY = 'signalsmesh.starred'
export const starred = ref<string[]>(JSON.parse(localStorage.getItem(KEY) ?? '[]'))
export function star(id: string) {
  starred.value = starred.value.includes(id) ? starred.value.filter((x) => x !== id) : [...starred.value, id]
  localStorage.setItem(KEY, JSON.stringify(starred.value))
}
