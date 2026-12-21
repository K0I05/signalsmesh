export interface Workspace {
  id: string
  parentId?: string
  name: string
  slug: string
  createdAt: string
  role?: string
}

export interface Device {
  id: string
  kind: string
  ownerWorkspace: string
  name: string
  labels: Record<string, string>
  createdAt: string
  access?: 'owner' | 'shared'
  grantId?: string
  deviceTypeId?: string
}

export interface Selector {
  kind?: string
  labels: Record<string, string>
}

export interface Grant {
  id: string
  ownerWorkspace: string
  resourceId?: string
  selector?: Selector
  granteeKind: 'workspace' | 'team' | 'user' | 'public'
  granteeId?: string
  permissions: string[]
  streams?: string[]
  dataFrom?: string
  expiresAt?: string
  revokedAt?: string
  reshare?: boolean
  parentGrantId?: string
  grantedBy?: string
}

export type ValueType = 'number' | 'bool' | 'string' | 'json'
export interface StreamSpec {
  name: string
  type: ValueType
  unit?: string
  description?: string
}
export interface DeviceType {
  id: string
  workspaceId: string
  name: string
  description: string
  spec: { streams: StreamSpec[]; attributes?: unknown[]; commands?: unknown[]; strict: boolean }
  createdAt: string
}

export interface Source {
  deviceId?: string
  labels?: Record<string, string>
  stream: string
}
export interface FlowSpec {
  source: Source
  aggregate: { fn: string; window: string; across?: 'device' | 'group'; grace?: string; state?: unknown }
  output: { stream: string; resourceId?: string }
}
export interface Flow {
  id: string
  workspaceId: string
  name: string
  spec: FlowSpec
  enabled: boolean
  watermark?: string
  lastRunAt?: string
  lastError: string
}

export type WidgetType = 'value' | 'chart' | 'table' | 'alarms' | 'text'
export interface Widget {
  id: string
  type: WidgetType
  title?: string
  x: number
  y: number
  w: number
  h: number
  source: { deviceId?: string; variable?: string; labels?: Record<string, string> }
  streams?: string[]
  options?: { unit?: string; decimals?: number; fn?: string; text?: string }
}
export interface DashboardVariable {
  name: string
  title?: string
  labels: Record<string, string>
}
export interface DashboardSpec {
  range?: string
  variables?: DashboardVariable[]
  widgets: Widget[]
}
export interface Dashboard {
  id: string
  ownerWorkspace: string
  name: string
  labels: Record<string, string>
  spec: DashboardSpec
  updatedAt: string
  access: 'owner' | 'shared'
  canEdit: boolean
}
export interface LatestRow {
  device: Device
  access: 'owner' | 'shared'
  streams: Record<string, Point>
}
export interface Bucket {
  ts: string
  value: number
  min: number
  max: number
  count: number
}

export interface AlarmSpec {
  source: Source
  condition: { op: string; value: number }
  for?: string
  severity: string
  notify: { webhook?: string; emails?: string[] }
}
export interface AlarmRule {
  id: string
  workspaceId: string
  name: string
  spec: AlarmSpec
  enabled: boolean
}
export interface Alarm {
  id: string
  ruleId: string
  ruleName: string
  resourceId: string
  resourceName: string
  severity: string
  raisedAt: string
  raiseValue?: number
  clearedAt?: string
  ackedAt?: string
}

export interface Point {
  ts: string
  value: unknown
}

const TOKEN_KEY = 'signalsmesh.token'
export const auth = {
  get token() {
    return localStorage.getItem(TOKEN_KEY) ?? ''
  },
  set(token: string) {
    localStorage.setItem(TOKEN_KEY, token)
  },
  clear() {
    localStorage.removeItem(TOKEN_KEY)
  },
}

export class ApiError extends Error {
  constructor(
    message: string,
    public status: number,
  ) {
    super(message)
  }
}

export interface PlanItem {
  kind: string
  name: string
  action: 'create' | 'update' | 'unchanged'
}

