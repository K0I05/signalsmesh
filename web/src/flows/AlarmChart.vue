<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import type { AlarmPreview } from '../api'
import { fmtAxis } from '../widgets/format'
import { fmtTime, timeTicks } from '../widgets/timerange'
import { LEFT, RIGHT, ms, scale, useWidth } from './chart'

// One device's readings with the rule's limit. The limit can be dragged.
// The bar below says when the alarm would have been on.
const props = defineProps<{ preview: AlarmPreview; device: string; stream: string; limit: number | null; timezone: string; silence?: boolean }>()
const emit = defineEmits<{ limit: [v: number] }>()
const box = ref<HTMLElement | null>(null)
const width = useWidth(box)
const AREA = { y: 22, h: 170 }
const BAR = { y: 204, h: 12 }
const HEIGHT = 242

const from = computed(() => ms(props.preview.from))
const to = computed(() => ms(props.preview.to))
const x = (t: number) => LEFT + ((t - from.value) / (to.value - from.value || 1)) * (width.value - LEFT - RIGHT)
const row = computed(() => props.preview.devices.find((d) => d.id === props.device))
const held = shallowRef<ReturnType<typeof scale>>(null) // stays still while the limit is dragged
const axis = computed(() => {
  const v = (row.value?.points ?? []).map((p) => p.value)
  return held.value ?? scale(v.length && props.limit !== null ? [...v, props.limit] : v, AREA)
})
const path = computed(() => (row.value?.points ?? []).map((p, i) => `${i ? 'L' : 'M'}${x(ms(p.ts)).toFixed(1)},${axis.value!.y(p.value).toFixed(1)}`).join(''))
const spans = computed(() =>
  (row.value?.spans ?? []).map((s) => {
    const on = s.raisedAt ? Math.min(ms(s.raisedAt), to.value) : null
    return { from: ms(s.from), to: ms(s.to), on }
  }),
)
const ticks = computed(() =>
  timeTicks({ key: '', live: false, from: from.value, to: to.value }, props.timezone, Math.max(2, Math.floor(width.value / 110))).filter((t) => x(t.t) < width.value - 28),
)
const limitY = computed(() => (axis.value && props.limit !== null ? Math.max(AREA.y, Math.min(AREA.y + AREA.h, axis.value.y(props.limit))) : null))

function grab(e: PointerEvent) {
  if (e.button !== 0 || !axis.value) return
  e.preventDefault()
  held.value = axis.value
  ;(e.currentTarget as Element).setPointerCapture(e.pointerId)
}
function drag(e: PointerEvent) {
  const a = held.value
  if (!a) return
  const y = Math.max(AREA.y, Math.min(AREA.y + AREA.h, e.clientY - box.value!.getBoundingClientRect().top))
  const unit = 10 ** Math.ceil(Math.log10(a.step)) // round to about a pixel
  emit('limit', Number((Math.round(a.value(y) / unit) * unit).toPrecision(12)))
}

const hover = ref<number | null>(null)
function point(e: PointerEvent) {
  const t = from.value + ((e.clientX - box.value!.getBoundingClientRect().left - LEFT) / (width.value - LEFT - RIGHT)) * (to.value - from.value)
  hover.value = !held.value && t >= from.value && t <= to.value ? t : null
}
const near = computed(() => {
  const pts = row.value?.points ?? []
  if (hover.value === null || !pts.length) return null
  // The value in force: the last one before the pointer.
  let k = 0
  while (k + 1 < pts.length && ms(pts[k + 1]!.ts) <= hover.value) k++
  const s = spans.value.find((q) => hover.value! >= q.from && hover.value! < q.to)
  return { ...pts[k]!, state: !s ? '' : s.on === null ? 'Did not last long enough' : hover.value >= s.on ? 'Alarm on' : 'Holding, not raised yet' }
})
const time = (t: number) => fmtTime(t, props.timezone, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
</script>

<template>
  <div ref="box" class="flowchart alarmchart" @pointermove="point" @pointerdown="point" @pointerleave="hover = null">
    <svg :width="width" :height="HEIGHT" role="img" :aria-label="`Readings of ${stream} with the limit, and when the alarm would have been on`">
      <text x="0" y="12" class="name">Readings: {{ stream }}</text>
      <template v-if="axis">
        <g v-for="t in axis.ticks" :key="t">
          <line class="rule" :x1="LEFT" :x2="width - RIGHT" :y1="axis.y(t)" :y2="axis.y(t)" />
          <text :x="LEFT - 6" :y="axis.y(t) + 4" text-anchor="end">{{ fmtAxis(t) }}</text>
        </g>
        <rect v-for="s in spans.filter((q) => q.on !== null)" :key="s.from" class="onband" :x="x(s.on!)" :width="Math.max(1, x(s.to) - x(s.on!))" :y="AREA.y" :height="AREA.h" />
        <path class="raw strong" :d="path" />
        <g v-if="limitY !== null" class="limitline" @pointerdown.stop="grab" @pointermove="drag" @pointerup="held = null" @pointercancel="held = null">
          <line class="hit" :x1="LEFT" :x2="width - RIGHT" :y1="limitY" :y2="limitY" />
          <line class="mark" :x1="LEFT" :x2="width - RIGHT" :y1="limitY" :y2="limitY" />
          <text :x="width - RIGHT - 4" :y="limitY < AREA.y + 16 ? limitY + 14 : limitY - 6" text-anchor="end">limit {{ fmtAxis(limit!) }}</text>
        </g>
      </template>
      <text v-else :x="LEFT" :y="AREA.y + AREA.h / 2">{{ row?.texts?.length ? `Only text values here (${row.texts.join(', ')})${silence ? '' : '; alarm rules compare numbers'}` : 'No numbers in this period' }}</text>
      <text x="0" :y="BAR.y + 10">Alarm</text>
      <rect class="bar" :x="LEFT" :y="BAR.y" :width="Math.max(0, width - LEFT - RIGHT)" :height="BAR.h" rx="3" />
      <g v-for="s in spans" :key="s.from">
        <rect class="wait" :x="x(s.from)" :y="BAR.y" :width="Math.max(2, x(s.on ?? s.to) - x(s.from))" :height="BAR.h" />
        <rect v-if="s.on !== null" class="on" :x="x(s.on)" :y="BAR.y" :width="Math.max(2, x(s.to) - x(s.on))" :height="BAR.h" />
      </g>
      <line v-if="hover !== null" class="cursor" :x1="x(hover)" :x2="x(hover)" :y1="AREA.y" :y2="BAR.y + BAR.h" />
      <text v-for="t in ticks" :key="t.t" :x="x(t.t)" :y="HEIGHT - 6" text-anchor="middle">{{ t.label }}</text>
    </svg>
    <div v-if="near && hover !== null" class="tip" :style="x(hover) > width / 2 ? { right: `${width - x(hover) + 8}px` } : { left: `${x(hover) + 8}px` }">
      <div class="tip-time">{{ time(hover) }}</div>
      <div><b>{{ Number(near.value.toPrecision(6)) }}</b></div>
      <div v-if="near.state">{{ near.state }}</div>
    </div>
  </div>
</template>
