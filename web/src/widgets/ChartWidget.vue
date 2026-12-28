<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { type Widget } from '../api'
import { colorOf, dashOf, fmt, fmtAxis, niceTicks } from './format'
import { reading as cellOf, timeCells, timeHead, type Csv } from './csv'
import { useReader } from '../reader'
import { bucketSeconds, bucketStart, compareShift, fmtTime, timeTicks, type Compare, type TimeWindow } from './timerange'

const reader = useReader()
const props = defineProps<{
  widget: Widget
  deviceIds: string[]
  names: Record<string, string>
  window: TimeWindow
  timezone: string
  tick: number
  editing: boolean
}>()
// Dragging across the plot asks the dashboard to show that range.
const emit = defineEmits<{ zoom: [from: number, to: number]; unzoom: [] }>()

interface Pt {
  t: number // start of the bucket, on the shown time axis
  v: number
  y0: number // where the mark starts: 0, or the top of the series below
  y1: number
  suspect: number // how many readings the quality checks marked
  bad: number // left out of v
}
interface Series {
  key: string
  label: string
  index: number // position in the tile's streams and devices: fixes the colour
  right: boolean
  earlier: boolean // the compared period
  pts: Pt[]
  lost: { t: number; bad: number }[] // times with bad readings only
}
const loaded = ref<Series[]>([])
const shown = ref<{ w: TimeWindow; bucket: number }>({ w: props.window, bucket: 60 })
const error = ref('')
const hidden = ref(new Set<string>())

const opts = computed(() => props.widget.options ?? {})
const style = computed(() => opts.value.style || 'line')
const stacked = computed(() => !!opts.value.stack && style.value !== 'line')
const isRight = (stream: string) => !stacked.value && (opts.value.right ?? []).includes(stream)

let run = 0
async function load() {
  const mine = ++run
  const w = { ...props.window }
  const tz = props.timezone
  const bars = style.value === 'bar'
  const bucket = bucketSeconds(opts.value.bucket, w.to - w.from, bars ? 40 : 200)
  if (bars) {
    // Whole bars at both ends; the last one is still filling.
    w.from = bucketStart(w.from, bucket, tz)
    w.to = Math.max(w.to, bucketStart(w.to - 1, bucket, tz) + bucket * 1000)
  }
  const shift = stacked.value ? 0 : compareShift(w, (opts.value.compare ?? '') as Compare, tz)
  const jobs: Promise<Series | null>[] = []
  let index = 0
  for (const d of props.deviceIds.slice(0, 10)) {
    for (const s of props.widget.streams ?? []) {
      const label = props.deviceIds.length > 1 ? `${props.names[d] ?? d.slice(0, 8)} ${s}` : s
      const i = index++
      for (const back of shift ? [0, shift] : [0]) {
        jobs.push(
          reader
            .buckets(d, s, { from: w.from - back, to: w.to - back, bucket: `${bucket}s`, fn: opts.value.fn, tz })
            .then((r) => ({
              key: `${d}/${s}/${back ? 'earlier' : 'now'}`,
              label: back ? `${label} (earlier)` : label,
              index: i,
              right: isRight(s),
              earlier: back > 0,
              pts: r.buckets.map((b) => ({ t: new Date(b.ts).getTime() + back, v: b.value, y0: 0, y1: b.value, suspect: b.suspect ?? 0, bad: b.bad ?? 0 })),
              lost: (r.lost ?? []).map((b) => ({ t: new Date(b.ts).getTime() + back, bad: b.bad })),
            }))
            .catch(() => null),
        )
      }
    }
  }
  const out = (await Promise.all(jobs)).filter((x): x is Series => x !== null)
  if (mine !== run) return // a newer request is on its way
  loaded.value = out
  shown.value = { w, bucket }
  error.value = props.deviceIds.length && !out.length ? 'No access to this data' : ''
}
const wanted = () =>
  JSON.stringify([
    props.deviceIds, props.widget.streams, props.timezone, opts.value.fn, opts.value.style, opts.value.bucket, opts.value.compare,
    opts.value.stack, opts.value.right, props.window.key,
  ])
