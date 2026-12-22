<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, formatLabels, parseLabels, type Command, type Device, type DeviceType, type Point, type Workspace } from '../api'
import AttributesPanel from '../components/AttributesPanel.vue'
import LoRaWANPanel from '../components/LoRaWANPanel.vue'
import { debounce, useLive, type Change } from '../live'

const devices = ref<Device[]>([])
const workspaces = ref<Workspace[]>([])
const filter = ref('')
const error = ref('')

const form = ref({ workspaceId: '', name: '', labels: '', deviceTypeId: '' })
const types = ref<DeviceType[]>([])
watch(
  () => form.value.workspaceId,
  async (ws) => {
    form.value.deviceTypeId = ''
    types.value = ws ? await api.deviceTypes(ws).catch(() => []) : []
  },
)
const newToken = ref<{ name: string; token: string } | null>(null)
const selected = ref<Device | null>(null)
const latest = ref<Record<string, Point>>({})

const editable = computed(() => workspaces.value.filter((w) => ['owner', 'admin', 'editor'].includes(w.role ?? '')))
const wsName = (id: string) => workspaces.value.find((w) => w.id === id)?.name ?? 'another workspace'

async function load() {
  error.value = ''
  try {
    ;[devices.value, workspaces.value] = await Promise.all([api.listDevices(parseLabels(filter.value)), api.listWorkspaces()])
    if (!form.value.workspaceId && editable.value[0]) form.value.workspaceId = editable.value[0].id
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function create() {
  error.value = ''
  try {
    const f = form.value
    const out = await api.createDevice({ workspaceId: f.workspaceId, name: f.name, labels: parseLabels(f.labels), deviceTypeId: f.deviceTypeId || undefined })
    newToken.value = { name: out.device.name, token: out.token }
    form.value.name = ''
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function open(d: Device) {
  selected.value = d
  latest.value = {}
  commands.value = []
  cmdNames.value = []
  cmd.value = { name: '', params: '{}', ttl: '1h' }
  try {
    latest.value = await api.latest(d.id)
    commands.value = await api.commands(d.id).catch(() => [])
    if (d.deviceTypeId && d.access === 'owner') {
      const ts = await api.deviceTypes(d.ownerWorkspace).catch(() => [])
      const spec = ts.find((t) => t.id === d.deviceTypeId)?.spec
      cmdNames.value = ((spec?.commands ?? []) as { name: string }[]).map((c) => c.name)
    }
  } catch (e) {
    error.value = (e as Error).message
  }
}

// Live: the open device's values, attributes and commands update as they change.
const attrBump = ref(0)
const liveIds = computed(() => (selected.value ? [selected.value.id] : []))
const reloadLatest = debounce(async () => {
  if (selected.value) latest.value = await api.latest(selected.value.id).catch(() => latest.value)
}, 300)
function onLive(c: Change) {
  if (c.k === 'data') reloadLatest()
  else if (c.k === 'command') refreshCommands()
  else if (c.k === 'attributes') attrBump.value++
}
useLive(liveIds, onLive, () => {
  reloadLatest()
  refreshCommands()
  attrBump.value++
})

// ---- commands ----
const commands = ref<Command[]>([])
const cmdNames = ref<string[]>([])
const cmd = ref({ name: '', params: '{}', ttl: '1h' })
async function sendCommand() {
  const d = selected.value
  if (!d) return
  error.value = ''
  try {
    const params = cmd.value.params.trim() ? JSON.parse(cmd.value.params) : {}
    await api.sendCommand(d.id, { name: cmd.value.name, params, ttl: cmd.value.ttl })
    commands.value = await api.commands(d.id)
  } catch (e) {
    error.value = e instanceof SyntaxError ? 'Parameters must be a JSON object.' : (e as Error).message
  }
}
async function refreshCommands() {
  if (selected.value) commands.value = await api.commands(selected.value.id).catch(() => commands.value)
}
async function cancelCommand(c: Command) {
  error.value = ''
  try {
    await api.cancelCommand(c.id)
    if (selected.value) commands.value = await api.commands(selected.value.id)
  } catch (e) {
    error.value = (e as Error).message
  }
}
const short = (v: unknown) => {
  const t = JSON.stringify(v)
  return t.length > 60 ? t.slice(0, 57) + '…' : t
}
const showResult = (c: Command) => (c.error ? c.error : c.result === undefined ? '' : JSON.stringify(c.result))

async function remove(d: Device) {
  if (!window.confirm(`Delete ${d.name} and all its data?`)) return
  try {
    await api.deleteDevice(d.id)
    selected.value = null
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

// ---- moving to another workspace ----
const moveTo = ref('')
const isAdmin = (id: string) => ['owner', 'admin'].includes(workspaces.value.find((w) => w.id === id)?.role ?? '')
const moveTargets = computed(() =>
  selected.value && isAdmin(selected.value.ownerWorkspace) ? workspaces.value.filter((w) => w.id !== selected.value!.ownerWorkspace && isAdmin(w.id)) : [],
)
async function move(d: Device) {
  const to = wsName(moveTo.value)
  if (!window.confirm(`Move ${d.name} and its history to ${to}? Shares made for this device end.`)) return
  error.value = ''
  try {
    const res = await api.moveDevice(d.id, moveTo.value)
    notice.value = `${d.name} now belongs to ${to}.` + (res.typeCleared ? ' Its device type is not available there, so it was removed.' : '')
    moveTo.value = ''
    selected.value = null
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

// ---- Selecting many devices ----
const picked = ref<string[]>([])
const owned = computed(() => devices.value.filter((d) => d.access === 'owner'))
const allPicked = computed({
  get: () => owned.value.length > 0 && picked.value.length === owned.value.length,
  set: (v: boolean) => (picked.value = v ? owned.value.map((d) => d.id) : []),
})
const bulk = ref({ add: '', remove: '', typeId: '' })
const bulkTypes = ref<DeviceType[]>([])
watch(picked, async (ids) => {
  const ws = devices.value.find((d) => d.id === ids[0])?.ownerWorkspace
  bulkTypes.value = ws ? await api.deviceTypes(ws).catch(() => []) : []
})
async function runBulk(action: 'label' | 'set_type' | 'delete') {
  const ids = picked.value
  if (action === 'delete' && !window.confirm(`Delete ${ids.length} devices and all their data?`)) return
  error.value = ''
  try {
    const res = await api.bulkDevices({
      ids,
      action,
      addLabels: action === 'label' ? parseLabels(bulk.value.add) : undefined,
      removeLabels: action === 'label' ? bulk.value.remove.split(',').map((x) => x.trim()).filter(Boolean) : undefined,
      deviceTypeId: action === 'set_type' ? bulk.value.typeId : undefined,
    })
    notice.value = `${res.changed} of ${ids.length} devices changed.`
    picked.value = []
    bulk.value = { add: '', remove: '', typeId: '' }
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
const notice = ref('')

// ---- CSV import ----
const importing = ref(false)
const csv = ref('')
const preview = ref<Awaited<ReturnType<typeof api.importDevices>> | null>(null)
const imported = ref(false)
async function readCsv(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (f) {
    csv.value = await f.text()
    preview.value = null
    imported.value = false
  }
}
async function runImport(dryRun: boolean) {
  error.value = ''
  try {
    preview.value = await api.importDevices(form.value.workspaceId, csv.value, dryRun)
    imported.value = !dryRun
    if (!dryRun) await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
function downloadTokens() {
  const rows = [['name', 'id', 'token'], ...(preview.value?.created ?? []).map((c) => [c.name, c.id ?? '', c.token ?? ''])]
  const text = rows.map((r) => r.map((v) => `"${v.replace(/"/g, '""')}"`).join(',')).join('\n')
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([text], { type: 'text/csv' }))
  a.download = 'device-tokens.csv'
  a.click()
  URL.revokeObjectURL(a.href)
}

onMounted(load)
</script>

<template>
  <h1>Devices</h1>
  <p>Devices you own through your workspaces, plus devices other workspaces share with you.</p>

  <form v-if="editable.length" class="card form" @submit.prevent="create">
    <label>
      Workspace
      <select v-model="form.workspaceId">
        <option v-for="w in editable" :key="w.id" :value="w.id">{{ w.name }}</option>
      </select>
    </label>
    <label>Name <input v-model="form.name" required maxlength="200" placeholder="th-101" /></label>
    <label class="wide">Labels <input v-model="form.labels" placeholder="site=hangar-7, model=th-200" /></label>
    <label v-if="types.length">
      Type
      <select v-model="form.deviceTypeId">
        <option value="">None</option>
        <option v-for="t in types" :key="t.id" :value="t.id">{{ t.name }}</option>
      </select>
    </label>
    <button type="submit" :disabled="!form.name">Add device</button>
    <button type="button" class="link" @click="importing = !importing">Import many from CSV</button>
  </form>

  <div v-if="importing" class="card form detail">
    <h2 class="wide">Import devices into {{ wsName(form.workspaceId) }}</h2>
    <p class="hint wide">
      A CSV with a <code>name</code> column, an optional <code>type</code> column (a device type name) and
      <code>label:&lt;key&gt;</code> columns, for example <code>name,type,label:site</code>. Existing names are skipped.
    </p>
    <label class="wide">File <input type="file" accept=".csv,text/csv" @change="readCsv" /></label>
    <button :disabled="!csv" @click="runImport(true)">Preview</button>
    <button :disabled="!preview || imported" @click="runImport(false)">Import</button>
    <button v-if="imported && preview?.created.length" @click="downloadTokens">Download tokens (shown once)</button>
    <button class="link" @click="importing = false">Close</button>
    <p v-if="preview" class="wide">
      {{ imported ? 'Created' : 'Will create' }} {{ preview.created.length }} device(s), skipped {{ preview.skipped.length }}.
    </p>
    <table v-if="preview?.skipped.length" class="wide">
      <thead><tr><th>Line</th><th>Name</th><th>Skipped because</th></tr></thead>
      <tbody><tr v-for="s in preview.skipped" :key="s.line"><td>{{ s.line }}</td><td>{{ s.name }}</td><td>{{ s.reason }}</td></tr></tbody>
    </table>
  </div>

  <div v-if="newToken" class="card notice">
    <strong>{{ newToken.name }}</strong> was created. Copy its access token now; it is not shown again.
    <code class="token">{{ newToken.token }}</code>
    <p class="hint">
      HTTP: <code>POST /api/v1/ingest</code> with <code>Authorization: Device &lt;token&gt;</code>.
      MQTT: username = token, topic <code>sm/v1/streams</code>, body <code>{"temperature": 21.5}</code>.
    </p>
    <button class="link" @click="newToken = null">Done</button>
  </div>

  <form class="filter" @submit.prevent="load">
    <input v-model="filter" placeholder="Filter by labels, e.g. site=hangar-7" />
    <button type="submit">Filter</button>
  </form>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="notice" class="hint">{{ notice }}</p>

  <div v-if="picked.length" class="card form editbar">
    <strong>{{ picked.length }} selected</strong>
    <label>Add labels <input v-model="bulk.add" placeholder="zone=a" /></label>
    <label>Remove labels <input v-model="bulk.remove" placeholder="old_key" size="10" /></label>
    <button class="small" :disabled="!bulk.add && !bulk.remove" @click="runBulk('label')">Apply labels</button>
    <label>
      Type
      <select v-model="bulk.typeId">
        <option value="">None</option>
        <option v-for="t in bulkTypes" :key="t.id" :value="t.id">{{ t.name }}</option>
      </select>
    </label>
    <button class="small" @click="runBulk('set_type')">Set type</button>
    <button class="danger small" @click="runBulk('delete')">Delete</button>
  </div>

  <table class="card">
    <thead><tr><th><input v-model="allPicked" type="checkbox" aria-label="Select all owned devices" /></th><th>Name</th><th>Labels</th><th>Owner</th><th>Access</th></tr></thead>
    <tbody>
      <tr v-for="d in devices" :key="d.id" class="clickable" @click="open(d)">
        <td @click.stop><input v-if="d.access === 'owner'" v-model="picked" type="checkbox" :value="d.id" :aria-label="'Select ' + d.name" /></td>
        <td>{{ d.name }}</td>
        <td><code>{{ formatLabels(d.labels) }}</code></td>
        <td>{{ wsName(d.ownerWorkspace) }}</td>
        <td><span :class="['pill', d.access]">{{ d.access }}</span></td>
      </tr>
      <tr v-if="!devices.length"><td colspan="5" class="empty">No devices.</td></tr>
    </tbody>
  </table>

  <div v-if="selected" class="card detail">
    <h2>{{ selected.name }}</h2>
    <table>
      <thead><tr><th>Stream</th><th>Latest value</th><th>At</th></tr></thead>
      <tbody>
        <tr v-for="(p, name) in latest" :key="name">
          <td><code>{{ name }}</code></td>
          <td>{{ p.value }}</td>
          <td>{{ new Date(p.ts).toLocaleString() }}</td>
        </tr>
        <tr v-if="!Object.keys(latest).length"><td colspan="3" class="empty">No data you can see yet.</td></tr>
      </tbody>
    </table>
    <AttributesPanel :bump="attrBump" :resource-id="selected.id" :is-device="true" :can-server="selected.access === 'owner'" :can-shared="true" />
    <LoRaWANPanel :device-id="selected.id" :can-manage="selected.access === 'owner'" @sent="refreshCommands" />
    <h3>Commands</h3>
    <form class="form" @submit.prevent="sendCommand">
      <label>
        Command
        <input v-model="cmd.name" required list="cmd-names" placeholder="reboot" />
        <datalist id="cmd-names"><option v-for="n in cmdNames" :key="n" :value="n" /></datalist>
      </label>
      <label class="wide">Parameters (JSON) <input v-model="cmd.params" placeholder='{"delay": 5}' /></label>
      <label>Give up after <input v-model="cmd.ttl" size="6" /></label>
      <button type="submit">Send</button>
    </form>
    <table>
      <thead><tr><th>Command</th><th>Status</th><th>Sent</th><th>Result</th><th></th></tr></thead>
      <tbody>
        <tr v-for="c in commands" :key="c.id">
          <td><code>{{ c.name }}</code> <span class="hint" :title="JSON.stringify(c.params)">{{ short(c.params) }}</span></td>
          <td><span :class="['pill', c.status]">{{ c.status }}</span></td>
          <td>{{ new Date(c.createdAt).toLocaleString() }}</td>
          <td :class="{ error: c.error }" :title="showResult(c)">{{ showResult(c).slice(0, 80) }}</td>
          <td class="actions">
            <button v-if="c.status === 'queued' || c.status === 'sent'" class="small" @click="cancelCommand(c)">Cancel</button>
          </td>
        </tr>
        <tr v-if="!commands.length"><td colspan="5" class="empty">No commands sent.</td></tr>
      </tbody>
    </table>
    <form v-if="moveTargets.length" class="form" @submit.prevent="move(selected)">
      <label>
        Move to another workspace
        <select v-model="moveTo" required>
          <option value="" disabled>Choose</option>
          <option v-for="w in moveTargets" :key="w.id" :value="w.id">{{ w.name }}</option>
        </select>
      </label>
      <button type="submit" :disabled="!moveTo">Move</button>
    </form>
    <button v-if="selected.access === 'owner'" class="danger" @click="remove(selected)">Delete device</button>
  </div>
</template>
