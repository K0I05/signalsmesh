<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type FieldReport, type WaterDay } from '../api'
import { confirm, say } from '../dialogs'
import { dayName, localDay, long, mm, needs, openOrder, ORDER } from '../farm'
import { dayTime, stop } from '../road'
import Modal from './Modal.vue'
import TimePlot from './TimePlot.vue'
import WaterOrder from './WaterOrder.vue'

// The water in the soil of a field: how much is left, when to water, and the
// orders to do so.
const props = defineProps<{ report: FieldReport }>()
const emit = defineEmits<{ changed: [] }>()
const soil = computed(() => props.report.soil!)
const setup = computed(() => props.report.setup!.water!)
const head = computed(() => (soil.value.advice ? needs(soil.value.advice, setup.value) : undefined))
const order = computed(() => soil.value.waterings.find(openOrder))
const past = computed(() => soil.value.waterings.filter((w) => !openOrder(w)))
const today = computed(() => soil.value.days.find((d) => d.day === props.report.day))
const error = ref('')
const ordering = ref(false)

async function halt() {
  const w = order.value!
  const runs = w.status !== 'planned'
  if (!(await confirm(runs ? 'Stop the water now?' : 'Call this order off?', { text: runs ? 'The valve is told to close. What the field got so far counts.' : 'Nothing has been sent to the valve yet.', action: runs ? 'Stop the water' : 'Call it off', danger: runs }))) return
  try {
    await api.stopWatering(props.report.id, w.id)
    say(runs ? 'The valve is told to close.' : 'The order is called off.')
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  }
}

// ---- chart: what is left within reach of the roots ----
const DAY = 86400_000
const time = (day: string, h = 0) => new Date(`${day}T00:00`).getTime() + h * 3600_000
const span = ref(30)
const days = computed(() => {
  const i = soil.value.days.findIndex((d) => d.ahead)
  const n = i < 0 ? soil.value.days.length : i
  return soil.value.days.slice(span.value ? Math.max(0, n - span.value) : 0)
})
const range = computed(() => ({ from: time(days.value[0]!.day), to: time(days.value.at(-1)!.day) + DAY }))
const top = computed(() => Math.ceil(Math.max(...days.value.map((d) => Math.max(d.holds, d.rain, d.water))) * 1.05))
type XY = { x: (t: number) => number; y: (v: number) => number; h: number; w: number }
const line = (list: WaterDay[], v: (d: WaterDay) => number, s: XY) => list.map((d, i) => `${i ? 'L' : 'M'}${s.x(time(d.day, 24)).toFixed(1)} ${s.y(v(d)).toFixed(1)}`).join('')
const left = (d: WaterDay) => d.holds - d.short
const seen = computed(() => days.value.filter((d) => d.day < props.report.day))
const ahead = computed(() => days.value.filter((d) => d.day >= (seen.value.at(-1)?.day ?? '')))
const wide = (s: XY) => Math.max(2, Math.min(14, (s.x(DAY) - s.x(0)) * 0.36))
const hover = ref<number | null>(null)
const at = computed(() => (hover.value === null ? undefined : days.value.reduce((a, b) => (Math.abs(time(b.day, 12) - hover.value!) < Math.abs(time(a.day, 12) - hover.value!) ? b : a))))
const FROM = { station: 'weather of the station', forecast: 'weather of the forecast', guess: 'no weather, so a guess' }

// ---- probe ----
const probe = computed(() => days.value.filter((d) => d.probe && d.day <= props.report.day).at(-1))
const apart = computed(() => (probe.value ? probe.value.soil! - probe.value.short : 0))
async function setTo(short: number, day: string, words: string) {
  if (!(await confirm(words, { text: 'The count goes on from there. Days before it are no longer shown.', action: 'Count from there' }))) return
  try {
    await api.putAttributes(props.report.id, 'server', { field: { ...props.report.setup!, water: { ...setup.value, full: day, short: Math.round(short * 10) / 10 || undefined } } })
    say('Saved. The count follows within a minute.')
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  }
}

