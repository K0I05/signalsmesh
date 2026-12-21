<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, parseLabels, formatLabels, type Alarm, type AlarmRule, type AlarmSpec } from '../api'
import { useWorkspace, when } from '../composables'
import { debounce, useLive } from '../live'

const rules = ref<AlarmRule[]>([])
const alarms = ref<Alarm[]>([])
const openOnly = ref(true)
const devices = ref<string[]>([])
const { workspaces, current, error, canEdit, attempt, reload } = useWorkspace(async (ws) => {
  ;[rules.value, alarms.value] = await Promise.all([api.alarmRules(ws), api.alarms(ws, openOnly.value)])
  devices.value = (await api.listDevices().catch(() => [])).filter((d) => d.access === 'owner').map((d) => d.id)
})

// Raised, cleared and acknowledged alarms show up without reloading.
const reloadAlarms = debounce(async () => {
  if (current.value) alarms.value = await api.alarms(current.value, openOnly.value).catch(() => alarms.value)
}, 500)
useLive(computed(() => devices.value), (c) => c.k === 'alarm' && reloadAlarms(), reloadAlarms)

const OPS = [
  ['gt', 'above'],
  ['gte', 'at or above'],
  ['lt', 'below'],
  ['lte', 'at or below'],
  ['eq', 'equal to'],
  ['ne', 'not equal to'],
]
const SEVERITIES = ['info', 'warning', 'minor', 'major', 'critical']
const blank = () => ({ name: '', labels: '', stream: '', op: 'gt', value: 0, for: '5m', severity: 'warning', webhook: '', emails: '' })
const form = ref(blank())

async function create() {
  const f = form.value
  const spec: AlarmSpec = {
    source: { labels: parseLabels(f.labels), stream: f.stream },
    condition: { op: f.op, value: Number(f.value) },
    for: f.for || undefined,
    severity: f.severity,
    notify: {
      webhook: f.webhook || undefined,
      emails: f.emails ? f.emails.split(',').map((e) => e.trim()).filter(Boolean) : undefined,
    },
  }
  if (await attempt(() => api.createAlarmRule(current.value, { name: f.name, spec }))) form.value = blank()
}

const ack = (a: Alarm) => attempt(() => api.ackAlarm(a.id))
const toggle = (r: AlarmRule) => attempt(() => api.updateAlarmRule({ ...r, enabled: !r.enabled }))
async function remove(r: AlarmRule) {
  if (window.confirm(`Delete the rule ${r.name} and its alarm history?`)) await attempt(() => api.deleteAlarmRule(r.id))
}
const opText = (op: string) => OPS.find(([v]) => v === op)?.[1] ?? op
const describe = (s: AlarmSpec) =>
  `${s.source.stream} ${opText(s.condition.op)} ${s.condition.value}` + (s.for && s.for !== '0s' ? ` for ${s.for}` : '')
</script>

<template>
  <h1>Alarms</h1>
  <p>
    Alarm rules watch a stream on every matching device. The stream can be raw data or a flow's output, such as a
    15 minute average. An alarm is raised once the condition has held for the set time, and clears by itself when it
    stops holding.
  </p>
  <label class="inline">
    Workspace
    <select v-model="current"><option v-for="w in workspaces" :key="w.id" :value="w.id">{{ w.name }}</option></select>
  </label>
  <p v-if="error" class="error">{{ error }}</p>

  <div class="section-head">
    <h2>{{ openOnly ? 'Open alarms' : 'All alarms' }}</h2>
    <label class="check"><input v-model="openOnly" type="checkbox" @change="reload" /> Open only</label>
  </div>
  <table class="card">
    <thead><tr><th>Severity</th><th>Rule</th><th>Device</th><th>Raised</th><th>Value</th><th></th></tr></thead>
    <tbody>
      <tr v-for="a in alarms" :key="a.id">
        <td><span class="pill" :class="'sev-' + a.severity">{{ a.severity }}</span></td>
        <td>{{ a.ruleName }}</td>
        <td>{{ a.resourceName }}</td>
        <td>{{ when(a.raisedAt) }}<div v-if="a.clearedAt" class="hint">cleared {{ when(a.clearedAt) }}</div></td>
        <td>{{ a.raiseValue ?? '' }}</td>
        <td>
          <span v-if="a.ackedAt" class="muted">acknowledged</span>
          <button v-else-if="canEdit" class="small" @click="ack(a)">Acknowledge</button>
        </td>
      </tr>
      <tr v-if="!alarms.length"><td colspan="6" class="empty">No alarms.</td></tr>
    </tbody>
  </table>

  <h2>Rules</h2>
  <form v-if="canEdit" class="card form" @submit.prevent="create">
    <label>Name <input v-model="form.name" required placeholder="Freezer too warm" /></label>
    <label class="wide">Devices with labels <input v-model="form.labels" required placeholder="room=cold" /></label>
    <label>Stream <input v-model="form.stream" required placeholder="temperature" /></label>
    <label>When <select v-model="form.op"><option v-for="[v, l] in OPS" :key="v" :value="v">{{ l }}</option></select></label>
    <label>Value <input v-model.number="form.value" type="number" step="any" required /></label>
    <label>For <input v-model="form.for" size="6" placeholder="5m" /></label>
    <label>Severity <select v-model="form.severity"><option v-for="s in SEVERITIES" :key="s">{{ s }}</option></select></label>
    <label class="wide">Webhook URL <input v-model="form.webhook" type="url" placeholder="https://hooks.example.com/alarms" /></label>
    <label class="wide">Email to <input v-model="form.emails" placeholder="ops@example.com, oncall@example.com" /></label>
    <button type="submit">Create rule</button>
  </form>
  <table class="card">
    <thead><tr><th>Rule</th><th>Devices</th><th>Severity</th><th>Notifies</th><th></th></tr></thead>
    <tbody>
      <tr v-for="r in rules" :key="r.id">
        <td>{{ r.name }} <span v-if="!r.enabled" class="pill">paused</span><div class="hint">{{ describe(r.spec) }}</div></td>
        <td>{{ r.spec.source.deviceId ? 'one device' : formatLabels(r.spec.source.labels) }}</td>
        <td><span class="pill" :class="'sev-' + r.spec.severity">{{ r.spec.severity }}</span></td>
        <td>{{ [r.spec.notify.webhook ? 'webhook' : '', ...(r.spec.notify.emails ?? [])].filter(Boolean).join(', ') || 'nobody' }}</td>
        <td class="actions" v-if="canEdit">
          <button class="small" @click="toggle(r)">{{ r.enabled ? 'Pause' : 'Resume' }}</button>
          <button class="danger small" @click="remove(r)">Delete</button>
        </td>
      </tr>
      <tr v-if="!rules.length"><td colspan="5" class="empty">No rules yet.</td></tr>
    </tbody>
  </table>
</template>