watch(wanted, load, { immediate: true })
watch(() => props.tick, () => props.window.live && load())

const series = computed(() => {
  const vis = loaded.value.filter((s) => !hidden.value.has(s.key))
  if (!stacked.value) return vis
  // Each series starts where the ones before it ended; negative values
  // stack downwards.
  const up = new Map<number, number>()
  const down = new Map<number, number>()
  const times = [...new Set(vis.flatMap((s) => s.pts.map((p) => p.t)))].sort((a, b) => a - b)
  return vis.map((s) => {
    const have = new Map(s.pts.map((p) => [p.t, p]))
    const pts = (style.value === 'area' ? times : s.pts.map((p) => p.t)).map((t) => {
      const v = have.get(t)?.v ?? 0
      const m = v < 0 ? down : up
      const y0 = m.get(t) ?? 0
      m.set(t, y0 + v)
      return { t, v, y0, y1: y0 + v, suspect: have.get(t)?.suspect ?? 0, bad: have.get(t)?.bad ?? 0 }
    })
    return { ...s, pts }
  })
})

// ---- Layout, in real pixels so text is never stretched ----
const box = ref<HTMLElement | null>(null)
const size = ref({ w: 600, h: 200 })
let watcher: ResizeObserver | null = null
onMounted(() => {
  watcher = new ResizeObserver(([e]) => {
    const r = e!.contentRect
    if (r.width > 0 && r.height > 0) size.value = { w: r.width, h: r.height }
  })
  if (box.value) watcher.observe(box.value)
})
watch(box, (el, old) => {
  if (old) watcher?.unobserve(old)
  if (el) watcher?.observe(el)
})
onUnmounted(() => watcher?.disconnect())

const thresholds = computed(() => (opts.value.thresholds ?? []).filter((t) => typeof t.value === 'number' && Number.isFinite(t.value)))
function domain(list: Series[], limits: boolean) {
  let lo = Infinity
  let hi = -Infinity
  const add = (v: number) => ((lo = Math.min(lo, v)), (hi = Math.max(hi, v)))
  for (const s of list) for (const p of s.pts) add(p.y1), stacked.value && add(p.y0)
  if (limits) for (const t of thresholds.value) add(t.value)
  if (style.value !== 'line' && Number.isFinite(lo)) add(0)
  if (!Number.isFinite(lo)) return { lo: 0, hi: 1 }
  if (lo === hi) (lo -= 1), (hi += 1)
  const pad = (hi - lo) * 0.06
  // Bars and areas stand on zero.
  if (!(style.value !== 'line' && lo === 0)) lo -= pad
  if (!(style.value !== 'line' && hi === 0)) hi += pad
  if (limits) {
    lo = opts.value.min ?? lo
    hi = opts.value.max ?? hi
    if (lo >= hi) hi = lo + 1
  }
  return { lo, hi }
}
const left = computed(() => domain(series.value.filter((s) => !s.right), true))
const hasRight = computed(() => series.value.some((s) => s.right))
const right = computed(() => domain(series.value.filter((s) => s.right), false))
const rows = computed(() => Math.max(2, Math.min(6, Math.floor(size.value.h / 40))))
const yTicks = computed(() => niceTicks(left.value.lo, left.value.hi, rows.value))
const rightTicks = computed(() => (hasRight.value ? niceTicks(right.value.lo, right.value.hi, rows.value) : []))
const room = (ts: number[]) => Math.max(...ts.map((v) => fmtAxis(v).length), 2) * 6.2 + 10
const unitRow = computed(() => (opts.value.unit || (hasRight.value && opts.value.rightUnit) ? 14 : 0))
const pad = computed(() => ({ l: room(yTicks.value), r: hasRight.value ? room(rightTicks.value) : 10, t: 8 + unitRow.value, b: 20 }))
const plot = computed(() => ({ w: Math.max(10, size.value.w - pad.value.l - pad.value.r), h: Math.max(10, size.value.h - pad.value.t - pad.value.b) }))

