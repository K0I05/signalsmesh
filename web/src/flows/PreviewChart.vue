<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import type { FlowPreview, PreviewPoint } from '../api'
import { fmtAxis, niceTicks } from '../widgets/format'
import { fmtTime, timeTicks } from '../widgets/timerange'

// Readings on top, what the flow makes of them below, on one time axis.
// Pointing at a window marks it in both.
const props = defineProps<{ preview: FlowPreview; stream: string; inputName: string; device: string; anomalies: boolean; timezone: string }>()

const box = ref<HTMLElement | null>(null)
const width = ref(700)
let watcher: ResizeObserver | null = null
onMounted(() => {
  watcher = new ResizeObserver(([e]) => e!.contentRect.width > 0 && (width.value = e!.contentRect.width))
  watcher.observe(box.value!)
})
onUnmounted(() => watcher?.disconnect())

const LEFT = 56
const RIGHT = 12
const TOP = { y: 22, h: 110 }
const LOW = { y: 168, h: 110 }
const HEIGHT = 304
const ms = (s: string) => new Date(s).getTime()
const span = computed(() => ({ from: ms(props.preview.from), to: ms(props.preview.to) }))
const x = (t: number) => LEFT + ((t - span.value.from) / (span.value.to - span.value.from || 1)) * (width.value - LEFT - RIGHT)

const inputs = computed(() => props.preview.inputs.filter((d) => !props.device || d.id === props.device))
const result = computed(() => props.preview.results.find((r) => !props.device || r.id === props.device))
const points = computed(() => result.value?.streams?.[props.stream] ?? [])

function scale(values: number[], area: { y: number; h: number }) {
  let lo = Infinity
  let hi = -Infinity
  for (const v of values) (lo = Math.min(lo, v)), (hi = Math.max(hi, v))
  if (!Number.isFinite(lo)) return null
  if (lo === hi) (lo -= Math.abs(lo) * 0.1 || 1), (hi += Math.abs(hi) * 0.1 || 1)
  const pad = (hi - lo) * 0.08
  ;(lo -= pad), (hi += pad)
  return { y: (v: number) => area.y + area.h - ((v - lo) / (hi - lo)) * area.h, ticks: niceTicks(lo, hi, 3) }
}
const upper = computed(() => scale(inputs.value.flatMap((d) => d.points.map((p) => p.value)), TOP))
const lower = computed(() => scale(points.value.map((p) => p.value), LOW))
const path = (pts: PreviewPoint[]) => pts.map((p, i) => `${i ? 'L' : 'M'}${x(ms(p.ts)).toFixed(1)},${upper.value!.y(p.value).toFixed(1)}`).join('')

const cells = computed(() => {
  const w = props.preview.windows.map(ms)
  const at = new Map(points.value.map((p) => [ms(p.ts), p.value]))
  const s = result.value?.streams ?? {}
  const base = props.stream.replace(/\.(score|anomaly)$/, '')
  const odd = new Map((s[`${base}.anomaly`] ?? []).map((p) => [ms(p.ts), p.value]))
  const score = new Map((s[`${base}.score`] ?? []).map((p) => [ms(p.ts), p.value]))
  return w.slice(0, -1).map((from, i) => ({ from, to: w[i + 1]!, value: at.get(from), odd: props.anomalies && odd.get(from) === 1, score: score.get(from) }))
})
const ticks = computed(() => timeTicks({ key: '', live: false, ...span.value }, props.timezone, Math.max(2, Math.floor(width.value / 110))).filter((t) => x(t.t) < width.value - 28))

const hover = ref(-1)
function point(e: PointerEvent) {
  const t = span.value.from + ((e.clientX - box.value!.getBoundingClientRect().left - LEFT) / (width.value - LEFT - RIGHT)) * (span.value.to - span.value.from)
  hover.value = cells.value.findIndex((c) => t >= c.from && t < c.to)
}
const time = (t: number, seconds = false) =>
  fmtTime(t, props.timezone, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', ...(seconds ? { second: '2-digit' } : {}) })
const num = (v: number) => String(Number(v.toPrecision(6)))
const now = computed(() => cells.value[hover.value])
const short = computed(() => (cells.value[0] ? cells.value[0].to - cells.value[0].from < 60e3 : false))
</script>

<template>
  <div ref="box" class="flowchart" @pointermove="point" @pointerdown="point" @pointerleave="hover = -1">
    <svg :width="width" :height="HEIGHT" role="img" :aria-label="`Readings of ${inputName} and the results in ${stream}`">
      <rect v-if="now" class="band" :x="x(now.from)" :y="TOP.y" :width="Math.max(1, x(now.to) - x(now.from))" :height="LOW.y + LOW.h - TOP.y" />
      <text :x="0" :y="12" class="name">Readings: {{ inputName }}</text>
      <text :x="0" :y="LOW.y - 10" class="name">Result: {{ stream }}</text>
      <g v-for="(s, k) in [upper, lower]" :key="k">
        <g v-for="t in s?.ticks ?? []" :key="t">
          <line class="rule" :x1="LEFT" :x2="width - RIGHT" :y1="s!.y(t)" :y2="s!.y(t)" />
          <text :x="LEFT - 6" :y="s!.y(t) + 4" text-anchor="end">{{ fmtAxis(t) }}</text>
        </g>
      </g>
      <template v-if="upper">
        <template v-for="d in inputs" :key="d.id">
          <path v-if="d.points.length > 1" class="raw" :d="path(d.points)" />
          <circle v-else-if="d.points[0]" class="rawdot" r="2.5" :cx="x(ms(d.points[0].ts))" :cy="upper.y(d.points[0].value)" />
        </template>
      </template>
      <text v-else :x="LEFT" :y="TOP.y + TOP.h / 2">{{ inputs[0]?.texts?.length ? `Values seen: ${inputs[0].texts.join(', ')}` : 'No numbers in this period' }}</text>
      <template v-if="lower">
        <template v-for="c in cells" :key="c.from">
          <line v-if="c.value !== undefined" class="result" :x1="x(c.from) + 1" :x2="Math.max(x(c.from) + 2, x(c.to) - 1)" :y1="lower.y(c.value)" :y2="lower.y(c.value)" />
          <circle v-if="c.odd && c.value !== undefined" class="odd" r="5" :cx="(x(c.from) + x(c.to)) / 2" :cy="lower.y(c.value)" />
        </template>
      </template>
      <text v-else :x="LEFT" :y="LOW.y + LOW.h / 2">No complete window has a result yet</text>
      <text v-for="t in ticks" :key="t.t" :x="x(t.t)" :y="HEIGHT - 6" text-anchor="middle">{{ t.label }}</text>
    </svg>
    <div v-if="now" class="tip" :style="x(now.from) > width / 2 ? { right: `${width - x(now.from) + 8}px` } : { left: `${x(now.to) + 8}px` }">
      <div class="tip-time">{{ time(now.from, short) }} to {{ time(now.to, short) }}</div>
      <div><b>{{ now.value === undefined ? 'no result' : num(now.value) }}</b></div>
      <div v-if="now.score !== undefined">{{ now.odd ? 'Unusual, score' : 'Score' }} {{ num(now.score) }}</div>
    </div>
  </div>
</template>
