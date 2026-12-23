<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, parseLabels, formatLabels, type Flow, type FlowSpec } from '../api'
import { useWorkspace, when } from '../composables'

const flows = ref<Flow[]>([])
const { workspaces, current, error, canEdit, attempt } = useWorkspace(async (ws) => {
  flows.value = await api.flows(ws)
})

const FNS = [
  ['avg', 'Average'],
  ['min', 'Minimum'],
  ['max', 'Maximum'],
  ['sum', 'Sum'],
  ['count', 'Count of samples'],
  ['first', 'First value'],
  ['last', 'Last value'],
  ['stddev', 'Standard deviation'],
  ['delta', 'Increase of a counter (handles resets)'],
  ['rate', 'Rate per second of a counter'],
  ['twa', 'Time-weighted average'],
  ['integral', 'Integral per hour (W to Wh)'],
  ['time_in_state', 'Seconds in a state'],
  ['wind', 'Wind: speed and direction as vectors'],
]
const blank = () => ({
  name: '',
  labels: '',
  stream: '',
  direction: '',
  fn: 'avg',
  window: '15m',
  period: '' as '' | 'day' | 'week' | 'month' | 'quarter' | 'year',
  timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  partial: false,
  across: 'device' as 'device' | 'group',
  output: '',
  resourceId: '',
  shared: false,
  state: '',
  grace: '',
  detect: false,
  seasonal: '' as '' | 'daily' | 'weekly',
  threshold: 3.5,
})
const form = ref(blank())
// One flow is created per window, so "2m, 10m, 1h" makes three.
const windows = computed(() => form.value.period ? [form.value.period as string] : [...new Set(form.value.window.split(',').map((w) => w.trim()).filter(Boolean))])
function outputFor(window: string) {
  const f = form.value
  if (f.output) return windows.value.length > 1 ? `${f.output}_${window}` : f.output
  if (!f.stream) return ''
  return f.fn === 'wind' ? `wind_${window}` : `${f.stream}_${f.fn}_${window}`
}
const outputHint = computed(() => outputFor(windows.value[0] ?? ''))

function stateValue(s: string): unknown {
  if (s === 'true' || s === 'false') return s === 'true'
  return s !== '' && !Number.isNaN(Number(s)) ? Number(s) : s
}

async function create() {
  const f = form.value
  const specFor = (window: string): FlowSpec => ({
    source: {
      labels: parseLabels(f.labels),
      stream: f.stream,
      ...(f.fn === 'wind' ? { directionStream: f.direction } : {}),
      ...(f.across === 'group' && f.shared ? { shared: true } : {}),
    },
    aggregate: {
      fn: f.fn,
      ...(f.period ? { calendar: f.period, timezone: f.timezone } : { window }),
      across: f.across,
      ...(f.partial ? { partial: true } : {}),
      ...(f.grace ? { grace: f.grace } : {}),
      ...(f.fn === 'time_in_state' ? { state: stateValue(f.state) } : {}),
    },
    output: { stream: outputFor(window), ...(f.across === 'group' ? { resourceId: f.resourceId } : {}) },
    ...(f.detect && !f.period ? { detect: { seasonal: f.seasonal || undefined, threshold: Number(f.threshold) } } : {}),
  })
  const all = windows.value
  const todo = all.map((w) => ({ window: w, name: all.length > 1 ? `${f.name} ${w}` : f.name, spec: specFor(w) }))
  while (todo.length) {
    const next = todo[0]
    if (!(await attempt(() => api.createFlow(current.value, { name: next.name, spec: next.spec })))) {
      // Leave only what is still to do, so a second try does not repeat the rest.
      if (todo.length < all.length) {
        f.window = todo.map((t) => t.window).join(', ')
        if (todo.length === 1) Object.assign(f, { name: next.name, output: next.spec.output.stream })
      }
      return
    }
    todo.shift()
  }
  form.value = blank()
}

