import type { Alarm, Relation, RelationKind, Thing } from './api'

// Words for relationships, and the layout of their diagram.

export const KINDS: { id: RelationKind; back: string; hint: string }[] = [
  { id: 'contains', back: 'is in', hint: 'a building its floors, a room its devices' },
  { id: 'feeds', back: 'is fed by', hint: 'a pump an ice pad, a switchboard a pump' },
  { id: 'measures', back: 'is measured by', hint: 'a sensor a room' },
  { id: 'controls', back: 'is controlled by', hint: 'a controller a valve' },
  { id: 'serves', back: 'is served by', hint: 'an ice pad an event, a fan a barn' },
]
export const MEDIA = ['power', 'water', 'air', 'cooling', 'heat', 'gas', 'fuel', 'data']
export const HIDDEN = 'Something that is not shared with you'

// verb reads a relationship from its start, or from its end when back is set.
export function verb(r: Pick<Relation, 'kind' | 'medium'>, back = false): string {
  const v = back ? KINDS.find((k) => k.id === r.kind)!.back : r.kind
  return !r.medium ? v : back ? `gets ${r.medium} from` : `feeds ${r.medium} to`
}

// affected lists what an alarm affects in a few words.
export function affected(a: Alarm['affects']): string {
  if (!a) return ''
  const more = [a.more && `${a.more} more`, a.hidden && `${a.hidden} not shared with you`].filter(Boolean) as string[]
  const all = [...a.names, ...more]
  return all.length > 1 ? `${all.slice(0, -1).join(', ')} and ${all.at(-1)}` : (all[0] ?? '')
}

export const holds = (r: Relation, now = Date.now()) => Date.parse(r.startsAt) <= now && (!r.endsAt || Date.parse(r.endsAt) > now)

const RANK = ['', 'info', 'warning', 'minor', 'major', 'critical']
export const worse = (a?: string, b?: string) => (RANK.indexOf(a ?? '') >= RANK.indexOf(b ?? '') ? a : b)

// ---- Places ----

export interface PlaceNode {
  thing: Thing
  depth: number
  alarm?: string // the worst in it, itself included
  inside: number // things in it, at any depth
}

// places lists what contains what as a tree, a thing below what it is in.
export function places(items: Relation[], things: Record<string, Thing>): PlaceNode[] {
  const kids = new Map<string, string[]>()
  const inner = new Set<string>()
  for (const r of items) {
    if (r.kind !== 'contains' || !r.from || !r.to || !holds(r)) continue
    kids.set(r.from, [...(kids.get(r.from) ?? []), r.to])
    inner.add(r.to)
  }
  const byName = (a: string, b: string) =>
    Number(kids.has(b)) - Number(kids.has(a)) || things[a]!.name.localeCompare(things[b]!.name, undefined, { numeric: true })
  const out: PlaceNode[] = []
  const walk = (id: string, depth: number, above: string[]) => {
    const node: PlaceNode = { thing: things[id]!, depth, alarm: things[id]!.alarm, inside: 0 }
    out.push(node)
    for (const k of [...(kids.get(id) ?? [])].sort(byName)) {
      if (above.includes(k)) continue
      const sub = walk(k, depth + 1, [...above, k])
      node.inside += sub.inside + 1
      node.alarm = worse(node.alarm, sub.alarm)
    }
    return node
  }
  for (const id of [...kids.keys()].filter((id) => !inner.has(id)).sort(byName)) walk(id, 0, [id])
  return out
}

// ---- Diagram ----

export interface Box {
  id: string
  thing?: Thing // left out for something hidden
  x: number
  y: number
}
export interface Wire {
  id: string
  relation: Relation
  from: string
  to: string
  path: string
  label: string
  lx: number
  ly: number
}
export interface Drawing {
  boxes: Box[]
  wires: Wire[]
  width: number
  height: number
}
export const BOX = { w: 168, h: 46 }
const GAP = { x: 68, y: 18, part: 34 }
export const MOST = 150 // boxes that one diagram shows

interface Link {
  r: Relation
  from: string
  to: string
}

// links are the relationships that a diagram draws: all that hold now but
// contains, which is the tree of places. What is hidden has a box for each.
export const links = (items: Relation[], at?: number): Link[] =>
  items.filter((r) => r.kind !== 'contains' && holds(r, at)).map((r) => ({ r, from: r.from ?? `?${r.id}`, to: r.to ?? `?${r.id}` }))