const x = (t: number) => pad.value.l + ((t - shown.value.w.from) / (shown.value.w.to - shown.value.w.from)) * plot.value.w
const timeAt = (px: number) => shown.value.w.from + ((px - pad.value.l) / plot.value.w) * (shown.value.w.to - shown.value.w.from)
const y = (v: number, onRight = false) => {
  const d = onRight ? right.value : left.value
  return pad.value.t + (1 - (v - d.lo) / (d.hi - d.lo)) * plot.value.h
}
const clampY = (v: number) => Math.min(pad.value.t + plot.value.h, Math.max(pad.value.t, v))
const xTicks = computed(() => timeTicks(shown.value.w, props.timezone, Math.max(2, Math.floor(plot.value.w / 75))).filter((t) => x(t.t) < size.value.w - 14))

// Runs of points without a hole: a device that went silent leaves a gap
// rather than a straight line. Slow senders set their own pace.
function pieces(s: Series): Pt[][] {
  if (s.pts.length < 2) return s.pts.length ? [s.pts] : []
  const steps = s.pts.slice(1).map((p, i) => p.t - s.pts[i]!.t).sort((a, b) => a - b)
  const limit = Math.max(shown.value.bucket * 1000, steps[Math.floor(steps.length / 2)]!) * 3.5
  const out: Pt[][] = [[s.pts[0]!]]
  for (let i = 1; i < s.pts.length; i++) {
    if (s.pts[i]!.t - s.pts[i - 1]!.t > limit) out.push([])
    out[out.length - 1]!.push(s.pts[i]!)
  }
  return out
}
const join = (ps: Pt[], f: (p: Pt) => number, r: boolean) => ps.map((p) => `${x(p.t).toFixed(1)},${y(f(p), r).toFixed(1)}`).join('L')
const lines = computed(() =>
  style.value === 'bar'
    ? []
    : series.value.map((s) => {
        const runs = pieces(s)
        return {
          s,
          line: runs.filter((r) => r.length > 1).map((r) => 'M' + join(r, (p) => p.y1, s.right)).join(''),
          dots: runs.filter((r) => r.length === 1).map((r) => ({ cx: x(r[0]!.t), cy: y(r[0]!.y1, s.right) })),
          area:
            style.value === 'area' && !s.earlier
              ? runs
                  .filter((r) => r.length > 1)
                  .map((r) => `M${join(r, (p) => p.y1, s.right)}L${join([...r].reverse(), (p) => p.y0, s.right)}Z`)
                  .join('')
              : '',
        }
      }),
)
const bars = computed(() => {
  if (style.value !== 'bar') return []
  const n = stacked.value ? 1 : Math.max(1, series.value.length)
  return series.value.flatMap((s, i) =>
    s.pts.map((p) => {
      const slot = Math.max(1, x(p.t + shown.value.bucket * 1000) - x(p.t))
      const gap = slot > 6 ? 2 : slot > 3 ? 1 : 0
      const each = Math.min(24, (slot - gap) / n)
      const x0 = x(p.t) + (slot - each * n) / 2 + (stacked.value ? 0 : each * i)
      const w = Math.max(0.5, each - (n > 1 && each > 4 ? 1 : 0))
      // Stacked segments are set apart by a hairline of background.
      const a = clampY(y(p.y0, s.right)) - (stacked.value && p.y0 ? Math.sign(p.v) : 0)
      const b = clampY(y(p.y1, s.right))
      const h = Math.abs(a - b)
      const r = Math.min(stacked.value ? 0 : 3, w / 2, h)
      const d = b <= a ? 1 : -1 // up or down from the baseline
      return {
        key: `${s.key}/${p.t}`,
        s,
        d: `M${x0},${a}V${b + d * r}Q${x0},${b} ${x0 + r},${b}H${x0 + w - r}Q${x0 + w},${b} ${x0 + w},${b + d * r}V${a}Z`,
      }
    }),
  )
})
// What the quality checks marked: suspect readings on the line itself, and
// bad ones, which are left out of it, along the bottom. Close ones share a
// mark, so that a long fault does not hide the chart.
const marks = computed(() => {
  const thin = (list: { x: number; y: number }[]) => {
    const out: typeof list = []
    for (const m of list) if (!out.length || m.x - out[out.length - 1]!.x >= 10) out.push(m)
    return out
  }
  const now = series.value.filter((s) => !s.earlier)
  const middle = (t: number) => (style.value === 'bar' ? x(t + shown.value.bucket * 500) : x(t))
  return {
    suspect: now.flatMap((s) => thin(s.pts.filter((p) => p.suspect).map((p) => ({ x: middle(p.t), y: clampY(y(p.y1, s.right)) })))),
    bad: thin(
      now.flatMap((s) => [...s.pts.filter((p) => p.bad).map((p) => p.t), ...s.lost.map((l) => l.t)]).sort((a, b) => a - b)
        .map((t) => ({ x: middle(t), y: pad.value.t + plot.value.h - 5 })),
    ),
  }
})
const empty = computed(() => !loaded.value.some((s) => s.pts.length))

