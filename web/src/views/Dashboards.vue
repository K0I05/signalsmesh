<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, formatLabels, parseLabels, type Dashboard, type DashboardSpec, type Workspace } from '../api'

const router = useRouter()
const dashboards = ref<Dashboard[]>([])
const workspaces = ref<Workspace[]>([])
const error = ref('')
const form = ref({ workspaceId: '', name: '', labels: '', streams: '', starter: 'device' })
const editable = computed(() => workspaces.value.filter((w) => ['owner', 'admin', 'editor'].includes(w.role ?? '')))
const wsName = (id: string) => workspaces.value.find((w) => w.id === id)?.name ?? 'another workspace'

async function load() {
  error.value = ''
  try {
    ;[dashboards.value, workspaces.value] = await Promise.all([api.dashboards(), api.listWorkspaces()])
    if (!form.value.workspaceId && editable.value[0]) form.value.workspaceId = editable.value[0].id
  } catch (e) {
    error.value = (e as Error).message
  }
}

// Starters: an empty page, or a per-device page with a picker.
function starter(kind: string, labels: Record<string, string>, streams: string[]): DashboardSpec {
  if (kind !== 'device' || !Object.keys(labels).length) return { widgets: [] }
  return {
    variables: [{ name: 'device', title: 'Device', labels }],
    widgets: [
      { id: 'list', type: 'table', x: 0, y: 0, w: 12, h: 4, title: 'All devices', source: { labels }, streams },
      { id: 'now', type: 'value', x: 0, y: 4, w: 4, h: 4, title: 'Now', source: { variable: 'device' }, streams },
      { id: 'chart', type: 'chart', x: 4, y: 4, w: 8, h: 4, title: 'History', source: { variable: 'device' }, streams },
      { id: 'alarms', type: 'alarms', x: 0, y: 8, w: 12, h: 3, title: 'Open alarms', source: {} },
    ],
  }
}

async function create() {
  error.value = ''
  const f = form.value
  const labels = parseLabels(f.labels)
  try {
    const d = await api.createDashboard({ workspaceId: f.workspaceId, name: f.name, spec: starter(f.starter, labels, f.streams.split(',').map((x) => x.trim()).filter(Boolean)) })
    router.push(`/dashboards/${d.id}`)
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function remove(d: Dashboard) {
  if (!window.confirm(`Delete the dashboard ${d.name}?`)) return
  try {
    await api.deleteDashboard(d.id)
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
onMounted(load)
</script>

<template>
  <h1>Dashboards</h1>
  <p>
    One dashboard can serve every device of a kind: add a device picker, and viewers choose which device the tiles show.
    Share a dashboard like a device, from the Sharing page; viewers only see data their own shares allow.
  </p>
  <p v-if="error" class="error">{{ error }}</p>

  <form v-if="editable.length" class="card form" @submit.prevent="create">
    <label>
      Workspace
      <select v-model="form.workspaceId"><option v-for="w in editable" :key="w.id" :value="w.id">{{ w.name }}</option></select>
    </label>
    <label>Name <input v-model="form.name" required maxlength="200" placeholder="Trucks" /></label>
    <label>
      Start from
      <select v-model="form.starter">
        <option value="device">Devices with labels, with a picker</option>
        <option value="empty">An empty page</option>
      </select>
    </label>
    <label v-if="form.starter === 'device'" class="wide">Devices with labels <input v-model="form.labels" required placeholder="kind=truck" /></label>
    <label v-if="form.starter === 'device'">Streams <input v-model="form.streams" required placeholder="speed, fuel" /></label>
    <button type="submit">Create dashboard</button>
  </form>

  <table class="card">
    <thead><tr><th>Name</th><th>Owner</th><th>Labels</th><th>Tiles</th><th></th></tr></thead>
    <tbody>
      <tr v-for="d in dashboards" :key="d.id" class="clickable" @click="router.push(`/dashboards/${d.id}`)">
        <td>{{ d.name }} <span v-if="d.access === 'shared'" class="pill shared">shared</span></td>
        <td>{{ wsName(d.ownerWorkspace) }}</td>
        <td><code>{{ formatLabels(d.labels) }}</code></td>
        <td>{{ d.spec.widgets.length }}</td>
        <td><button v-if="d.canEdit && d.access === 'owner'" class="danger small" @click.stop="remove(d)">Delete</button></td>
      </tr>
      <tr v-if="!dashboards.length"><td colspan="5" class="empty">No dashboards yet.</td></tr>
    </tbody>
  </table>
</template>
