<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Parking, type ParkingReport } from '../api'
import { DAYS, saveCsv } from '../building'
import { say } from '../dialogs'
import { away, COUNTS, far, hasRoom, kindName, says, usually } from '../parking'
import { ago, lasted } from '../widgets/format'
import { fmtTime, wall } from '../widgets/timerange'
import ParkingMap from './ParkingMap.vue'
import TimePlot from './TimePlot.vue'

// One street or lot: how full it is now and usually, and its spaces.
const props = defineProps<{ place: string; others: Parking[]; bump: number }>()
const report = ref<ParkingReport>()
const error = ref('')
let gone = false
async function load() {
  try {
    const got = await api.parking(props.place)
    if (!gone) (report.value = got), (error.value = '')
  } catch (e) {
    if (!gone) error.value = (e as Error).message
  }
}
watch(() => props.bump, load, { immediate: true })
const timer = setInterval(() => !document.hidden && load(), 20_000)
onUnmounted(() => ((gone = true), clearInterval(timer)))

const head = computed(() => says(report.value!))
const setup = computed(() => report.value!.setup)
const s = computed(() => (setup.value?.enabled ? report.value!.state : undefined))
const tz = computed(() => setup.value?.tz ?? 'UTC')
const hasWeek = computed(() => report.value!.week.some((d) => d?.some(Boolean)))
const often = computed(() => usually(report.value!.week))
// The usual hour of a moment; Date counts from Sunday.
function usual(t: number) {
  const w = wall(t, tz.value)
  return report.value!.week[(new Date(Date.UTC(w.y, w.m - 1, w.d)).getUTCDay() + 6) % 7]?.[w.h]
}
const nowUsual = computed(() => usual(Date.now()))
const compared = computed(() => {
  if (!nowUsual.value || !s.value) return ''
  const by = Math.round(s.value.used - nowUsual.value.used)
  return Math.abs(by) < 10 ? 'As full as usual' : by > 0 ? 'Fuller than usual' : 'Emptier than usual'
})

// ---- spaces ----
const all = ref(false)
const spaces = computed(() => [...report.value!.spaces].sort((a, b) => Number(!!b.until) - Number(!!a.until)))
const placed = computed(() => report.value!.spaces.filter((x) => x.position))
const since = (t: string) => lasted(Math.max(60, (Date.now() - Date.parse(t)) / 1000))

// ---- where else ----
const near = computed(() => {
  const at = report.value!.position
  return props.others.filter(hasRoom).map((p) => ({ p, m: at && p.position ? away(at, p.position) : undefined }))
    .sort((a, b) => (a.m ?? 1e9) - (b.m ?? 1e9)).slice(0, 3)
})

// ---- the last days ----
const HOUR = 3600_000
const SPAN = [1, 7] as const
const span = ref<(typeof SPAN)[number]>(1)
const range = computed(() => ({ from: Date.now() - span.value * 24 * HOUR, to: Date.now() }))
const bars = computed(() => report.value!.hours.map((h) => ({ ...h, t: Date.parse(h.hour) })).filter((h) => h.t + HOUR > range.value.from))
const line = computed(() => {
  const out: { t: number; v: number }[] = []
  for (let t = Math.floor(range.value.from / HOUR) * HOUR; t < range.value.to; t += HOUR) {
    const u = usual(t)
    if (u) out.push({ t: Math.max(t, range.value.from), v: u.used })
  }
  return out
})
type XY = { x: (t: number) => number; y: (v: number) => number }
const path = (xy: XY) => line.value.map((p, i) => `${i && p.t - line.value[i - 1]!.t <= HOUR ? 'L' : 'M'}${xy.x(p.t).toFixed(1)} ${xy.y(p.v).toFixed(1)}h${(xy.x(Math.min(range.value.to, Math.floor(p.t / HOUR) * HOUR + HOUR)) - xy.x(p.t)).toFixed(1)}`).join('')
const hover = ref<number | null>(null)
const tip = computed(() => {
  if (hover.value === null) return null
  const t = Math.floor(hover.value / HOUR) * HOUR
  return { t, bar: bars.value.find((b) => b.t === t), usual: usual(t) }
})

