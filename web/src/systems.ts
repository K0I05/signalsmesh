import { api, type Level, type MapFilter, type Status, type SystemDesign, type SystemItem, type SystemSetting } from './api'

// How things are doing, the most urgent first, as the server ranks them.
export const STATUSES: Status[] = ['urgent', 'attention', 'quiet', 'none', 'ok', 'hidden']
export const STATUS: Record<Status, { name: string; about: string; sign: string }> = {
  urgent: { name: 'Urgent', about: 'A critical or major alarm, or a warning in effect', sign: '!' },
  attention: { name: 'Needs a look', about: 'A smaller alarm, an advisory, or part of a system went quiet', sign: '!' },
  quiet: { name: 'Quiet', about: 'No data for longer than usual', sign: '…' },
  none: { name: 'No data yet', about: 'Never sent anything', sign: '' },
  ok: { name: 'OK', about: 'Sends data and has no alarm', sign: '' },
  hidden: { name: 'Not told', about: 'Shared with you without its state', sign: '?' },
}
export const LEVELS: Record<Level, string> = { normal: 'Normal', advisory: 'Advisory', fault: 'Fault', warning: 'Warning' }

// Tabs of the device page that control a device.
export const OPENS: Record<string, string> = {
  '': 'Readings', wind: 'Wind warning', sign: 'Sign', beacon: 'Beacon', station: 'Weather station', signal: 'Signal', ramp: 'Ramp meter',
  lighting: 'Lighting', roadside: 'Roadside unit', pictures: 'Pictures', commands: 'Commands',
}
export const readingLabel = (s: string) => s.replace(/^attr:/, '').replace(/[._]/g, ' ')

// The filter as the address of the page holds it, so a link or the back
// button brings it back.
export type Query = Record<string, string | null | (string | null)[] | undefined>
const list = (v: Query[string]) => (Array.isArray(v) ? v : v ? [v] : []).filter((x): x is string => !!x)
export function filterOf(q: Query): MapFilter {
  const f: MapFilter = {}
  const labels: Record<string, string> = {}
  for (const l of list(q.label)) {
    const at = l.indexOf('=')
    if (at > 0) labels[l.slice(0, at)] = l.slice(at + 1)
  }
  if (Object.keys(labels).length) f.labels = labels
  const statuses = list(q.status).filter((s): s is Status => s in STATUS)
  if (statuses.length) f.statuses = statuses
  if (list(q.device_type)[0]) f.deviceType = list(q.device_type)[0]
  if (list(q.system_type)[0]) f.systemType = list(q.system_type)[0]
  if (list(q.q)[0]) f.q = list(q.q)[0]
  return f
}
export const queryOf = (f: MapFilter): Query => ({
  label: f.labels ? Object.entries(f.labels).map(([k, v]) => `${k}=${v}`) : undefined,
  status: f.statuses?.length ? f.statuses : undefined,
  device_type: f.deviceType || undefined,
  system_type: f.systemType || undefined,
  q: f.q || undefined,
})
export const isFiltered = (f: MapFilter) => Object.values(queryOf(f)).some((v) => v !== undefined)

// ---- limits of a system ----

export interface SettingRow { set: SystemSetting; items: SystemItem[]; value: number | null; mixed: boolean }
// settingsOf says what each limit is now. The devices of a part can differ.
export function settingsOf(d: SystemDesign | undefined, parts: { key: string; items: SystemItem[] }[]): SettingRow[] {
  return (d?.settings ?? []).map((set) => {
    const items = parts.find((p) => p.key === set.part)?.items ?? []
    const values = [...new Set(items.map((i) => i.settings?.[set.key] ?? set.default ?? null))]
    return { set, items, value: values.length === 1 && typeof values[0] === 'number' ? values[0] : null, mixed: values.length > 1 }
  })
}
export const applySetting = (row: SettingRow, value: number) =>
  Promise.all(
    row.items.map((i) =>
      row.set.stream
        ? api.sendCommand(i.id, { name: 'write', params: { stream: row.set.stream, value: { [row.set.key]: value } }, ttl: '5m' })
        : api.putAttributes(i.id, 'server', { [row.set.key]: value }),
    ),
  )
