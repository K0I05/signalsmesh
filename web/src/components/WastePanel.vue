<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, type WasteReport } from '../api'
import { saveCsv } from '../building'
import { say } from '../dialogs'
import { binColor, BRIM, kilometres, says, when } from '../waste'
import { ago, percent } from '../widgets/format'
import { fmtTime } from '../widgets/timerange'
import WasteMap from './WasteMap.vue'

// One area: which bins to empty next and in what order, and how each is doing.
const props = defineProps<{ area: string; bump: number }>()
const router = useRouter()
const report = ref<WasteReport>()
const ahead = ref<number>()
const error = ref('')
let run = 0
async function load() {
  const mine = ++run
  try {
    const got = await api.wasteArea(props.area, ahead.value)
    if (mine !== run) return
    if (JSON.stringify(got) !== JSON.stringify(report.value)) report.value = got
    error.value = ''
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => [props.bump, ahead.value], load, { immediate: true })
const timer = setInterval(() => !document.hidden && load(), 30_000)
onUnmounted(() => (run++, clearInterval(timer)))

const head = computed(() => says(report.value!))
const setup = computed(() => report.value!.setup)
const round = computed(() => report.value!.round)
const by = computed(() => new Map(report.value!.bins.map((b) => [b.id, b])))
const stops = computed(() => round.value.stops.flatMap((id) => by.value.get(id) ?? []))
const nowhere = computed(() => round.value.nowhere.flatMap((id) => by.value.get(id) ?? []))
const silent = computed(() => report.value!.bins.filter((b) => !b.known))
const DAYS = computed(() => [...new Set([0, 1, 2, 3, 7, setup.value?.ahead ?? 1])].sort((a, b) => a - b))
const dayName = (n: number) => (n === 0 ? 'Now' : n === 1 ? '1 day' : `${n} days`)

const all = ref(false)
const bins = computed(() => [...report.value!.bins].sort((a, b) => Number(b.known) - Number(a.known) || (a.due ? Date.parse(a.due) : 9e15) - (b.due ? Date.parse(b.due) : 9e15) || b.fill - a.fill || a.name.localeCompare(b.name, undefined, { numeric: true })))

// How full bins were when somebody came: too early costs a trip, too late
// leaves waste on the ground.
const past = computed(() => {
  const list = report.value!.emptied
  if (!list.length) return null
  return { n: list.length, average: list.reduce((n, e) => n + e.before, 0) / list.length, early: list.filter((e) => e.before < 50).length, late: list.filter((e) => e.before >= BRIM).length }
})
async function csv(get: Promise<string>, name: string) {
  try {
    saveCsv(await get, name)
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
    <p v-if="report.pending" class="hint">The readings of the last three months are being looked at.</p>

    <template v-if="setup && report.state">
      <div class="section-head"><h2>The next round</h2>
        <span class="segmented" role="group" aria-label="How many days the round looks ahead"><button v-for="n in DAYS" :key="n" type="button" :aria-pressed="round.ahead === n" @click="ahead = n">{{ dayName(n) }}</button></span></div>
      <p>
        <template v-if="stops.length || nowhere.length">{{ stops.length + nowhere.length }} of {{ report.bins.length }} bins {{ round.ahead ? `are at ${setup.limit} % or get there within ${round.ahead === 1 ? 'a day' : `${round.ahead} days`}` : `are at ${setup.limit} % or more` }}.
          <template v-if="stops.length">The round is about {{ kilometres(round.metres) }}<template v-if="round.all > round.metres"> instead of {{ kilometres(round.all) }} for all of them</template>, in straight lines.</template></template>
        <template v-else>No bin needs a visit{{ round.ahead ? ` within ${round.ahead === 1 ? 'a day' : `${round.ahead} days`}` : ' now' }}.</template>
      </p>
      <div class="waste-round">
        <WasteMap class="waste-map" :model-value="setup.start ?? null" :bins="report.bins" :stops="round.stops" :limit="setup.limit" @pick="(id) => router.push(`/devices/${id}`)" @error="(m) => (error = m)" />
        <div>
          <ol v-if="stops.length || nowhere.length" class="waste-stops" aria-label="Bins in the order of the round">
            <li v-for="(b, i) in stops" :key="b.id"><b>{{ i + 1 }}</b><RouterLink :to="`/devices/${b.id}`">{{ b.name }}</RouterLink><span>{{ Math.round(b.fill) }} %</span></li>
            <li v-for="b in nowhere" :key="b.id"><b>?</b><RouterLink :to="`/devices/${b.id}`">{{ b.name }}</RouterLink><span>{{ Math.round(b.fill) }} %, not on the map</span></li>
          </ol>
          <p v-if="stops.length || nowhere.length"><button type="button" class="link" @click="csv(api.wasteRoundCsv(area, round.ahead), 'round.csv')">Download the round as CSV</button></p>
        </div>
      </div>
      <p v-if="silent.length" class="hint">Look at {{ silent.slice(0, 4).map((b) => b.name).join(', ') }}{{ silent.length > 4 ? ` and ${silent.length - 4} more` : '' }} too: {{ silent.length === 1 ? 'its sensor' : 'their sensors' }} sent nothing for two days.</p>

      <div class="section-head"><h2>All bins</h2></div>
      <table class="card">
        <thead><tr><th>Bin</th><th>Full</th><th class="n opt">A day</th><th>At {{ setup.limit }} %</th><th class="opt">Last emptied</th></tr></thead>
        <tbody>
          <tr v-for="b in all ? bins : bins.slice(0, 25)" :key="b.id">
            <td><RouterLink :to="`/devices/${b.id}`">{{ b.name }}</RouterLink></td>
            <td v-if="b.known"><span class="waste-bar"><i :style="{ width: `${b.fill}%`, background: binColor(b, setup.limit) }"></i></span>{{ Math.round(b.fill) }} %<small v-if="b.doubt !== undefined" class="sub">{{ Math.round(b.doubt) }} % in the last reading, waits for one more</small></td>
            <td v-else>{{ b.seen ? `Last reading ${ago(b.seen)}` : 'No readings' }}</td>
            <td class="n opt">{{ b.pace === undefined ? '' : `${b.pace < 10 ? b.pace.toFixed(1) : Math.round(b.pace)} %` }}</td>
            <td>{{ when(b, setup) }}</td>
            <td class="opt">{{ b.emptied ? fmtTime(Date.parse(b.emptied), setup.tz ?? 'UTC', { weekday: 'short', day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit' }) : '' }}</td>
          </tr>
        </tbody>
      </table>
      <p v-if="bins.length > 25"><button type="button" class="link" @click="all = !all">{{ all ? 'Show fewer' : `Show all ${bins.length}` }}</button></p>

      <div class="section-head"><h2>Was it worth the trip?</h2><button v-if="past" type="button" class="link" @click="csv(api.wasteEmptiedCsv(area), 'emptied.csv')">Download as CSV</button></div>
      <template v-if="past">
        <div class="field-facts">
          <div class="card"><small>Emptied in the last 90 days</small><strong>{{ past.n.toLocaleString() }} times</strong><span>{{ Math.round(past.average) }} % full on average</span></div>
          <div class="card"><small>Too early</small><strong>{{ percent(past.early, past.n) }}</strong><span>{{ past.early.toLocaleString() }} times less than half full</span></div>
          <div class="card"><small>Too late</small><strong>{{ percent(past.late, past.n) }}</strong><span>{{ past.late.toLocaleString() }} times full to the brim</span></div>
        </div>
      </template>
      <p v-else class="empty">The sensors saw no bin being emptied in the last 90 days.</p>
      <p class="hint">Each bin is taken to fill as fast as it did lately. Before a holiday, a fair or a hot weekend, let the round look further ahead. The order of the stops knows no one-way streets, turns or rivers.</p>
    </template>
  </template>
</template>
