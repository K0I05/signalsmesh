import {
  formatLabels, type AlarmRule, type AutomationSpec, type CalcSpec, type Flow, type Processor, type ResourceSelector, type Source, type Step, type Target,
} from '../api'
import { shortDuration, WIND_EXTRA } from './spec'

// The flow map: what reads which stream, worked out from the definitions.
// Nothing about it is stored, so it cannot disagree with what runs.

// Whose streams: one device or asset, those with labels, or not known here.
export interface Who {
  id?: string
  labels?: Record<string, string>
  kind?: 'device' | 'asset'
  shared?: boolean
}
export interface Use {
  who: Who
  stream: string
}
// What an alarm rule passes on; no stream can have this name.
export const ALARM = '(alarm)'
export const streamName = (s: string) => (s === ALARM ? 'alarm raised or cleared' : s)
export type Made = 'flow' | 'alarm' | 'calculation' | 'automation'
export type Draft =
  | { kind: 'flow'; item: Flow }
  | { kind: 'alarm'; item: AlarmRule }
  | { kind: 'calculation'; item: Processor<CalcSpec> }
  | { kind: 'automation'; item: Processor<AutomationSpec> }
export type NodeKind = 'source' | 'flow' | 'calculation' | 'automation' | 'alarm'
export interface MapNode {
  key: string
  kind: NodeKind
  id: string // of the flow, rule or calculation
  title: string
  detail: string
  off: boolean
  error: string
  draft: boolean
  reads: Use[]
  writes: Use[]
  outs: Use[] // the writes that get a row on the card
  x: number
  y: number
  h: number
}
export interface MapEdge {
  key: string
  from: MapNode
  to: MapNode
  out: number // row on the card it leaves from
  stream: string
}
export interface FlowMap {
  nodes: MapNode[]
  edges: MapEdge[]
  width: number
  height: number
}
export interface MapInput {
  flows: Flow[]
  draft: Draft | null // being built; replaces the saved one with its ID
  rules: AlarmRule[]
  calculations: Processor<CalcSpec>[]
  automations: Processor<AutomationSpec>[]
  labelsOf: Map<string, Record<string, string>> // of known devices
  names: Map<string, string>
}

export const CARD = { w: 230, head: 54, row: 26, gapX: 90, gapY: 18, pad: 24 }
export const portY = (n: MapNode, out: number) => n.y + CARD.head + CARD.row * out + CARD.row / 2
export const inY = (n: MapNode) => n.y + CARD.head / 2

const known = (w: Who) => !!w.id || !!w.labels
// What can be made from a stream: flows and alarm rules only pick devices by
// label, and only automations start on alarms.
export function canMake(u: Use): Made[] {
  if (u.stream === ALARM) return ['automation']
  if (u.who.id) return ['flow', 'alarm', 'calculation', 'automation']
  if (!Object.keys(u.who.labels ?? {}).length) return []
  return u.who.kind === 'asset' ? ['calculation', 'automation'] : u.who.shared ? ['flow'] : ['flow', 'alarm', 'calculation', 'automation']
}

const fits = (have: Record<string, string>, want: Record<string, string>) => Object.entries(want).every(([k, v]) => have[k] === v)
export function overlap(a: Who, b: Who, labelsOf: MapInput['labelsOf']): boolean {
  if (!known(a) || !known(b)) return true
  if (a.id && b.id) return a.id === b.id
  if (a.id || b.id) {
    const [one, many] = a.id ? [a, b] : [b, a]
    const l = labelsOf.get(one.id!)
    if (many.kind === 'asset') return !l && !one.id!.startsWith('new:') // only the labels of devices are known here
    return !!l && fits(l, many.labels!)
  }
  if ((a.kind ?? 'device') !== (b.kind ?? 'device')) return false
  // Two sets of labels can pick the same device unless a label differs.
  return Object.entries(a.labels!).every(([k, v]) => b.labels![k] === undefined || b.labels![k] === v)
}

