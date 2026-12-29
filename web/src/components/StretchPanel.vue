<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type RoadStretch, type StretchReport } from '../api'
import { CONDITION, CONDITION_COLOR, dayTime, gripWord, hoursOf, km, outlook, upper } from '../road'
import { ago } from '../widgets/format'
import StretchSetup from './StretchSetup.vue'
import TimePlot from './TimePlot.vue'

// One road in the next 24 hours: a chart of all its stretches, from its
// beginning to its end and hour by hour, and one stretch closely.
const props = defineProps<{ resource: string; canEdit?: boolean; bump?: number }>()
const hour = defineModel<number>('hour', { default: 0 })
const picked = defineModel<number | null>('picked', { default: null }) // of the stretches
const emit = defineEmits<{ changed: [] }>()
const report = ref<StretchReport>()
const error = ref('')
const editing = ref(false)
async function load() {
  const id = props.resource
  try {
    const r = await api.roadStretches(id)
    if (id === props.resource) report.value = r
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => props.resource, () => ((report.value = undefined), (editing.value = false)))
watch(() => [props.resource, props.bump], load, { immediate: true })
const timer = setInterval(() => !document.hidden && load(), 30_000)
onUnmounted(() => clearInterval(timer))
function saved() {
  editing.value = false
  load()
  emit('changed')
}

const list = computed(() => report.value?.stretches ?? [])
const at = computed(() => Date.parse(report.value?.at ?? ''))
const total = computed(() => list.value[list.value.length - 1]?.to ?? 1)
const one = computed(() => (picked.value === null ? undefined : list.value[picked.value]))

// ---- the chart of all: along the road from left to right, time downwards ----
const W = 1000
const ROW = 9
const x = (m: number) => (m / total.value) * W
// Hours in a row with the same state are one mark.
const marks = computed(() => list.value.flatMap((s, i) => {
  const out: { key: string; x: number; w: number; y: number; h: number; c: string }[] = []
  let from = 0
  for (let h = 1; h <= s.condition.length; h++) {
    if (h < s.condition.length && s.condition[h] === s.condition[from]) continue
    out.push({ key: `${i}/${from}`, x: x(s.from), w: x(s.to) - x(s.from), y: from * ROW, h: (h - from) * ROW, c: s.condition[from]! })
    from = h
  }
  return out
}))
const used = computed(() => [...new Set(marks.value.map((m) => m.c))])
const hover = ref<{ i: number; h: number; left: number; right: number } | null>(null)
function find(e: PointerEvent | MouseEvent) {
  const r = (e.currentTarget as Element).getBoundingClientRect()
  const m = ((e.clientX - r.left) / r.width) * total.value
  const i = Math.max(0, list.value.findIndex((s) => m >= s.from && m <= s.to))
  return { i, h: Math.max(0, Math.min(24, Math.floor(((e.clientY - r.top) / r.height) * 25))), left: e.clientX - r.left, right: r.width - (e.clientX - r.left) }
}
function choose(e: MouseEvent) {
  const f = find(e)
  picked.value = f.i
  hour.value = f.h
}
const tip = computed(() => (hover.value ? { s: list.value[hover.value.i]!, h: hover.value.h } : null))
const clock = (t: number) => new Date(t).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
const num = (v: number, d = 1) => v.toFixed(d).replace(/^-(0(\.0+)?)$/, '$1')
const place = (s: RoadStretch) => `Km ${km(s.from)} to ${km(s.to)}`

// ---- one stretch ----
const hours = computed(() => (one.value && report.value?.at ? hoursOf(one.value, report.value.at) : []))
const words = computed(() => (hours.value.length ? outlook(hours.value, dayTime) : undefined))
const range = computed(() => ({ from: at.value, to: at.value + 24 * 3600_000 }))
const scale = computed(() => {
  const all = [0, ...hours.value.flatMap((h) => [...h.roadRange, h.air])]
  return { min: Math.floor(Math.min(...all) - 1), max: Math.ceil(Math.max(...all) + 1) }
})
type XY = { x: (t: number) => number; y: (v: number) => number }
const path = (get: (h: (typeof hours.value)[number]) => number, s: XY, back = false) =>
  (back ? [...hours.value].reverse() : hours.value).map((h, i) => `${i || back ? 'L' : 'M'}${s.x(Date.parse(h.time)).toFixed(1)} ${s.y(get(h)).toFixed(1)}`).join('')
const here = computed(() => hours.value[hour.value])
const about = computed(() => {
  const s = one.value
  if (!s) return ''
  const parts = [s.bridge ? 'Bridge' : '', s.concrete ? 'concrete' : 'asphalt', s.height !== undefined ? `${s.height} m above the sea` : '', s.sky < 0.95 ? `${Math.round((1 - s.sky) * 100)} % of the sky is hidden` : '']
  return `${upper(parts.filter(Boolean).join(', '))}.`
})
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <StretchSetup v-if="report && editing" :resource="resource" :setup="report.setup" @saved="saved" @cancel="editing = false" />
  <template v-else-if="report && !report.enabled">
    <h3>Know where the road freezes first</h3>
    <p>The server can cut this road into stretches and work out every hour how cold each gets in the next 24 hours and what lies on it. It goes by the weather stations around, the public weather forecast there, and by where the road crosses bridges, climbs or lies in the shade of hills.</p>
    <button v-if="canEdit" type="button" @click="editing = true">Set up the forecast</button>
    <p v-else class="hint">An editor of its workspace can switch it on.</p>
  </template>
  <template v-else-if="report">
    <p v-if="report.problem" class="error" role="status">There is no new forecast: {{ report.problem }}.</p>
    <p v-else-if="!list.length" class="hint">The first forecast comes within a few minutes.</p>
    <template v-if="list.length">
      <div class="section-head">
        <strong>From km 0 to {{ km(total) }}, hour by hour</strong>
        <span class="hint">Made {{ ago(report.at!) }}</span>
      </div>
      <div class="stretch-chart">
        <div class="stretch-times"><span v-for="h in [0, 6, 12, 18, 24]" :key="h" :style="{ top: `${((h + 0.5) / 25) * 100}%` }">{{ clock(at + h * 3600_000) }}</span></div>
        <div class="stretch-plot">
          <svg :viewBox="`0 0 ${W} ${25 * ROW}`" preserveAspectRatio="none" role="img" aria-label="State of the road along its length, now at the top and in 24 hours at the bottom" @pointermove="hover = find($event)" @pointerleave="hover = null" @click="choose">
            <rect v-for="m in marks" :key="m.key" :x="m.x" :y="m.y" :width="m.w + 0.6" :height="m.h + 0.3" :fill="CONDITION_COLOR[m.c]" />
            <rect v-if="one" class="stretch-picked" :x="x(one.from)" y="0" :width="x(one.to) - x(one.from)" :height="25 * ROW" />
            <line class="stretch-hour" x1="0" :x2="W" :y1="hour * ROW" :y2="hour * ROW" /><line class="stretch-hour" x1="0" :x2="W" :y1="(hour + 1) * ROW" :y2="(hour + 1) * ROW" />
          </svg>
          <i v-for="s in list.filter((s) => s.bridge)" :key="s.from" class="stretch-bridge" title="Bridge" :style="{ left: `${(s.from / total) * 100}%`, width: `max(4px, ${((s.to - s.from) / total) * 100}%)` }"></i>
          <div v-if="tip" class="stretch-tip" :style="hover!.left > hover!.right ? { right: `${hover!.right + 10}px` } : { left: `${hover!.left + 10}px` }">
            <b>{{ place(tip.s) }}</b><br />{{ dayTime(at + tip.h * 3600_000) }}: {{ CONDITION[tip.s.condition[tip.h]!] }}, {{ num(tip.s.road[tip.h]!) }} °C
          </div>
        </div>
      </div>
      <p class="road-legend">
        <span v-for="c in used" :key="c"><i class="b" :style="{ background: CONDITION_COLOR[c], opacity: 1 }"></i> {{ CONDITION[c] }}</span>
        <span v-if="list.some((s) => s.bridge)"><i class="stretch-bridge-key"></i> Bridge</span>
      </p>
      <p v-if="report.note" class="hint">{{ report.note }}</p>

      <template v-if="one && words">
        <h3>{{ place(one) }}</h3>
        <div class="road-outlook" :class="words.level"><strong>{{ words.title }}</strong><span>{{ words.text }}</span><span v-if="words.salt">{{ words.salt }}</span></div>
        <TimePlot v-bind="range" :min="scale.min" :max="scale.max" unit="°C" :height="190" :at="here ? Date.parse(here.time) : null" label="Road temperature forecast" @point="(t) => (hour = Math.max(0, Math.min(24, Math.round((t - at) / 3600_000))))">
          <template #default="s">
            <path :d="`${path((h) => h.roadRange[1], s)}${path((h) => h.roadRange[0], s, true)}Z`" class="road-band" />
            <line class="road-zero" :x2="s.w" :y1="s.y(0)" :y2="s.y(0)" />
            <path :d="path((h) => h.air, s)" class="road-air" />
            <path :d="path((h) => h.road, s)" class="road-ahead" />
          </template>
          <template #tip>
            <template v-if="here">
              <div class="tip-time">{{ dayTime(here.time) }}</div>
              <div>Road {{ num(here.road) }} °C, likely {{ num(here.roadRange[0]) }} to {{ num(here.roadRange[1]) }}</div>
              <div>Air {{ num(here.air) }} °C</div>
              <div>{{ upper(CONDITION[here.condition]!) }}, chance of ice {{ Math.round(here.ice * 100) }} %, {{ gripWord(here.grip) }} grip</div>
              <div v-if="one.precip[hour]! >= 0.1">{{ one.snow[hour]! > 0.8 ? 'Snow' : one.snow[hour]! > 0.2 ? 'Rain and snow' : 'Rain' }}, {{ num(one.precip[hour]!) }} mm/h of water</div>
              <div v-if="here.unsalted">{{ upper(CONDITION[here.unsalted]!) }} without salt</div>
            </template>
          </template>
        </TimePlot>
        <p class="road-legend"><span><i class="l ahead"></i> Road</span><span><i class="b"></i> Likely range</span><span><i class="l air"></i> Air</span></p>
        <p>{{ about }}
          <template v-if="one.km < 0">No weather station is near, so this rests on the weather forecast alone and is less certain.</template>
          <template v-else-if="one.km > report.sureKm">The nearest weather station is {{ Math.round(one.km) }} km away, so this is less certain.</template>
          <template v-else>The nearest weather station is {{ one.km < 1 ? 'less than 1' : Math.round(one.km) }} km away.</template></p>
      </template>
      <p v-else class="hint">Click a place in the chart to see it closely.</p>
    </template>
    <button v-if="canEdit" type="button" class="secondary" @click="editing = true">Settings</button>
    <details class="hint"><summary>Where this comes from</summary>
      <p>Bridges, shade and pavement are worked out from physics and were not checked against measurements. Trees and buildings are not known unless someone sets them.</p>
      <p v-for="c in report.credits" :key="c.text"><a :href="c.url" target="_blank" rel="noopener">{{ c.text }}</a></p>
    </details>
  </template>
</template>
