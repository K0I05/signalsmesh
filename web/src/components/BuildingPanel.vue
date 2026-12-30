<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type BuildingDayUse, type BuildingEquipment, type BuildingOptions, type BuildingReport } from '../api'
import { against, amount, carbon, clock, DAYS, dayName, finds, KIND, kwh, moment, money, openWeek, says, signed, startOf, verdict } from '../building'
import { say } from '../dialogs'
import { stop } from '../road'
import { lasted, percent } from '../widgets/format'
import BuildingFloors from './BuildingFloors.vue'
import TimePlot from './TimePlot.vue'

// One building: what runs although it is closed, and its energy.
const props = defineProps<{ building: string; options: BuildingOptions; bump: number }>()
const report = ref<BuildingReport>()
const error = ref('')
let gone = false
async function load() {
  try {
    const got = await api.building(props.building)
    if (!gone) (report.value = got), (error.value = '')
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => props.bump, load, { immediate: true })
let turn = 0
// More often while its past is being worked out.
const timer = setInterval(() => !document.hidden && (report.value?.pending || ++turn % 6 === 0) && load(), 10_000)
onUnmounted(() => ((gone = true), clearInterval(timer)))

const setup = computed(() => report.value?.setup)
const tz = computed(() => setup.value?.tz ?? 'UTC')
const cash = (v?: number) => (v === undefined ? '' : money(v, setup.value?.currency))
const now = computed(() => says(report.value!))
const head = computed(() => verdict(report.value!))
const change = computed(() => against(report.value!))
const last = computed(() => report.value!.last)
const open = computed(() => (setup.value ? openWeek(setup.value) : []))

// The week of a piece of equipment: which share of each hour it runs, in the
// colour of waste where that is while the building is closed.
const HOURS = Array.from({ length: 24 }, (_, h) => h)
function cell(e: BuildingEquipment, d: number, h: number) {
  const c = e.week[d]?.[h]
  const at = `${DAYS[d]} ${String(h).padStart(2, '0')}:00`
  if (!c) return { style: {}, none: true, title: `${at}: no readings` }
  const waste = c.off > c.ran / 2 // not one holiday in four weeks
  const share = waste ? c.off : c.ran
  return { none: false, title: `${at}: runs ${percent(c.ran, 1)} of the time${waste ? `, ${percent(c.off, 1)} while closed` : ''}`,
    style: share > 0.02 ? { background: `color-mix(in oklab, var(${waste ? '--build-off' : '--build-on'}) ${Math.round(25 + 75 * share)}%, var(--track))` } : {} }
}

// Energy per day.
const spans = [{ n: 35, name: '5 weeks' }, { n: 92, name: '3 months' }, { n: 400, name: 'All' }]
const back = ref(35)
interface Bar { d: BuildingDayUse; t: number; end: number; used: number; off: number }
const bars = computed<Bar[]>(() => {
  const r = report.value!
  return r.days.filter((d) => d.day < r.today).slice(-back.value).map((d) => {
    const all = Object.values(d.fuels ?? {})
    const t = startOf(d.day, tz.value)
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
const fuelName = (id: string) => props.options.fuels.find((f) => f.id === id)?.name ?? id

async function csv() {
  try {
    const url = URL.createObjectURL(new Blob(['\ufeff', await api.buildingDaysCsv(props.building)], { type: 'text/csv;charset=utf-8' }))
    Object.assign(document.createElement('a'), { href: url, download: 'building-days.csv' }).click()
    setTimeout(() => URL.revokeObjectURL(url), 10000)
  } catch (e) {
    say((e as Error).message)
  }
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!report && !error" class="empty">Loading…</p>
  <template v-if="report">
    <div class="road-outlook" :class="head.level"><strong>{{ head.title }}</strong><span>{{ head.text }}</span></div>
    <p v-if="report.problem" class="hint">{{ stop(report.problem) }}</p>
    <p v-if="report.pending && setup?.enabled && head.level" class="hint">Its past is still being worked out, a week at a time.</p>

    <div v-if="setup?.enabled" class="field-facts build-facts">
      <div class="card"><small>Now</small><strong :class="{ 'build-bad': report.running.length }">{{ report.open ? 'Open' : 'Closed' }}</strong><span>{{ report.running.length ? `${now.title.replace('Closed, but e', 'E')}: ${now.text}` : now.text }}</span></div>
      <template v-if="last.days">
        <div class="card"><small>Energy, {{ last.days }} days</small><strong>{{ last.cost === undefined ? kwh(last.used) : cash(last.cost) }}</strong><span>{{ last.cost === undefined ? '' : `${kwh(last.used)}. ` }}{{ last.perArea === undefined ? 'Without the floor area it cannot be compared.' : `${amount(last.perArea * last.days)} kWh per m².` }}</span></div>
        <div class="card"><small>While closed, {{ last.days }} days</small><strong>{{ last.offCost === undefined ? kwh(last.off) : cash(last.offCost) }}</strong><span>{{ percent(last.off, last.used) }} of the energy. {{ setup.equipment?.length ? `${last.lostCost === undefined ? kwh(last.lost) : cash(last.lostCost)} of it by equipment that should rest.` : '' }}</span></div>
        <div v-if="report.change && change !== undefined" class="card"><small>Against usual, {{ report.change.days }} days</small><strong :class="{ 'build-bad': report.change.clear && change > 0, 'build-good': report.change.clear && change < 0 }">{{ signed(change) }}</strong><span>{{ report.change.clear ? `${kwh(Math.abs(report.change.used - report.change.usual))} ${change > 0 ? 'more' : 'less'} than before in the same weather.` : 'No more than days differ by chance.' }}</span></div>
        <div v-if="last.carbon !== undefined" class="card"><small>Carbon, {{ last.days }} days</small><strong>{{ carbon(last.carbon) }}</strong><span>CO₂ equivalent</span></div>
      </template>
    </div>

    <BuildingFloors v-if="setup" :building="building" :tz="tz" />

    <template v-if="report.equipment.length">
      <h2>When its equipment runs</h2>
      <p class="road-legend build-legend"><span><i class="b full" style="background: var(--build-on)"></i> Runs</span><span><i class="b full" style="background: var(--build-off)"></i> Runs while closed</span><span><i class="b full" style="background: var(--track)"></i> Stands still</span><span><i class="open"></i> Open</span></p>
      <section v-for="e in report.equipment" :key="`${e.device} ${e.stream}`" class="card build-item">
        <div class="build-says">
          <h3><RouterLink :to="`/devices/${e.device}`">{{ e.name || 'A device that is gone' }}</RouterLink> <small>{{ KIND[e.kind] ?? e.kind }}</small></h3>
          <p v-for="f in e.findings" :key="f.kind" class="build-find"><i class="stretch-dot bad"></i><span>{{ finds(f, setup!) }}</span></p>
          <p v-if="!e.findings.length" class="build-find"><i class="stretch-dot" :class="{ good: e.week.some((d) => d.some((c) => c)) }"></i><span>{{ e.week.some((d) => d.some((c) => c)) ? (e.hours >= 0.5 ? 'It ran while closed now and then, but not again and again.' : 'It keeps to the opening hours.') : report.pending ? 'Its past is being worked out.' : 'There are no readings of it in the last four weeks.' }}</span></p>
          <p v-if="e.findings.length && e.since">{{ e.sinceFirst ? 'It does so for as long as there are readings of it.' : `It does so since ${dayName(e.since, { weekday: 'long', month: 'long', day: 'numeric' })}.` }}</p>
          <p v-if="e.hours >= 0.5">In four weeks: {{ amount(e.hours) }} hours while closed{{ e.lost ? `, ${kwh(e.lost)}` : '' }}{{ e.lostCost ? `, ${cash(e.lostCost)}` : '' }}.</p>
          <details v-if="e.episodes.length"><summary>When that was</summary>
            <ul><li v-for="x in e.episodes" :key="x.start">{{ moment(x.start, tz) }} to {{ moment(x.end, tz) }}, {{ lasted(x.hours * 3600) }}{{ x.kwh ? `, ${kwh(x.kwh)}` : '' }}</li></ul>
          </details>
        </div>
        <div class="build-week" role="img" :aria-label="`The usual week of ${e.name}, from the last four weeks`">
          <template v-for="(d, i) in DAYS" :key="d">
            <small>{{ d.slice(0, 3) }}</small>
            <i v-for="h in HOURS" :key="h" :class="{ none: cell(e, i, h).none, open: open[i]?.[h] }" :style="cell(e, i, h).style" :title="cell(e, i, h).title"></i>
          </template>
          <small></small><small v-for="h in [0, 6, 12, 18]" :key="h" class="hour">{{ String(h).padStart(2, '0') }}:00</small>
        </div>
      </section>
    </template>

    <template v-if="bars.length">
      <div class="section-head"><h2>Energy per day</h2>
        <span class="segmented"><button v-for="s in spans" :key="s.n" type="button" :aria-pressed="back === s.n" @click="back = s.n">{{ s.name }}</button></span></div>
      <TimePlot :from="bars[0]!.t" :to="bars.at(-1)!.end" :max="top" unit="kWh" :height="250" :at="at ? (at.t + at.end) / 2 : null" label="Energy that the building used each day, while open and while closed, with what is usual in that weather" @point="(t) => (hover = t)" @leave="hover = null">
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
      <p class="road-legend"><span><i class="b full" style="background: var(--build-on)"></i> While open</span><span><i class="b full" style="background: var(--build-off)"></i> While closed</span><span v-if="report.baseline"><i class="l build-line"></i> Usual</span></p>
      <p v-if="report.baseline" class="hint">Usual is learned from {{ report.baseline.days }} days before the last four weeks: {{ kwh(report.baseline.closed) }} on a mild day when it is closed, {{ report.baseline.open ? `${kwh(Math.abs(report.baseline.open))} ${report.baseline.open > 0 ? 'more' : 'less'} when it is open, ` : '' }}and {{ kwh(report.baseline.heat) }} more for each degree below 18 °C outside. It explains {{ percent(report.baseline.fit, 1) }} of the differences between days.</p>
      <p v-else class="hint">What is usual shows once there are 40 days with readings before the last four weeks, and a temperature outside.</p>
      <p><button type="button" class="link" @click="csv">Download all days as CSV</button></p>
    </template>
    <p v-else-if="setup?.enabled" class="empty">{{ setup.meters?.length ? report.pending ? 'The days are being worked out.' : 'No day with readings of its meters yet.' : 'Add its meters in the settings to see its energy.' }}</p>

    <template v-if="setup?.enabled">
      <h2>Special days ahead</h2>
      <ul v-if="report.coming.length" class="build-coming"><li v-for="c in report.coming" :key="c.day"><strong>{{ dayName(c.day) }}</strong> {{ c.why || 'Exception' }}: {{ c.open?.length ? c.open.map((o) => `open ${clock(o.start, tz)} to ${clock(o.end, tz)}`).join(', ') : 'closed' }}</li></ul>
      <p v-else class="hint">None in the next 60 days. Holidays and other days are part of the settings.</p>
      <p class="hint">Equipment may run from {{ setup.before }} minutes before the building opens until {{ setup.after }} minutes after it closes.<template v-if="setup.heatTo !== undefined"> Heating may keep it at {{ setup.heatTo }} °C at any time.</template><template v-if="setup.coolTo !== undefined"> Cooling may keep it at {{ setup.coolTo }} °C at any time.</template> Costs are what was used times your prices, without fees that do not depend on use. All times are those of the building ({{ tz }}).</p>
    </template>
  </template>
</template>
