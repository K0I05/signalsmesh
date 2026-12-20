export interface Workspace {
  id: string
  parentId?: string
  name: string
  slug: string
  createdAt: string
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
  })
  const body = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(body.error ?? `Request failed (${res.status})`)
  return body as T
}

export const api = {
  health: () => request<{ status: string; version: string }>('/healthz'),
  listWorkspaces: () => request<{ items: Workspace[] }>('/api/v1/workspaces').then((r) => r.items),
  createWorkspace: (w: { name: string; slug: string; parentId?: string }) =>
    request<Workspace>('/api/v1/workspaces', { method: 'POST', body: JSON.stringify(w) }),
}