const ofSource = (s: Source): Who => (s.deviceId ? { id: s.deviceId } : { labels: s.labels ?? {}, shared: s.shared || undefined })
export const ofSelector = (s: ResourceSelector): Who => (s.resourceId ? { id: s.resourceId } : { labels: s.labels ?? {}, kind: s.kind })
const ofTarget = (t: Target | undefined, self: Who): Who => (!t ? self : t.resourceId ? { id: t.resourceId } : {})
// Results kept elsewhere go to assets unless the target says otherwise.
const ofResults = (t: Target | undefined, self: Who): Who => (t && !t.resourceId ? { labels: t.labels ?? {}, kind: t.kind ?? 'asset' } : ofTarget(t, self))

// Stream names in an expression: words that are not text, calls or inputs.
const WORDS = new Set(['true', 'false', 'null', 'and', 'or', 'not', 'in', 'if', 'else', 'pi', 'e', 'now', 'ts', 'value', 'values'])
function wordsOf(expr = '', except: Record<string, unknown> = {}): string[] {
  const out = expr.replace(/"[^"]*"|'[^']*'/g, ' ').match(/(?<![\w.])[A-Za-z_]\w*(?![\w.]*\s*\()/g) ?? []
  return [...new Set(out)].filter((w) => !WORDS.has(w) && !(w in except))
}
const stepExprs = (steps: Step[] = []): string[] => steps.flatMap((s) => [s.when ?? '', ...stepExprs(s.then), ...stepExprs(s.else)])
const stepWrites = (steps: Step[] = []): Step[] =>
  steps.flatMap((s) => [...(s.type === 'write' && s.stream ? [s] : []), ...stepWrites(s.then), ...stepWrites(s.else)])

function flowNode(f: Flow): Omit<MapNode, 'outs' | 'x' | 'y' | 'h'> {
  const s = f.spec
  const who = ofSource(s.source)
  const to: Who = s.aggregate.across === 'group' ? (s.output.resourceId ? { id: s.output.resourceId } : { id: `new:${f.id}` }) : who
  const extra = [...(s.aggregate.fn === 'wind' ? WIND_EXTRA : []), ...(s.detect ? ['.score', '.anomaly'] : [])]
  return {
    key: `flow:${f.id}`,
    kind: 'flow',
    id: f.id,
    title: f.name || 'New flow',
    detail: `${s.aggregate.fn} every ${s.aggregate.calendar ?? (shortDuration(s.aggregate.window) || '…')}${s.aggregate.across === 'group' ? ', whole group' : ''}`,
    off: !f.enabled,
    error: f.lastError,
    draft: false,
    reads: [s.source.stream, s.source.directionStream].filter((x): x is string => !!x).map((stream) => ({ who, stream })),
    writes: (s.output.stream ? ['', ...extra] : []).map((e) => ({ who: to, stream: s.output.stream + e })),
  }
}