// around keeps the links on the way to and from one thing.
export function around(all: Link[], id: string): Link[] {
  const keep = new Set<string>()
  for (const down of [true, false]) {
    const seen = new Set([id])
    const queue = [id]
    for (let at = queue.shift(); at !== undefined; at = queue.shift()) {
      for (const l of all) {
        const [a, b] = down ? [l.from, l.to] : [l.to, l.from]
        if (a !== at) continue
        keep.add(l.r.id)
        if (!seen.has(b)) queue.push(b)
        seen.add(b)
      }
    }
  }
  // The sensors of what is shown belong to it.
  const shown = new Set(all.filter((l) => keep.has(l.r.id)).flatMap((l) => [l.from, l.to]))
  return all.filter((l) => keep.has(l.r.id) || (l.r.kind === 'measures' && shown.has(l.to)))
}

// draw puts sources on the left and what depends on them to the right, each
// group of things that hang together below the last.
export function draw(all: Link[], things: Record<string, Thing>): Drawing {
  const near = new Map<string, string[]>()
  for (const l of all) {
    near.set(l.from, [...(near.get(l.from) ?? []), l.to])
    near.set(l.to, [...(near.get(l.to) ?? []), l.from])
  }
  const part = new Map<string, number>()
  let parts = 0
  for (const id of near.keys()) {
    if (part.has(id)) continue
    const queue = [id]
    part.set(id, parts)
    for (let at = queue.pop(); at !== undefined; at = queue.pop())
      for (const n of near.get(at)!) if (!part.has(n)) (part.set(n, parts), queue.push(n))
    parts++
  }
  const groups = Array.from({ length: parts }, (_, i) => all.filter((l) => part.get(l.from) === i)).sort((a, b) => b.length - a.length)
  const out: Drawing = { boxes: [], wires: [], width: 0, height: 0 }
  for (const g of groups) {
    const d = drawPart(g, things)
    const top = out.height ? out.height + GAP.part : 0
    out.boxes.push(...d.boxes.map((b) => ({ ...b, y: b.y + top })))
    out.wires.push(...d.wires(top))
    out.width = Math.max(out.width, d.width)
    out.height = top + d.height
  }
  return out
}