// ---- by hand ----
const hand = ref<{ day: string; rain: number | ''; water: number | '' } | null>(null)
const given = (day: string) => past.value.filter((w) => w.got && localDay(new Date(w.beganAt ?? w.startsAt)) === day).reduce((a, w) => a + w.got!, 0)
function enter(d?: WaterDay) {
  const day = d ?? today.value!
  const extra = Math.round((day.water - given(day.day)) * 10) / 10
  hand.value = { day: day.day, rain: day.byHand ? day.rain : '', water: extra > 0 ? extra : '' }
}
async function keep() {
  try {
    const { day, rain, water } = hand.value!
    await api.setWaterDay(props.report.id, day, { rain: rain === '' ? undefined : rain, water: water === '' ? undefined : water })
    hand.value = null
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  }
}
const all = ref(false)
const table = computed(() => soil.value.days.filter((d) => d.day <= props.report.day).reverse().slice(0, all.value ? undefined : 7))
async function csv() {
  try {
    const url = URL.createObjectURL(new Blob(['\ufeff', await api.waterCsv(props.report.id)], { type: 'text/csv;charset=utf-8' }))
    Object.assign(document.createElement('a'), { href: url, download: 'field-water.csv' }).click()
    setTimeout(() => URL.revokeObjectURL(url), 10000)
  } catch (e) {
    say((e as Error).message)
  }
}
</script>