export function buildMap(o: MapInput): FlowMap {
  const nodes: MapNode[] = []
  const add = (n: Omit<MapNode, 'outs' | 'x' | 'y' | 'h'>) => nodes.push({ ...n, outs: [], x: 0, y: 0, h: 0 })
  const drafted = <T extends { id: string }>(kind: Made, list: T[]): T[] =>
    o.draft?.kind === kind ? [...list.filter((x) => x.id !== o.draft!.item.id), o.draft.item as unknown as T] : list
  for (const f of drafted('flow', o.flows)) add(flowNode(f))
  for (const c of drafted('calculation', o.calculations)) {
    const self = ofSelector(c.spec.source)
    const inputs = c.spec.inputs ?? {}
    const outs = c.spec.outputs ?? []
    const words = [c.spec.when, c.spec.position?.lat, c.spec.position?.lon, c.spec.levels?.value, ...outs.map((x) => x.expr)].flatMap((x) => wordsOf(x, inputs))
    add({
      key: `calculation:${c.id}`, kind: 'calculation', id: c.id, title: c.name || 'New calculation', detail: c.spec.kind, off: !c.enabled, error: c.lastError, draft: false,
      reads: [
        ...Object.values(inputs).filter((i) => i.stream).map((i) => ({ who: ofTarget(i.from, self), stream: i.stream! })),
        ...[...new Set(words)].map((stream) => ({ who: self, stream })),
      ],
      writes: [
        ...outs.filter((x) => x.stream).map((x) => ({ who: ofResults(c.spec.to, self), stream: x.stream! })),
        ...(c.spec.zones ?? []).filter((z) => z.name).flatMap((z) => ['.inside', '.event'].map((e) => ({ who: self, stream: z.name + e }))),
        ...(c.spec.levels?.stream ? ['', '.name'].map((e) => ({ who: self, stream: c.spec.levels!.stream + e })) : []),
      ],
    })
  }
  for (const a of drafted('automation', o.automations)) {
    const self = ofSelector(a.spec.source)
    const inputs = a.spec.inputs ?? {}
    const names = [...(a.spec.streams ?? []), ...[a.spec.when, ...stepExprs(a.spec.steps)].flatMap((x) => wordsOf(x, inputs))]
    add({
      key: `automation:${a.id}`, kind: 'automation', id: a.id, title: a.name || 'New automation', detail: a.spec.on === 'alarm' ? 'runs on alarms' : `${a.spec.steps.length} step${a.spec.steps.length === 1 ? '' : 's'}`,
      off: !a.enabled, error: a.lastError, draft: false,
      reads: [
        ...Object.values(inputs).filter((i) => i.stream).map((i) => ({ who: ofTarget(i.from, self), stream: i.stream! })),
        ...(a.spec.on === 'alarm' ? [{ who: self, stream: ALARM }] : [...new Set(names)].map((stream) => ({ who: self, stream }))),
      ],
      writes: stepWrites(a.spec.steps).map((x) => ({ who: ofResults(x.to, self), stream: x.stream! })),
    })
  }
  const OPS: Record<string, string> = { gt: '>', gte: '≥', lt: '<', lte: '≤', eq: '=', ne: '≠' }
  for (const r of drafted('alarm', o.rules)) {
    const s = r.spec
    add({
      key: `alarm:${r.id}`, kind: 'alarm', id: r.id, title: r.name || 'New alarm rule', detail: `${s.source.stream} ${s.condition.op === 'silent' ? 'silent' : `${OPS[s.condition.op] ?? s.condition.op} ${s.condition.value}`}, ${s.severity}`,
      off: !r.enabled, error: '', draft: false, reads: s.source.stream ? [{ who: ofSource(s.source), stream: s.source.stream }] : [],
      writes: [{ who: ofSource(s.source), stream: ALARM }],
    })
  }

  const draft = o.draft && nodes.find((n) => n.key === `${o.draft!.kind}:${o.draft!.item.id}`)
  if (draft) draft.draft = true

  // Connect every read to the nodes that write it, or to the devices.
  const edges: MapEdge[] = []
  const sources = new Map<string, MapNode>()
  const connect = (from: MapNode, to: MapNode, use: Use) => {
    let out = from.outs.findIndex((x) => x.stream === use.stream)
    if (out < 0) out = from.outs.push(use) - 1
    const key = `${from.key}/${use.stream}>${to.key}`
    if (!edges.some((e) => e.key === key)) edges.push({ key, from, to, out, stream: use.stream })
  }
  const makers = [...nodes]
  const writers = new Map<string, [MapNode, Use][]>()
  for (const n of makers) {
    if (n.writes[0]) n.outs.push(n.writes[0])
    if (n.kind !== 'flow') n.outs = [...new Map(n.writes.map((w) => [w.stream, w])).values()]
    for (const w of n.writes) writers.set(w.stream, [...(writers.get(w.stream) ?? []), [n, w]])
  }
  for (const n of makers) {
    for (const r of n.reads) {
      const from = (writers.get(r.stream) ?? []).filter(([m, w]) => m !== n && overlap(w.who, r.who, o.labelsOf))
      for (const [m, w] of from) connect(m, n, w)
      if (from.length || r.stream === ALARM) continue
      const key = `source:${JSON.stringify([r.who.id, Object.entries(r.who.labels ?? {}).sort(), r.who.kind ?? 'device', !!r.who.shared])}`
      let s = sources.get(key)
      if (!s) {
        const asset = r.who.kind === 'asset'
        s = {
          key, kind: 'source', id: r.who.id ?? '', off: false, error: '', draft: false, reads: [], writes: [], outs: [], x: 0, y: 0, h: 0,
          title: r.who.id ? (o.names.get(r.who.id) ?? `Resource ${r.who.id.slice(0, 8)}`) : formatLabels(r.who.labels) || (known(r.who) ? (asset ? 'All assets' : 'All devices') : 'Related devices'),
          detail: r.who.id ? 'One device or asset' : asset ? 'Assets with labels' : r.who.shared ? 'Devices with labels, shared too' : 'Devices with labels',
        }
        sources.set(key, s)
        nodes.push(s)
      }
      connect(s, n, r)
    }
  }
  return place(nodes, edges)
}