function drawPart(all: Link[], things: Record<string, Thing>) {
  const ids = [...new Set(all.flatMap((l) => [l.from, l.to]))]
  const next = new Map(ids.map((id) => [id, [] as Link[]]))
  for (const l of all) next.get(l.from)!.push(l)

  // Links that close a loop do not count for the columns.
  const state = new Map<string, 1 | 2>()
  const back = new Set<Link>()
  const visit = (id: string) => {
    state.set(id, 1)
    for (const l of next.get(id)!) {
      if (state.get(l.to) === 1) back.add(l)
      else if (!state.has(l.to)) visit(l.to)
    }
    state.set(id, 2)
  }
  const into = new Map<string, number>()
  for (const l of all) into.set(l.to, (into.get(l.to) ?? 0) + 1)
  for (const id of [...ids].sort((a, b) => (into.get(a) ?? 0) - (into.get(b) ?? 0))) if (!state.has(id)) visit(id)
  const ahead = all.filter((l) => !back.has(l))

  // The column of each: after all that lead to it, and what nothing leads to
  // right before what it leads to.
  const col = new Map(ids.map((id) => [id, 0]))
  for (let moved = true; moved; ) {
    moved = false
    for (const l of ahead) if (col.get(l.to)! <= col.get(l.from)!) (col.set(l.to, col.get(l.from)! + 1), (moved = true))
  }
  for (const id of ids) {
    const to = ahead.filter((l) => l.from === id)
    if (to.length && !ahead.some((l) => l.to === id)) col.set(id, Math.min(...to.map((l) => col.get(l.to)!)) - 1)
  }

  // Long links pass through each column on the way, so that they go round
  // the boxes there.
  const cols: string[][] = Array.from({ length: Math.max(...col.values()) + 1 }, () => [])
  for (const id of ids) cols[col.get(id)!]!.push(id)
  const steps: [string, string][] = []
  const via = new Map<Link, string[]>()
  for (const l of ahead) {
    const [a, b] = [col.get(l.from)!, col.get(l.to)!]
    const way = [l.from]
    for (let c = a + 1; c < b; c++) {
      const id = `|${l.r.id}|${c}`
      cols[c]!.push(id)
      way.push(id)
    }
    way.push(l.to)
    via.set(l, way)
    for (let i = 1; i < way.length; i++) steps.push([way[i - 1]!, way[i]!])
  }

  // Order each column by where its neighbours are, back and forth, and keep
  // the order with the fewest crossings.
  const crossings = () => {
    let n = 0
    const pos = new Map(cols.flatMap((c) => c.map((id, i) => [id, i] as const)))
    const colOf = new Map(cols.flatMap((c, k) => c.map((id) => [id, k] as const)))
    for (let i = 0; i < steps.length; i++)
      for (let j = i + 1; j < steps.length; j++) {
        const [a, b] = [steps[i]!, steps[j]!]
        if (colOf.get(a[0]) === colOf.get(b[0]) && (pos.get(a[0])! - pos.get(b[0])!) * (pos.get(a[1])! - pos.get(b[1])!) < 0) n++
      }
    return n
  }
  let best = cols.map((c) => [...c])
  let least = crossings()
  for (let round = 0; round < 8 && least; round++) {
    const down = round % 2 === 0
    const order = cols.map((_, i) => (down ? i : cols.length - 1 - i))
    for (const c of order) {
      const other = cols[c + (down ? -1 : 1)]
      if (!other) continue
      const mean = new Map(
        cols[c]!.map((id, i) => {
          const at = steps.flatMap(([a, b]) => (down && b === id ? [other.indexOf(a)] : !down && a === id ? [other.indexOf(b)] : []))
          return [id, at.length ? at.reduce((x, y) => x + y, 0) / at.length : i]
        }),
      )
      cols[c]!.sort((a, b) => mean.get(a)! - mean.get(b)!)
    }
    const n = crossings()
    if (n < least) ((least = n), (best = cols.map((c) => [...c])))
  }

  // Heights: close to the middle of the neighbours, without overlap.
  const tall = (id: string) => (id[0] === '|' ? 14 : BOX.h)
  const y = new Map<string, number>()
  for (const c of best) {
    let at = 0
    for (const id of c) (y.set(id, at), (at += tall(id) + GAP.y))
  }
  const mid = (id: string) => y.get(id)! + tall(id) / 2
  for (let round = 0; round < 12; round++) {
    const down = round % 2 === 0
    for (const c of down ? best : [...best].reverse()) {
      const want = c.map((id) => {
        const at = steps.flatMap(([a, b]) => (b === id ? [mid(a)] : a === id ? [mid(b)] : []))
        return at.length ? at.reduce((x, v) => x + v, 0) / at.length - tall(id) / 2 : y.get(id)!
      })
      // Down with a push, then the same up, and the middle of both.
      const lo = [...want]
      for (let i = 1; i < c.length; i++) lo[i] = Math.max(lo[i]!, lo[i - 1]! + tall(c[i - 1]!) + GAP.y)
      const hi = [...want]
      for (let i = c.length - 2; i >= 0; i--) hi[i] = Math.min(hi[i]!, hi[i + 1]! - tall(c[i]!) - GAP.y)
      c.forEach((id, i) => y.set(id, (lo[i]! + hi[i]!) / 2))
    }
  }
  const top = Math.min(...y.values())
  const x = (id: string) => (id[0] === '|' ? Number(id.slice(id.lastIndexOf('|') + 1)) : col.get(id)!) * (BOX.w + GAP.x)
  const boxes: Box[] = ids.map((id) => ({ id, thing: things[id], x: x(id), y: y.get(id)! - top }))
  let height = Math.max(...best.flat().map((id) => y.get(id)! - top + tall(id)))

  const lines: { l: Link; path: string; lx: number; ly: number }[] = []
  for (const l of all) {
    const way = via.get(l)
    if (way) {
      let path = ''
      const pts = way.map((id) => ({ x: x(id), y: mid(id) - top, bend: id[0] === '|' }))
      let from = { x: pts[0]!.x + BOX.w, y: pts[0]!.y }
      path = `M${from.x} ${from.y}`
      let label = { x: 0, y: 0 }
      for (const [i, p] of pts.slice(1).entries()) {
        const m = (from.x + p.x) / 2
        path += `C${m} ${from.y} ${m} ${p.y} ${p.x} ${p.y}`
        if (!i) label = { x: m, y: (from.y + p.y) / 2 }
        from = { x: p.x + BOX.w, y: p.y }
        if (p.bend) path += `H${from.x}`
      }
      lines.push({ l, path, lx: label.x, ly: label.y })
    } else {
      // Back to an earlier column, below everything.
      height += 26
      const a = { x: x(l.from) + BOX.w, y: mid(l.from) - top }
      const b = { x: x(l.to), y: mid(l.to) - top }
      const low = height - 8
      const r = 26
      lines.push({
        l,
        path: `M${a.x} ${a.y}C${a.x + r} ${a.y} ${a.x + r} ${low} ${a.x} ${low}H${b.x}C${b.x - r} ${low} ${b.x - r} ${b.y} ${b.x} ${b.y}`,
        lx: (a.x + b.x) / 2,
        ly: low,
      })
    }
  }
  return {
    boxes,
    width: cols.length * (BOX.w + GAP.x) - GAP.x,
    height,
    wires: (dy: number): Wire[] =>
      lines.map(({ l, path, lx, ly }) => ({
        id: l.r.id, relation: l.r, from: l.from, to: l.to, lx, ly: ly + dy,
        label: l.r.medium || l.r.kind,
        path: dy ? path.replace(/([MCH])([^MCH]+)/g, (_, c: string, n: string) => c + (c === 'H' ? n : n.trim().split(' ').map((v, i) => (i % 2 ? +v + dy : v)).join(' '))) : path,
      })),
  }
}