<template>
  <section class="field-water" aria-label="Water in the soil">
    <h2>Water in the soil</h2>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <p v-if="soil.problem" class="hint">{{ stop(soil.problem[0]!.toUpperCase() + soil.problem.slice(1)) }}</p>
    <div v-if="order" class="road-outlook field-head">
      <strong>{{ order.stoppedBy ? 'The valve is told to close' : order.status === 'running' ? 'The water is on' : ORDER[order.status] }}: {{ mm(order.mm) }}</strong>
      <span v-if="order.status === 'planned'">It starts {{ dayTime(order.startsAt) }} and takes {{ long(order.seconds / 60) }}{{ setup.pump ? ', after other fields on the same pump' : '' }}. Ordered by {{ order.createdBy }}.</span>
      <span v-else-if="order.status === 'sent'">{{ soil.valve?.name ?? 'The valve' }} has yet to answer. Ordered by {{ order.createdBy }}.</span>
      <span v-else-if="order.stoppedBy">{{ order.stoppedBy }} stopped it. Ordered by {{ order.createdBy }}.</span>
      <span v-else>It ends about {{ stop(dayTime(new Date(order.beganAt!).getTime() + order.seconds * 1000)) }} {{ soil.valve?.name ?? 'The valve' }} closes by itself. Ordered by {{ order.createdBy }}.</span>
      <span v-if="order.note">{{ order.note }}</span>
      <span v-if="!order.stoppedBy && (soil.canWater || (report.canEdit && order.status === 'planned'))"><button type="button" class="secondary" @click="halt">{{ order.status === 'planned' ? 'Call it off' : 'Stop the water' }}</button></span>
    </div>
    <div v-if="head" class="road-outlook field-head" :class="head.level">
      <strong>{{ head.title }}</strong><span>{{ order ? 'With that order: ' : '' }}{{ head.text }}</span>
      <span v-if="soil.canWater && !order"><button type="button" :class="{ secondary: soil.advice!.need < 2 }" @click="ordering = true">Order water</button></span>
    </div>

    <template v-if="days.length">
      <TimePlot v-bind="range" :max="top" unit="mm" :height="240" :at="at ? time(at.day, 24) : null" label="Water left within reach of the roots, with rain and watering" @point="(t) => (hover = t)" @leave="hover = null">
        <template #default="s">
          <rect v-for="d in days" :key="d.day" class="water-rain" :class="{ ahead: d.ahead }" :x="s.x(time(d.day, 12)) - wide(s)" :width="wide(s)" :y="s.y(d.rain)" :height="Math.max(0, s.h - s.y(d.rain))" />
          <rect v-for="d in days" :key="`w${d.day}`" class="water-given" :class="{ ahead: d.ahead }" :x="s.x(time(d.day, 12))" :width="wide(s)" :y="s.y(d.water)" :height="Math.max(0, s.h - s.y(d.water))" />
          <path :d="line(days, (d) => d.holds, s)" class="water-full" />
          <path :d="line(days, (d) => d.holds - d.limit, s)" class="field-limit water-limit" />
          <path :d="line(ahead, left, s)" class="water-ahead" />
          <path :d="line(seen, left, s)" class="water-seen" />
          <circle v-for="d in days.filter((d) => d.probe)" :key="`p${d.day}`" class="water-probe" r="3" :cx="s.x(Math.min(time(d.day, 24), Date.now()))" :cy="s.y(d.holds - d.soil!)" />
          <line class="road-now" :x1="s.x(Date.now())" :x2="s.x(Date.now())" :y2="s.h" />
        </template>
        <template #tip>
          <template v-if="at">
            <div class="tip-time">{{ dayName(at.day) }}{{ at.ahead ? ', expected' : '' }}</div>
            <div>{{ mm(left(at)) }} left in the evening, {{ mm(at.short) }} missing</div>
            <div>The crop used {{ mm(at.used) }}{{ at.ks < 0.995 ? ', less than it wanted' : '' }}</div>
            <div v-if="at.rain">Rain {{ mm(at.rain) }}{{ at.byHand ? ', by hand' : '' }}</div>
            <div v-if="at.water">Watered {{ mm(at.water) }}</div>
            <div v-if="at.drained >= 0.05">{{ mm(at.drained) }} drained away</div>
            <div v-if="at.probe">Probe: {{ mm(at.soil!) }} missing</div>
          </template>
        </template>
      </TimePlot>
      <p class="road-legend"><span><i class="l water-seen"></i> Left for the roots</span><span><i class="l water-ahead"></i> Expected</span><span><i class="l water-limit"></i> Below this the crop suffers</span><span><i class="b water-rain"></i> Rain</span><span><i class="b water-given"></i> Watered</span><span v-if="days.some((d) => d.probe)"><i class="water-dot"></i> By the probe</span>
        <span v-if="soil.days.length > 39"><button type="button" class="link" @click="span = span ? 0 : 30">{{ span ? 'Show the whole season' : 'Show the last month' }}</button></span></p>
      <p v-if="today" class="hint">The roots reach {{ Math.round(today.root * 100) }} cm deep, where the soil holds {{ mm(today.holds) }} for them. Today the crop uses {{ mm(today.used) }}: {{ mm(today.eto) }} evaporate from a lawn, and it uses {{ today.kc.toFixed(2) }} times that at this age.</p>
      <p v-if="probe" class="hint">{{ soil.probe?.name ?? 'The probe' }} says that {{ mm(probe.soil!) }} are missing{{ probe.day === report.day ? '' : ` (${dayName(probe.day)})` }}, and the count {{ mm(probe.short) }}.
        <template v-if="Math.abs(apart) > Math.max(5, probe.holds * 0.15)"><strong>They are {{ mm(Math.abs(apart)) }} apart.</strong> A probe sees one spot. Dig a small hole near it to see who is right. <button v-if="report.canEdit" type="button" class="link" @click="setTo(probe.soil!, report.day, 'Count from what the probe says?')">Count from the probe</button></template></p>
      <p v-if="report.canEdit"><button type="button" class="link" @click="enter()">Enter rain or water by hand</button> · <button type="button" class="link" @click="setTo(0, report.day, 'Is the soil full this morning?')">The soil is full today</button></p>
    </template>

    <template v-if="past.length">
      <h3>Watering</h3>
      <table class="card"><thead><tr><th>When</th><th class="n">Ordered</th><th class="n">Given</th><th>How it went</th></tr></thead>
        <tbody><tr v-for="w in past.slice(0, 5)" :key="w.id"><td>{{ dayTime(w.beganAt ?? w.startsAt) }}<small class="sub">{{ w.createdBy }}</small></td><td class="n">{{ mm(w.mm) }}</td><td class="n">{{ w.got === undefined ? '' : mm(w.got) }}<small v-if="w.got !== undefined" class="sub">{{ w.metered ? 'metered' : 'by the clock' }}</small></td>
          <td>{{ w.stoppedBy && w.status !== 'failed' ? `Stopped by ${w.stoppedBy}` : ORDER[w.status] }}<small v-if="w.note" class="sub">{{ w.note }}</small></td></tr></tbody></table>
    </template>

    <template v-if="table.length">
      <div class="section-head"><h3>Day by day</h3><button type="button" class="link" @click="csv">Download as CSV</button></div>
      <p v-if="soil.missing">{{ soil.missing }} {{ soil.missing === 1 ? 'day has' : 'days have' }} no weather, so the evaporation of the day before is used.</p>
      <table class="card"><thead><tr><th>Day</th><th class="n">Used (mm)</th><th class="n">Rain (mm)</th><th class="n">Watered (mm)</th><th class="n">Missing in the evening (mm)</th><th class="opt">From</th></tr></thead>
        <tbody><tr v-for="d in table" :key="d.day"><td><button v-if="report.canEdit" type="button" class="link" title="Enter rain or water by hand" @click="enter(d)">{{ dayName(d.day) }}</button><template v-else>{{ dayName(d.day) }}</template><small v-if="d.day === report.day" class="sub">today, as expected</small></td><td class="n">{{ d.used.toFixed(1) }}</td><td class="n">{{ d.rain.toFixed(1) }}<small v-if="d.byHand" class="sub">by hand</small><small v-else-if="d.noGauge" class="sub">forecast</small></td><td class="n">{{ d.water ? d.water.toFixed(1) : '' }}</td>
          <td class="n">{{ d.short.toFixed(1) }}<small v-if="d.ks < 0.995" class="sub">too dry</small></td><td class="opt">{{ FROM[d.from] }}</td></tr></tbody></table>
      <p v-if="soil.days.length > 7"><button type="button" class="link" @click="all = !all">{{ all ? 'Show fewer' : 'Show all days' }}</button></p>
      <p class="hint">Counted after <a href="https://www.fao.org/4/x0490e/x0490e00.htm" target="_blank" rel="noopener">FAO Irrigation and Drainage Paper 56</a>. Water that runs off a slope is not known, and salty soil or water needs more than this. {{ soil.crop.own ? 'The lengths of the growth stages of this crop are our own start: set them to what you see.' : '' }}</p>
    </template>

    <WaterOrder v-if="ordering" :fields="[{ ...report, water: soil.advice }]" @close="ordering = false" @ordered="(ordering = false), emit('changed')" />
    <Modal v-if="hand" v-model:error="error" :title="`Rain and water on ${dayName(hand.day)}`" help="irrigation#rain-and-water-by-hand" @close="hand = null">
      <form class="form" @submit.prevent="keep">
        <label>Rain (mm) <input v-model.number="hand.rain" type="number" min="0" max="500" step="any" placeholder="as measured or forecast" /></label>
        <label>Water given besides orders (mm) <input v-model.number="hand.water" type="number" min="0" max="500" step="any" placeholder="none" /></label>
        <p class="hint full">Leave a field empty to go back to what the gauge or the forecast says.</p>
        <div class="full"><button type="submit">Save</button> <button type="button" class="secondary" @click="hand = null">Cancel</button></div>
      </form>
    </Modal>
  </section>
</template>
