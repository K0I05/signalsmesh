<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, type CommandSpec, type Device, type DeviceType, type StreamSpec, type ValueType } from '../api'
import { useWorkspace } from '../composables'
import EdgeSettings from '../components/EdgeSettings.vue'
import ProfileForm from '../components/ProfileForm.vue'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'
import { confirm, say } from '../dialogs'
import { protocolName } from '../edge'
import { fieldsText } from '../lorawan'
import { applied } from '../profiles'
import { hasRole, nameOf, pick, scope } from '../workspace'
import Modal from '../components/Modal.vue'

const route = useRoute()
const types = ref<DeviceType[]>([])
const devices = ref<Device[]>([])
const { workspaces, current, error, ready, canEdit, reload, attempt } = useWorkspace(async (ws) => {
  const [t, d] = await Promise.all([api.deviceTypes(ws), api.listDevices().catch(() => [])])
  types.value = t
  devices.value = d
})

const TYPES: ValueType[] = ['number', 'bool', 'string', 'json']
const blank = () => ({ name: '', description: '', strict: false, streams: [{ name: '', type: 'number', unit: '' }] as StreamSpec[], commands: [] as CommandSpec[] })
const form = ref(blank())
const adding = ref(false)
const editing = ref<DeviceType | null>(null) // the one that is changed; none for a new one
function open(t: DeviceType | null) {
  editing.value = t
  form.value = t ? { ...blank(), ...JSON.parse(JSON.stringify({ name: t.name, description: t.description, strict: t.spec.strict, streams: t.spec.streams ?? [], commands: t.spec.commands ?? [] })) } : blank()
  adding.value = true
}
const locksOf = (c: CommandSpec) => (c.interlocks ??= [])
const locked = (t: DeviceType) => (t.spec.commands ?? []).filter((c) => c.interlocks?.length).length

async function save() {
  const f = form.value
  const old = editing.value
  const commands = f.commands
    .filter((c) => c.name.trim())
    .map((c) => ({ ...c, name: c.name.trim(), interlocks: (c.interlocks ?? []).filter((l) => l.allow.trim()).map((l) => ({ ...l, when: l.when || undefined, message: l.message || undefined, maxAge: l.maxAge || undefined })) }))
  // What the form does not show, such as attributes, stays as it was.
  const t = { name: f.name, description: f.description, spec: { ...old?.spec, streams: f.streams.filter((s) => s.name.trim()), commands, strict: f.strict } }
  const ok = await attempt(() => (old ? api.updateDeviceType({ id: old.id, ...t }) : api.createDeviceType(current.value, t)), old ? `Saved ${f.name}` : `Created ${f.name}`)
  if (ok) adding.value = false
}

// ---- Looking at one ----
const looking = ref<DeviceType | null>(null)
const canChange = (t: DeviceType) => hasRole(t.workspaceId, 'editor')
// One opened by a link can be of a workspace that is not the present one.
onMounted(async () => {
  if (!route.query.type) return
  try {
    looking.value = await api.deviceType(String(route.query.type))
  } catch (e) {
    error.value = (e as Error).message
  }
})
// How its devices connect.
const connecting = ref<DeviceType | null>(null)
function connect(t: DeviceType) {
  looking.value = null
  connecting.value = t
}
const connection = (t: DeviceType) => {
  const c = t.spec.connection
  return [c?.edge && protocolName(c.edge.section), c?.lorawan && 'LoRaWAN', c?.quietAfter && `quiet after ${c.quietAfter}`, c?.reportEvery && `every ${c.reportEvery}`].filter(Boolean).join(', ')
}
function change(t: DeviceType) {
  looking.value = null
  open(t)
}