// ---- the usual week ----
const HOURS = Array.from({ length: 24 }, (_, h) => h)
function cell(d: number, h: number) {
  const c = report.value!.week[d]?.[h]
  const at = `${DAYS[d]} ${String(h).padStart(2, '0')}:00`
  if (!c) return { none: true, style: {}, title: `${at}: not known` }
  const full = c.full >= 50
  return { none: false, title: `${at}: ${Math.round(c.used)} % taken, full ${Math.round(c.full)} % of the time, from ${c.days} ${c.days === 1 ? 'day' : 'days'}`,
    style: { background: full ? 'var(--build-off)' : `color-mix(in oklab, var(--build-on) ${Math.round(c.used)}%, var(--track))` } }
}
async function csv() {
  try {
    saveCsv(await api.parkingHoursCsv(props.place), 'parking-hours.csv')
  } catch (e) {
    say((e as Error).message)
  }
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!report" class="empty">{{ error ? '' : 'Loading…' }}</p>
  <template v-else>
    <div class="road-outlook field-head" :class="head.level"><strong>{{ head.title }}</strong><span v-if="head.text">{{ head.text }}</span></div>

    <div v-if="s" class="field-facts">
      <div class="card"><small>Free now</small><strong>{{ s.free.toLocaleString() }}</strong><span>of {{ s.known.toLocaleString() }}<template v-if="s.known < setup!.spaces">; {{ (setup!.spaces - s.known).toLocaleString() }} not known</template>, {{ ago(s.time) }}</span></div>
      <div class="card"><small>Taken</small><strong>{{ Math.round(s.used) }} %</strong><span v-if="nowUsual">{{ compared }}: {{ Math.round(nowUsual.used) }} % at this hour</span></div>
      <div v-for="(k, name) in s.kinds" :key="name" class="card"><small>{{ kindName(name) }}</small><strong>{{ k.free }} free</strong><span>of {{ k.known }}</span></div>
      <div v-if="s.level && near.length" class="card"><small>Room elsewhere</small><span v-for="{ p, m } in near" :key="p.id"><RouterLink :to="{ query: { place: p.id } }">{{ p.name }}</RouterLink>: {{ p.state!.free.toLocaleString() }} free{{ m === undefined ? '' : `, ${far(m)} away` }}</span></div>
    </div>

    <template v-if="setup?.counts === 'spaces'">
      <div class="section-head"><h2>Spaces</h2></div>
      <template v-if="spaces.length">
        <ParkingMap v-if="placed.length" class="position-map" :spaces="placed" @error="(m) => (error = m)" />
        <ul class="park-spaces">
          <li v-for="x in all ? spaces : spaces.slice(0, 40)" :key="x.id" :class="x.until ? 'over' : x.taken ? 'taken' : x.taken === false ? 'free' : ''">
            <RouterLink :to="`/devices/${x.id}`" :title="x.name">{{ x.name }}</RouterLink>
            <span v-if="x.taken === undefined">{{ x.seen ? `Last reading ${ago(x.seen)}` : 'No readings yet' }}</span>
            <span v-else>{{ x.taken ? 'Taken' : 'Free' }} for {{ since(x.since!) }}</span>
            <small v-if="x.until">{{ since(x.until) }} too long</small>
            <small v-if="x.kind">{{ kindName(x.kind) }}</small>
          </li>
        </ul>
        <p v-if="spaces.length > 40"><button type="button" class="link" @click="all = !all">{{ all ? 'Show fewer' : `Show all ${spaces.length}` }}</button></p>
        <p v-if="setup.limit" class="hint">A car may stay {{ lasted(setup.limit * 60) }}{{ setup.from === '00:00' && setup.to === '24:00' ? '' : ` from ${setup.from} to ${setup.to}` }}{{ setup.days?.length && setup.days.length < 7 ? `, on ${setup.days.map((d) => DAYS[d - 1]!.slice(0, 3)).join(', ')}` : '' }}. The sensors see that a space is taken, not which car it is or whether it has a permit.</p>
      </template>
      <p v-else class="empty">No device of this workspace has these labels.</p>
    </template>
    <p v-else-if="setup" class="hint">
      Counted by {{ COUNTS[setup.counts] }}: {{ [...new Set(setup.gates ? setup.gates.map((g) => g.device) : [setup.device ?? ''])].map((d) => report!.names[d] ?? 'a device').join(', ') }}.
      <template v-if="setup.counted">Somebody counted the cars on {{ fmtTime(Date.parse(setup.counted.at), tz, { day: 'numeric', month: 'long' }) }}. Counters miss a car now and then, so count again under Settings when the number is off.</template>
    </p>

    <div class="section-head"><h2>Against usual</h2>
      <span class="segmented" role="group" aria-label="Time shown"><button v-for="n in SPAN" :key="n" type="button" :aria-pressed="span === n" @click="span = n">{{ n === 1 ? '24 hours' : '7 days' }}</button></span></div>
    <template v-if="bars.length">
      <TimePlot v-bind="range" :max="100" unit="%" :height="220" :at="tip ? tip.t + HOUR / 2 : null" label="How many of the spaces were taken in each hour, with what is usual" @point="(t) => (hover = t)" @leave="hover = null">
        <template #default="xy">
          <rect v-for="b in bars" :key="b.t" class="park-used" :x="xy.x(Math.max(b.t, range.from)) + 0.5" :width="Math.max(1, xy.x(Math.min(b.t + HOUR, range.to)) - xy.x(Math.max(b.t, range.from)) - 1)" :y="xy.y(b.used)" :height="xy.y(0) - xy.y(b.used)" />
          <path :d="path(xy)" class="park-usual" />
        </template>
        <template #tip><template v-if="tip"><div class="tip-time">{{ fmtTime(tip.t, tz, { weekday: 'short', hour: 'numeric', minute: '2-digit' }) }}</div><div v-if="tip.bar">{{ Math.round(tip.bar.used) }} % taken<template v-if="tip.bar.full">, full for {{ tip.bar.full }} min</template></div><div v-if="tip.bar?.came">{{ tip.bar.came }} {{ tip.bar.came === 1 ? 'car' : 'cars' }} came</div><div v-if="tip.usual">{{ Math.round(tip.usual.used) }} % usually</div></template></template>
      </TimePlot>
      <p class="road-legend"><span><i class="b park-is"></i> Taken</span><span><i class="l seen"></i> Usually at that hour</span></p>
    </template>
    <p v-else class="empty">{{ report.pending ? 'The readings of the last weeks are being looked at.' : 'No readings in this time.' }}</p>

    <div class="section-head"><h2>The usual week</h2><button v-if="report.hours.length" type="button" class="link" @click="csv">Download the hours as CSV</button></div>
    <template v-if="hasWeek">
      <p>{{ often }}<template v-if="report.pending"> The readings of the last weeks are still being looked at.</template></p>
      <div class="build-week" role="img" :aria-label="`How full it usually is by weekday and hour. ${often}`">
        <template v-for="(d, i) in DAYS" :key="d">
          <small>{{ d.slice(0, 3) }}</small>
          <i v-for="h in HOURS" :key="h" :class="{ none: cell(i, h).none }" :style="cell(i, h).style" :title="cell(i, h).title"></i>
        </template>
        <small></small><small v-for="h in [0, 6, 12, 18]" :key="h" class="hour">{{ String(h).padStart(2, '0') }}:00</small>
      </div>
      <p class="road-legend"><span><i class="b" style="opacity: 1; background: color-mix(in oklab, var(--build-on) 15%, var(--track))"></i> Nearly empty</span><span><i class="b park-is"></i> Nearly all taken</span><span><i class="b park-full"></i> Full at least half the time</span></p>
      <p class="hint">From the last eight weeks, by the clock in {{ tz }}.</p>
    </template>
    <p v-else class="empty">{{ report.pending ? 'It is being worked out.' : 'It comes once there are readings.' }}</p>
  </template>
</template>