// ---- Pointer: read values, drag to zoom ----
const hover = ref<{ px: number; t: number } | null>(null)
const drag = ref<{ a: number; b: number } | null>(null)
const inPlot = (e: PointerEvent) => {
  const r = (e.currentTarget as Element).getBoundingClientRect()
  return Math.min(pad.value.l + plot.value.w, Math.max(pad.value.l, e.clientX - r.left))
}
function down(e: PointerEvent) {
  if (props.editing || e.button !== 0 || e.pointerType === 'touch') return
  ;(e.currentTarget as Element).setPointerCapture(e.pointerId)
  drag.value = { a: inPlot(e), b: inPlot(e) }
}
function move(e: PointerEvent) {
  const px = inPlot(e)
  hover.value = { px, t: timeAt(px) }
  if (drag.value) drag.value.b = px
}
function up() {
  const d = drag.value
  drag.value = null
  if (!d || Math.abs(d.a - d.b) < 8) return
  const [a, b] = [timeAt(Math.min(d.a, d.b)), timeAt(Math.max(d.a, d.b))]
  if (b - a >= 5000) emit('zoom', a, b)
}
const reading = computed(() => {
  if (!hover.value) return null
  const t = hover.value.t
  const bucket = shown.value.bucket * 1000
  let at: number | null = null
  // A stretch of bad readings only has nothing on the line to point at.
  for (const s of series.value) for (const l of s.earlier ? [] : s.lost) if (Math.abs(l.t - t) <= bucket / 2) at = l.t
  const nearest = series.value.map((s) => {
    let best: Pt | undefined
    // A bar is read under the pointer; a line at the closest point.
    const dist = (p: Pt) => (style.value === 'bar' ? (t >= p.t && t < p.t + bucket ? 0 : Infinity) : Math.abs(p.t - t))
    for (const p of s.pts) if (dist(p) < (best ? dist(best) : Infinity)) best = p
    if (best && (at === null || Math.abs(best.t - t) < Math.abs(at - t))) at = best.t
    return { s, p: best }
  })
  if (at === null) return null
  const list = nearest.filter((n): n is { s: Series; p: Pt } => !!n.p && Math.abs(n.p.t - at!) <= bucket * 1.5)
  const o: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric' }
  if (shown.value.bucket < 86400) Object.assign(o, { hour: '2-digit', minute: '2-digit' }, shown.value.bucket < 60 ? { second: '2-digit' } : {})
  return {
    at: at as number,
    title: fmtTime(at, props.timezone, o),
    // Bad readings around here, also where a series has no good ones.
    lost: series.value.filter((s) => !s.earlier).flatMap((s) => s.lost.filter((l) => Math.abs(l.t - at!) < bucket).slice(0, 1).map((l) => ({ key: s.key, label: s.label, bad: l.bad }))),
    rows: list.map(({ s, p }) => ({
      key: s.key,
      label: s.label,
      index: s.index,
      earlier: s.earlier,
      text: fmt(p.v, s.right ? { ...props.widget, options: { ...opts.value, unit: opts.value.rightUnit } } : props.widget),
      cx: x(p.t),
      cy: y(p.y1, s.right),
      note: [p.suspect && `${p.suspect} suspect`, p.bad && `${p.bad} bad left out`].filter(Boolean).join(', '),
    })),
  }
})
function toggle(key: string) {
  const next = new Set(hidden.value)
  if (!next.delete(key)) next.add(key)
  hidden.value = next
}

