<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, parseLabels, formatLabels, type Alarm, type AlarmRule, type AlarmSpec, type CallRun, type Incident, type Shelf } from '../api'
import { SHELF_TIMES, byCause, byUrgency } from '../alarm'
import { countAlarms } from '../attention'
import { useWorkspace, when } from '../composables'
import { ask, confirm, say } from '../dialogs'
import { OPS, SEVERITIES, SILENT, describeAlarm, tells } from '../flows/alarm'
import { debounce, useLive } from '../live'
import { affected } from '../relations'
import { ago } from '../widgets/format'
import { hasChildren, hasRole, scope } from '../workspace'
import AlertDialog from '../components/AlertDialog.vue'
import AlarmDoubt from '../components/AlarmDoubt.vue'
import CallLists from '../components/CallLists.vue'
import CallListChoice from '../components/CallListChoice.vue'
import CallState from '../components/CallState.vue'
import InsideHint from '../components/InsideHint.vue'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'

const LIMIT = 1000
const rules = ref<AlarmRule[]>([])
const alarms = ref<Alarm[]>([])
const view = ref<'open' | 'shelved' | 'all' | 'rules' | 'calls'>('open')
const shelves = ref<Shelf[]>([])
const devices = ref<string[]>([])
const incidents = ref<Record<string, Incident>>({}) // the open ones, by their alarm
const runs = ref<CallRun[]>([]) // whom the call lists told
const list = (ws: string) => api.alarms(ws, { open: view.value !== 'all', below: true, limit: LIMIT })
const { current, error, ready, canEdit, attempt, reload } = useWorkspace(async (ws) => {
  ;[rules.value, alarms.value, shelves.value] = await Promise.all([api.alarmRules(ws), list(ws), api.shelves(ws)])
  incidents.value = Object.fromEntries((await api.incidents(ws, false, 1000).catch(() => [])).filter((i) => i.alarmId).map((i) => [i.alarmId, i]))
  runs.value = await api.callRuns(ws).catch(() => [])
  devices.value = (await api.listDevices().catch(() => [])).filter((d) => scope.value.has(d.ownerWorkspace)).map((d) => d.id)
})
watch(view, reload)

// Raised, cleared and acknowledged alarms show up without reloading.
const reloadAlarms = debounce(async () => {
  if (current.value) [alarms.value, shelves.value] = await Promise.all([list(current.value), api.shelves(current.value)]).catch(() => [alarms.value, shelves.value] as const)
  countAlarms()
}, 500)
useLive(computed(() => devices.value), (c) => c.k === 'alarm' && reloadAlarms(), reloadAlarms)

// Who was called changes without an alarm changing.
const runOf = computed(() => new Map([...runs.value].reverse().flatMap((r) => r.alarms.map((a) => [a, r] as const))))
const telling = computed(() => runs.value.some((r) => r.state === 'calling'))
const timer = window.setInterval(async () => {
  if (current.value && view.value === 'open' && !document.hidden && (telling.value || alarms.value.some((a) => !a.ackedAt))) runs.value = await api.callRuns(current.value).catch(() => runs.value)
}, 5000)
onUnmounted(() => clearInterval(timer))

// ---- The list ----
const search = ref('')
const severity = ref('')
const unacked = ref(false)
const found = computed(() => {
  const q = search.value.trim().toLowerCase()
  const hits = alarms.value.filter(
    (a) =>
      (view.value === 'all' || !a.shelved) &&
      (!severity.value || a.severity === severity.value) &&
      (!unacked.value || !a.ackedAt) &&
      (!q || `${a.ruleName} ${a.resourceName} ${a.workspaceName}`.toLowerCase().includes(q)),
  )
  return view.value === 'open' ? byCause(byUrgency(hits)) : hits
})
// The alarms that another one in the list explains, which stand below it.
const under = computed(() => {
  const heads = new Set(found.value.map((a) => a.id))
  return new Set(view.value === 'open' ? found.value.filter((a) => a.cause && heads.has(a.cause.id)).map((a) => a.id) : [])
})
const SIZE = 50
const page = ref(0)
watch([search, severity, unacked, view, current], () => (page.value = 0))
watch(() => found.value.length, (n) => page.value * SIZE >= n && (page.value = Math.max(0, Math.ceil(n / SIZE) - 1)))

