<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import type { StateTime } from '../api'
import type { Sorter } from './categories'
import { lasted, percent } from './format'
import { fmtTime, timeTicks, type TimeWindow } from './timerange'

// Bars over time. Each is one interval, split by how long every category
// lasted in it. What is left open at the top had no good readings.
const props = defineProps<{ label: string; states: StateTime[]; sorter: Sorter; window: TimeWindow; bucket: number; timezone: string; editing: boolean }>()
const emit = defineEmits<{ zoom: [from: number, to: number]; unzoom: [] }>()

const box = ref<HTMLElement | null>(null)
const size = ref({ w: 600, h: 160 })
let watcher: ResizeObserver | null = null
onMounted(() => {
  watcher = new ResizeObserver(([e]) => {
    const r = e!.contentRect
    if (r.width > 0 && r.height > 0) size.value = { w: r.width, h: r.height }
  })
  watcher.observe(box.value!)
})
onUnmounted(() => watcher?.disconnect())

const L = 40
const T = 8
const plot = computed(() => ({ w: Math.max(10, size.value.w - L - 10), h: Math.max(10, size.value.h - T - 20) }))
const x = (t: number) => L + ((t - props.window.from) / (props.window.to - props.window.from)) * plot.value.w
const timeAt = (px: number) => props.window.from + ((px - L) / plot.value.w) * (props.window.to - props.window.from)
const y = (share: number) => T + (1 - share) * plot.value.h
const xTicks = computed(() => timeTicks(props.window, props.timezone, Math.max(2, Math.floor(plot.value.w / 75))).filter((t) => x(t.t) < size.value.w - 14))
const yTicks = computed(() => (plot.value.h > 90 ? [0, 0.25, 0.5, 0.75, 1] : [0, 0.5, 1]))

const columns = computed(() => {
  const by = new Map<number, Map<string, number>>()
  for (const s of props.states) {
    const t = Date.parse(s.ts)
    if (!by.has(t)) by.set(t, new Map())
    const m = by.get(t)!
    const k = props.sorter.of(s).key
    m.set(k, (m.get(k) ?? 0) + s.seconds)
  }
  return [...by].map(([t, m]) => {
    const known = [...m.values()].reduce((a, b) => a + b, 0)
    const whole = Math.max(props.bucket, known) // a day has 25 hours when the clocks go back
    const slot = x(t + props.bucket * 1000) - x(t)
    const gap = slot > 6 ? 2 : slot > 3 ? 1 : 0
    const width = Math.min(48, slot - gap)
    let sum = 0
    const parts = props.sorter.list.flatMap((c) => {
      const seconds = m.get(c.key)
      if (!seconds) return []
      const [a, b] = [y(sum / whole), y((sum += seconds) / whole)]
      // Parts are set apart by a hairline of background.
      return [{ c, seconds, y: b, h: Math.max(0.5, a - b - (a - b > 3 && a < y(0) - 0.01 ? 1 : 0)) }]
    })
    return { t, known, x: x(t) + (slot - width) / 2, width, parts }
  })
})

const hover = ref<{ px: number; t: number } | null>(null)
const drag = ref<{ a: number; b: number } | null>(null)
const inPlot = (e: PointerEvent) => Math.min(L + plot.value.w, Math.max(L, e.clientX - (e.currentTarget as Element).getBoundingClientRect().left))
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
  const h = hover.value
  const c = h && !drag.value && columns.value.find((k) => h.t >= k.t && h.t < k.t + props.bucket * 1000)
  if (!c) return null
  const o: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric' }
  if (props.bucket < 86400) Object.assign(o, { hour: '2-digit', minute: '2-digit' })
  return { c, px: h.px, title: fmtTime(c.t, props.timezone, o) }
})
</script>

<template>
  <div ref="box" class="w-plot">
    <svg :viewBox="`0 0 ${size.w} ${size.h}`" role="img" :aria-label="label" @pointerdown="down" @pointermove="move" @pointerup="up" @pointercancel="drag = null" @pointerleave="hover = null" @dblclick="emit('unzoom')">
      <g class="grid">
        <line v-for="v in yTicks" :key="v" :x1="L" :x2="L + plot.w" :y1="y(v)" :y2="y(v)" :class="{ zero: !v }" />
        <text v-for="v in yTicks" :key="'l' + v" :x="L - 6" :y="y(v) + 3.5" text-anchor="end">{{ v * 100 }} %</text>
        <text v-for="t in xTicks" :key="t.t" :x="x(t.t)" :y="size.h - 5" text-anchor="middle">{{ t.label }}</text>
      </g>
      <g v-for="c in columns" :key="c.t" :opacity="reading && reading.c.t !== c.t ? 0.6 : 1">
        <rect v-for="p in c.parts" :key="p.c.key" :x="c.x" :width="Math.max(0.5, c.width)" :y="p.y" :height="p.h" :style="{ fill: p.c.color }" />
      </g>
      <rect v-if="drag" class="zoom" :x="Math.min(drag.a, drag.b)" :width="Math.abs(drag.a - drag.b)" :y="T" :height="plot.h" />
    </svg>
    <div v-if="reading" class="tip" :style="reading.px > size.w / 2 ? { right: `${size.w - reading.px + 14}px` } : { left: `${reading.px + 14}px` }">
      <div class="tip-time">{{ reading.title }}</div>
      <div v-for="p in [...reading.c.parts].reverse()" :key="p.c.key"><i class="swatch" :style="{ background: p.c.color }"></i>{{ p.c.label }}: <b>{{ lasted(p.seconds) }}</b> ({{ percent(p.seconds, reading.c.known) }})</div>
    </div>
  </div>
</template>