// ---- The devices of a type ----
const inScope = computed(() => devices.value.filter((d) => d.access === 'owner' && scope.value.has(d.ownerWorkspace)))
const countOf = (t: DeviceType) => inScope.value.filter((d) => d.deviceTypeId === t.id).length
const giving = ref<DeviceType | null>(null)
const chosen = ref<string[]>([])
const search = ref('')
const candidates = computed(() => {
  const words = search.value.toLowerCase().split(/\s+/).filter(Boolean)
  return inScope.value
    .filter((d) => d.deviceTypeId !== giving.value?.id && hasRole(d.ownerWorkspace, 'editor'))
    .filter((d) => words.every((w) => `${d.name} ${Object.entries(d.labels ?? {}).map(([k, v]) => `${k}=${v}`).join(' ')}`.toLowerCase().includes(w)))
    .sort((a, b) => Number(suits(b)) - Number(suits(a)) || a.name.localeCompare(b.name, undefined, { numeric: true }))
})
// Types of packs say in their description which label their devices have.
const kindOf = (t: DeviceType | null) => t?.description.match(/\bkind=([\w-]+)/)?.[1]
const suits = (d: Device) => !!kindOf(giving.value) && d.labels?.kind === kindOf(giving.value)
const typeName = (d: Device) => types.value.find((t) => t.id === d.deviceTypeId)?.name
function give(t: DeviceType) {
  looking.value = null
  giving.value = t
  search.value = ''
  chosen.value = candidates.value.filter((d) => suits(d) && !d.deviceTypeId).map((d) => d.id)
}
const withProfile = ref(true)
async function giveNow() {
  const t = giving.value!
  let n = 0
  const ok = await attempt(async () => {
    n = (await api.bulkDevices({ ids: chosen.value, action: 'set_type', deviceTypeId: t.id })).changed
    if (t.spec.connection && withProfile.value) applied(await api.applyDeviceType(t.id, chosen.value))
  })
  if (ok) {
    say(n === 1 ? `1 device has the type ${t.name} now.` : `${n} devices have the type ${t.name} now.`)
    giving.value = null
  }
}

async function remove(t: DeviceType) {
  if (!(await confirm(`Delete the device type ${t.name}?`))) return
  await attempt(() => api.deleteDeviceType(t.id))
}
</script>

