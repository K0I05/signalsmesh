<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, parseLabels, type Device, type DeviceType } from '../api'
import { PULSE, pulseOf } from '../attention'
import { when } from '../composables'
import { confirm, copyText, say } from '../dialogs'
import { applied } from '../profiles'
import { ago } from '../widgets/format'
import { current, hasRole, loadWorkspaces, nameOf, tree } from '../workspace'
import DevicePanel from '../components/DevicePanel.vue'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'
import StationFinder from '../components/StationFinder.vue'
import ScopeTabs, { type Scope } from '../components/ScopeTabs.vue'

const route = useRoute()
const router = useRouter()
const devices = ref<Device[]>([])
const error = ref('')
const loading = ref(true)
const editable = computed(() => tree.value.filter((t) => hasRole(t.ws.id, 'editor')))

async function load() {
  try {
    ;[devices.value] = await Promise.all([api.listDevices({}, true), loadWorkspaces()])
    if (!current.value) where.value = 'all' // in no workspace: only shares
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
  loading.value = false
}
const timer = setInterval(() => !document.hidden && load(), 60000)
onUnmounted(() => clearInterval(timer))

// ---- Which devices are listed ----
const startScope = String(route.query.scope ?? '')
const where = ref<Scope>(startScope === 'shared' || startScope === 'all' ? startScope : 'here')
const inScope = ref<Device[]>([])
const search = ref(String(route.query.q ?? ''))
const STATUS = { '': 'Any status', alarm: 'With open alarms', live: PULSE.live, quiet: PULSE.quiet, never: PULSE.never }
const status = ref(String(route.query.status ?? '') in STATUS ? String(route.query.status ?? '') : '')
// "kind=fridge north" finds devices with that label and "north" in their
// name or in any label.
const found = computed(() => {
  const words = search.value.toLowerCase().split(/[\s,]+/).filter(Boolean)
  return inScope.value.filter((d) => {
    if (status.value === 'alarm' ? !d.openAlarms : status.value && (d.access !== 'owner' || pulseOf(d) !== status.value)) return false
    const labels = Object.entries(d.labels).map(([k, v]) => `${k}=${v}`.toLowerCase())
    const name = d.name.toLowerCase()
    return words.every((w) => (w.includes('=') ? labels.some((l) => (w.endsWith('=') ? l.startsWith(w) : l === w)) : name.includes(w) || d.id === w || labels.some((l) => l.includes(w))))
  })
})
function addLabel(k: string, v: string) {
  const w = `${k}=${v}`
  if (!search.value.split(/[\s,]+/).includes(w)) search.value = `${search.value.trim()} ${w}`.trim()
}

type Column = 'name' | 'workspace' | 'seen'
const sort = ref<{ by: Column; down: boolean }>({ by: 'name', down: false })
const sortBy = (by: Column) => (sort.value = { by, down: sort.value.by === by ? !sort.value.down : by === 'seen' })
const arrow = (by: Column) => (sort.value.by !== by ? undefined : sort.value.down ? 'descending' : 'ascending')
const collator = new Intl.Collator(undefined, { numeric: true })
const sorted = computed(() => {
  const key = { name: (d: Device) => d.name, workspace: (d: Device) => nameOf(d.ownerWorkspace), seen: (d: Device) => d.lastSeen ?? '' }[sort.value.by]
  const sign = sort.value.down ? -1 : 1
  return [...found.value].sort((a, b) => sign * collator.compare(key(a), key(b)) || collator.compare(a.name, b.name))
})
const SIZE = 50
const page = ref(0)
watch([search, status, where, current, sort], () => (page.value = 0))
const rows = computed(() => sorted.value.slice(page.value * SIZE, (page.value + 1) * SIZE))
watch(() => sorted.value.length, (n) => page.value * SIZE >= n && (page.value = Math.max(0, Math.ceil(n / SIZE) - 1)))

// ---- One device, in the address so it can be linked to ----
const outside = ref<Device | null>(null) // opened by link, not in the list
const selected = computed(() => devices.value.find((d) => d.id === route.query.device) ?? (outside.value?.id === route.query.device ? outside.value : null))
const open = (d: Device) => router.push({ query: { ...route.query, device: d.id, tab: undefined } })
const close = () => router.replace({ query: { ...route.query, device: undefined } })
watch(
  [() => route.query.device, loading],
  async ([id, wait]) => {
    if (!id || wait || selected.value) return
    try {
      outside.value = await api.getResource(String(id))
    } catch {
      error.value = 'That device does not exist, or you cannot see it.'
      close()
    }
  },
  { immediate: true },
)

// ---- Adding ----
const adding = ref(false)
const form = ref({ workspaceId: '', name: '', labels: '', deviceTypeId: '' })
const types = ref<DeviceType[]>([])
const newToken = ref<{ name: string; token: string } | null>(null)
watch(
  () => form.value.workspaceId,
  async (ws) => {
    form.value.deviceTypeId = ''
    types.value = ws ? await api.deviceTypes(ws).catch(() => []) : []
  },
)
const useCurrent = () => (form.value.workspaceId = hasRole(current.value, 'editor') ? current.value : (editable.value[0]?.ws.id ?? ''))
function startAdding() {
  useCurrent()
  newToken.value = null
  adding.value = true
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
const example = computed(
  () => `curl -X POST ${location.origin}/api/v1/ingest \\\n  -H "Authorization: Device ${newToken.value?.token}" \\\n  -d '{"temperature": 21.5}'`,
)

const finding = ref(false) // public stations

// ---- Selecting many devices ----
const picked = ref<string[]>([])
const owned = computed(() => found.value.filter((d) => d.access === 'owner'))
const allPicked = computed({
  get: () => owned.value.length > 0 && picked.value.length === owned.value.length,
  set: (v: boolean) => (picked.value = v ? owned.value.map((d) => d.id) : []),
})
// Only devices that are still listed stay selected, so nothing out of sight is changed.
watch(owned, (list) => {
  const ids = new Set(list.map((d) => d.id))
  if (picked.value.some((id) => !ids.has(id))) picked.value = picked.value.filter((id) => ids.has(id))
})
const bulk = ref({ add: '', remove: '', typeId: '' })
const bulkTypes = ref<DeviceType[]>([])
watch(picked, async (ids) => {
  const ws = devices.value.find((d) => d.id === ids[0])?.ownerWorkspace
  bulkTypes.value = ws ? await api.deviceTypes(ws).catch(() => []) : []
})
async function runBulk(action: 'label' | 'set_type' | 'delete') {
  const ids = picked.value
  if (action === 'delete' && !(await confirm(ids.length === 1 ? 'Delete 1 device?' : `Delete ${ids.length} devices?`, { text: 'All their data goes too. This cannot be undone.' }))) return
  const type = action === 'set_type' ? bulkTypes.value.find((t) => t.id === bulk.value.typeId) : undefined
  const connect = !!type?.spec.connection && (await confirm(`Also give them the connection profile of ${type.name}?`, { text: 'They then share how they are read and how often they should send. Each keeps its own address, user name, password and keys. Without it, they only get the type.', action: 'Give them the profile', danger: false }))
  error.value = ''
  try {
    const res = await api.bulkDevices({
      ids,
      action,
      addLabels: action === 'label' ? parseLabels(bulk.value.add) : undefined,
      removeLabels: action === 'label' ? bulk.value.remove.split(',').map((x) => x.trim()).filter(Boolean) : undefined,
      deviceTypeId: action === 'set_type' ? bulk.value.typeId : undefined,
    })
    say(`${res.changed} of ${ids.length} devices changed.`)
    if (connect) applied(await api.applyDeviceType(type!.id, ids))
    picked.value = []
    bulk.value = { add: '', remove: '', typeId: '' }
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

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

onMounted(async () => {
  await load()
  if (route.query.new && editable.value.length) startAdding()
})
</script>

<template>
  <PageHead title="Devices">
    <template v-if="editable.length" #actions>
      <button class="secondary" @click="useCurrent(), (importing = true)">Import from CSV</button>
      <button class="secondary" @click="useCurrent(), (finding = true)">Add public stations</button>
      <button @click="startAdding">Add device</button>
    </template>
  </PageHead>

  <div class="toolbar">
    <ScopeTabs v-model="where" :items="devices" @shown="inScope = $event" />
    <input v-model="search" type="search" placeholder="Search by name or label, like kind=fridge" aria-label="Search devices" />
    <select v-model="status" aria-label="Status"><option v-for="(l, k) in STATUS" :key="k" :value="k">{{ l }}</option></select>
  </div>
  <p v-if="error && !adding && !importing" class="error">{{ error }}</p>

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
    <button class="link" @click="picked = []">Clear selection</button>
  </div>

  <table class="card">
    <thead>
      <tr>
        <th class="tick"><input v-model="allPicked" type="checkbox" :disabled="!owned.length" :aria-label="`Select all ${owned.length} listed devices you own`" /></th>
        <th :aria-sort="arrow('name')"><button class="sort" @click="sortBy('name')">Name</button></th>
        <th class="opt">Labels</th>
        <th class="opt" :aria-sort="arrow('workspace')"><button class="sort" @click="sortBy('workspace')">Workspace</button></th>
        <th :aria-sort="arrow('seen')"><button class="sort" @click="sortBy('seen')">Last data</button></th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="d in rows" :key="d.id" class="clickable" @click="open(d)">
        <td class="tick" @click.stop><input v-if="d.access === 'owner'" v-model="picked" type="checkbox" :value="d.id" :aria-label="'Select ' + d.name" /></td>
        <td><button class="link name">{{ d.name }}</button> <span v-if="d.openAlarms" class="pill sev-major">{{ d.openAlarms }} alarm{{ d.openAlarms === 1 ? '' : 's' }}</span></td>
        <td class="opt"><button v-for="(v, k) in d.labels" :key="k" class="tag" :title="`Only devices with ${k}=${v}`" @click.stop="addLabel(String(k), v)">{{ k }}={{ v }}</button></td>
        <td class="opt">{{ nameOf(d.ownerWorkspace) || 'another workspace' }} <span v-if="d.access === 'shared'" class="pill shared">shared</span></td>
        <td class="nowrap">
          <template v-if="d.access === 'owner'"><i class="dot" :class="pulseOf(d)" :title="PULSE[pulseOf(d)]"></i><span :title="when(d.lastSeen)">{{ d.lastSeen ? ago(d.lastSeen) : 'never' }}</span></template>
        </td>
      </tr>
      <tr v-if="!rows.length">
        <td colspan="5" class="empty">
          <template v-if="loading">Loading…</template>
          <template v-else-if="search || status">No device matches. <button class="link" @click="(search = ''), (status = '')">Clear the search</button></template>
          <template v-else>No devices here yet.</template>
        </td>
      </tr>
    </tbody>
  </table>
  <Pager v-model="page" :total="sorted.length" :size="SIZE" />

  <DevicePanel v-if="selected" :key="selected.id" :device="selected" :start="route.query.tab === 'calibration' || route.query.tab === 'connection' ? route.query.tab : undefined" @close="close" @changed="load" />

  <StationFinder v-if="finding" :workspace="form.workspaceId" @close="finding = false" @added="load" />

  <Modal help="devices#labels-do-the-work" v-if="adding" :title="newToken ? `${newToken.name} was added` : 'Add a device'" v-model:error="error" @close="adding = false">
    <template v-if="newToken">
      <p>Copy its access token now. It is not shown again.</p>
      <code class="token">{{ newToken.token }}</code>
      <button class="small" @click="copyText(newToken.token)">Copy token</button>
      <h3>Send a first reading</h3>
      <pre class="token">{{ example }}</pre>
      <p class="hint">Over MQTT: the token is the username, the topic is <code>sm/v1/streams</code> and the message is <code>{"temperature": 21.5}</code>.</p>
      <div class="modal-foot">
        <button class="secondary" @click="newToken = null">Add another</button>
        <button @click="adding = false">Done</button>
      </div>
    </template>
    <form v-else class="form" @submit.prevent="create">
      <label class="full">Name <input v-model="form.name" required maxlength="200" placeholder="th-101" autofocus /></label>
      <label class="full">
        Workspace
        <select v-model="form.workspaceId">
          <option v-for="t in editable" :key="t.ws.id" :value="t.ws.id">{{ '\u00a0\u00a0\u00a0'.repeat(t.depth) }}{{ t.ws.name }}</option>
        </select>
      </label>
      <label class="full">Labels <input v-model="form.labels" placeholder="site=hangar-7, model=th-200" /><span class="hint">Dashboards, flows and alarm rules find devices by their labels.</span></label>
      <label v-if="types.length" class="full">
        Type
        <select v-model="form.deviceTypeId">
          <option value="">None</option>
          <option v-for="t in types" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
      </label>
      <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit" :disabled="!form.name">Add device</button></div>
    </form>
  </Modal>

  <Modal help="devices#many-devices-at-once" v-if="importing" :title="`Import devices into ${nameOf(form.workspaceId)}`" wide v-model:error="error" @close="importing = false">
    <div class="form">
    <p class="hint wide">
      A CSV with a <code>name</code> column, an optional <code>type</code> column (a device type name) and
      <code>label:&lt;key&gt;</code> columns, for example <code>name,type,label:site</code>. Existing names are skipped.
    </p>
    <label class="wide">File <input type="file" accept=".csv,text/csv" @change="readCsv" /></label>
    <p v-if="preview" class="wide">
      {{ imported ? 'Created' : 'Will create' }} {{ preview.created.length }} device(s), skipped {{ preview.skipped.length }}.
    </p>
    <table v-if="preview?.skipped.length" class="wide">
      <thead><tr><th>Line</th><th>Name</th><th>Skipped because</th></tr></thead>
      <tbody><tr v-for="s in preview.skipped" :key="s.line"><td>{{ s.line }}</td><td>{{ s.name }}</td><td>{{ s.reason }}</td></tr></tbody>
    </table>
    </div>
    <div class="modal-foot">
      <button class="secondary" @click="importing = false">Close</button>
      <button v-if="!imported" class="secondary" :disabled="!csv" @click="runImport(true)">Preview</button>
      <button v-if="!imported" :disabled="!preview" @click="runImport(false)">Import</button>
      <button v-else-if="preview?.created.length" @click="downloadTokens">Download tokens (shown once)</button>
    </div>
  </Modal>
</template>
