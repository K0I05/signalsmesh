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

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (auth.token) headers.Authorization = `Bearer ${auth.token}`
  const res = await fetch(path, { ...init, headers: { ...headers, ...(init?.headers ?? {}) } })
  if (res.status === 204) return undefined as T
  const body = await res.json().catch(() => ({}))
  if (!res.ok) throw new ApiError(body.error ?? `Request failed (${res.status})`, res.status)
  return body as T
}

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
  createDevice: (d: { workspaceId: string; name: string; labels: Record<string, string> }) =>
    post<{ device: Device; token: string }>('/api/v1/devices', d),
  deleteDevice: (id: string) => request<void>(`/api/v1/devices/${id}`, { method: 'DELETE' }),
  latest: (id: string) =>
    request<{ streams: Record<string, Point> }>(`/api/v1/devices/${id}/latest`).then((r) => r.streams),

  grantsGiven: (ws: string) => request<{ items: Grant[] }>(`/api/v1/workspaces/${ws}/grants`).then((r) => r.items),
  grantsReceived: () => request<{ items: Grant[] }>('/api/v1/grants/received').then((r) => r.items),
  createGrant: (g: Partial<Grant>) => post<Grant>('/api/v1/grants', g),
  revokeGrant: (id: string) => post<Grant>(`/api/v1/grants/${id}/revoke`),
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
