<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type BuildingFuel, type Tenancy } from '../api'
import { amount, carbon, dayName, kwh, money, saveCsv, signed } from '../building'
import { say } from '../dialogs'
import { percent } from '../widgets/format'
import EnergyDays from './EnergyDays.vue'
import PageHead from './PageHead.vue'
import TimePlot from './TimePlot.vue'

// What a tenant of a building sees: its own energy, and nobody else's.
const props = defineProps<{ tenancy: string; fuels: BuildingFuel[] }>()
const got = ref<Tenancy>()
const error = ref('')
let gone = false
async function load() {
  try {
    const x = await api.tenancy(props.tenancy)
    if (!gone) (got.value = x), (error.value = '')
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => props.tenancy, load, { immediate: true })
let turn = 0
const timer = setInterval(() => !document.hidden && (got.value?.pending || ++turn % 6 === 0) && load(), 10_000)
onUnmounted(() => ((gone = true), clearInterval(timer)))

const long: Intl.DateTimeFormatOptions = { year: 'numeric', month: 'long', day: 'numeric' }
const where = computed(() => {
  const t = got.value!
  return `${[t.building, t.place, t.area ? `${amount(t.area)} m²` : ''].filter(Boolean).join(', ')}. ${t.ends ? `${dayName(t.starts, long)} to ${dayName(t.ends, long)}` : `Since ${dayName(t.starts, long)}`}.`
})
const cash = (v?: number) => (v === undefined ? '' : money(v, got.value?.currency))
const whole = computed(() => got.value!.days.filter((d) => d.day < got.value!.today))
const last = computed(() => got.value!.last)
// Spans with a different number of days are compared by the day.
const before = computed(() => {
  const b = got.value!.before
  return b.days >= 7 && b.used > 0 && last.value.days ? (last.value.used / last.value.days / (b.used / b.days) - 1) * 100 : undefined
})
const usual = computed(() => (got.value!.change && got.value!.change.usual > 0 ? (got.value!.change.used / got.value!.change.usual - 1) * 100 : undefined))
const used = computed(() => props.fuels.filter((f) => got.value!.rates[f.id]))
const months = computed(() => [...got.value!.months].reverse())
const daysIn = (m: string) => new Date(Date.UTC(Number(m.slice(0, 4)), Number(m.slice(5)), 0)).getUTCDate()
const monthName = (m: string) => dayName(`${m}-01`, { year: 'numeric', month: 'long' })

// The usual power over a day, drawn on a day of no meaning.
const day = new Date(2026, 0, 15).getTime()
const HOUR = 36e5
const ticks = [0, 6, 12, 18, 24].map((h) => ({ t: day + h * HOUR, label: `${String(h).padStart(2, '0')}:00` }))
const shape = computed(() => got.value!.shape)
const top = computed(() => Math.max(...[...shape.value.open, ...shape.value.closed].map((v) => v ?? 0), 0.1) * 1.1)
type Scale = { x: (t: number) => number; y: (v: number) => number }
function steps(list: (number | null)[], s: Scale) {
  let path = ''
  list.forEach((v, h) => {
    if (v !== null) path += `${h && list[h - 1] !== null ? 'L' : 'M'}${s.x(day + h * HOUR).toFixed(1)} ${s.y(v).toFixed(1)}H${s.x(day + (h + 1) * HOUR).toFixed(1)}`
  })
  return path
}
const hour = ref<number | null>(null)
const point = (t: number) => (hour.value = Math.min(23, Math.max(0, Math.floor((t - day) / HOUR))))
const two = (h: number) => `${String(h).padStart(2, '0')}:00`
const kw = (v: number | null | undefined) => (v == null ? 'no readings' : `${amount(v)} kW`)
const has = (list: (number | null)[]) => list.some((v) => v !== null)

async function csv(by: 'day' | 'month') {
  try {
    saveCsv(await api.tenancyCsv(props.tenancy, by), `energy-by-${by}.csv`)
  } catch (e) {
    say((e as Error).message)
  }
}
</script>

<template>
  <PageHead :title="got?.name ?? 'Tenant'"><template v-if="got">{{ where }}</template></PageHead>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!got && !error" class="empty">Loading…</p>
  <template v-if="got">
    <p v-if="!got.watched" class="hint">This building is not watched at the moment, so nothing new is added.</p>
    <p v-else-if="got.pending" class="hint">The past is still being worked out, a week at a time.</p>
    <div v-if="last.days" class="field-facts build-facts">
      <div class="card"><small>Energy, {{ last.days }} days</small><strong>{{ last.cost === undefined ? kwh(last.used) : cash(last.cost) }}</strong><span>{{ last.cost === undefined ? '' : `${kwh(last.used)}. ` }}{{ last.perArea === undefined ? '' : `${amount(last.perArea * last.days)} kWh per m².` }}</span></div>
      <div v-if="before !== undefined" class="card"><small>Against the {{ got.span }} days before</small><strong>{{ signed(before) }}</strong><span>A day took {{ kwh(last.used / last.days) }}, and {{ kwh(got.before.used / got.before.days) }} before.</span></div>
      <div class="card"><small>While the building was closed</small><strong>{{ percent(last.off, last.used) }}</strong><span>{{ kwh(last.off) }}{{ last.offCost === undefined ? '' : `, ${cash(last.offCost)}` }}</span></div>
      <div v-if="got.change && usual !== undefined" class="card"><small>Against usual, {{ got.change.days }} days</small><strong :class="{ 'build-bad': got.change.clear && usual > 0, 'build-good': got.change.clear && usual < 0 }">{{ signed(usual) }}</strong><span>{{ got.change.clear ? `${kwh(Math.abs(got.change.used - got.change.usual))} ${usual > 0 ? 'more' : 'less'} than before in the same weather.` : 'No more than days differ by chance.' }}</span></div>
      <div v-if="last.carbon !== undefined" class="card"><small>Carbon, {{ last.days }} days</small><strong>{{ carbon(last.carbon) }}</strong><span>CO₂ equivalent</span></div>
    </div>

    <EnergyDays v-if="whole.length" :days="whole" :tz="got.tz" :fuels="fuels" :baseline="got.baseline" label="Energy used each day, while the building was open and while it was closed" @csv="csv('day')" />
    <p v-else class="empty">{{ got.meters ? 'No whole day with readings yet.' : 'There is no meter for this tenant yet.' }}</p>

    <template v-if="has(shape.open) || has(shape.closed)">
      <h2>Over the day</h2>
      <TimePlot :from="day" :to="day + 24 * HOUR" :max="top" unit="kW" :height="220" :ticks="ticks" :at="hour === null ? null : day + (hour + 0.5) * HOUR" label="Usual power in each hour of the day, on days when the building is open and on days when it is closed" @point="point" @leave="hour = null">
        <template #default="s">
          <path v-if="has(shape.closed)" :d="steps(shape.closed, s)" class="tenant-line" stroke="var(--build-off)" />
          <path v-if="has(shape.open)" :d="steps(shape.open, s)" class="tenant-line" stroke="var(--build-on)" />
        </template>
        <template #tip><template v-if="hour !== null">
          <div class="tip-time">{{ two(hour) }} to {{ two(hour + 1) }}</div>
          <div v-if="has(shape.open)">On open days {{ kw(shape.open[hour]) }}</div>
          <div v-if="has(shape.closed)">On closed days {{ kw(shape.closed[hour]) }}</div>
        </template></template>
      </TimePlot>
      <p class="road-legend"><span v-if="has(shape.open)"><i class="l tenant-open"></i> Days when the building is open</span><span v-if="has(shape.closed)"><i class="l tenant-closed"></i> Days when it is closed</span></p>
      <p class="hint">The mean of the last four weeks. What is left at night never rests: servers, fridges, or something that somebody forgot.</p>
    </template>

    <template v-if="months.length">
      <h2>By month</h2>
      <div>
        <table class="card">
          <thead><tr><th>Month</th><th v-for="f in used" :key="f.id" class="n">{{ f.name }}</th><th v-if="months.some((m) => m.cost !== undefined)" class="n">Cost</th><th v-if="months.some((m) => m.carbon !== undefined)" class="n opt">CO₂e</th></tr></thead>
          <tbody>
            <tr v-for="m in months" :key="m.month">
              <td>{{ monthName(m.month) }}<small v-if="m.days < m.of" class="sub">{{ m.of - m.days }} of {{ m.of }} days without readings are left out</small><small v-else-if="m === months[0]" class="sub">so far</small><small v-else-if="m.of < daysIn(m.month)" class="sub">{{ m.of }} days</small></td>
              <td v-for="f in used" :key="f.id" class="n">{{ kwh(m.fuels[f.id]?.used ?? 0) }}</td>
              <td v-if="months.some((x) => x.cost !== undefined)" class="n">{{ cash(m.cost) }}</td>
              <td v-if="months.some((x) => x.carbon !== undefined)" class="n opt">{{ m.carbon === undefined ? '' : carbon(m.carbon) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p><button type="button" class="link" @click="csv('month')">Download months as CSV</button></p>
    </template>
    <p class="hint">Costs are what these meters counted times the prices that the building entered. They are not a bill: fixed fees and a share of the lifts, the corridors and the shared heating are not in them. All days are those of the building ({{ got.tz }}).</p>
  </template>
</template>
