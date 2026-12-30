<script setup lang="ts">
import { computed, ref } from 'vue'
import type { BuildingDayUse, BuildingFuel, BuildingReport } from '../api'
import { amount, dayName, kwh, startOf } from '../building'
import { percent } from '../widgets/format'
import TimePlot from './TimePlot.vue'

// The energy of each whole day, of a building or of a tenant in one.
const props = defineProps<{ days: BuildingDayUse[]; tz: string; fuels: BuildingFuel[]; baseline?: BuildingReport['baseline']; label: string }>()
// A few percent on a freezing day are not worth a number.
const cold = (b: NonNullable<typeof props.baseline>) => (b.heat * 18 < 0.05 * (b.closed + Math.max(0, b.open)) ? 'hardly any more when it is cold outside' : `${kwh(b.heat)} more for each degree below 18 °C outside`)
const emit = defineEmits<{ csv: [] }>()
const spans = [{ n: 35, name: '5 weeks' }, { n: 92, name: '3 months' }, { n: 400, name: 'All' }]
const back = ref(35)
interface Bar { d: BuildingDayUse; t: number; end: number; used: number; off: number }
const bars = computed<Bar[]>(() => {
  return props.days.slice(-back.value).map((d) => {
    const all = Object.values(d.fuels ?? {})
    const t = startOf(d.day, props.tz)
    return { d, t, end: t + 864e5, used: all.reduce((a, f) => a + f.used, 0), off: all.reduce((a, f) => a + f.off, 0) }
  })
})
const top = computed(() => Math.max(...bars.value.map((b) => Math.max(b.used, b.d.usual ?? 0)), 1) * 1.08)
const hover = ref<number | null>(null)
const at = computed(() => (hover.value === null ? undefined : bars.value.find((b) => hover.value! >= b.t && hover.value! < b.end)))
type Scale = { x: (t: number) => number; y: (v: number) => number }
const usual = (s: Scale) => {
  let path = ''
  let on = false
  for (const b of bars.value) {
    if (b.d.usual === undefined) { on = false; continue }
    path += `${on ? 'L' : 'M'}${s.x(b.t).toFixed(1)} ${s.y(b.d.usual).toFixed(1)}H${s.x(b.end).toFixed(1)}`
    on = true
  }
  return path
}
const fuelName = (id: string) => props.fuels.find((f) => f.id === id)?.name ?? id
</script>

<template>
    <div class="section-head"><h2>Energy per day</h2>
      <span class="segmented"><button v-for="s in spans" :key="s.n" type="button" :aria-pressed="back === s.n" @click="back = s.n">{{ s.name }}</button></span></div>
    <TimePlot :from="bars[0]!.t" :to="bars.at(-1)!.end" :max="top" unit="kWh" :height="250" :at="at ? (at.t + at.end) / 2 : null" :label="label" @point="(t) => (hover = t)" @leave="hover = null">
      <template #default="s">
        <g v-for="b in bars" :key="b.t">
          <rect :x="s.x(b.t) + (back > 100 ? 0.3 : 1)" :width="Math.max(0.8, s.x(b.end) - s.x(b.t) - (back > 100 ? 0.6 : 2))" :y="s.y(b.used - b.off)" :height="Math.max(0, s.h - s.y(b.used - b.off))" fill="var(--build-on)" />
          <rect :x="s.x(b.t) + (back > 100 ? 0.3 : 1)" :width="Math.max(0.8, s.x(b.end) - s.x(b.t) - (back > 100 ? 0.6 : 2))" :y="s.y(b.used)" :height="Math.max(0, s.y(b.used - b.off) - s.y(b.used))" fill="var(--build-off)" />
        </g>
        <path :d="usual(s)" class="build-usual" />
      </template>
      <template #tip>
        <template v-if="at">
          <div class="tip-time">{{ dayName(at.d.day) }}, {{ at.d.open ? 'open' : 'closed all day' }}</div>
          <div>{{ kwh(at.used) }}, {{ kwh(at.off) }} of it while closed</div>
          <div v-for="(f, k) in at.d.fuels ?? {}" :key="k">{{ fuelName(String(k)) }} {{ kwh(f.used) }}</div>
          <div v-if="at.d.usual !== undefined">Usual {{ kwh(at.d.usual) }}</div>
          <div v-if="at.d.outside !== undefined">Outside {{ at.d.outside.toFixed(1) }} °C</div>
          <div v-if="at.d.known < 20" class="tip-note">Only {{ amount(at.d.known) }} hours with readings</div>
        </template>
      </template>
    </TimePlot>
    <p class="road-legend"><span><i class="b full" style="background: var(--build-on)"></i> While open</span><span><i class="b full" style="background: var(--build-off)"></i> While closed</span><span v-if="baseline"><i class="l build-line"></i> Usual</span></p>
    <p v-if="baseline" class="hint">Usual is learned from {{ baseline.days }} days before the last four weeks: {{ kwh(baseline.closed) }} on a mild day when it is closed, {{ baseline.open ? `${kwh(Math.abs(baseline.open))} ${baseline.open > 0 ? 'more' : 'less'} when it is open, ` : '' }}and {{ cold(baseline) }}. It explains {{ percent(baseline.fit, 1) }} of the differences between days.</p>
    <p v-else class="hint">What is usual shows once there are 40 days with readings before the last four weeks, and a temperature outside.</p>
    <p><button type="button" class="link" @click="emit('csv')">Download all days as CSV</button></p>
</template>