async function newAsset() {
  const name = window.prompt('Name of the asset that will hold the group results', form.value.name || 'Group results')
  if (!name) return
  await attempt(async () => {
    form.value.resourceId = (await api.createAsset({ workspaceId: current.value, name })).id
  })
}

const toggle = (f: Flow) => attempt(() => api.updateFlow({ ...f, enabled: !f.enabled }))
const run = (f: Flow) => attempt(() => api.runFlow(f.id))
async function backfill(f: Flow) {
  const d = window.prompt('Recompute windows from which date? (YYYY-MM-DD)', new Date(Date.now() - 7 * 864e5).toISOString().slice(0, 10))
  if (d) await attempt(() => api.backfillFlow(f.id, new Date(d).toISOString()))
}
async function remove(f: Flow) {
  if (window.confirm(`Delete the flow ${f.name}? Results already written stay.`)) await attempt(() => api.deleteFlow(f.id))
}
const describe = (s: FlowSpec) =>
  `${s.aggregate.fn} of ${s.source.stream}${s.source.directionStream ? ` and ${s.source.directionStream}` : ''} every ${s.aggregate.calendar ?? s.aggregate.window}` +
  (s.aggregate.timezone ? ` (${s.aggregate.timezone})` : '') +
  (s.aggregate.partial ? ', updated as it goes' : '') +
  (s.aggregate.across === 'group' ? ', across the group' : ', per device') +
  (s.source.shared ? ', including shared devices' : '')
const from = (s: FlowSpec) => (s.source.deviceId ? `device ${s.source.deviceId.slice(0, 8)}` : formatLabels(s.source.labels))
</script>

