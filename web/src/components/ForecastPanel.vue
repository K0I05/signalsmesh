<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type RoadForecast, type RoadHour, type RoadReport, type RoadScore, type RoadSource } from '../api'
import { CONDITION, CONDITION_COLOR, FORECASTS, gripWord, outlook, slippery, upper, WHY } from '../road'
import { ago } from '../widgets/format'
import ForecastSetup from './ForecastSetup.vue'
import TimePlot from './TimePlot.vue'

// The road at a weather station in the next 24 hours: how cold it gets, what
// lies on it and how much grip that leaves, and how far to trust that.
const props = defineProps<{ device: string; canEdit?: boolean; bump?: number }>()
const report = ref<RoadReport>()
const error = ref('')
const editing = ref(false)
async function load() {
  try {
    report.value = await api.roadForecast(props.device)
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [props.device, props.bump], load, { immediate: true })

const picked = ref<RoadForecast['source']>()
const forecast = computed(() => {
  const all = report.value?.forecasts ?? []
  return all.find((f) => f.source === picked.value) ?? all.find((f) => f.source === report.value?.used) ?? all[0]
})
const auto = computed(() => !report.value?.setup?.weather)
const hours = computed(() => forecast.value?.hours ?? [])
const clock = (t: string | number) => new Date(t).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
const time = (t: string) => {
  const d = new Date(t)
  return d.toDateString() === new Date().toDateString() ? clock(t) : `${d.toLocaleDateString(undefined, { weekday: 'short' })} ${clock(t)}`
}
const words = computed(() => (hours.value.length ? outlook(hours.value, time) : undefined))

// ---- charts ----
const PAST = 6 * 3600_000
const start = computed(() => Date.parse(hours.value[0]?.time ?? ''))
const range = computed(() => ({ from: start.value - PAST, to: start.value + 24 * 3600_000 }))
const measured = computed(() => (report.value?.measured ?? []).filter((m) => Date.parse(m.time) >= range.value.from))
const scale = computed(() => {
  const all = [...hours.value.flatMap((h) => [...h.roadRange, h.air]), ...measured.value.flatMap((m) => [m.road, m.air]).filter((v) => v !== undefined), 0]
  return { min: Math.floor(Math.min(...all) - 1), max: Math.ceil(Math.max(...all) + 1) }
})
type XY = { x: (t: number) => number; y: (v: number) => number }
const line = (points: [number, number][], s: XY) => points.map(([t, v], i) => `${i ? 'L' : 'M'}${s.x(t).toFixed(1)} ${s.y(v).toFixed(1)}`).join('')
const ahead = (get: (h: RoadHour) => number, s: XY) => line(hours.value.map((h) => [Date.parse(h.time), get(h)]), s)
const band = (get: (h: RoadHour) => [number, number], s: XY) =>
  `${ahead((h) => get(h)[1], s)}${line([...hours.value].reverse().map((h) => [Date.parse(h.time), get(h)[0]]), s).replace('M', 'L')}Z`
function past(key: 'road' | 'air' | 'grip', s: XY) {
  // A gap of more than an hour is not drawn over.
  let last = 0
  return measured.value.filter((m) => m[key] !== undefined).map((m) => {
    const t = Date.parse(m.time)
    const cmd = t - last > 3600_000 ? 'M' : 'L'
    last = t
    return `${cmd}${s.x(t).toFixed(1)} ${s.y(m[key]!).toFixed(1)}`
  }).join('')
}
const hover = ref<number | null>(null)
const over = (t: number) => (hover.value = t)
const at = computed(() => {
  if (hover.value === null) return null
  if (hover.value < start.value) {
    const m = measured.value.reduce<(typeof measured.value)[number] | undefined>((a, b) => (!a || Math.abs(Date.parse(b.time) - hover.value!) < Math.abs(Date.parse(a.time) - hover.value!) ? b : a), undefined)
    return m ? { t: Date.parse(m.time), seen: m } : null
  }
  const h = hours.value[Math.min(24, Math.round((hover.value - start.value) / 3600_000))]
  return h ? { t: Date.parse(h.time), hour: h } : null
})
const used = computed(() => [...new Set(hours.value.map((h) => h.condition))])
const hasGrip = computed(() => measured.value.some((m) => m.grip !== undefined))

const all = ref(false)
const listed = computed(() => hours.value.filter((_, i) => i && (all.value || i % 3 === 0)))
const num = (v: number, d = 1) => v.toFixed(d).replace(/^-(0(\.0+)?)$/, '$1')

// ---- how it did ----
const LEADS = [6, 12, 24]
const compared = computed(() => {
  const all = report.value?.scores ?? []
  return (Object.keys(FORECASTS) as RoadSource[]).map((source) => {
    const of = (lead: number) => all.find((s) => s.source === source && s.lead === lead)
    return { source, off: LEADS.map((l) => of(l)?.off), air: of(12)?.airOff, half: of(12) }
  }).filter((x) => x.off.some((v) => v !== undefined))
})
const least = computed(() => LEADS.map((_, i) => Math.min(...compared.value.map((x) => x.off[i] ?? Infinity))))
const scores = computed(() => (report.value?.scores ?? []).filter((s) => s.source === forecast.value?.source))
const share = (a: number, n: number) => (n ? `${a} of ${n}` : '–')
const warm = (s: RoadScore) => (Math.abs(s.warm) < 0.3 ? '' : s.warm > 0 ? 'too warm' : 'too cold')
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="report && !report.enabled">
    <h3>Know when the road freezes before it does</h3>
    <p>The server can work out every hour how cold this road gets in the next 24 hours, what lies on it, and how much grip that leaves. It needs a road sensor and the air temperature and humidity from this station, and the station's position.</p>
    <p v-if="report.problem" class="error">{{ report.problem }}</p>
    <button v-if="canEdit" type="button" @click="editing = true">Set up the road forecast</button>
    <p v-else class="hint">An editor of its workspace can switch it on.</p>
  </template>

  <template v-else-if="report">
    <p v-if="report.problem" class="error" role="status">There is no new forecast: {{ report.problem }}.</p>
    <p v-else-if="!forecast" class="hint">The first forecast comes within a few minutes.</p>
    <template v-if="forecast && words">
      <div class="road-outlook" :class="words.level">
        <strong>{{ words.title }}</strong>
        <span>{{ words.text }}</span>
        <span v-if="words.salt">{{ words.salt }}</span>
      </div>
      <div class="section-head road-source">
        <span class="hint">Made {{ ago(forecast.madeAt) }}, for the next 24 hours{{ forecast.place ? `, with the forecast of ${forecast.place}` : '' }}</span>
        <label v-if="report.forecasts.length > 1" class="road-pick">Weather from
          <select :value="forecast.source" @change="picked = ($event.target as HTMLSelectElement).value as RoadSource">
            <option v-for="f in report.forecasts" :key="f.source" :value="f.source">{{ FORECASTS[f.source] }}{{ f.source === report.used ? ' (in use)' : '' }}</option>
          </select>
        </label>
      </div>
      <p v-if="report.used && forecast.source !== report.used" class="hint">Alarms go by the forecast with weather from {{ FORECASTS[report.used] }}, not by this one.</p>
      <p v-if="report.weatherProblem && report.used" class="hint">{{ report.used === 'station' ? 'This station alone is used, which is much less sure after about 6 hours' : `${FORECASTS[report.used]} is used instead` }}. {{ upper(report.weatherProblem) }}.</p>

      <h3>Road temperature</h3>
      <TimePlot v-bind="range" :min="scale.min" :max="scale.max" unit="°C" :height="230" :at="at?.t ?? null" label="Road temperature, measured and forecast" @point="over" @leave="hover = null">
        <template #default="s">
          <path :d="band((h) => h.roadRange, s)" class="road-band" />
          <line class="road-zero" :x2="s.w" :y1="s.y(0)" :y2="s.y(0)" />
          <path :d="past('air', s) + ahead((h) => h.air, s)" class="road-air" />
          <path :d="past('road', s)" class="road-seen" />
          <path :d="ahead((h) => h.road, s)" class="road-ahead" />
          <line class="road-now" :x1="s.x(start)" :x2="s.x(start)" :y2="s.h" />
          <rect v-for="h in hours.slice(1)" :key="h.time" :x="s.x(Date.parse(h.time) - 3600_000)" :width="Math.max(0, s.x(Date.parse(h.time)) - s.x(Date.parse(h.time) - 3600_000) - 1)" :y="s.h - 7" height="7" :fill="CONDITION_COLOR[h.condition]" />
        </template>
        <template #tip>
          <template v-if="at?.hour">
            <div class="tip-time">{{ time(at.hour.time) }}</div>
            <div>Road {{ num(at.hour.road) }} °C, likely {{ num(at.hour.roadRange[0]) }} to {{ num(at.hour.roadRange[1]) }}</div>
            <div>Air {{ num(at.hour.air) }} °C, dew point {{ num(at.hour.dew) }} °C</div>
            <div>{{ CONDITION[at.hour.condition] }}, chance of ice {{ Math.round(at.hour.ice * 100) }} %</div>
            <div v-if="at.hour.unsalted">{{ upper(CONDITION[at.hour.unsalted]!) }} without salt</div>
          </template>
          <template v-else-if="at?.seen">
            <div class="tip-time">{{ time(at.seen.time) }}, measured</div>
            <div v-if="at.seen.road !== undefined">Road {{ num(at.seen.road) }} °C</div>
            <div v-if="at.seen.condition">{{ CONDITION[at.seen.condition] }}</div>
          </template>
        </template>
      </TimePlot>
      <p class="road-key">
        <span><i class="l seen"></i> Road, measured</span><span><i class="l ahead"></i> Road, forecast</span><span><i class="b"></i> Likely range</span><span><i class="l air"></i> Air</span>
        <span v-for="c in used" :key="c"><i class="b" :style="{ background: CONDITION_COLOR[c], opacity: 1 }"></i> {{ CONDITION[c] }}</span>
      </p>

      <h3>Grip</h3>
      <TimePlot v-bind="range" :max="1" :height="150" :at="at?.t ?? null" label="Grip, measured and forecast" @point="over" @leave="hover = null">
        <template #default="s">
          <path :d="band((h) => h.gripRange, s)" class="road-band" />
          <path :d="past('grip', s)" class="road-seen" />
          <path :d="ahead((h) => h.grip, s)" class="road-ahead" />
          <line class="road-now" :x1="s.x(start)" :x2="s.x(start)" :y2="s.h" />
        </template>
        <template #tip>
          <template v-if="at?.hour">
            <div class="tip-time">{{ time(at.hour.time) }}</div>
            <div>Grip {{ num(at.hour.grip, 2) }}, {{ gripWord(at.hour.grip) }}; likely {{ num(at.hour.gripRange[0], 2) }} to {{ num(at.hour.gripRange[1], 2) }}</div>
          </template>
          <template v-else-if="at?.seen">
            <div class="tip-time">{{ time(at.seen.time) }}</div>
            <div>{{ at.seen.grip === undefined ? 'Grip not measured' : `Grip ${num(at.seen.grip, 2)}, measured` }}</div>
          </template>
        </template>
      </TimePlot>
      <p class="hint">About 0.8 is a dry road and 0.1 is wet ice. {{ forecast.measured
        ? 'The forecast starts from what the grip sensor measures.'
        : hasGrip ? 'The grip sensor gave no value for this hour, so this is an estimate from what lies on the road.' : 'No sensor here measures grip, so this is an estimate from what lies on the road and how cold it is.' }}</p>

      <h3>Hour by hour</h3>
      <table class="road-hours">
        <thead><tr><th>Time</th><th class="n">Road</th><th class="n">Air</th><th>On the road</th><th class="n">Grip</th><th class="n">Chance of ice</th></tr></thead>
        <tbody>
          <tr v-for="h in listed" :key="h.time">
            <td class="nowrap">{{ time(h.time) }}</td>
            <td class="n">{{ num(h.road) }} °C</td>
            <td class="n">{{ num(h.air) }} °C</td>
            <td><strong v-if="slippery(h.condition)">{{ CONDITION[h.condition] }}</strong><template v-else>{{ CONDITION[h.condition] }}</template><div v-if="h.reason" class="hint">{{ WHY[h.reason] }}</div><div v-if="h.unsalted" class="hint">{{ CONDITION[h.unsalted] }} without salt</div></td>
            <td class="n">{{ num(h.grip, 2) }}<div class="hint">{{ gripWord(h.grip) }}</div></td>
            <td class="n">{{ Math.round(h.ice * 100) }} %</td>
          </tr>
        </tbody>
      </table>
      <p><button type="button" class="link" @click="all = !all">{{ all ? 'Show every third hour' : 'Show every hour' }}</button></p>

      <template v-if="compared.length > 1">
        <h3>Which weather did best here</h3>
        <table>
          <thead><tr><th>Weather from</th><th v-for="l in LEADS" :key="l" class="n">Road off by, {{ l }} h</th><th class="n">Air off by, 12 h</th><th class="n">Freezing foreseen, 12 h</th></tr></thead>
          <tbody>
            <tr v-for="x in compared" :key="x.source">
              <td>{{ FORECASTS[x.source] }} <span v-if="x.source === report.used" class="pill">in use</span></td>
              <td v-for="(v, i) in x.off" :key="i" class="n"><strong v-if="v !== undefined && v === least[i]">{{ num(v) }} °C</strong><template v-else>{{ v === undefined ? '–' : `${num(v)} °C` }}</template></td>
              <td class="n">{{ x.air === undefined ? '–' : `${num(x.air)} °C` }}</td>
              <td class="n">{{ x.half ? share(x.half.coldHit, x.half.coldHit + x.half.coldMiss) : '–' }}</td>
            </tr>
          </tbody>
        </table>
        <p class="hint">{{ auto ? 'The one that did best is used. It changes when another was at least 5 % better on 5 or more days that both have.' : 'The settings say which one is used.' }} Averages over the last {{ report.scoreDays }} days.</p>
      </template>

      <h3>How well it did here</h3>
      <template v-if="scores.length">
        <table>
          <thead><tr><th>Ahead</th><th class="n">Road off by</th><th class="n">If it had stayed the same</th><th class="n">Within the range</th><th class="n">Freezing foreseen</th><th class="n">False warnings</th><th v-if="scores.some((s) => s.gripN)" class="n">Grip off by</th></tr></thead>
          <tbody>
            <tr v-for="s in scores" :key="s.lead">
              <td class="nowrap">{{ s.lead }} h</td>
              <td class="n">{{ num(s.off) }} °C<div v-if="warm(s)" class="hint">{{ warm(s) }}</div></td>
              <td class="n">{{ num(s.stayOff) }} °C</td>
              <td class="n">{{ Math.round(s.within * 100) }} %</td>
              <td class="n">{{ share(s.coldHit, s.coldHit + s.coldMiss) }}</td>
              <td class="n">{{ s.coldFalse }}</td>
              <td v-if="scores.some((x) => x.gripN)" class="n">{{ s.gripOff === undefined ? '–' : num(s.gripOff, 2) }}</td>
            </tr>
          </tbody>
        </table>
        <p class="hint">Each forecast of the last {{ report.scoreDays }} days against what the station measured when its time came. Freezing means a road at 0 °C or below.</p>
      </template>
      <p v-else class="hint">Every forecast is compared with what the station measures when its time comes. The first result is there after an hour.</p>
    </template>
    <p class="hint">
      This is guidance for people who decide. It never changes a sign on its own.
      <template v-for="c in report.credits" :key="c?.url"><template v-if="c"><br /><a :href="c.url" target="_blank" rel="noopener">{{ c.text }}</a>.</template></template>
    </p>
    <button v-if="canEdit" type="button" class="secondary small" @click="editing = true">Forecast settings</button>
  </template>
  <p v-else-if="!error" class="hint">Loading…</p>

  <ForecastSetup v-if="editing" :device="device" :setup="report?.setup" @close="editing = false" @saved="(editing = false), load()" />
</template>

<style scoped>
.road-outlook { display: flex; flex-direction: column; gap: 4px; padding: 12px 14px; border-radius: 8px; margin: 4px 0 12px; border: 1px solid var(--line); background: var(--raised); }
.road-outlook strong { font-size: 17px; }
.road-outlook.bad { background: var(--bad-bg); color: var(--bad-text); border-color: var(--bad-line); }
.road-outlook.warn { background: var(--warn-bg); color: var(--warn-text); border-color: var(--warn-line); }
.road-source { flex-wrap: wrap; }
.road-pick { display: flex; align-items: center; gap: 8px; font-size: 14px; }
.road-band { fill: #257de0; opacity: 0.18; }
.road-seen { fill: none; stroke: var(--strong); stroke-width: 2; }
.road-ahead { fill: none; stroke: #257de0; stroke-width: 2.5; }
.road-air { fill: none; stroke: #f47230; stroke-width: 1.5; stroke-dasharray: 4 3; }
.road-now { stroke: var(--muted); stroke-dasharray: 2 3; }
.road-zero { stroke: var(--axis); }
.road-key { display: flex; flex-wrap: wrap; gap: 4px 14px; font-size: 13px; color: var(--text-2); margin: 4px 0 0; }
.road-key i { display: inline-block; width: 16px; vertical-align: middle; margin-right: 4px; }
.road-key .l { height: 0; border-top: 2.5px solid #257de0; }
.road-key .l.seen { border-color: var(--strong); }
.road-key .l.air { border-top: 2px dashed #f47230; }
.road-key .b { height: 10px; background: #257de0; opacity: 0.25; border-radius: 2px; }
.road-hours td { vertical-align: top; }
td.n { white-space: nowrap; }
</style>