// The points as drawn, one row per time and one column per series.
function csv(): Csv {
  const list = loaded.value.filter((s) => !hidden.value.has(s.key))
  const at = list.map((s) => new Map(s.pts.map((p) => [p.t, p.v])))
  const times = [...new Set(list.flatMap((s) => s.pts.map((p) => p.t)))].sort((a, b) => a - b)
  return [[...timeHead(props.timezone), ...list.map((s) => s.label)], ...times.map((t) => [...timeCells(t, props.timezone), ...at.map((m) => m.get(t))])]
}
// Every stored reading in the shown period, fetched a page at a time.
const MOST = 200000
async function everything(): Promise<Csv> {
  const out: Csv = [[...timeHead(props.timezone), 'Device', 'Stream', 'Value']]
  const { from, to } = shown.value.w
  for (const d of props.deviceIds.slice(0, 10)) {
    for (const s of props.widget.streams ?? []) {
      let next = new Date(from).toISOString()
      let last = ''
      for (;;) {
        const page = await reader.points(d, s, next, new Date(to).toISOString(), 10000)
        // A page starts with the reading the one before it ended with.
        const fresh = page.length && page[0]!.ts === last ? page.slice(1) : page
        for (const p of fresh) out.push([...timeCells(p.ts, props.timezone), props.names[d] ?? d, s, cellOf(p.value)])
        if (out.length > MOST) throw new Error('That is more than 200,000 readings. Choose a shorter period.')
        if (page.length < 10000) break
        next = last = page[page.length - 1]!.ts
      }
    }
  }
  return out
}
defineExpose({ csv, everything })
</script>

