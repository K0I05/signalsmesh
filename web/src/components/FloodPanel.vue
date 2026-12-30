<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Alarm, type Bucket, type FloodReport, type Incident, type Point, type WeatherAlert } from '../api'
import { say } from '../dialogs'
import { ahead, height, metres, minutes, moment, says, time } from '../flood'
import { wordsOf } from '../weather'
import { ago, toNumber } from '../widgets/format'
import { hasRole } from '../workspace'
import AffectsView from './AffectsView.vue'
import TimePlot from './TimePlot.vue'

// One place: its water against the road, the rain, what is at risk, and how
// high it was before.
const props = defineProps<{ place: string; bump: number }>()
const report = ref<FloodReport>()
const seen = ref<Bucket[]>([])
const alarm = ref<Alarm>()
const incident = ref<Incident>()
const alerts = ref<WeatherAlert[]>([])
const radar = ref<Record<string, Point>>({})
const error = ref('')
const HOUR = 3600_000
const SPAN = [6, 24, 168] as const
const span = ref<(typeof SPAN)[number]>(6)
let run = 0
async function load() {
  const mine = ++run
  try {
    const r = await api.flood(props.place)
    const [p, all, open, w, now] = await Promise.all([
      // What the sensor sent, so that a new place has its past too.
      r.setup ? api.buckets(r.setup.device, r.setup.stream, { from: Date.now() - span.value * HOUR, to: Date.now() + 60_000, bucket: span.value > 24 ? '10m' : span.value > 6 ? '5m' : '1m', tz: 'UTC' }).then((x) => x.buckets).catch(() => []) : [],
      api.alarms(r.workspaceId, { open: true, below: false, limit: 500 }).catch(() => []),
      api.incidents(r.workspaceId, false, 500).catch(() => []),
      api.resourceAlerts(props.place).then((x) => x.items).catch(() => []),
      api.latest(props.place).catch(() => ({})),
    ])
    if (mine !== run) return
    ;[report.value, seen.value, error.value, alerts.value, radar.value] = [r, p, '', w, now]
    alarm.value = all.find((a) => a.resourceId === props.place && !/silent/i.test(a.ruleName))
    incident.value = open.find((i) => i.alarmId && i.alarmId === alarm.value?.id) ?? open.find((i) => i.resourceId === props.place)
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => [props.place, props.bump, span.value], load, { immediate: true })
const timer = setInterval(() => !document.hidden && load(), 20_000)
onUnmounted(() => clearInterval(timer))

const head = computed(() => (report.value ? says(report.value) : undefined))
const s = computed(() => report.value?.state)
const soon = computed(() => {
  const p = radar.value['radar.soon']
  return p && Date.now() - Date.parse(p.ts) < HOUR ? (toNumber(radar.value['radar.strength_now']?.value) ? 'It rains or snows here now.' : toNumber(p.value) ? 'Rain or snow gets here within the hour.' : 'Nothing comes within the hour.') : ''
})

// ---- chart ----
const points = computed(() => seen.value.flatMap((p) => {
  const v = toNumber(p.value)
  return v === null || !report.value?.setup ? [] : [[Date.parse(p.ts), height(report.value.setup, v)] as [number, number]]
}))
const last = computed(() => (s.value ? Date.parse(s.value.time) : Date.now()))
// The course at the present pace, for as long as it means something.
const goes = computed<[number, number][]>(() => {
  const x = s.value
  if (!x || report.value!.lost || span.value > 24 || !x.until) return []
  const end = Math.min(last.value + 2 * HOUR, Date.parse(x.until) + HOUR / 4)
  return [[last.value, x.height], [end, x.height + (x.rise * (end - last.value)) / HOUR]]
})
const range = computed(() => ({ from: Date.now() - span.value * HOUR, to: Math.max(Date.now(), goes.value[1]?.[0] ?? 0) }))
const road = computed(() => report.value?.setup?.road ?? 0)
const high = computed(() => report.value?.setup?.watch ?? road.value)
const scale = computed(() => {
  const all = [...points.value.map(([, v]) => v), ...goes.value.map(([, v]) => v), road.value]
  const [low, top] = [Math.min(...all), Math.max(...all)]
  const pad = Math.max((top - low) * 0.12, 0.05)
  return { min: low >= 0 ? Math.max(0, low - pad) : low - pad, max: top + pad }
})
type XY = { x: (t: number) => number; y: (v: number) => number }
const line = (list: [number, number][], xy: XY) => list.map(([t, v], i) => `${i && t - list[i - 1]![0] <= HOUR ? 'L' : 'M'}${xy.x(t).toFixed(1)} ${xy.y(v).toFixed(1)}`).join('')
const hover = ref<number | null>(null)
const at = computed(() => {
  if (hover.value === null || !points.value.length) return null
  const [t, v] = points.value.reduce((a, b) => (Math.abs(b[0] - hover.value!) < Math.abs(a[0] - hover.value!) ? b : a))
  return { t, v }
})

// ---- events ----
const all = ref(false)
const events = computed(() => report.value?.events ?? [])
const flooded = computed(() => events.value.filter((e) => e.reached))
const told = computed(() => flooded.value.flatMap((e) => ahead(e) ?? []))
async function csv() {
  try {
    const url = URL.createObjectURL(new Blob(['\ufeff', await api.floodEventsCsv(props.place)], { type: 'text/csv;charset=utf-8' }))
    Object.assign(document.createElement('a'), { href: url, download: 'high-water.csv' }).click()
    setTimeout(() => URL.revokeObjectURL(url), 10000)
  } catch (e) {
    say((e as Error).message)
  }
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!report" class="empty">{{ error ? '' : 'Loading…' }}</p>
  <template v-else-if="head">
    <div class="road-outlook field-head" :class="head.level">
      <strong>{{ head.title }}</strong><span v-if="head.text">{{ head.text }}</span>
      <span v-if="incident"><RouterLink :to="`/incidents/${incident.id}`">Incident {{ incident.number }}: {{ incident.title }}</RouterLink></span>
      <span v-else-if="alarm && s && s.level > 1 && hasRole(report.workspaceId, 'editor')"><RouterLink class="button small" :to="{ path: '/incidents', query: { alarm: alarm.id } }">Open an incident</RouterLink></span>
    </div>

    <div v-if="s && report.setup" class="field-facts">
      <div class="card"><small>{{ s.below > 0 ? 'Below the road' : 'Over the road' }}</small><strong>{{ metres(Math.abs(s.below)) }}</strong><span>{{ report.names[report.setup.device] ?? 'Sensor' }}, {{ ago(s.time) }}</span></div>
      <div class="card"><small>{{ s.rise < 0 ? 'Falls' : 'Rises' }}</small><strong>{{ metres(Math.abs(s.rise)) }}/h</strong><span>{{ s.until ? `At the road about ${time(s.until)}` : 'By the last half hour' }}</span></div>
      <div v-if="report.rain" class="card"><small>Rain in the last hour</small><strong>{{ report.rain.h1.toFixed(1) }} mm</strong><span>{{ report.rain.h6.toFixed(0) }} mm in 6 hours, {{ report.rain.h24.toFixed(0) }} mm in 24. {{ soon }}</span></div>
      <div v-else-if="soon" class="card"><small>Radar</small><strong>{{ soon }}</strong></div>
      <div v-if="alerts.length" class="card"><small>Official {{ alerts.length === 1 ? 'alert' : 'alerts' }}</small><span v-for="a in alerts.slice(0, 3)" :key="a.id"><RouterLink to="/weather">{{ wordsOf(a, 'en').headline || wordsOf(a, 'en').name }}</RouterLink></span></div>
    </div>

    <div class="section-head"><h2>The water</h2>
      <span class="segmented" role="group" aria-label="Time shown"><button v-for="n in SPAN" :key="n" type="button" :aria-pressed="span === n" @click="span = n">{{ n === 168 ? '7 days' : `${n} hours` }}</button></span></div>
    <TimePlot v-if="points.length" v-bind="range" :min="scale.min" :max="scale.max" unit="m" :height="260" :at="at?.t ?? null" label="Height of the water, with the height of the road" @point="(t) => (hover = t)" @leave="hover = null">
      <template #default="xy">
        <rect class="field-harm" :width="xy.w" :height="Math.max(0, xy.y(road))" />
        <line class="field-limit" :x2="xy.w" :y1="xy.y(road)" :y2="xy.y(road)" />
        <line v-if="high > scale.min" class="flood-high" :x2="xy.w" :y1="xy.y(high)" :y2="xy.y(high)" />
        <path :d="line(points, xy)" class="flood-water" />
        <path v-if="goes.length" :d="`M${goes.map(([t, v]) => `${xy.x(t).toFixed(1)} ${xy.y(v).toFixed(1)}`).join('L')}`" class="flood-goes" />
      </template>
      <template #tip><template v-if="at"><div class="tip-time">{{ moment(new Date(at.t).toISOString()) }}</div><div>{{ at.v.toFixed(2) }} m</div><div>{{ at.v < road ? `${metres(road - at.v)} below the road` : `${metres(at.v - road)} over the road` }}</div></template></template>
    </TimePlot>
    <p v-else class="empty">No readings in this time.</p>
    <p class="road-legend"><span><i class="l"></i> Water</span><span v-if="goes.length"><i class="l goes"></i> If it goes on like this</span><span><i class="l high"></i> High water</span><span><i class="b harm"></i> On the road</span></p>

    <div class="section-head"><h2>What is at risk</h2></div>
    <AffectsView :thing="place" :name="report.name" :bump="bump" />
    <p v-if="report.canEdit" class="hint">Say on <RouterLink :to="{ path: '/relationships', query: { thing: place } }">Relationships</RouterLink> what this place serves, such as the road above the culvert, and what goes along that road.</p>

    <div class="section-head"><h2>High water before</h2><button v-if="events.length" type="button" class="link" @click="csv">Download as CSV</button></div>
    <p v-if="flooded.length">The water reached the road {{ flooded.length === 1 ? 'once' : `${flooded.length} times` }}.<template v-if="told.length"> {{ told.length === 1 ? 'It was' : 'On average it was' }} said {{ minutes(Math.round(told.reduce((a, b) => a + b, 0) / told.length)) }} before.</template></p>
    <table v-if="events.length" class="card">
      <thead><tr><th>Began</th><th class="n">Highest</th><th class="n opt">Against the road</th><th class="n">On the road for</th><th class="n opt">Said before</th></tr></thead>
      <tbody>
        <tr v-for="e in all ? events : events.slice(0, 8)" :key="e.began">
          <td>{{ moment(e.began) }} <RouterLink class="hint" :to="{ path: '/replay', query: { at: e.reached ?? e.began } }">Replay</RouterLink><small v-if="!e.ended" class="sub">not over yet</small></td>
          <td class="n">{{ e.peak.toFixed(2) }} m<small class="sub">{{ time(e.peakAt) }}</small></td>
          <td class="n opt">{{ metres(Math.abs(e.peak - e.road)) }} {{ e.peak < e.road ? 'below' : 'over' }}</td>
          <td class="n">{{ e.reached ? minutes(e.minutes) : '' }}</td>
          <td class="n opt">{{ !e.reached ? '' : e.warned ? (ahead(e)! > 0 ? minutes(ahead(e)!) : 'not before') : 'not watched then' }}</td>
        </tr>
      </tbody>
    </table>
    <p v-else class="empty">{{ report.pending ? 'The readings of the last months are being looked at.' : 'None in the readings there are.' }}</p>
    <p v-if="events.length > 8"><button type="button" class="link" @click="all = !all">{{ all ? 'Show fewer' : `Show all ${events.length}` }}</button></p>
    <p class="hint">This is advice from one sensor and the pace of the last half hour. It does not know of rain that is still to come, a blocked grate or a dam. People decide about closing a road, and only somebody who looked can open it again.</p>
  </template>
</template>
