<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type DeviceQuality, type QualityChanges, type QualityHold, type QualityLimits, type QualityStream } from '../api'
import { when } from '../composables'
import { say } from '../dialogs'
import { limitsInWords, MARK, share, why } from '../quality'
import { ago } from '../widgets/format'
import Modal from './Modal.vue'

// What the quality checks say about the readings of a device, and what a
// person decided about them.
const props = defineProps<{ device: string; bump?: number; unitOf: (stream: string) => string | undefined }>()
const q = ref<DeviceQuality>()
const canEdit = ref(false)
const error = ref('')
let run = 0
async function load() {
  const mine = ++run
  try {
    const r = await api.quality(props.device)
    if (mine !== run) return
    q.value = r.quality
    canEdit.value = r.canEdit
    error.value = ''
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => [props.device, props.bump], load, { immediate: true })

const checked = computed(() => (q.value?.streams ?? []).filter((s) => s.mark !== null || holdOn(s.stream)))
const holdOn = (stream: string) => q.value?.holds.find((h) => h.stream === stream)
const WORST = { bad: 0, suspect: 1, good: 2 }
const list = computed(() => [...checked.value].sort((a, b) => WORST[a.mark ?? 'good'] - WORST[b.mark ?? 'good'] || a.stream.localeCompare(b.stream)))
// What the device or the server works out from readings is no sensor of its own.
const result = (s: QualityStream) => !!s.checks?.includes('input')
const sensed = computed(() => checked.value.filter((s) => !s.derived?.length && !result(s)))
const count = (m: string) => sensed.value.filter((s) => s.mark === m).length
const verdict = computed(() => {
  const [bad, suspect, n] = [count('bad'), count('suspect'), sensed.value.length]
  const be = (k: number) => (k === 1 ? 'is' : 'are')
  if (!bad && !suspect) return { mark: 'good', text: `All ${n} checked readings are good.` }
  return { mark: bad ? 'bad' : 'suspect', text: [bad && `${bad} ${be(bad)} bad`, suspect && `${suspect} ${be(suspect)} suspect`].filter(Boolean).join(' and ') + `, of ${n} checked readings.` }
})
const show = (v: unknown, stream: string) =>
  typeof v === 'number' ? `${v.toLocaleString(undefined, { maximumFractionDigits: 2 })} ${props.unitOf(stream) ?? ''}`.trim() : String(v ?? '')
const pace = (s: number) => (s >= 5400 ? `${Math.round(s / 360) / 10} h` : s >= 90 ? `${Math.round(s / 60)} min` : `${Math.round(s)} s`)

const opened = ref('')
const reasons = (s: QualityStream) => (holdOn(s.stream)?.mark === 'good' ? 'Trusted by a person' : why(s.checks))

const began = (s: QualityStream) => holdOn(s.stream)?.since ?? s.since

async function change(fn: () => Promise<unknown>, done: string) {
  busy.value = true
  problem.value = ''
  try {
    await fn()
    holding.value = undefined
    editing.value = undefined
    ending.value = undefined
    say(done)
    await load()
  } catch (e) {
    problem.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const busy = ref(false)
const problem = ref('')

// ---- a person decides ----
const holding = ref<{ stream: string; mark: 'good' | 'bad'; note: string; from: string; since: string; until: string }>()
const start = (stream: string, mark: 'good' | 'bad') => (holding.value = { stream, mark, note: '', from: 'now', since: '', until: '' })
function hold() {
  const h = holding.value!
  const back = { day: 24, week: 168 }[h.from]
  const since = h.from === 'pick' ? new Date(h.since) : back ? new Date(Date.now() - back * 3600_000) : undefined
  return change(
    () => api.holdQuality(props.device, h.stream, { mark: h.mark, note: h.note, since: since?.toISOString(), until: h.until ? new Date(h.until).toISOString() : undefined }),
    h.mark === 'good' ? `${h.stream} is trusted` : `${h.stream} is out of use`,
  )
}
const ending = ref<{ hold: QualityHold; undo: boolean }>()
const end = () => change(() => api.endQualityHold(props.device, ending.value!.hold.stream, ending.value!.undo), 'The checks decide again')

// ---- limits of its own ----
type Form = { stream: string; min: number | ''; max: number | ''; stuck: string; never: boolean; near: number | ''; off: boolean; usual: QualityLimits }
const editing = ref<Form>()
const own = (stream: string) => q.value?.changes?.[stream]
function edit(s: QualityStream) {
  const c = own(s.stream) ?? {}
  editing.value = {
    stream: s.stream, min: c.min ?? '', max: c.max ?? '', stuck: c.stuck?.for ?? '', never: c.stuck === null, near: c.near ?? '', off: !!c.off, usual: s.limits ?? {},
  }
}
function saveLimits(clear = false) {
  const f = editing.value!
  const all: QualityChanges = { ...q.value?.changes }
  // Limits without a field here, such as jumps, stay as they are.
  const { min: _min, max: _max, stuck, near: _near, off: _off, ...rest } = all[f.stream] ?? {}
  const c = {
    ...rest,
    ...(f.min === '' ? {} : { min: f.min }), ...(f.max === '' ? {} : { max: f.max }), ...(f.near === '' ? {} : { near: f.near }), ...(f.off ? { off: true } : {}),
    ...(f.never ? { stuck: null } : f.stuck.trim() ? { stuck: { ...(stuck ?? f.usual.stuck), for: f.stuck.trim() } } : {}),
  }
  delete all[f.stream]
  if (!clear && Object.keys(c).length) all[f.stream] = c
  return change(() => api.setQualityLimits(props.device, all), clear ? 'Back to the usual limits' : 'Saved. They count from the next reading.')
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="q && !checked.length">
    <p>Nothing checks the readings of this device{{ q.name ? ' yet' : '' }}.</p>
    <p v-if="q.name" class="hint">{{ q.name }} looks at each new reading from now on.</p>
    <p v-else class="hint">
      Under <RouterLink to="/calculations">Calculations</RouterLink>, quality checks mark each reading good, suspect or bad as it arrives. The road weather
      starter pack brings them for road weather stations.
    </p>
  </template>
  <template v-else-if="q">
    <p v-if="q.problem" class="error" role="status">Its own limits do not count: {{ q.problem }}</p>
    <div class="quality-now" :class="`mark-${verdict.mark}`">
      <strong>{{ verdict.text }}</strong>
      <span v-if="q.expected">{{ q.reports.toLocaleString() }} of about {{ q.expected.toLocaleString() }} reports came in the last 24 hours, one every {{ pace(q.every) }}.</span>
    </div>
    <table>
      <thead><tr><th>Stream</th><th class="n">Latest</th><th>Quality</th><th class="n">Good in 24 h</th></tr></thead>
      <tbody>
        <template v-for="s in list" :key="s.stream">
          <tr class="clickable" :class="{ on: opened === s.stream }" @click="opened = opened === s.stream ? '' : s.stream">
            <td><button type="button" class="link code" :aria-expanded="opened === s.stream" title="Its limits">{{ s.stream }}</button><div v-if="own(s.stream)" class="hint">own limits</div></td>
            <td class="n">{{ show(s.value, s.stream) }}</td>
            <td>
              <span class="pill mark" :class="`mark-${s.mark ?? 'good'}`">{{ s.mark ? MARK[s.mark] : 'Not checked' }}</span>
              <div v-if="reasons(s)" class="reason">{{ reasons(s) }}<span v-if="s.since && s.mark !== 'good'" class="hint" :title="when(began(s))">, began {{ ago(began(s)) }}</span></div>
            </td>
            <td class="n">{{ result(s) ? '–' : share(s.day) }}<div v-if="!result(s) && s.week" class="hint">7 days: {{ share(s.week) }}</div></td>
          </tr>
          <tr v-if="opened === s.stream" class="quality-more">
            <td colspan="4">
              <p v-if="holdOn(s.stream)">
                <strong>{{ holdOn(s.stream)!.mark === 'good' ? 'Trusted' : 'Out of use' }}</strong>
                since {{ when(holdOn(s.stream)!.since) }}<template v-if="holdOn(s.stream)!.until">, until {{ when(holdOn(s.stream)!.until) }}</template><template v-if="holdOn(s.stream)!.note">: {{ holdOn(s.stream)!.note }}</template>
                <span v-if="holdOn(s.stream)!.setBy" class="hint"> ({{ holdOn(s.stream)!.setBy }})</span>
              </p>
              <ul v-if="limitsInWords(s.limits, unitOf(s.stream)).length"><li v-for="l in limitsInWords(s.limits, unitOf(s.stream))" :key="l">{{ l }}</li></ul>
              <p v-if="s.derived?.length" class="hint">The device works this out from {{ s.derived.join(', ') }}, so it is as good as those.</p>
              <div v-if="canEdit" class="actions">
                <button v-if="holdOn(s.stream)" type="button" class="small" @click="ending = { hold: holdOn(s.stream)!, undo: false }">Let the checks decide again</button>
                <template v-else>
                  <button type="button" class="small secondary" @click="start(s.stream, 'bad')">Take out of use…</button>
                  <button type="button" class="small secondary" @click="start(s.stream, 'good')">Trust it anyway…</button>
                </template>
                <button type="button" class="small secondary" @click="edit(s)">Limits of its own…</button>
              </div>
            </td>
          </tr>
        </template>
      </tbody>
    </table>
    <p class="hint">Bad readings start no alarm and count in no result. Suspect ones count, and what they start says so.<template v-if="q.name"> Checked by {{ q.name }}, under <RouterLink to="/calculations">Calculations</RouterLink>.</template></p>
  </template>
  <p v-else-if="!error" class="hint">Loading…</p>

  <Modal help="data-quality#when-you-know-better" v-if="holding" v-model:error="problem" :title="holding.mark === 'good' ? `Trust ${holding.stream}` : `Take ${holding.stream} out of use`" @close="holding = undefined">
    <form class="form" @submit.prevent="hold">
      <p class="hint full">{{ holding.mark === 'good'
        ? 'Every reading counts as good, whatever the checks say. Use it when you know that the value is right.'
        : 'Every reading counts as bad: no alarm starts from it, and results leave it out. An open alarm of this reading stays open. Use it while a sensor is broken or being worked on.' }}</p>
      <label class="full">Why <input v-model="holding.note" required maxlength="500" placeholder="Sensor sent for repair" /></label>
      <label>From
        <select v-model="holding.from"><option value="now">now</option><option value="day">24 hours ago</option><option value="week">7 days ago</option><option value="pick">a time I pick</option></select>
      </label>
      <label v-if="holding.from === 'pick'">Since <input v-model="holding.since" type="datetime-local" required /></label>
      <label>Until (optional) <input v-model="holding.until" type="datetime-local" /></label>
      <p v-if="holding.from !== 'now'" class="hint full">Readings already stored get the mark too. Alarms and results from before are not worked out again.</p>
      <div class="modal-foot full">
        <button type="button" class="secondary" @click="holding = undefined">Cancel</button>
        <button type="submit" :disabled="busy">{{ holding.mark === 'good' ? 'Trust it' : 'Take out of use' }}</button>
      </div>
    </form>
  </Modal>

  <Modal v-if="ending" v-model:error="problem" title="Let the checks decide again" @close="ending = undefined">
    <form class="form" @submit.prevent="end">
      <p class="hint full">The checks mark {{ ending.hold.stream }} again from the next reading on.</p>
      <label class="check full"><input v-model="ending.undo" type="checkbox" /> It was a mistake: also undo the marks since {{ when(ending.hold.since) }}</label>
      <div class="modal-foot full">
        <button type="button" class="secondary" @click="ending = undefined">Cancel</button>
        <button type="submit" :disabled="busy">Let the checks decide</button>
      </div>
    </form>
  </Modal>

  <Modal v-if="editing" v-model:error="problem" :title="`Limits of ${editing.stream} here`" @close="editing = undefined">
    <form class="form own-limits" @submit.prevent="saveLimits()">
      <p class="hint full">For this device only, for example at a place that is always colder. What stays empty is as the checks have it.</p>
      <label>Lowest possible <input v-model.number="editing.min" type="number" step="any" :placeholder="editing.usual.min?.toString()" /></label>
      <label>Highest possible <input v-model.number="editing.max" type="number" step="any" :placeholder="editing.usual.max?.toString()" /></label>
      <label>Must move within <input v-model="editing.stuck" :disabled="editing.never" size="8" :placeholder="editing.usual.stuck?.for ?? '6h'" pattern="\s*([0-9.]+(h|m|s))+\s*" title="A time such as 6h or 90m" /></label>
      <label>From neighbours at most <input v-model.number="editing.near" type="number" step="any" min="0" :placeholder="editing.usual.near?.toString()" /></label>
      <label class="check full"><input v-model="editing.never" type="checkbox" /> It may stay the same as long as it likes</label>
      <label class="check full"><input v-model="editing.off" type="checkbox" /> Do not check it at all</label>
      <div class="modal-foot full">
        <button v-if="own(editing.stream)" type="button" class="secondary" :disabled="busy" @click="saveLimits(true)">Use the usual limits</button>
        <button type="button" class="secondary" @click="editing = undefined">Cancel</button>
        <button type="submit" :disabled="busy">Save</button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.quality-now { display: flex; flex-direction: column; gap: 4px; padding: 10px 14px; border-radius: 8px; margin: 4px 0 12px; }
.mark { margin-left: 0; }
.own-limits label:not(.check) { flex: 1 1 180px; }
.own-limits label:not(.check) input { width: 100%; box-sizing: border-box; }
.reason { font-size: 13px; margin-top: 3px; }
td { vertical-align: top; }
td.n { white-space: nowrap; }
.quality-more td { background: var(--soft); font-size: 14px; }
.quality-more p { margin: 0 0 8px; }
.quality-more ul { margin: 0 0 10px; padding-left: 18px; }
.quality-more .actions { flex-wrap: wrap; }
@media (min-width: 701px) { .reason { min-width: 135px; } }
/* On a phone each stream is a block instead of a row. */
@media (max-width: 700px) {
  thead { display: none; }
  table, tbody { display: block; }
  tr { display: grid; grid-template-columns: 1fr auto; padding: 8px 4px; border-bottom: 1px solid var(--line-soft); }
  td { padding: 2px 4px; border: 0; }
  td .code { overflow-wrap: anywhere; }
  .quality-more td { grid-column: 1 / -1; padding: 8px; }
}
</style>
