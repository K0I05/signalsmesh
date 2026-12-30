<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { fmtAxis, niceTicks } from '../widgets/format'
import { browserZone, timeTicks } from '../widgets/timerange'

// The frame of a chart over time: axes, grid and a pointer. The page draws
// the marks in the slot, in real pixels, and says what the pointer is on.
const props = withDefaults(
  defineProps<{
    from: number
    to: number
    max: number // the top of the scale
    min?: number // and its bottom, 0 if not given
    label: string // what the chart shows, for screen readers
    unit?: string
    height?: number
    rows?: string[] // names of rows instead of a scale, the first on top
    ticks?: { t: number; label: string }[] // instead of dates and times
    at?: number | null // where the pointer's line goes
  }>(),
  { min: 0, unit: '', height: 240, rows: undefined, ticks: undefined, at: null },
)
const emit = defineEmits<{ point: [t: number, v: number, near: number]; leave: [] }>()

const box = ref<HTMLElement | null>(null)
const width = ref(800)
let watcher: ResizeObserver | null = null
onMounted(() => {
  watcher = new ResizeObserver(([e]) => (width.value = Math.max(200, e!.contentRect.width)))
  watcher.observe(box.value!)
})
onUnmounted(() => watcher?.disconnect())

const M = computed(() => ({ left: props.rows ? 62 : 44, right: 30, top: 18, bottom: 22 }))
const w = computed(() => width.value - M.value.left - M.value.right)
const h = computed(() => props.height - M.value.top - M.value.bottom)
const x = (t: number) => ((t - props.from) / (props.to - props.from)) * w.value
const y = (v: number) => h.value * (1 - (v - props.min) / (props.max - props.min))
const marks = computed(() => props.ticks ?? timeTicks({ key: '', from: props.from, to: props.to, live: false }, browserZone(), Math.max(2, Math.floor(w.value / 80))))
const levels = computed(() => (props.rows ? [] : niceTicks(props.min, props.max, Math.max(2, Math.floor(h.value / 45)))))

function move(e: PointerEvent) {
  const r = (e.currentTarget as Element).getBoundingClientRect()
  const px = e.clientX - r.left - M.value.left
  const t = props.from + (px / w.value) * (props.to - props.from)
  if (px < -4 || px > w.value + 4) return emit('leave')
  emit('point', t, props.min + (1 - (e.clientY - r.top - M.value.top) / h.value) * (props.max - props.min), (12 / w.value) * (props.to - props.from))
}
const tip = computed(() => {
  if (props.at === null) return null
  const px = M.value.left + x(props.at)
  return px > width.value / 2 ? { right: `${width.value - px + 10}px` } : { left: `${px + 10}px` }
})
</script>

<template>
  <div ref="box" class="timeplot w-plot">
    <svg :width="width" :height="height" role="img" :aria-label="label" @pointermove="move" @pointerdown="move" @pointerleave="emit('leave')">
      <g :transform="`translate(${M.left} ${M.top})`">
        <g class="grid">
          <line v-for="v in levels" :key="v" :x2="w" :y1="y(v)" :y2="y(v)" :class="{ zero: v === 0 }" />
          <line v-for="(_, i) in rows" :key="`r${i}`" :x2="w" :y1="(h * (i + 1)) / rows!.length" :y2="(h * (i + 1)) / rows!.length" />
        </g>
        <text v-for="v in levels" :key="v" x="-6" :y="y(v) + 4" text-anchor="end">{{ fmtAxis(v) }}</text>
        <text v-if="unit" :x="-M.left + 2" y="-7">{{ unit }}</text>
        <text v-for="(r, i) in rows" :key="r" x="-8" :y="(h * (i + 0.5)) / rows!.length + 4" text-anchor="end">{{ r }}</text>
        <text v-for="m in marks" :key="m.t" :x="x(m.t)" :y="h + 16" text-anchor="middle">{{ m.label }}</text>
        <slot :x="x" :y="y" :w="w" :h="h" />
        <line v-if="at !== null" class="cursor" :x1="x(at)" :x2="x(at)" :y2="h" />
      </g>
    </svg>
    <div v-if="tip" class="tip" :style="tip"><slot name="tip" /></div>
  </div>
</template>
