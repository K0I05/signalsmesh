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
]
const blank = () => ({
  name: '',
  labels: '',
  stream: '',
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
const outputHint = computed(() => form.value.output || (form.value.stream ? `${form.value.stream}_${form.value.fn}_${form.value.period || form.value.window}` : ''))

function stateValue(s: string): unknown {
  if (s === 'true' || s === 'false') return s === 'true'
  return s !== '' && !Number.isNaN(Number(s)) ? Number(s) : s
}

async function create() {
  const f = form.value
  const spec: FlowSpec = {
    source: { labels: parseLabels(f.labels), stream: f.stream, ...(f.across === 'group' && f.shared ? { shared: true } : {}) },
    aggregate: {
      fn: f.fn,
      ...(f.period ? { calendar: f.period, timezone: f.timezone } : { window: f.window }),
      across: f.across,
      ...(f.partial ? { partial: true } : {}),
      ...(f.grace ? { grace: f.grace } : {}),
    },
    output: { stream: outputHint.value, ...(f.across === 'group' ? { resourceId: f.resourceId } : {}) },
  }
  if (f.fn === 'time_in_state') spec.aggregate.state = stateValue(f.state)
  if (f.detect && !f.period) spec.detect = { seasonal: f.seasonal || undefined, threshold: Number(f.threshold) }
  if (await attempt(() => api.createFlow(current.value, { name: f.name, spec }))) form.value = blank()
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
  `${s.aggregate.fn} of ${s.source.stream} every ${s.aggregate.calendar ?? s.aggregate.window}` +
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
    <label>Stream <input v-model="form.stream" required placeholder="energy" /></label>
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
    <label v-if="!form.period">Length <input v-model="form.window" required size="6" placeholder="15m" /></label>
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
    <button type="submit">Create flow</button>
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