<template>
  <div class="w-chart">
    <p v-if="!deviceIds.length" class="muted">No device to show. Pick one above.</p>
    <p v-else-if="error" class="muted">{{ error }}</p>
    <template v-else>
      <div ref="box" class="w-plot">
        <svg
          :viewBox="`0 0 ${size.w} ${size.h}`"
          role="img"
          :aria-label="`${widget.title || (widget.streams ?? []).join(', ')}, ${style} chart`"
          @pointerdown="down"
          @pointermove="move"
          @pointerup="up"
          @pointercancel="drag = null"
          @pointerleave="hover = null"
          @dblclick="emit('unzoom')"
        >
          <g class="grid">
            <line v-for="v in yTicks" :key="v" :x1="pad.l" :x2="pad.l + plot.w" :y1="y(v)" :y2="y(v)" :class="{ zero: v === 0 && style !== 'line' }" />
            <text v-for="v in yTicks" :key="'l' + v" :x="pad.l - 6" :y="y(v) + 3.5" text-anchor="end">{{ fmtAxis(v) }}</text>
            <text v-for="v in rightTicks" :key="'r' + v" :x="pad.l + plot.w + 6" :y="y(v, true) + 3.5">{{ fmtAxis(v) }}</text>
            <text v-if="opts.unit" :x="2" :y="11">{{ opts.unit }}</text>
            <text v-if="hasRight" :x="size.w - 2" :y="11" text-anchor="end">{{ opts.rightUnit }}</text>
            <text v-for="t in xTicks" :key="t.t" :x="x(t.t)" :y="size.h - 5" text-anchor="middle">{{ t.label }}</text>
          </g>
          <svg :x="0" :y="pad.t - 3" :width="size.w" :height="plot.h + 6" :viewBox="`0 ${pad.t - 3} ${size.w} ${plot.h + 6}`">
            <path v-for="b in bars" :key="b.key" :d="b.d" :fill="colorOf(b.s.index)" :opacity="b.s.earlier ? 0.4 : 1" />
            <path v-for="l in lines" :key="'a' + l.s.key" :d="l.area" :fill="colorOf(l.s.index)" :opacity="stacked ? 0.35 : 0.12" />
            <g v-for="t in thresholds" :key="'t' + t.value + t.label" class="limit">
              <line :x1="pad.l" :x2="pad.l + plot.w" :y1="y(t.value)" :y2="y(t.value)" :style="{ stroke: t.color || undefined }" />
            </g>
            <g v-for="l in lines" :key="l.s.key" :opacity="l.s.earlier ? 0.5 : 1">
              <path :d="l.line" fill="none" :stroke="colorOf(l.s.index)" :stroke-width="l.s.earlier ? 1.5 : 2" :stroke-dasharray="l.s.earlier ? '4 3' : dashOf(l.s.index)" stroke-linejoin="round" />
              <circle v-for="d in l.dots" :key="d.cx" :cx="d.cx" :cy="d.cy" r="3" :fill="colorOf(l.s.index)" />
            </g>
          </svg>
          <g class="marks">
            <path v-for="(m, i) in marks.suspect" :key="'s' + i" class="suspect" :d="`M${m.x} ${m.y - 5}l5 5l-5 5l-5 -5z`" />
            <path v-for="(m, i) in marks.bad" :key="'b' + i" class="bad" :d="`M${m.x - 3.5} ${m.y - 3.5}l7 7m0 -7l-7 7`" />
          </g>
          <g class="limit">
            <text v-for="t in thresholds" :key="'n' + t.value + t.label" :x="pad.l + plot.w - 4" :y="y(t.value) - 4" text-anchor="end">{{ t.label ? t.label + ' ' : '' }}{{ fmt(t.value, widget) }}</text>
          </g>
          <template v-if="reading && !drag">
            <line class="cursor" :x1="x(reading.at)" :x2="x(reading.at)" :y1="pad.t" :y2="pad.t + plot.h" />
            <template v-if="style !== 'bar'">
              <circle v-for="r in reading.rows" :key="r.key" :cx="r.cx" :cy="r.cy" r="4" :fill="colorOf(r.index)" stroke="var(--surface)" stroke-width="2" />
            </template>
          </template>
          <rect v-if="drag" class="zoom" :x="Math.min(drag.a, drag.b)" :width="Math.abs(drag.a - drag.b)" :y="pad.t" :height="plot.h" />
        </svg>
        <p v-if="empty" class="muted w-none">{{ marks.bad.length ? 'No good readings in this period.' : 'No data in this period.' }}</p>
        <div v-if="reading && !drag && hover" class="tip" :style="hover.px > size.w / 2 ? { right: `${size.w - hover.px + 14}px` } : { left: `${hover.px + 14}px` }">
          <div class="tip-time">{{ reading.title }}</div>
          <div v-for="r in reading.rows" :key="r.key"><i :style="{ background: colorOf(r.index), opacity: r.earlier ? 0.5 : 1 }"></i>{{ r.label }}: <b>{{ r.text }}</b><span v-if="r.note" class="tip-note"> ({{ r.note }})</span></div>
          <div v-for="l in reading.lost" :key="'x' + l.key">{{ l.label }}: <b>{{ l.bad }} bad left out</b></div>
        </div>
      </div>
      <div v-if="marks.suspect.length || marks.bad.length" class="legend marks">
        <span v-if="marks.suspect.length"><svg width="12" height="12" aria-hidden="true"><path class="suspect" d="M6 1l5 5l-5 5l-5 -5z" /></svg>suspect readings</span>
        <span v-if="marks.bad.length"><svg width="12" height="12" aria-hidden="true"><path class="bad" d="M2.5 2.5l7 7m0 -7l-7 7" /></svg>bad readings, left out</span>
      </div>
      <div v-if="loaded.length > 1" class="legend">
        <button v-for="s in loaded" :key="s.key" type="button" :class="{ off: hidden.has(s.key) }" :aria-pressed="!hidden.has(s.key)" title="Show or hide" @click.stop="toggle(s.key)">
          <svg width="16" height="8" aria-hidden="true">
            <line x1="0" x2="16" y1="4" y2="4" :stroke="colorOf(s.index)" stroke-width="3" :opacity="s.earlier ? 0.5 : 1" :stroke-dasharray="s.earlier ? '4 2' : dashOf(s.index)" />
          </svg>
          {{ s.label }}{{ s.right ? ' (right)' : '' }}
        </button>
      </div>
    </template>
  </div>
</template>