<template>
  <PageHead title="Device types" scoped>
    A device type describes the streams a kind of device sends, with units. Devices of a strict type reject streams that
    are not listed. Types are shared down the workspace tree, so a type made at the top can be used by every site.
    <template #actions>
      <button v-if="canEdit" @click="open(null)">New device type</button>
    </template>
  </PageHead>
  <p v-if="error && !adding && !giving" class="error">{{ error }}</p>

  <Modal v-if="adding" :title="editing ? `Change ${editing.name}` : 'New device type'" wide v-model:error="error" @close="adding = false">
  <form class="form" @submit.prevent="save">
    <label>Name <input v-model="form.name" required placeholder="TH-200 sensor" /></label>
    <label class="wide">Description <input v-model="form.description" /></label>
    <label class="check wide"><input v-model="form.strict" type="checkbox" /> Strict: reject streams that are not listed here</label>
    <table class="wide">
      <thead><tr><th>Stream</th><th>Type</th><th>Unit</th><th>What it is</th><th></th></tr></thead>
      <tbody>
        <tr v-for="(s, i) in form.streams" :key="i">
          <td><input v-model="s.name" placeholder="temperature" /></td>
          <td><select v-model="s.type"><option v-for="t in TYPES" :key="t">{{ t }}</option></select></td>
          <td><input v-model="s.unit" placeholder="°C" /></td>
          <td><input v-model="s.description" maxlength="500" aria-label="What it is" /></td>
          <td><button type="button" class="link" @click="form.streams.splice(i, 1)">Remove</button></td>
        </tr>
      </tbody>
    </table>
    <button type="button" class="secondary small" @click="form.streams.push({ name: '', type: 'number', unit: '' })">Add stream</button>
    <h3 class="full">Commands</h3>
    <p class="hint full">
      If any are listed, only those can be sent. An interlock is a condition that must hold for a command to be sent, by people and automations alike.
      It looks at the device's own readings, such as <code>level &gt; 20 &amp;&amp; door == 0</code>, and refuses if one of them is unknown or old. It helps against mistakes; the
      equipment still needs its own protection.
    </p>
    <div v-for="(c, i) in form.commands" :key="'c' + i" class="full card type-command">
      <div class="actions">
        <label>Command <input v-model="c.name" required placeholder="start_pump" /></label>
        <button type="button" class="secondary small" @click="locksOf(c).push({ allow: '' })">Add interlock</button>
        <button type="button" class="link" @click="form.commands.splice(i, 1)">Remove</button>
      </div>
      <div v-for="(l, j) in c.interlocks ?? []" :key="j" class="type-lock">
        <label>Needs <input v-model="l.allow" required placeholder="level > 20" /></label>
        <label>Only when (optional) <input v-model="l.when" placeholder="params.value == true" /></label>
        <label>Tell the operator <input v-model="l.message" maxlength="300" placeholder="The tank is too low" /></label>
        <label>Readings no older than <input v-model="l.maxAge" size="5" placeholder="5m" /></label>
        <button type="button" class="link" @click="c.interlocks!.splice(j, 1)">Remove</button>
      </div>
    </div>
    <button type="button" class="secondary small" @click="form.commands.push({ name: '' })">Add command</button>
    <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit">{{ editing ? 'Save changes' : 'Create type' }}</button></div>
  </form>
  </Modal>

  <Modal v-if="looking" :title="looking.name" wide @close="looking = null">
    <p v-if="looking.description">{{ looking.description }}</p>
    <p class="type-facts muted">
      <span>Belongs to {{ nameOf(looking.workspaceId) || 'another workspace' }}</span>
      <span>{{ looking.spec.strict ? 'Strict: streams that are not listed are refused' : 'Not strict: other streams come in too' }}</span>
    </p>
    <table v-if="looking.spec.streams?.length">
      <thead><tr><th>Stream</th><th>Type</th><th>Unit</th><th>What it is</th></tr></thead>
      <tbody><tr v-for="s in looking.spec.streams" :key="s.name"><td><code>{{ s.name }}</code></td><td>{{ s.type }}</td><td>{{ s.unit }}</td><td>{{ s.description }}</td></tr></tbody>
    </table>
    <template v-if="looking.spec.commands?.length">
      <h3>Commands</h3>
      <table>
        <thead><tr><th>Command</th><th>Parameters</th><th>Interlocks</th></tr></thead>
        <tbody>
          <tr v-for="c in looking.spec.commands" :key="c.name">
            <td><code>{{ c.name }}</code></td>
            <td>{{ (c.params ?? []).map((p) => `${p.name} (${p.type})`).join(', ') }}</td>
            <td><div v-for="(l, i) in c.interlocks ?? []" :key="i"><code>{{ l.allow }}</code>{{ l.when ? ` when ${l.when}` : '' }}</div></td>
          </tr>
        </tbody>
      </table>
    </template>
    <h3>Connection profile</h3>
    <template v-if="looking.spec.connection">
      <p class="hint">Its devices share these settings. Each has its own address, user name, password and keys.</p>
      <template v-if="looking.spec.connection.edge">
        <p>Read by an edge node: <strong>{{ protocolName(looking.spec.connection.edge.section) }}</strong></p>
        <EdgeSettings :section="looking.spec.connection.edge.section" :spec="looking.spec.connection.edge.spec" />
      </template>
      <p v-if="looking.spec.connection.lorawan">LoRaWAN, class {{ looking.spec.connection.lorawan.class }}, payload {{ looking.spec.connection.lorawan.codec.format || 'hex' }}
        <code v-if="looking.spec.connection.lorawan.codec.fields" class="token">{{ fieldsText(looking.spec.connection.lorawan.codec.fields) }}</code></p>
      <p v-if="looking.spec.connection.quietAfter || looking.spec.connection.reportEvery">{{ [looking.spec.connection.quietAfter && `Quiet after ${looking.spec.connection.quietAfter}`, looking.spec.connection.reportEvery && `expected every ${looking.spec.connection.reportEvery}`].filter(Boolean).join(', ') }}</p>
    </template>
    <p v-else class="hint">None yet. With one, many devices share how they are read, and one change reaches all of them.</p>
    <p v-if="!canChange(looking)" class="hint">Editors of {{ nameOf(looking.workspaceId) || 'its workspace' }} can change it.</p>
    <div class="modal-foot">
      <button v-if="canEdit" type="button" class="secondary" @click="give(looking)">Give to devices</button>
      <button v-if="canChange(looking)" type="button" class="secondary" @click="connect(looking)">{{ looking.spec.connection ? 'Change the connection' : 'Set up a connection' }}</button>
      <button v-if="canChange(looking)" type="button" @click="change(looking)">Change</button>
    </div>
  </Modal>

  <ProfileForm v-if="connecting" :key="connecting.id" :type="connecting" @close="connecting = null" @saved="reload" />

  <Modal help="devices#device-types-and-assets" v-if="giving" :title="`Which devices are of the type ${giving.name}?`" v-model:error="error" @close="giving = null">
    <form class="form" @submit.prevent="giveNow">
      <p v-if="kindOf(giving)" class="hint full">Those with the label <code>kind={{ kindOf(giving) }}</code> and no type yet are chosen already.</p>
      <p v-if="giving.spec.strict" class="card notice full">This type is strict: readings of these devices with streams that it does not list will be refused.</p>
      <label v-if="giving.spec.connection" class="check full"><input v-model="withProfile" type="checkbox" /> Also give them its connection profile: {{ connection(giving) }}. They keep their addresses, passwords and keys.</label>
      <label class="full">Find <input v-model="search" type="search" placeholder="name or label" /></label>
      <div v-if="candidates.length > 1" class="full actions connection-acts">
        <button type="button" class="small secondary" @click="chosen = [...new Set([...chosen, ...candidates.map((d) => d.id)])]">{{ search ? `Choose all ${candidates.length} found` : `Choose all ${candidates.length}` }}</button>
        <button v-if="chosen.length" type="button" class="link" @click="chosen = []">Choose none</button>
      </div>
      <div class="full type-devices">
        <label v-for="d in candidates" :key="d.id"><input v-model="chosen" type="checkbox" :value="d.id" /> <span>{{ d.name }} <span class="hint">{{ [d.labels?.kind && `kind=${d.labels.kind}`, typeName(d) && `now ${typeName(d)}`].filter(Boolean).join(', ') }}</span></span></label>
        <p v-if="!candidates.length" class="empty">No other devices here.</p>
      </div>
      <div class="modal-foot"><button type="button" class="secondary" @click="giving = null">Cancel</button><button type="submit" :disabled="!chosen.length">{{ chosen.length === 1 ? 'Give it to 1 device' : `Give it to ${chosen.length} devices` }}</button></div>
    </form>
  </Modal>

  <table class="card">
    <thead><tr><th>Name</th><th>Streams</th><th class="opt">Commands</th><th class="opt">Connection</th><th class="n">Devices</th><th></th></tr></thead>
    <tbody>
      <tr v-for="t in types" :key="t.id">
        <td><button type="button" class="link name" @click="looking = t">{{ t.name }}</button><div class="hint">{{ t.description }}</div></td>
        <td>{{ t.spec.streams.slice(0, 8).map((s) => s.name + (s.unit ? ` (${s.unit})` : '')).join(', ') }}<button v-if="t.spec.streams.length > 8" type="button" class="link hint" @click="looking = t">, and {{ t.spec.streams.length - 8 }} more</button><div v-if="t.spec.strict" class="hint">strict: no others</div></td>
        <td class="opt">{{ (t.spec.commands ?? []).map((c) => c.name).join(', ') }}<div v-if="locked(t)" class="hint">{{ locked(t) }} with interlocks</div></td>
        <td class="opt"><button v-if="canChange(t)" type="button" class="link" :title="`How ${t.name} devices connect`" @click="connect(t)">{{ connection(t) || 'Set up' }}</button><template v-else>{{ connection(t) }}</template></td>
        <td class="n">{{ countOf(t) }}</td>
        <td class="actions">
          <button v-if="canEdit" class="small secondary" :title="`Choose which devices are of the type ${t.name}`" @click="give(t)">Give to devices</button>
          <button v-if="canChange(t)" class="small" @click="open(t)">Change</button>
          <button v-else class="small secondary" @click="looking = t">Show</button>
          <button v-if="canEdit && t.workspaceId === current" class="danger small" @click="remove(t)">Delete</button>
          <button v-else-if="t.workspaceId !== current" class="link muted" @click="pick(t.workspaceId)">from {{ nameOf(t.workspaceId) || 'a parent' }}</button>
        </td>
      </tr>
      <tr v-if="!types.length"><td colspan="6" class="empty">
        No device types yet. <RouterLink to="/packs">Starter packs</RouterLink> bring some: for road equipment, <em>Roadside equipment types</em>.
      </td></tr>
    </tbody>
  </table>
  <InsideHint v-if="ready && !types.length" />
</template>
