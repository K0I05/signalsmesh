<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Widget } from '../api'
import { PALETTE, bucketFor, fmt } from './format'

const props = defineProps<{ widget: Widget; deviceIds: string[]; names: Record<string, string>; rangeMs: number; tick: number }>()
interface Series {
  label: string
  pts: { t: number; v: number }[]
}
const series = ref<Series[]>([])
const error = ref('')
const hover = ref<number | null>(null)
const W = 600
const H = 220
const PAD = { l: 44, r: 8, t: 8, b: 20 }

async function load() {
  error.value = ''
  const from = new Date(Date.now() - props.rangeMs)
  const bucket = bucketFor(props.rangeMs)
  const jobs: Promise<Series | null>[] = []
  for (const d of props.deviceIds.slice(0, 10)) {
    for (const s of props.widget.streams ?? []) {
      const label = props.deviceIds.length > 1 ? `${props.names[d] ?? d.slice(0, 8)} ${s}` : s
      jobs.push(
        api
          .buckets(d, s, from, bucket, props.widget.options?.fn ?? 'avg')
          .then((r) => ({ label, pts: r.buckets.map((b) => ({ t: new Date(b.ts).getTime(), v: b.value })) }))
          .catch(() => null),
      )
    }
  }
  const out = await Promise.all(jobs)
  series.value = out.filter((x): x is Series => x !== null)
  if (props.deviceIds.length && !series.value.length) error.value = 'No access to this data'
}
watch(() => [props.deviceIds.join(), props.rangeMs, props.tick, props.widget.streams?.join(), props.widget.options?.fn], load, {
  immediate: true,
})

const t1 = computed(() => Date.now() + 0 * props.tick)
const t0 = computed(() => t1.value - props.rangeMs)
const bounds = computed(() => {
  const vs = series.value.flatMap((s) => s.pts.map((p) => p.v))
  if (!vs.length) return { lo: 0, hi: 1 }
  let lo = Math.min(...vs)
  let hi = Math.max(...vs)
  if (lo === hi) {
    lo -= 1
    hi += 1
  }
  const pad = (hi - lo) * 0.08
  return { lo: lo - pad, hi: hi + pad }
})
const x = (t: number) => PAD.l + ((t - t0.value) / (t1.value - t0.value)) * (W - PAD.l - PAD.r)
const y = (v: number) => PAD.t + (1 - (v - bounds.value.lo) / (bounds.value.hi - bounds.value.lo)) * (H - PAD.t - PAD.b)
const path = (s: Series) => s.pts.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join('')
const ticks = computed(() => {
  const { lo, hi } = bounds.value
  return [0, 1, 2, 3].map((i) => lo + ((hi - lo) * i) / 3)
})
const timeTicks = computed(() =>
  [0, 1, 2, 3, 4].map((i) => {
    const t = t0.value + ((t1.value - t0.value) * i) / 4
    const d = new Date(t)
    return { t, label: props.rangeMs > 2 * 86400e3 ? d.toLocaleDateString() : d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) }
  }),
)
function move(e: PointerEvent) {
  const svg = e.currentTarget as SVGSVGElement
  const r = svg.getBoundingClientRect()
  const px = ((e.clientX - r.left) / r.width) * W
  hover.value = t0.value + ((px - PAD.l) / (W - PAD.l - PAD.r)) * (t1.value - t0.value)
}
const hoverRows = computed(() => {
  if (hover.value === null) return []
  return series.value
    .map((s, i) => {
      let best = s.pts[0]
      for (const p of s.pts) if (Math.abs(p.t - hover.value!) < Math.abs((best?.t ?? Infinity) - hover.value!)) best = p
      return best ? { label: s.label, v: best.v, color: PALETTE[i % PALETTE.length] } : null
    })
    .filter((r) => r !== null)
})
</script>

<template>
  <div class="w-chart">
    <p v-if="!deviceIds.length" class="muted">Pick a device above.</p>
    <p v-else-if="error" class="muted">{{ error }}</p>
    <template v-else>
      <svg :viewBox="`0 0 ${W} ${H}`" preserveAspectRatio="none" @pointermove="move" @pointerleave="hover = null">
        <g class="grid">
          <line v-for="v in ticks" :key="v" :x1="PAD.l" :x2="W - PAD.r" :y1="y(v)" :y2="y(v)" />
          <text v-for="v in ticks" :key="'l' + v" :x="PAD.l - 4" :y="y(v) + 3" text-anchor="end">{{ fmt(v, { ...widget, options: { ...widget.options, unit: '' } }) }}</text>
          <text v-for="tt in timeTicks" :key="tt.t" :x="x(tt.t)" :y="H - 4" text-anchor="middle">{{ tt.label }}</text>
        </g>
        <path v-for="(s, i) in series" :key="s.label" :d="path(s)" fill="none" :stroke="PALETTE[i % PALETTE.length]" stroke-width="1.6" vector-effect="non-scaling-stroke" />
        <line v-if="hover !== null" class="cursor" :x1="x(hover)" :x2="x(hover)" :y1="PAD.t" :y2="H - PAD.b" />
      </svg>
      <div class="legend">
        <span v-for="(s, i) in series" :key="s.label"><i :style="{ background: PALETTE[i % PALETTE.length] }"></i>{{ s.label }}</span>
      </div>
      <div v-if="hoverRows.length" class="tip">
        <div v-for="r in hoverRows" :key="r.label"><i :style="{ background: r.color }"></i>{{ r.label }}: {{ fmt(r.v, widget) }}</div>
      </div>
    </template>
  </div>
</template>