// Text endpoints (YAML export and apply).
export async function requestText(path: string, init?: RequestInit): Promise<string> {
  const res = await fetch(path, { ...init, headers: { Authorization: `Bearer ${auth.token}`, ...(init?.headers ?? {}) } })
  const text = await res.text()
  if (!res.ok) {
    let msg = `Request failed (${res.status})`
    try {
      msg = JSON.parse(text).error ?? msg
    } catch {
      /* not JSON */
    }
    throw new ApiError(msg, res.status)
  }
  return text
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (auth.token) headers.Authorization = `Bearer ${auth.token}`
  const res = await fetch(path, { ...init, headers: { ...headers, ...(init?.headers ?? {}) } })
  if (res.status === 204) return undefined as T
  const body = await res.json().catch(() => ({}))
  if (!res.ok) throw new ApiError(body.error ?? `Request failed (${res.status})`, res.status)
  return body as T
}

const put = <T>(path: string, body: unknown) => request<T>(path, { method: 'PUT', body: JSON.stringify(body) })
const del = (path: string) => request<void>(path, { method: 'DELETE' })
const items = <T>(path: string) => request<{ items: T[] }>(path).then((r) => r.items)

const post = <T>(path: string, body?: unknown) =>
  request<T>(path, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) })

export const api = {
  health: () => request<{ status: string; version: string }>('/healthz'),
  me: () => request<{ user: { id: string; email: string; isAdmin: boolean } }>('/api/v1/me'),

  listWorkspaces: () => request<{ items: Workspace[] }>('/api/v1/workspaces').then((r) => r.items),
  createWorkspace: (w: { name: string; slug: string; parentId?: string }) => post<Workspace>('/api/v1/workspaces', w),

  listDevices: (labels: Record<string, string> = {}) => {
    const q = new URLSearchParams()
    for (const [k, v] of Object.entries(labels)) q.append('label', `${k}=${v}`)
    return request<{ items: Device[] }>(`/api/v1/devices?${q}`).then((r) => r.items)
  },
  lookupWorkspace: (slug: string) =>
    request<{ id: string; name: string; slug: string }>(`/api/v1/workspaces/lookup?slug=${encodeURIComponent(slug)}`),
  createDevice: (d: { workspaceId: string; name: string; labels: Record<string, string>; deviceTypeId?: string }) =>
    post<{ device: Device; token: string }>('/api/v1/devices', d),
  bulkDevices: (b: {
    workspace?: string
    labels?: Record<string, string>
    ids?: string[]
    action: 'label' | 'set_type' | 'delete'
    addLabels?: Record<string, string>
    removeLabels?: string[]
    deviceTypeId?: string
    dryRun?: boolean
  }) => post<{ matched: number; changed: number; items: { id: string; name: string }[] }>('/api/v1/devices/bulk', b),
  importDevices: (ws: string, csv: string, dryRun: boolean) =>
    requestText(`/api/v1/devices/import?workspace=${ws}${dryRun ? '&dryRun=true' : ''}`, {
      method: 'POST',
      body: csv,
      headers: { 'Content-Type': 'text/csv' },
    }).then(
      (t) =>
        JSON.parse(t) as {
          created: { line: number; name: string; id?: string; token?: string }[]
          skipped: { line: number; name: string; reason: string }[]
        },
    ),
  deleteDevice: (id: string) => request<void>(`/api/v1/devices/${id}`, { method: 'DELETE' }),
  latest: (id: string) =>
    request<{ streams: Record<string, Point> }>(`/api/v1/devices/${id}/latest`).then((r) => r.streams),

  grantsGiven: (ws: string) => request<{ items: Grant[] }>(`/api/v1/workspaces/${ws}/grants`).then((r) => r.items),
  grantsReceived: () => request<{ items: Grant[] }>('/api/v1/grants/received').then((r) => r.items),
  createGrant: (g: Partial<Grant>) => post<Grant>('/api/v1/grants', g),
  revokeGrant: (id: string) => post<Grant>(`/api/v1/grants/${id}/revoke`),

  createAsset: (a: { workspaceId: string; name: string; labels?: Record<string, string> }) => post<Device>('/api/v1/assets', a),

  deviceTypes: (ws: string) => items<DeviceType>(`/api/v1/workspaces/${ws}/device-types`),
  createDeviceType: (ws: string, t: Pick<DeviceType, 'name' | 'description' | 'spec'>) =>
    post<DeviceType>(`/api/v1/workspaces/${ws}/device-types`, t),
  deleteDeviceType: (id: string) => del(`/api/v1/device-types/${id}`),

  flows: (ws: string) => items<Flow>(`/api/v1/workspaces/${ws}/flows`),
  createFlow: (ws: string, f: { name: string; spec: FlowSpec; enabled?: boolean }) => post<Flow>(`/api/v1/workspaces/${ws}/flows`, f),
  updateFlow: (f: Flow) => put<Flow>(`/api/v1/flows/${f.id}`, { name: f.name, spec: f.spec, enabled: f.enabled }),
  deleteFlow: (id: string) => del(`/api/v1/flows/${id}`),
  runFlow: (id: string) => post<Flow>(`/api/v1/flows/${id}/run`),
  backfillFlow: (id: string, from: string) => post<Flow>(`/api/v1/flows/${id}/backfill`, { from }),

  alarmRules: (ws: string) => items<AlarmRule>(`/api/v1/workspaces/${ws}/alarm-rules`),
  createAlarmRule: (ws: string, r: { name: string; spec: AlarmSpec; enabled?: boolean }) =>
    post<AlarmRule>(`/api/v1/workspaces/${ws}/alarm-rules`, r),
  updateAlarmRule: (r: AlarmRule) => put<AlarmRule>(`/api/v1/alarm-rules/${r.id}`, { name: r.name, spec: r.spec, enabled: r.enabled }),
  deleteAlarmRule: (id: string) => del(`/api/v1/alarm-rules/${id}`),
  alarms: (ws: string, open = false) => items<Alarm>(`/api/v1/workspaces/${ws}/alarms?open=${open}`),
  ackAlarm: (id: string) => post<Alarm>(`/api/v1/alarms/${id}/ack`),

  exportWorkspace: (ws: string) => requestText(`/api/v1/workspaces/${ws}/export`),
  applyBundle: (ws: string, yaml: string, dryRun: boolean) =>
    requestText(`/api/v1/workspaces/${ws}/apply${dryRun ? '?dryRun=true' : ''}`, {
      method: 'POST',
      body: yaml,
      headers: { 'Content-Type': 'application/yaml' },
    }).then((t) => JSON.parse(t) as { dryRun: boolean; plan: PlanItem[] }),

  dashboards: () => items<Dashboard>('/api/v1/dashboards'),
  dashboard: (id: string) => request<Dashboard>(`/api/v1/dashboards/${id}`),
  createDashboard: (d: { workspaceId: string; name: string; labels?: Record<string, string>; spec: DashboardSpec }) =>
    post<Dashboard>('/api/v1/dashboards', d),
  saveDashboard: (d: Dashboard) =>
    put<Dashboard>(`/api/v1/dashboards/${d.id}`, { name: d.name, labels: d.labels, spec: d.spec, ifUpdatedAt: d.updatedAt }),
  deleteDashboard: (id: string) => del(`/api/v1/dashboards/${id}`),

  latestMany: (q: { labels?: Record<string, string>; devices?: string[]; streams?: string[] }) => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries(q.labels ?? {})) p.append('label', `${k}=${v}`)
    for (const d of q.devices ?? []) p.append('device', d)
    for (const s of q.streams ?? []) p.append('stream', s)
    return items<LatestRow>(`/api/v1/latest?${p}`)
  },
  buckets: (device: string, stream: string, from: Date, bucket: string, fn = 'avg') =>
    request<{ buckets: Bucket[]; clamped: boolean }>(
      `/api/v1/devices/${device}/streams/${encodeURIComponent(stream)}?` +
        new URLSearchParams({ from: from.toISOString().replace(/\.\d+Z$/, 'Z'), bucket, fn }),
    ),
}

// "site=hangar-7, model=th-200" <-> { site: 'hangar-7', model: 'th-200' }
export function parseLabels(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of text.split(',')) {
    const [k, ...rest] = part.split('=')
    if (k?.trim()) out[k.trim()] = rest.join('=').trim()
  }
  return out
}
export const formatLabels = (l: Record<string, string> = {}) =>
  Object.entries(l)
    .map(([k, v]) => `${k}=${v}`)
    .join(', ')
