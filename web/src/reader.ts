import { inject, provide, type InjectionKey } from 'vue'
import { api, type Alarm, type Bucket, type Camera, type CameraImage, type Device, type ImageQuery, type LatestRows, type Point, type RadarInfo, type RadarPicture, type SharedLink, type SortRule, type StateTime } from './api'

// What tiles read data with: the signed-in API, or a public link that only
// opens what its dashboard shows.
export interface Reader {
  latestMany(q: { labels?: Record<string, string>; devices?: string[]; streams?: string[]; assets?: boolean }): Promise<LatestRows>
  buckets(device: string, stream: string, q: { from: number; to: number; bucket: string; fn?: string; tz: string }): Promise<{ buckets: Bucket[]; lost?: { ts: string; bad: number }[] }>
  states(device: string, stream: string, q: { from: number; to: number; bucket?: string; rules: SortRule[]; hold?: string; tz: string }): Promise<{ to: string; states: StateTime[] }>
  points(device: string, stream: string, from: string, to: string, limit: number): Promise<Point[]>
  mapSettings(): Promise<{ tiles: string; attribution: string }>
  openAlarms(workspace: string): Promise<Pick<Alarm, 'id' | 'severity' | 'ruleName' | 'resourceName' | 'workspaceId' | 'workspaceName' | 'raisedAt' | 'ackedAt' | 'shelved' | 'suspect' | 'unsure'>[]>
  listDevices(labels?: Record<string, string>): Promise<Pick<Device, 'id' | 'name' | 'labels'>[]>
  listAssets(): Promise<Pick<Device, 'id' | 'name' | 'labels'>[]>
  cameras(ids: string[]): Promise<Camera[]>
  images(device: string, q: ImageQuery): Promise<{ items: CameraImage[]; next: string }>
  picture(device: string, image: string, full: boolean): Promise<Blob>
  radar(workspace?: string): Promise<RadarInfo>
  weatherMap(workspace: string, bbox: number[], zoom: number): ReturnType<typeof api.weatherMap>
  radarTile(picture: RadarPicture, frame: string, z: number, x: number, y: number, signal: AbortSignal): Promise<Blob>
  visitor: boolean
}

const KEY: InjectionKey<Reader> = Symbol('reader')
const signedIn: Reader = {
  latestMany: api.latestMany,
  buckets: api.buckets,
  states: api.states,
  points: api.points,
  mapSettings: api.mapSettings,
  openAlarms: (ws) => api.alarms(ws, { open: true, below: true }),
  listDevices: (labels) => api.listDevices(labels),
  listAssets: () => api.assets(),
  cameras: (ids) => api.cameras(ids),
  images: (d, q) => api.images(d, q),
  picture: (d, i, full) => api.picture(d, i, full),
  radar: (ws) => api.radar(ws),
  weatherMap: (ws, bbox, zoom) => api.weatherMap(ws, bbox, zoom),
  radarTile: (p, f, z, x, y, signal) => api.radarTile(p, f, z, x, y, signal),
  visitor: false,
}

export const matches = (labels: Record<string, string>, want: Record<string, string>) => Object.entries(want).every(([k, v]) => labels[k] === v)

// visitorReader reads through a public link to a dashboard.
export function visitorReader(token: string, page: () => SharedLink): Reader {
  const base = `/api/v1/shared/${encodeURIComponent(token)}`
  return {
    latestMany: (q) => api.latestMany(q, base),
    buckets: (d, s, q) => api.buckets(d, s, q, base),
    states: (d, s, q) => api.states(d, s, q, base),
    points: (d, s, from, to, limit) => api.points(d, s, from, to, limit, base),
    mapSettings: async () => page().map ?? { tiles: '', attribution: '' },
    openAlarms: () => api.sharedAlarms(token),
    listDevices: async (labels = {}) => (page().devices ?? []).filter((d) => d.kind !== 'asset' && matches(d.labels, labels)),
    listAssets: async () => (page().devices ?? []).filter((d) => d.kind === 'asset'),
    cameras: (ids) => api.cameras(ids, base),
    images: (d, q) => api.images(d, q, base),
    picture: (d, i, full) => api.picture(d, i, full, base),
    radar: () => api.radar('', base),
    weatherMap: (_, bbox, zoom) => api.weatherMap('', bbox, zoom, base),
    radarTile: (p, f, z, x, y, signal) => api.radarTile(p, f, z, x, y, signal, base),
    visitor: true,
  }
}

export const provideReader = (r: Reader | undefined) => {
  provide(KEY, r ?? signedIn)
  return r ?? signedIn
}
export const useReader = () => inject(KEY, signedIn)
