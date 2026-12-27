<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, parseLabels, formatLabels, type Alarm, type AlarmRule, type AlarmSpec, type Incident } from '../api'
import { countAlarms } from '../attention'
import { useWorkspace, when } from '../composables'
import { confirm, say } from '../dialogs'
import { OPS, SEVERITIES, SILENT, describeAlarm } from '../flows/alarm'
import { debounce, useLive } from '../live'
import { ago } from '../widgets/format'
import { hasChildren, hasRole, scope } from '../workspace'
import InsideHint from '../components/InsideHint.vue'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'

const LIMIT = 1000
const rules = ref<AlarmRule[]>([])
const alarms = ref<Alarm[]>([])
const view = ref<'open' | 'all' | 'rules'>('open')
const devices = ref<string[]>([])
const incidents = ref<Record<string, Incident>>({}) // the open ones, by their alarm
const list = (ws: string) => api.alarms(ws, { open: view.value !== 'all', below: true, limit: LIMIT })
const { current, error, ready, canEdit, attempt, reload } = useWorkspace(async (ws) => {
  ;[rules.value, alarms.value] = await Promise.all([api.alarmRules(ws), list(ws)])
  incidents.value = Object.fromEntries((await api.incidents(ws, false, 1000).catch(() => [])).filter((i) => i.alarmId).map((i) => [i.alarmId, i]))
  devices.value = (await api.listDevices().catch(() => [])).filter((d) => scope.value.has(d.ownerWorkspace)).map((d) => d.id)
})
watch(view, reload)

// Raised, cleared and acknowledged alarms show up without reloading.
const reloadAlarms = debounce(async () => {
  if (current.value) alarms.value = await list(current.value).catch(() => alarms.value)
  countAlarms()
}, 500)
useLive(computed(() => devices.value), (c) => c.k === 'alarm' && reloadAlarms(), reloadAlarms)

// ---- The list ----
const search = ref('')
const severity = ref('')
const unacked = ref(false)
const found = computed(() => {
  const q = search.value.trim().toLowerCase()
  return alarms.value.filter(
    (a) =>
      (!severity.value || a.severity === severity.value) &&
      (!unacked.value || !a.ackedAt) &&
      (!q || `${a.ruleName} ${a.resourceName} ${a.workspaceName}`.toLowerCase().includes(q)),
  )
})
const SIZE = 50
const page = ref(0)
watch([search, severity, unacked, view, current], () => (page.value = 0))
watch(() => found.value.length, (n) => page.value * SIZE >= n && (page.value = Math.max(0, Math.ceil(n / SIZE) - 1)))

const ack = (a: Alarm) => attempt(() => api.ackAlarm(a.id), 'Alarm acknowledged')
const waiting = computed(() => found.value.filter((a) => !a.ackedAt && hasRole(a.workspaceId, 'editor')))
async function ackAll() {
  const todo = waiting.value
  if (!(await confirm(`Acknowledge ${todo.length} alarms?`, { text: 'This covers the alarms the filters show. They stay open until their condition ends.', action: 'Acknowledge', danger: false }))) return
  let failed = 0
  for (let i = 0; i < todo.length; i += 8) await Promise.all(todo.slice(i, i + 8).map((a) => api.ackAlarm(a.id).catch(() => failed++)))
  say(`${todo.length - failed} alarms acknowledged`)
  await reload()
  if (failed) error.value = `${failed} alarms could not be acknowledged.`
}

// ---- Rules ----
const blank = () => ({ name: '', labels: '', stream: '', op: 'gt', value: 0, for: '5m', severity: 'warning', webhook: '', emails: '' })
const form = ref(blank())
const adding = ref(false)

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
  if (await attempt(() => api.createAlarmRule(current.value, { name: f.name, spec }), `Created ${f.name}`)) {
    form.value = blank()
    adding.value = false
    view.value = 'rules'
  }
}
const toggle = (r: AlarmRule) => attempt(() => api.updateAlarmRule({ ...r, enabled: !r.enabled }), r.enabled ? `Paused ${r.name}` : `Resumed ${r.name}`)
async function remove(r: AlarmRule) {
  if (await confirm(`Delete the rule ${r.name}?`, { text: 'Its alarm history goes too.' })) await attempt(() => api.deleteAlarmRule(r.id), `Deleted ${r.name}`)
}
</script>