<template>
  <h1>Flows</h1>
  <p>
    A flow turns raw samples into fixed or calendar windows: per device, or one result for a whole labelled group. Results are
    written as a new stream, so dashboards and alarms use them like any other data. Late samples are picked up during the
    grace period, and a backfill recomputes past windows.
  </p>
  <label class="inline">
    Workspace
    <select v-model="current"><option v-for="w in workspaces" :key="w.id" :value="w.id">{{ w.name }}</option></select>
  </label>
  <p v-if="error" class="error">{{ error }}</p>

  <form v-if="canEdit" class="card form" @submit.prevent="create">
    <label>Name <input v-model="form.name" required placeholder="Hourly energy" /></label>
    <label class="wide">Devices with labels <input v-model="form.labels" required placeholder="site=hangar-7, kind=meter" /></label>
    <label>
      {{ form.fn === 'wind' ? 'Speed stream' : 'Stream' }}
      <input v-model="form.stream" required :placeholder="form.fn === 'wind' ? 'wind_speed' : 'energy'" />
    </label>
    <label v-if="form.fn === 'wind'">Direction stream (degrees) <input v-model="form.direction" required placeholder="wind_direction" /></label>
    <label>
      Function
      <select v-model="form.fn"><option v-for="[v, l] in FNS" :key="v" :value="v">{{ l }}</option></select>
    </label>
    <label v-if="form.fn === 'time_in_state'">State <input v-model="form.state" required placeholder="running" /></label>
    <label>
      Window
      <select v-model="form.period">
        <option value="">Fixed length</option>
        <option value="day">Calendar day</option>
        <option value="week">Calendar week</option>
        <option value="month">Calendar month</option>
        <option value="quarter">Calendar quarter</option>
        <option value="year">Calendar year</option>
      </select>
    </label>
    <label v-if="!form.period">Length <input v-model="form.window" required size="12" placeholder="15m or 2m, 10m, 1h" /></label>
    <label v-else>Time zone <input v-model="form.timezone" placeholder="UTC" /></label>
    <label>
      Result
      <select v-model="form.across">
        <option value="device">Per device</option>
        <option value="group">One for the group</option>
      </select>
    </label>
    <label v-if="form.across === 'group'">
      Write results to (resource ID)
      <span class="picker"><input v-model="form.resourceId" required /><button type="button" class="small" @click="newAsset">New asset</button></span>
    </label>
    <label v-if="form.across === 'group'" class="check">
      <input v-model="form.shared" type="checkbox" /> Include devices other workspaces share with this one
    </label>
    <label>Output stream <input v-model="form.output" :placeholder="outputHint || 'energy_sum_1h'" /></label>
    <label>Grace <input v-model="form.grace" size="6" placeholder="1m" /></label>
    <label class="check"><input v-model="form.partial" type="checkbox" :disabled="form.detect" /> Show the window in progress</label>
    <label v-if="!form.period" class="check"><input v-model="form.detect" type="checkbox" :disabled="form.partial" /> Flag anomalies</label>
    <template v-if="form.detect && !form.period">
      <label>
        Compare with
        <select v-model="form.seasonal">
          <option value="">the windows just before</option>
          <option value="daily">the same time on earlier days</option>
          <option value="weekly">the same time in earlier weeks</option>
        </select>
      </label>
      <label>Flag at score <input v-model="form.threshold" type="number" step="0.5" min="0.5" max="50" /></label>
      <p class="hint wide">
        Also writes <code>{{ outputHint || 'output' }}.score</code> (how unusual, in standard deviations) and
        <code>{{ outputHint || 'output' }}.anomaly</code> (1 or 0). Add an alarm rule on either.
      </p>
    </template>
    <p v-if="windows.length > 1" class="hint wide">
      Creates {{ windows.length }} flows, writing <code>{{ windows.map(outputFor).join(', ') }}</code>.
    </p>
    <p v-if="form.fn === 'wind'" class="hint wide">
      <code>{{ outputHint || 'wind_10m' }}</code> is the average speed. Also writes <code>.min</code>, <code>.max</code>,
      <code>.max_dir</code> (direction at the highest speed), <code>.stddev</code>, <code>.dir</code> (average direction,
      weighted by speed), <code>.unit_dir</code> (average direction, not weighted), <code>.dir_stddev</code>, <code>.dir_stddev_w</code> and <code>.vector_speed</code>.
    </p>
    <button type="submit">Create {{ windows.length > 1 ? `${windows.length} flows` : 'flow' }}</button>
  </form>

  <table class="card">
    <thead><tr><th>Flow</th><th>From</th><th>Output</th><th>Last run</th><th></th></tr></thead>
    <tbody>
      <tr v-for="f in flows" :key="f.id">
        <td>
          {{ f.name }} <span v-if="!f.enabled" class="pill">paused</span>
          <div class="hint">{{ describe(f.spec) }}</div>
        </td>
        <td>{{ from(f.spec) }}</td>
        <td>
          {{ f.spec.output.stream }}
          <div v-if="f.spec.aggregate.fn === 'wind'" class="hint">+ .min, .max, .max_dir, .stddev, .dir, .unit_dir, .dir_stddev, .dir_stddev_w, .vector_speed</div>
          <div v-if="f.spec.detect" class="hint">
            + .score, .anomaly{{ f.spec.detect.seasonal ? ` (vs ${f.spec.detect.seasonal === 'daily' ? 'earlier days' : 'earlier weeks'})` : '' }}
          </div>
        </td>
        <td>
          {{ when(f.lastRunAt) || 'not yet' }}
          <div v-if="f.watermark" class="hint">done up to {{ when(f.watermark) }}</div>
          <div v-if="f.lastError" class="error">{{ f.lastError }}</div>
        </td>
        <td class="actions" v-if="canEdit">
          <button class="small" @click="run(f)">Run now</button>
          <button class="small" @click="backfill(f)">Backfill</button>
          <button class="small" @click="toggle(f)">{{ f.enabled ? 'Pause' : 'Resume' }}</button>
          <button class="danger small" @click="remove(f)">Delete</button>
        </td>
      </tr>
      <tr v-if="!flows.length"><td colspan="5" class="empty">No flows yet.</td></tr>
    </tbody>
  </table>
</template>