const ack = (a: Alarm) => attempt(() => api.ackAlarm(a.id), 'Alarm acknowledged')
async function ackWithNote(a: Alarm) {
  const note = await ask(`Acknowledge ${a.ruleName} on ${a.resourceName}?`, { label: 'Note', action: 'Acknowledge' })
  if (note !== null) await attempt(() => api.ackAlarm(a.id, note), 'Alarm acknowledged')
}

// ---- Shelving ----
const shelving = ref<Alarm | null>(null)
const shelf = ref({ for: '8h', reason: '' })
function startShelving(a: Alarm) {
  shelf.value = { for: '8h', reason: a.shelved?.reason ?? '' }
  shelving.value = a
}
async function shelve() {
  const a = shelving.value!
  if (await attempt(() => api.shelveAlarm(a.id, shelf.value), `Shelved ${a.ruleName}`)) {
    shelving.value = null
    countAlarms()
  }
}
async function unshelve(s: Shelf) {
  if (await attempt(() => api.unshelve(s.id), `${s.ruleName} is off the shelf`)) countAlarms()
}
const reading = ref<Alarm['about']>() // the official weather alert behind an alarm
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
const blank = () => ({ name: '', labels: '', stream: '', op: 'gt', value: 0, for: '5m', severity: 'warning', webhook: '', emails: '', callList: '' })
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
      callList: f.callList || undefined,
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
  <p v-if="error && !adding && !shelving" class="error">{{ error }}</p>

  <div class="tabs" role="tablist">
    <button type="button" role="tab" :aria-selected="view === 'open'" @click="view = 'open'">Open</button>
    <button type="button" role="tab" :aria-selected="view === 'shelved'" @click="view = 'shelved'">Shelved <small>{{ shelves.length }}</small></button>
    <button type="button" role="tab" :aria-selected="view === 'all'" @click="view = 'all'">History</button>
    <button type="button" role="tab" :aria-selected="view === 'rules'" @click="view = 'rules'">Rules <small>{{ rules.length }}</small></button>
    <button type="button" role="tab" :aria-selected="view === 'calls'" @click="view = 'calls'">Call lists</button>
  </div>

  <CallLists v-if="view === 'calls' && current" :key="current" :workspace="current" />

  <template v-else-if="view === 'shelved'">
    <p class="hint">
      These alarms are set aside: they are not counted and nobody is told about them. When the time is up, those that are still on come back
      and people are told. Automations run all the same.
    </p>
    <table class="card">
      <thead><tr><th>Alarm</th><th>Device</th><th v-if="hasChildren" class="opt">Workspace</th><th>Why</th><th>Until</th><th></th></tr></thead>
      <tbody>
        <tr v-for="s in shelves" :key="s.id">
          <td>{{ s.ruleName }} <span class="pill" :class="{ waiting: s.open }">{{ s.open ? 'on now' : 'off now' }}</span></td>
          <td><RouterLink class="name" :to="{ path: '/devices', query: { device: s.resourceId } }">{{ s.resourceName }}</RouterLink></td>
          <td v-if="hasChildren" class="opt">{{ s.workspaceName }}</td>
          <td>{{ s.reason }}<div class="hint" :title="when(s.setAt)">{{ s.setBy }}, {{ ago(s.setAt) }}</div></td>
          <td class="nowrap">{{ when(s.until) }}</td>
          <td class="actions"><button v-if="hasRole(s.workspaceId, 'editor')" class="small" @click="unshelve(s)">Take off the shelf</button></td>
        </tr>
        <tr v-if="!shelves.length"><td :colspan="hasChildren ? 6 : 5" class="empty">Nothing is shelved.</td></tr>
      </tbody>
    </table>
  </template>

  <template v-else-if="view !== 'rules'">
    <div class="toolbar">
      <input v-model="search" type="search" placeholder="Search by device, rule or workspace" aria-label="Search alarms" />
      <select v-model="severity" aria-label="Severity"><option value="">Any severity</option><option v-for="s in [...SEVERITIES].reverse()" :key="s">{{ s }}</option></select>
      <label class="check"><input v-model="unacked" type="checkbox" /> Not acknowledged</label>
      <button v-if="view === 'open' && waiting.length > 1" class="secondary push" @click="ackAll">Acknowledge all {{ waiting.length }}</button>
    </div>
    <table class="card">
      <thead><tr><th>Severity</th><th>Device</th><th>Rule</th><th v-if="hasChildren" class="opt">Workspace</th><th>Raised</th><th class="n opt">Value</th><th></th></tr></thead>
      <tbody>
        <tr v-for="a in found.slice(page * SIZE, (page + 1) * SIZE)" :key="a.id" :class="{ 'alarm-under': under.has(a.id) }">
          <td><span class="pill" :class="'sev-' + a.severity">{{ a.severity }}</span></td>
          <td><RouterLink class="name" :to="{ path: '/devices', query: { device: a.resourceId } }">{{ a.resourceName }}</RouterLink></td>
          <td>
            {{ a.ruleName }}<AlarmDoubt :alarm="a" />
            <div v-if="a.cause" class="hint">Likely because of {{ a.cause.ruleName }} on {{ a.cause.resourceName }}</div>
            <div v-if="affected(a.affects)" class="hint">Affects <RouterLink :to="{ path: '/relationships', query: { thing: a.resourceId } }" title="Show how they hang together">{{ affected(a.affects) }}</RouterLink></div>
            <CallState v-if="runOf.get(a.id)" :run="runOf.get(a.id)!" />
            <div v-if="a.about" class="hint">{{ a.about.issuer }} · <button type="button" class="link" @click="reading = a.about">Official text</button></div>
          </td>
          <td v-if="hasChildren" class="opt">{{ a.workspaceName }}</td>
          <td class="nowrap"><RouterLink :to="{ path: '/replay', query: { at: a.raisedAt, thing: a.resourceId } }" :title="`${when(a.raisedAt)}. Look at that moment in replay.`">{{ ago(a.raisedAt) }}</RouterLink><div v-if="a.clearedAt" class="hint" :title="when(a.clearedAt)">cleared {{ ago(a.clearedAt) }}</div></td>
          <td class="n opt">{{ a.raiseValue ?? '' }}</td>
          <td class="actions">
            <span v-if="a.ackedAt" class="muted" :title="when(a.ackedAt)">acknowledged<template v-if="a.ackedByName"> by {{ a.ackedByName }}</template><span v-if="a.ackNote" class="hint alarm-note">{{ a.ackNote }}</span></span>
            <template v-else-if="hasRole(a.workspaceId, 'editor')">
              <button class="small" @click="ack(a)">Acknowledge</button>
              <button class="small secondary" title="Acknowledge with a note" @click="ackWithNote(a)">Note…</button>
            </template>
            <span v-if="a.shelved" class="pill" :title="`${a.shelved.reason} (${a.shelved.setBy})`">shelved</span>
            <button v-if="!a.clearedAt && hasRole(a.workspaceId, 'editor')" class="small secondary" @click="startShelving(a)">Shelve…</button>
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
          <td>{{ tells(r.spec.notify).join(', ') || 'nobody' }}</td>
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

  <AlertDialog v-if="reading" :source="reading.source" :id="reading.alertId" @close="reading = undefined" />
  <Modal help="alarms#work-with-an-alarm" v-if="shelving" v-model:error="error" :title="`Shelve ${shelving.ruleName} on ${shelving.resourceName}`" @close="shelving = null">
    <form class="form" @submit.prevent="shelve">
      <p class="hint full">Until then it is not counted and nobody is told, also when it goes off and comes back. If it is still on when the time is up, people are told again.</p>
      <label>For <select v-model="shelf.for"><option v-for="[d, n] in SHELF_TIMES" :key="d" :value="d">{{ n }}</option></select></label>
      <label class="full">Why <input v-model="shelf.reason" required maxlength="500" placeholder="Sensor is being replaced" autofocus /></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="shelving = null">Cancel</button><button type="submit">Shelve</button></div>
    </form>
  </Modal>

  <Modal help="alarms#make-a-rule" v-if="adding" title="New alarm rule" wide v-model:error="error" @close="adding = false">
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
      <CallListChoice v-model="form.callList" :workspace="current" />
      <label class="wide">Webhook URL <input v-model="form.webhook" type="url" placeholder="https://hooks.example.com/alarms" /></label>
      <label class="wide">Email to <input v-model="form.emails" placeholder="ops@example.com, oncall@example.com" /></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit">Create rule</button></div>
    </form>
  </Modal>
</template>