// True when what node a writes reaches node b.
export function reaches(m: FlowMap, a: string, b: string): boolean {
  const seen = new Set<string>()
  const todo = [a]
  while (todo.length) {
    const k = todo.pop()!
    if (k === b) return true
    if (seen.has(k)) continue
    seen.add(k)
    for (const e of m.edges) if (e.from.key === k) todo.push(e.to.key)
  }
  return false
}

// Columns from left to right by the longest way from the devices; within a
// column, cards sit next to what feeds them.
function place(nodes: MapNode[], edges: MapEdge[]): FlowMap {
  const into = new Map<MapNode, MapEdge[]>()
  const outOf = new Map<MapNode, MapEdge[]>()
  for (const e of edges) {
    into.set(e.to, [...(into.get(e.to) ?? []), e])
    outOf.set(e.from, [...(outOf.get(e.from) ?? []), e])
  }
  const rank = new Map<MapNode, number>()
  const open = new Set<MapNode>()
  const rankOf = (n: MapNode): number => {
    if (rank.has(n)) return rank.get(n)!
    if (open.has(n)) return 0 // a loop: two calculations feeding each other
    open.add(n)
    const r = n.kind === 'source' ? 0 : Math.max(1, ...(into.get(n) ?? []).map((e) => rankOf(e.from) + 1))
    open.delete(n)
    rank.set(n, r)
    return r
  }
  const columns: MapNode[][] = []
  for (const n of nodes) (columns[rankOf(n)] ??= []).push(n)
  for (const n of nodes) {
    n.h = CARD.head + CARD.row * n.outs.length + (n.outs.length ? 6 : 0)
    n.x = CARD.pad + rank.get(n)! * (CARD.w + CARD.gapX)
  }
  const mean = (v: number[]) => v.reduce((a, b) => a + b, 0) / v.length
  const settle = (col: MapNode[], want: (n: MapNode) => number) => {
    const at = new Map(col.map((n) => [n, want(n)]))
    col.sort((a, b) => at.get(a)! - at.get(b)! || a.title.localeCompare(b.title))
    let y = CARD.pad
    for (const n of col) {
      n.y = Math.max(y, Number.isFinite(at.get(n)!) ? at.get(n)! : y)
      y = n.y + n.h + CARD.gapY
    }
  }
  for (let c = 0; c < columns.length; c++) columns[c] ??= []
  columns[0]?.sort((a, b) => a.title.localeCompare(b.title))
  let y = CARD.pad
  for (const n of columns[0] ?? []) {
    n.y = y
    // Room for everything it feeds, so columns further right line up.
    y += Math.max(n.h, (outOf.get(n)?.length ?? 0) * 60) + CARD.gapY
  }
  for (const col of columns.slice(1))
    settle(col, (n) => {
      const from = into.get(n) ?? []
      return from.length ? mean(from.map((e) => portY(e.from, e.out))) - CARD.head / 2 : Infinity
    })
  if (columns[0])
    settle(columns[0], (n) => {
      const to = outOf.get(n) ?? []
      return to.length ? Math.min(...to.map((e) => e.to.y)) : n.y
    })
  return {
    nodes,
    edges,
    width: columns.length * (CARD.w + CARD.gapX) - CARD.gapX + 2 * CARD.pad,
    height: Math.max(0, ...nodes.map((n) => n.y + n.h)) + CARD.pad,
  }
}