<template>
  <PageHead title="Alarms" scoped>
    <template v-if="canEdit" #actions><button @click="adding = true">New rule</button></template>
  </PageHead>
  <p v-if="error && !adding" class="error">{{ error }}</p>

  <div class="tabs" role="tablist">
    <button type="button" role="tab" :aria-selected="view === 'open'" @click="view = 'open'">Open</button>
    <button type="button" role="tab" :aria-selected="view === 'all'" @click="view = 'all'">History</button>
    <button type="button" role="tab" :aria-selected="view === 'rules'" @click="view = 'rules'">Rules <small>{{ rules.length }}</small></button>
  </div>

  <template v-if="view !== 'rules'">
    <div class="toolbar">
      <input v-model="search" type="search" placeholder="Search by device, rule or workspace" aria-label="Search alarms" />
      <select v-model="severity" aria-label="Severity"><option value="">Any severity</option><option v-for="s in [...SEVERITIES].reverse()" :key="s">{{ s }}</option></select>
      <label class="check"><input v-model="unacked" type="checkbox" /> Not acknowledged</label>
      <button v-if="view === 'open' && waiting.length > 1" class="secondary push" @click="ackAll">Acknowledge all {{ waiting.length }}</button>
    </div>
    <table class="card">
      <thead><tr><th>Severity</th><th>Device</th><th>Rule</th><th v-if="hasChildren" class="opt">Workspace</th><th>Raised</th><th class="n opt">Value</th><th></th></tr></thead>
      <tbody>
        <tr v-for="a in found.slice(page * SIZE, (page + 1) * SIZE)" :key="a.id">
          <td><span class="pill" :class="'sev-' + a.severity">{{ a.severity }}</span></td>
          <td><RouterLink class="name" :to="{ path: '/devices', query: { device: a.resourceId } }">{{ a.resourceName }}</RouterLink></td>
          <td>{{ a.ruleName }}</td>
          <td v-if="hasChildren" class="opt">{{ a.workspaceName }}</td>
          <td class="nowrap"><span :title="when(a.raisedAt)">{{ ago(a.raisedAt) }}</span><div v-if="a.clearedAt" class="hint" :title="when(a.clearedAt)">cleared {{ ago(a.clearedAt) }}</div></td>
          <td class="n opt">{{ a.raiseValue ?? '' }}</td>
          <td class="actions">
            <span v-if="a.ackedAt" class="muted" :title="when(a.ackedAt)">acknowledged</span>
            <button v-else-if="hasRole(a.workspaceId, 'editor')" class="small" @click="ack(a)">Acknowledge</button>
            <RouterLink v-if="incidents[a.id]" class="button small" :to="`/incidents/${incidents[a.id]!.id}`">Incident {{ incidents[a.id]!.number }}</RouterLink>
            <RouterLink v-else-if="!a.clearedAt && hasRole(a.workspaceId, 'editor')" class="button small" :to="{ path: '/incidents', query: { alarm: a.id } }">Open incident</RouterLink>
          </td>
        </tr>
        <tr v-if="!found.length">
          <td :colspan="hasChildren ? 7 : 6" class="empty">{{ !ready ? 'Loading…' : alarms.length ? 'No alarm matches the filters.' : view === 'open' ? 'No open alarms.' : 'No alarms so far.' }}</td>
        </tr>
      </tbody>
    </table>
    <Pager v-model="page" :total="found.length" :size="SIZE" />
    <p v-if="alarms.length === LIMIT" class="hint">Only the newest {{ LIMIT.toLocaleString() }} are listed.</p>
  </template>

  <template v-else>
    <p class="hint">
      A rule watches a stream on every matching device, raw or worked out by a flow. It raises an alarm once the condition has held for the set
      time, and clears it when the condition ends.
    </p>
    <table class="card">
      <thead><tr><th>Rule</th><th>Devices</th><th>Severity</th><th>Notifies</th><th></th></tr></thead>
      <tbody>
        <tr v-for="r in rules" :key="r.id">
          <td>{{ r.name }} <span v-if="!r.enabled" class="pill">paused</span><div class="hint">{{ describeAlarm(r.spec) }}</div></td>
          <td>{{ r.spec.source.deviceId ? 'one device' : formatLabels(r.spec.source.labels) + (r.spec.except ? `, except ${formatLabels(r.spec.except)}` : '') }}</td>
          <td><span class="pill" :class="'sev-' + r.spec.severity">{{ r.spec.severity }}</span></td>
          <td>{{ [r.spec.notify.webhook ? 'webhook' : '', ...(r.spec.notify.emails ?? [])].filter(Boolean).join(', ') || 'nobody' }}</td>
          <td class="actions" v-if="canEdit">
            <RouterLink class="button small" :to="{ path: '/flows', query: { workspace: current, edit: `alarm:${r.id}` } }">Edit</RouterLink>
            <button class="small" @click="toggle(r)">{{ r.enabled ? 'Pause' : 'Resume' }}</button>
            <button class="danger small" @click="remove(r)">Delete</button>
          </td>
        </tr>
        <tr v-if="!rules.length"><td colspan="5" class="empty">No rules in this workspace yet.</td></tr>
      </tbody>
    </table>
    <InsideHint v-if="ready && !rules.length" />
  </template>

  <Modal v-if="adding" title="New alarm rule" wide v-model:error="error" @close="adding = false">
    <p class="hint">
      Want to see when it would have gone off? <RouterLink :to="{ path: '/flows', query: { workspace: current, new: 'alarm' } }">Build it on the flow map</RouterLink> with a chart.
    </p>
    <form class="form" @submit.prevent="create">
      <label>Name <input v-model="form.name" required placeholder="Freezer too warm" /></label>
      <label class="wide">Devices with labels <input v-model="form.labels" required placeholder="room=cold" /></label>
      <label>Stream <input v-model="form.stream" required placeholder="temperature" /></label>
      <label>When <select v-model="form.op"><option v-for="[v, l] in OPS" :key="v" :value="v">{{ l }}</option></select></label>
      <label v-if="form.op !== SILENT">Value <input v-model.number="form.value" type="number" step="any" required /></label>
      <label>For <input v-model="form.for" size="6" placeholder="5m" :required="form.op === SILENT" /></label>
      <label>Severity <select v-model="form.severity"><option v-for="s in SEVERITIES" :key="s">{{ s }}</option></select></label>
      <label class="wide">Webhook URL <input v-model="form.webhook" type="url" placeholder="https://hooks.example.com/alarms" /></label>
      <label class="wide">Email to <input v-model="form.emails" placeholder="ops@example.com, oncall@example.com" /></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit">Create rule</button></div>
    </form>
  </Modal>
</template>
