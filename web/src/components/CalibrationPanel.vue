<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Calibration } from '../api'
import { addMonths, CAL_RESULT, CAL_STATE, day, errorsOf, today } from '../calibration'
import { confirm, say } from '../dialogs'
import Modal from './Modal.vue'

// The calibrations of the instruments of a device: how each stands, what was
// done before, and a form to write the next one down.
const props = defineProps<{ device: string; streams: string[]; unitOf: (stream: string) => string | undefined }>()
const list = ref<Calibration[]>()
const canEdit = ref(false)
const error = ref('')
async function load() {
  try {
    const r = await api.calibrations(props.device)
    list.value = r.items
    canEdit.value = r.canEdit
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => props.device, load, { immediate: true })
const now = computed(() => (list.value ?? []).filter((c) => c.state))
const before = (stream: string) => list.value!.filter((c) => c.stream === stream)
const opened = ref('')

const EVERY: [number, string][] = [[1, 'in 1 month'], [3, 'in 3 months'], [6, 'in 6 months'], [12, 'in 1 year'], [24, 'in 2 years'], [36, 'in 3 years'], [60, 'in 5 years']]
type Form = { stream: string; doneOn: string; every: number; dueOn: string; result: Calibration['result']; found: number | ''; left: number | ''; doneBy: string; certificate: string; note: string }
const form = ref<Form>()
const problem = ref('')
const busy = ref(false)
function start(stream = '') {
  const last = now.value.find((c) => c.stream === stream)
  // The same time until the next one as before.
  const every = last?.dueOn ? (EVERY.find(([m]) => addMonths(last.doneOn, m) === last.dueOn)?.[0] ?? 12) : 12
  form.value = { stream, doneOn: today(), every, dueOn: '', result: 'passed', found: '', left: '', doneBy: last?.doneBy ?? '', certificate: '', note: '' }
}
const next = computed(() => {
  const f = form.value
  if (!f) return ''
  return f.every > 0 && f.doneOn ? addMonths(f.doneOn, f.every) : f.every < 0 ? f.dueOn : ''
})
async function save() {
  const f = form.value!
  busy.value = true
  problem.value = ''
  try {
    await api.addCalibration(props.device, {
      stream: f.stream.trim(), doneOn: f.doneOn, dueOn: next.value, result: f.result, doneBy: f.doneBy, certificate: f.certificate, note: f.note,
      ...(f.found === '' ? {} : { foundError: f.found }), ...(f.left === '' || f.result !== 'adjusted' ? {} : { leftError: f.left }),
    })
    form.value = undefined
    say('Calibration recorded')
    await load()
  } catch (e) {
    problem.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function remove(c: Calibration) {
  if (!(await confirm('Remove this record?', { text: `The calibration of ${c.stream} on ${day(c.doneOn)} goes from the list. The operator log keeps a line about it.`, action: 'Remove' }))) return
  try {
    await api.deleteCalibration(props.device, c.id)
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="list">
    <p v-if="!now.length">No calibration of this device is recorded yet.</p>
    <table v-else>
      <thead><tr><th>Stream</th><th>State</th><th>Last</th><th>Next</th></tr></thead>
      <tbody>
        <template v-for="c in now" :key="c.id">
          <tr class="clickable" @click="opened = opened === c.stream ? '' : c.stream">
            <td><button type="button" class="link code" :aria-expanded="opened === c.stream" title="All its calibrations">{{ c.stream }}</button></td>
            <td><span class="pill mark" :class="`mark-${CAL_STATE[c.state!].mark}`">{{ CAL_STATE[c.state!].name }}</span></td>
            <td class="nowrap">{{ day(c.doneOn) }}</td>
            <td class="nowrap">{{ day(c.dueOn) || '–' }}</td>
          </tr>
          <tr v-if="opened === c.stream">
            <td colspan="4">
              <ul class="cal-history">
                <li v-for="x in before(c.stream)" :key="x.id">
                  <div>
                    <strong>{{ day(x.doneOn) }}: {{ CAL_RESULT[x.result] }}</strong><template v-if="errorsOf(x)">, {{ errorsOf(x, unitOf(x.stream)) }}</template>
                    <div class="hint">
                      <template v-if="x.doneBy">By {{ x.doneBy }}. </template><template v-if="x.certificate">Certificate {{ x.certificate }}. </template>Recorded by {{ x.recordedBy }}.
                    </div>
                    <div v-if="x.note">{{ x.note }}</div>
                  </div>
                  <button v-if="canEdit" type="button" class="small secondary" @click="remove(x)">Remove</button>
                </li>
              </ul>
              <button v-if="canEdit" type="button" class="small" @click="start(c.stream)">Record the next one</button>
            </td>
          </tr>
        </template>
      </tbody>
    </table>
    <p class="hint">Overview says when a calibration is overdue or failed. All of them are under <RouterLink to="/calibrations">Calibrations</RouterLink>.</p>
    <button v-if="canEdit" type="button" @click="start()">Record a calibration</button>
  </template>
  <p v-else-if="!error" class="hint">Loading…</p>

  <Modal help="measurement#keep-track-of-calibrations" v-if="form" v-model:error="problem" title="Record a calibration" @close="form = undefined">
    <form class="form" @submit.prevent="save">
      <label>Stream
        <input v-model="form.stream" required list="cal-streams" placeholder="level" />
        <datalist id="cal-streams"><option v-for="s in streams" :key="s" :value="s" /></datalist>
      </label>
      <label>Done on <input v-model="form.doneOn" type="date" required :max="today()" /></label>
      <label>Result
        <select v-model="form.result"><option value="passed">Passed as found</option><option value="adjusted">Adjusted, then passed</option><option value="failed">Failed, not fit for use</option></select>
      </label>
      <label>Next one due
        <select v-model.number="form.every"><option v-for="[m, n] in EVERY" :key="m" :value="m">{{ n }}</option><option :value="-1">on a day I pick</option><option :value="0">not planned</option></select>
      </label>
      <label v-if="form.every === -1">Due on <input v-model="form.dueOn" type="date" required :min="form.doneOn" /></label>
      <label>Error as found{{ unitOf(form.stream) ? `, ${unitOf(form.stream)}` : '' }} (optional) <input v-model.number="form.found" type="number" step="any" /></label>
      <label v-if="form.result === 'adjusted'">Error after adjusting{{ unitOf(form.stream) ? `, ${unitOf(form.stream)}` : '' }} (optional) <input v-model.number="form.left" type="number" step="any" /></label>
      <label>Done by (optional) <input v-model="form.doneBy" maxlength="200" placeholder="Person or laboratory" /></label>
      <label>Certificate (optional) <input v-model="form.certificate" maxlength="200" placeholder="Number or link" /></label>
      <label class="full">Note (optional) <input v-model="form.note" maxlength="500" /></label>
      <p v-if="next && form.every > 0" class="hint full">The next one is due on {{ day(next) }}.</p>
      <div class="modal-foot full">
        <button type="button" class="secondary" @click="form = undefined">Cancel</button>
        <button type="submit" :disabled="busy">Record</button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.mark { margin-left: 0; }
.cal-history { list-style: none; margin: 0 0 10px; padding: 0; }
.cal-history li { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; padding: 6px 0; border-bottom: 1px solid var(--line); }
</style>
