<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, formatLabels, parseLabels, type Device, type DeviceType, type Point, type Workspace } from '../api'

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
  try {
    latest.value = await api.latest(d.id)
  } catch (e) {
    error.value = (e as Error).message
  }
}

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
  </form>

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

  <table class="card">
    <thead><tr><th>Name</th><th>Labels</th><th>Owner</th><th>Access</th></tr></thead>
    <tbody>
      <tr v-for="d in devices" :key="d.id" class="clickable" @click="open(d)">
        <td>{{ d.name }}</td>
        <td><code>{{ formatLabels(d.labels) }}</code></td>
        <td>{{ wsName(d.ownerWorkspace) }}</td>
        <td><span :class="['pill', d.access]">{{ d.access }}</span></td>
      </tr>
      <tr v-if="!devices.length"><td colspan="4" class="empty">No devices.</td></tr>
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
    <button v-if="selected.access === 'owner'" class="danger" @click="remove(selected)">Delete device</button>
  </div>
</template>
