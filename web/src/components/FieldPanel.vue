<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Crop, type FieldHour, type FieldReport, type Point } from '../api'
import { say } from '../dialogs'
import { dayName, deg, grows, localDay, says, unit, WEATHER } from '../farm'
import { dayTime, stop, upper } from '../road'
import { ago, toNumber } from '../widgets/format'
import FieldWater from './FieldWater.vue'
import TimePlot from './TimePlot.vue'

// One field: the frost to expect in the next 24 hours, its warmth, and how
// the outlooks of the nights before did.
const props = defineProps<{ field: string; crops: Crop[]; bump: number }>()
const emit = defineEmits<{ changed: []; water: [] }>()
const report = ref<FieldReport>()
const seen = ref<Point[]>([])
const error = ref('')
let run = 0
async function load() {
  const mine = ++run
  try {
    const [r, p] = await Promise.all([
      api.field(props.field),
      api.points(props.field, 'frost.now', new Date(Date.now() - 12 * 3600_000).toISOString(), new Date(Date.now() + 60_000).toISOString(), 1000).catch(() => []),
    ])
    if (mine === run) [report.value, seen.value, error.value] = [r, p, '']
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => [props.field, props.bump], load, { immediate: true })
const timer = setInterval(() => !document.hidden && load(), 30_000)
onUnmounted(() => clearInterval(timer))

const head = computed(() => (report.value ? says(report.value) : undefined))
const what = computed(() => (report.value ? grows(report.value, props.crops) : undefined))
const crop = computed(() => props.crops.find((c) => c.id === report.value?.setup?.crop))
const o = computed(() => report.value?.outlook)
const some = computed(() => report.value?.limits.some)
const most = computed(() => report.value?.limits.most)

// A crop without frost limits is here for its water.
const age = computed(() => Math.max(0, Math.round((Date.parse(`${report.value!.day}T12:00`) - Date.parse(`${report.value!.setup!.water!.start}T12:00`)) / 86400_000)))
const thirsty = computed(() => !!crop.value && !crop.value.stages.length && some.value === undefined)
const soil = computed(() => report.value?.soil)
async function changed() {
  emit('changed')
  await load()
}

const busy = ref(false)
async function setStage(id: string) {
  busy.value = true
  try {
    await api.putAttributes(props.field, 'server', { field: { ...report.value!.setup!, stage: id, stageOn: localDay() } })
    say('Growth stage saved. The outlook follows within a minute.')
    emit('changed')
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
  busy.value = false
}

// Sprinklers work by freezing water, and the wet bulb says when to start.
const sprinkle = computed(() => {
  const x = o.value
  if (!x?.sprinkle || some.value === undefined || report.value!.level < 1) return ''
  const n = report.value!.now
  const already = Date.parse(x.sprinkle) <= Date.now() || (n?.wet !== undefined && n.wet - (n.air - n.low) <= some.value)
  if (already) return `If you protect with sprinklers: a wet blossom is at or below ${deg(some.value)} already. Sprinklers that run must keep running until the ice has melted. Starting them now can chill the blossoms further, so ask your advisor first.`
  const wind = Math.max(0, ...(x.hours ?? []).filter((h) => h.air <= some.value! + 1).map((h) => h.wind))
  return `If you protect with sprinklers: a wet blossom gets down to ${deg(some.value)} from ${dayTime(x.sprinkle)} on, which is before the air does. Have them running by then, and keep them running until the ice has melted.${
    wind > 4.5 ? ` The wind may reach ${wind.toFixed(1)} m/s, which is too much for sprinklers: they can do more harm than good.` : ''}`
})
const why = computed(() => {
  const x = o.value
  if (!x) return ''
  const by = (v: number, warm: string, cold: string) => (v > 0 ? `${deg(v)} ${warm}` : `${deg(-v)} ${cold}`)
  const out = [`${WEATHER[x.source]}${x.place ? ` (${x.place})` : ''} expects a low of ${deg(x.raw)}.`]
  if (Math.abs(x.learned) >= 0.1) out.push(`Nights here were ${x.learned < 0 ? 'colder' : 'warmer'} than their forecast of late, so it counts on ${by(x.learned, 'more', 'less')}.`)
  if (Math.abs(x.offset) >= 0.3) out.push(`The station is ${by(x.offset, 'above', 'below')} the forecast now.`)
  if (x.station - x.low >= 0.1) out.push(`The lowest spot gets ${deg(x.station - x.low)} colder than the station tonight.`)
  return out.join(' ')
})

// ---- chart ----
const HOUR = 3600_000
const hours = computed(() => o.value?.hours ?? [])
const measured = computed(() => seen.value.flatMap((p) => {
  const v = toNumber(p.value)
  return v === null ? [] : [[Date.parse(p.ts), v] as [number, number]]
}))
const start = computed(() => Date.parse(hours.value[0]?.time ?? ''))
const range = computed(() => ({ from: start.value - 6 * HOUR, to: start.value + 24 * HOUR }))
const past = computed(() => measured.value.filter(([t]) => t >= range.value.from))
const scale = computed(() => {
  const all = [...hours.value.flatMap((h) => [h.air, h.wet]), ...past.value.map(([, v]) => v), ...[some.value, most.value].filter((v) => v !== undefined), 0]
  return { min: Math.floor(Math.min(...all) - 1), max: Math.ceil(Math.max(...all) + 1) }
})
type XY = { x: (t: number) => number; y: (v: number) => number }
const line = (points: [number, number][], s: XY) => points.map(([t, v], i) => `${i && t - points[i - 1]![0] <= HOUR ? 'L' : 'M'}${s.x(t).toFixed(1)} ${s.y(v).toFixed(1)}`).join('')
const ahead = (k: 'air' | 'wet', s: XY) => line(hours.value.map((h) => [Date.parse(h.time), h[k]]), s)
const hover = ref<number | null>(null)
const at = computed<{ t: number; hour?: FieldHour; seen?: number } | null>(() => {
  if (hover.value === null || !hours.value.length) return null
  if (hover.value < start.value && past.value.length) {
    const [t, v] = past.value.reduce((a, b) => (Math.abs(b[0] - hover.value!) < Math.abs(a[0] - hover.value!) ? b : a))
    return { t, seen: v }
  }
  const h = hours.value[Math.max(0, Math.min(24, Math.round((hover.value - start.value) / HOUR)))]!
  return { t: Date.parse(h.time), hour: h }
})

// ---- days ----
const all = ref(false)
const days = computed(() => [...(report.value?.days ?? [])].reverse().filter((d, i) => (all.value || i < 11) && (d.day <= report.value!.day || d.said !== undefined)))
const total = computed(() => [...(report.value?.days ?? [])].reverse().find((d) => d.total !== undefined))
const one = (v?: number) => (v === undefined ? '' : v.toFixed(1).replace(/^-(0\.0)$/, '$1'))
const miss = (d: { said?: number; night?: number; day: string }) => {
  if (d.said === undefined || d.night === undefined || d.day >= report.value!.day) return ''
  const v = d.night - d.said
  return Math.abs(v) < 0.05 ? 'as expected' : `${Math.abs(v).toFixed(1)} ${v < 0 ? 'colder' : 'warmer'}`
}
async function csv() {
  try {
    const url = URL.createObjectURL(new Blob(['\ufeff', await api.fieldDaysCsv(props.field)], { type: 'text/csv;charset=utf-8' }))
    Object.assign(document.createElement('a'), { href: url, download: 'field-days.csv' }).click()
    setTimeout(() => URL.revokeObjectURL(url), 10000)
  } catch (e) {
    say((e as Error).message)
  }
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!report" class="empty">{{ error ? '' : 'Loading…' }}</p>
  <template v-else-if="head && what">
    <div v-if="!(thirsty && report.soil)" class="road-outlook field-head" :class="head.level"><strong>{{ head.title }}</strong><span v-if="head.text">{{ head.text }}</span><span v-if="sprinkle">{{ sprinkle }}</span></div>
    <p v-if="report.problem && o" class="hint">There is no newer outlook: {{ stop(report.problem) }}</p>
    <p v-if="report.note" class="hint">{{ report.note }}</p>

    <div class="field-facts">
      <div class="card"><small>{{ what.crop }}</small>
        <select v-if="report.canEdit && crop?.stages.length" :value="report.setup?.stage" :disabled="busy" aria-label="Growth stage" @change="setStage(($event.target as HTMLSelectElement).value)"><option v-for="s in crop.stages" :key="s.id" :value="s.id">{{ s.name }}</option></select>
        <strong v-else>{{ what.stage?.name ?? (soil?.crop && soil.days.length ? `${age} days old` : '') }}</strong>
        <span v-if="some !== undefined">First damage at {{ deg(some) }}{{ most === undefined ? '' : `, heavy at ${deg(most)}` }}{{ report.setup?.some !== undefined ? ' (your own limits)' : '' }}</span><span v-else>{{ thirsty ? 'No frost limits are set' : 'Needs no frost watch' }}</span></div>
      <div v-if="report.now" class="card"><small>Now, lowest spot</small><strong>{{ deg(report.now.low) }}</strong>
        <span>{{ report.station?.name ?? 'Station' }}: {{ deg(report.now.air) }}{{ report.now.wet === undefined ? '' : `, wet bulb ${deg(report.now.wet)}` }}{{ report.now.humidity === undefined ? '' : `, ${Math.round(report.now.humidity)} %` }}, {{ ago(report.now.time) }}</span></div>
      <div v-if="total && report.setup?.since" class="card"><small>{{ upper(unit(report.setup.method)) }} since {{ dayName(report.setup.since) }}</small><strong>{{ Math.round(total.total!) }}</strong>
        <span>{{ report.setup.method === 'chu' ? '' : `Base ${deg(report.setup.base!)}. ` }}{{ report.missing ? `${report.missing} ${report.missing === 1 ? 'day has' : 'days have'} too few readings and ${report.missing === 1 ? 'is' : 'are'} left out.` : 'Every day is in it.' }}</span></div>
    </div>

    <FieldWater v-if="soil && thirsty" :report="report" @changed="changed" />
    <template v-if="hours.length && (some !== undefined || !soil)">
      <h2>The next 24 hours at the lowest spot</h2>
      <TimePlot v-bind="range" :min="scale.min" :max="scale.max" unit="°C" :height="260" :at="at?.t ?? null" label="Air and wet bulb at the lowest spot, measured and expected, with the limits of the crop" @point="(t) => (hover = t)" @leave="hover = null">
        <template #default="s">
          <rect v-if="some !== undefined" class="field-harm" :width="s.w" :y="s.y(some)" :height="Math.max(0, s.h - s.y(some))" />
          <rect v-if="most !== undefined" class="field-harm" :width="s.w" :y="s.y(most)" :height="Math.max(0, s.h - s.y(most))" />
          <line v-if="some !== undefined" class="field-limit" :x2="s.w" :y1="s.y(some)" :y2="s.y(some)" />
          <path :d="ahead('wet', s)" class="field-wet" />
          <path :d="line(past, s)" class="road-seen" />
          <path :d="ahead('air', s)" class="road-ahead" />
          <line class="road-now" :x1="s.x(start)" :x2="s.x(start)" :y2="s.h" />
        </template>
        <template #tip>
          <template v-if="at?.hour">
            <div class="tip-time">{{ dayTime(at.hour.time) }}</div>
            <div>Air {{ deg(at.hour.air) }}, wet bulb {{ deg(at.hour.wet) }}</div>
            <div>Dew point {{ deg(at.hour.dew) }}</div>
            <div>Wind {{ at.hour.wind.toFixed(1) }} m/s, clouds {{ Math.round(at.hour.cloud * 100) }} %</div>
          </template>
          <template v-else-if="at?.seen !== undefined"><div class="tip-time">{{ dayTime(at.t) }}, measured</div><div>{{ deg(at.seen) }}</div></template>
        </template>
      </TimePlot>
      <p class="road-legend"><span><i class="l seen"></i> Air, measured</span><span><i class="l ahead"></i> Air, expected</span><span><i class="l wet"></i> Wet bulb, expected</span><span v-if="some !== undefined"><i class="b harm"></i> The crop is harmed</span></p>
      <p class="hint">{{ why }} Made {{ ago(o!.made) }}.</p>
    </template>

    <FieldWater v-if="soil && !thirsty" :report="report" @changed="changed" />
    <div v-else-if="!soil && report.canEdit && report.setup?.enabled" class="card field-offer"><strong>Know when this field needs water</strong><span>From the weather, the soil and the crop, the server can count the water that is left for the roots, and say when to water and how much.</span><span><button type="button" class="secondary" @click="emit('water')">Count the water in the soil</button></span></div>

    <div class="section-head"><h2>Nights and days</h2><button v-if="report.days.length" type="button" class="link" @click="csv">Download as CSV</button></div>
    <p v-if="report.score">Over {{ report.score.nights }} {{ report.score.nights === 1 ? 'night' : 'nights' }}, the low that was said in the evening was off by {{ deg(report.score.off) }} on average at the station. The weather forecast alone was off by {{ deg(report.score.raw) }}.</p>
    <table v-if="days.length" class="card">
      <thead><tr><th>Night to</th><th class="n">Expected low (°C)</th><th class="n">Measured (°C)</th><th class="n opt">Difference</th><th class="n opt">Hours at the limit</th><th class="n">{{ report.setup?.since ? upper(unit(report.setup.method)) : 'High (°C)' }}</th><th v-if="report.setup?.since" class="n opt">Since the start</th></tr></thead>
      <tbody>
        <tr v-for="d in days" :key="d.day">
          <td>{{ dayName(d.day) }}<small v-if="d.day === report.day" class="sub">today</small><small v-else-if="d.day > report.day" class="sub">tonight</small></td>
          <td class="n">{{ one(d.said) }}</td><td class="n">{{ d.day > report.day ? '' : one(d.night) }}</td><td class="n opt">{{ miss(d) }}</td>
          <td class="n opt">{{ d.day > report.day ? '' : one(d.under) }}</td>
          <td class="n">{{ report.setup?.since ? (d.missing ? 'too few readings' : one(d.degrees)) : one(d.high) }}</td><td v-if="report.setup?.since" class="n opt">{{ one(d.total) }}</td>
        </tr>
      </tbody>
    </table>
    <p v-else class="empty">The first night is still to come.</p>
    <p v-if="report.days.length > 11"><button type="button" class="link" @click="all = !all">{{ all ? 'Show fewer' : 'Show all days' }}</button></p>
    <p class="hint">Expected and measured lows are those at the station, a night going from noon to noon. This is advice from a forecast and a calculation; damage also depends on how the buds hardened, how long it stays cold and how wet they are. {{ crop?.note }} <template v-if="crop">{{ crop.stages.length ? 'Limits' : 'How it uses water is' }} from <a :href="crop.url" target="_blank" rel="noopener">{{ crop.source }}</a>.</template></p>
    <details class="hint"><summary>Where the forecast comes from</summary><p v-for="c in report.credits" :key="c.text"><a :href="c.url" target="_blank" rel="noopener">{{ c.text }}</a></p></details>
  </template>
</template>
