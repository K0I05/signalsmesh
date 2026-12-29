<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type WinterEntry, type WinterLog, type WinterOption, type WinterRouteReport } from '../api'
import { when } from '../composables'
import { ask, confirm, say } from '../dialogs'
import { CONDITION_COLOR, dayTime, stop } from '../road'
import { CHOICE, DECISION, TARGET, amount, because, doing, says, weight, where } from '../winter'
import { ago } from '../widgets/format'
import WinterRound from './WinterRound.vue'

// One route: what to do in the next 24 hours, what other choices would lead
// to, and the record of what was advised and done.
const props = defineProps<{ route: string; bump: number }>()
const report = ref<WinterRouteReport>()
const error = ref('')
const wait = ref(2)
let run = 0
async function load() {
  const mine = ++run
  try {
    const r = await api.winterRoute(props.route, wait.value)
    if (mine === run) [report.value, error.value] = [r, '']
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
const days = ref(1)
const log = ref<WinterLog>()
let logRun = 0
const period = () => [new Date(Date.now() - days.value * 864e5), new Date(Date.now() + 60_000)] as const
async function loadLog() {
  const mine = ++logRun
  try {
    const l = await api.winterLog(props.route, ...period())
    if (mine === logRun) log.value = l
  } catch (e) {
    if (mine === logRun) error.value = (e as Error).message
  }
}
watch([() => props.bump, wait], load, { immediate: true })
watch([() => props.bump, days], loadLog, { immediate: true })
const timer = setInterval(() => !document.hidden && (load(), loadLog()), 30_000)
onUnmounted(() => clearInterval(timer))

const names = computed(() => Object.fromEntries((report.value?.roads ?? []).map((r) => [r.id, r.name])))
const best = computed(() => report.value?.options?.find((o) => o.key === 'advised'))
const head = computed(() => (report.value ? says(report.value, names.value) : undefined))
const at = computed(() => Date.parse(report.value?.at ?? ''))
// A choice that is the same as the advice has its numbers.
const rows = computed(() => (report.value?.options ?? []).map((o) => ({ o, n: o.same && best.value ? best.value : o })))
const clock = (h: number) => new Date(at.value + h * 3600_000).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
const share = (v: number) => `${Math.round(v * 100)} %`
const hourSays = (o: WinterOption, h: number) => {
  const x = o.hours[h]!
  return `${dayTime(at.value + h * 3600_000)}: ${share(x.good)} as it should be, ${share(x.snow)} with snow or slush, ${share(x.ice)} with ice or frost`
}

const done = (e: WinterEntry) => {
  const s = e.served
  if (!s) return ''
  return [s.plowed ? `${share(Math.min(1, s.plowed))} plowed` : '', s.treated ? `${share(Math.min(1, s.treated))} treated` : '', s.kg ? weight(s.kg) : '', s.litres ? `${Math.round(s.litres)} L` : ''].filter(Boolean).join(', ')
}
const did = (e: WinterEntry) => doing(e.act, where(e.act, names.value))
async function attempt(fn: () => Promise<unknown>, text: string) {
  try {
    await fn()
    say(text)
    await Promise.all([load(), loadLog()])
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function decide(e: WinterEntry, d: keyof typeof DECISION) {
  let note = ''
  if (d !== 'follow') {
    const v = await ask(d === 'change' ? 'What do you do instead?' : 'Why is this round not needed?', { label: 'Note for the record', action: 'Save', optional: true })
    if (v === null) return
    note = v
  }
  await attempt(() => api.decideWinter(props.route, e.id, d, note), 'Noted')
}
const remove = async (e: WinterEntry) =>
  (await confirm('Remove this round from the record?', { text: 'The next plan no longer counts on it.' })) && attempt(() => api.deleteWinterRound(props.route, e.id), 'Removed')
const recording = ref(false)
async function save() {
  try {
    const url = URL.createObjectURL(new Blob(['\ufeff', await api.winterLogCsv(props.route, ...period())], { type: 'text/csv;charset=utf-8' }))
    Object.assign(document.createElement('a'), { href: url, download: 'winter-record.csv' }).click()
    setTimeout(() => URL.revokeObjectURL(url), 10000)
  } catch (e) {
    say((e as Error).message)
  }
}
const sums = computed(() => {
  const s = log.value?.sums
  if (!s) return ''
  const out = [s.advised ? `${s.advised} ${s.advised === 1 ? 'round' : 'rounds'} advised${s.advisedKg ? ` with ${weight(s.advisedKg)} of salt` : ''}: ${s.followed} followed, ${s.changed} done differently, ${s.declined} declined.` : '']
  if (s.vehicleKm) out.push(`Vehicles worked on ${s.vehicleKm} km${s.amountKnown ? ` and spread ${weight(s.spreadKg)} of salt` : ''}.`)
  if (s.recordedKg) out.push(`Recorded by hand: ${weight(s.recordedKg)} of salt.`)
  return out.filter(Boolean).join(' ')
})
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!report" class="empty">{{ error ? '' : 'Loading…' }}</p>
  <template v-else>
    <p v-if="report.km && report.setup" class="hint">{{ report.km }} km, {{ report.setup.lanes }} {{ report.setup.lanes === 1 ? 'lane' : 'lanes' }}. One round takes about {{ report.round }} h with {{ report.setup.trucks }} {{ report.setup.trucks === 1 ? 'truck' : 'trucks' }}. The road is to be: {{ TARGET[report.setup.target ?? 'bare'].toLowerCase() }}. {{ stop(`Plan made for ${dayTime(report.at!)}`) }}</p>
    <p v-if="report.setup && !report.setup.enabled" class="empty">This route is switched off.</p>
    <p v-else-if="report.problem" class="error" role="status">There is no plan: {{ report.problem }}</p>
    <p v-else-if="!report.options" class="empty">The first plan comes within a few minutes.</p>
    <template v-if="best && head">
      <div class="road-outlook winter-head" :class="head.level"><strong>{{ head.title }}</strong><span>{{ head.text }}</span></div>
      <p v-if="report.note" class="hint">{{ report.note }}</p>

      <ol v-if="best.acts.length" class="card winter-acts">
        <li v-for="a in best.acts" :key="a.at">
          <time :datetime="a.at">{{ dayTime(a.at) }}</time>
          <div>
            <strong>{{ doing(a, where(a, names)) }}</strong>
            <span v-if="a.material">{{ amount(a) }}. About {{ a.hours < 0.1 ? 'a few minutes' : `${a.hours} h` }}.</span>
            <span v-else>{{ a.laneKm }} km of lane. About {{ a.hours < 0.1 ? 'a few minutes' : `${a.hours} h` }}.</span>
            <small>{{ because(a) }}</small>
          </div>
        </li>
      </ol>

      <div class="section-head"><h2>What each choice leads to</h2>
        <label class="inline">Wait <select v-model="wait"><option v-for="h in [1, 2, 3, 4, 6, 8, 12]" :key="h" :value="h">{{ h }} h</option></select></label></div>
      <table class="card winter-choices">
        <thead><tr><th>Choice</th><th>The next 24 hours</th><th class="n" title="Hours that the route is not as it should be, on average over its length">Bad hours</th><th class="n">With ice</th><th class="n">Rounds</th><th class="n">Salt</th><th v-if="rows.some((r) => r.n.sand)" class="n">Sand</th><th class="n opt">Lane km</th></tr></thead>
        <tbody>
          <tr v-for="{ o, n } in rows" :key="o.key">
            <td><strong v-if="o.key === 'advised'">{{ CHOICE(o) }}</strong><template v-else>{{ CHOICE(o) }}</template><small v-if="o.same" class="sub">same as the advice</small></td>
            <td class="winter-strip">
              <svg viewBox="0 0 250 30" preserveAspectRatio="none" role="img" :aria-label="`${CHOICE(o)}: ${n.bad.toFixed(1)} hours not as it should be`">
                <g v-for="(h, i) in n.hours" :key="i">
                  <title>{{ hourSays(n, i) }}</title>
                  <rect :x="i * 10" y="0" width="9" height="30" class="winter-clear" />
                  <rect :x="i * 10" :y="30 - 30 * (h.ice + h.snow)" width="9" :height="30 * h.snow" :fill="CONDITION_COLOR.snow" />
                  <rect :x="i * 10" :y="30 - 30 * h.ice" width="9" :height="30 * h.ice" :fill="CONDITION_COLOR.ice" />
                </g>
              </svg>
            </td>
            <td class="n"><strong>{{ n.bad.toFixed(1) }}</strong></td><td class="n">{{ n.ice.toFixed(1) }}</td><td class="n">{{ n.acts.length }}</td><td class="n">{{ n.salt ? weight(n.salt * 1000) : '' }}</td>
            <td v-if="rows.some((r) => r.n.sand)" class="n">{{ n.sand ? weight(n.sand * 1000) : '' }}</td><td class="n opt">{{ Math.round(n.laneKm) }}</td>
          </tr>
          <tr class="winter-axis" aria-hidden="true"><td></td><td><span v-for="h in [0, 6, 12, 18]" :key="h">{{ clock(h) }}</span></td><td colspan="6"></td></tr>
        </tbody>
      </table>
      <p class="road-legend"><span><i class="b" :style="{ background: CONDITION_COLOR.snow, opacity: 1 }"></i> Snow or slush</span><span><i class="b" :style="{ background: CONDITION_COLOR.ice, opacity: 1 }"></i> Ice or frost</span><span>Each bar is an hour, its height the share of the route.</span></p>
      <p class="hint">This is advice from a weather forecast and a calculation. It was not checked against what plowing and salting did on real roads. Whoever is in charge of the route decides.</p>
    </template>

    <div class="section-head"><h2>Record</h2>
      <span class="toolbar winter-tools">
        <button v-if="log?.items.length" type="button" class="link" @click="save">Download as CSV</button>
        <button v-if="report.canEdit && report.km" type="button" class="secondary small" @click="recording = true">Record a round</button>
        <select v-model="days" aria-label="Period"><option :value="1">Last 24 hours</option><option :value="7">Last 7 days</option><option :value="31">Last 31 days</option><option :value="92">Last 3 months</option></select>
      </span>
    </div>
    <p v-if="sums">{{ sums }}</p>
    <p v-if="log?.more" class="hint">Only the newest {{ log.items.length }} are listed and counted.</p>
    <table v-if="log?.items.length" class="card">
      <thead><tr><th>Time</th><th>Advised or done</th><th>Decision</th><th class="opt">What vehicles did</th></tr></thead>
      <tbody>
        <tr v-for="e in log.items" :key="e.id">
          <td :title="when(e.at)">{{ dayTime(e.at) }}<small v-if="e.again" class="sub">still at {{ dayTime(e.again) }}</small></td>
          <td>{{ e.kind === 'done' ? 'Done: ' : '' }}{{ did(e) }}<small class="sub">{{ amount(e.act) }}</small></td>
          <td>
            <template v-if="e.kind === 'done'"><span>Recorded by {{ e.by }}</span> <button v-if="report.canEdit" type="button" class="link" @click="remove(e)">Remove</button></template>
            <template v-else-if="e.decision"><span :title="when(e.saidAt)">{{ DECISION[e.decision] }}</span><small v-if="e.by" class="sub">{{ e.by }}, {{ ago(e.saidAt!) }}</small></template>
            <span v-else-if="report.canEdit" class="winter-decide">
              <button type="button" class="small" @click="decide(e, 'follow')">Follow</button>
              <button type="button" class="secondary small" @click="decide(e, 'change')">Do it differently</button>
              <button type="button" class="secondary small" @click="decide(e, 'decline')">Decline</button>
            </span>
            <span v-else class="hint">No answer yet</span>
            <small v-if="e.note" class="sub">{{ e.note }}</small>
          </td>
          <td class="opt">{{ e.kind === 'done' ? '' : done(e) || 'nothing seen' }}<small v-if="e.served?.first" class="sub">from {{ dayTime(e.served.first) }}</small></td>
        </tr>
      </tbody>
    </table>
    <p v-else class="empty">{{ log ? 'Nothing was advised or recorded in this time.' : 'Loading…' }}</p>
    <p class="hint">Vehicles with a plow or spreader contact fill in the last column by themselves: see <RouterLink to="/vehicles">Vehicles</RouterLink>.</p>
    <details class="hint"><summary>Where the forecast comes from</summary>
      <p v-for="c in report.credits" :key="c.text"><a :href="c.url" target="_blank" rel="noopener">{{ c.text }}</a></p>
    </details>
    <WinterRound v-if="recording" :route="route" :first="best?.acts[0]" @close="recording = false" @saved="((recording = false), load(), loadLog())" />
  </template>
</template>
