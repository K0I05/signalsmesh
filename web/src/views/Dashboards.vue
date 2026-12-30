<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, formatLabels, parseLabels, type Dashboard, type DashboardSpec } from '../api'
import { star, starred } from '../attention'
import { when } from '../composables'
import { confirm, say } from '../dialogs'
import { ago } from '../widgets/format'
import { current, hasRole, loadWorkspaces, nameOf, tree } from '../workspace'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'
import ScopeTabs, { type Scope } from '../components/ScopeTabs.vue'

const router = useRouter()
const dashboards = ref<Dashboard[]>([])
const error = ref('')
const loading = ref(true)
const editable = computed(() => tree.value.filter((t) => hasRole(t.ws.id, 'editor')))

async function load() {
  error.value = ''
  try {
    ;[dashboards.value] = await Promise.all([api.dashboards(), loadWorkspaces()])
    if (!current.value) where.value = 'all' // in no workspace: only shares
  } catch (e) {
    error.value = (e as Error).message
  }
  loading.value = false
}

// ---- The list: starred ones first ----
const where = ref<Scope>('here')
const inScope = ref<Dashboard[]>([])
const search = ref('')
const found = computed(() => {
  const words = search.value.toLowerCase().split(/[\s,]+/).filter(Boolean)
  return inScope.value
    .filter((d) => {
      const text = `${d.name} ${formatLabels(d.labels)} ${nameOf(d.ownerWorkspace)}`.toLowerCase()
      return words.every((w) => text.includes(w))
    })
    .sort((a, b) => Number(starred.value.includes(b.id)) - Number(starred.value.includes(a.id)) || a.name.localeCompare(b.name, undefined, { numeric: true }))
})
const SIZE = 50
const page = ref(0)
watch([search, where, current], () => (page.value = 0))
watch(() => found.value.length, (n) => page.value * SIZE >= n && (page.value = Math.max(0, Math.ceil(n / SIZE) - 1)))

// ---- Making one ----
const adding = ref(false)
const form = ref({ workspaceId: '', name: '', labels: '', streams: '', starter: 'device' })
function startAdding() {
  form.value.workspaceId = hasRole(current.value, 'editor') ? current.value : (editable.value[0]?.ws.id ?? '')
  adding.value = true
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
  if (!(await confirm(`Delete the dashboard ${d.name}?`, { text: 'Its shares and public links end too. Device data stays.' }))) return
  try {
    await api.deleteDashboard(d.id)
    say(`Deleted ${d.name}`)
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
onMounted(load)
</script>

<template>
  <PageHead title="Dashboards">
    <template v-if="editable.length" #actions><button @click="startAdding">New dashboard</button></template>
  </PageHead>

  <div class="toolbar">
    <ScopeTabs v-model="where" :items="dashboards" @shown="inScope = $event" />
    <input v-model="search" type="search" placeholder="Search dashboards" aria-label="Search dashboards" />
  </div>
  <p v-if="error && !adding" class="error">{{ error }}</p>

  <table class="card">
    <thead><tr><th class="tick"></th><th>Name</th><th>Workspace</th><th class="opt">Labels</th><th class="n opt">Tiles</th><th class="opt">Changed</th><th></th></tr></thead>
    <tbody>
      <tr v-for="d in found.slice(page * SIZE, (page + 1) * SIZE)" :key="d.id" class="clickable" @click="router.push(`/dashboards/${d.id}`)">
        <td class="tick" @click.stop>
          <button class="star" :class="{ starred: starred.includes(d.id) }" :aria-pressed="starred.includes(d.id)" :aria-label="`Star ${d.name}`" title="Keep at the top, in this browser" @click="star(d.id)">{{ starred.includes(d.id) ? '★' : '☆' }}</button>
        </td>
        <td>
          <RouterLink class="name" :to="`/dashboards/${d.id}`" @click.stop>{{ d.name }}</RouterLink>
          <span v-if="d.access === 'shared'" class="pill shared">shared</span><span v-if="d.public" class="pill shared" title="A public link shows this dashboard">public</span>
        </td>
        <td>{{ nameOf(d.ownerWorkspace) || 'another workspace' }}</td>
        <td class="opt"><span v-for="(v, k) in d.labels" :key="k" class="tag">{{ k }}={{ v }}</span></td>
        <td class="n opt">{{ d.spec.widgets.length }}</td>
        <td class="nowrap opt" :title="when(d.updatedAt)">{{ ago(d.updatedAt) }}</td>
        <td class="actions"><button v-if="d.canEdit && d.access === 'owner'" class="danger small" @click.stop="remove(d)">Delete</button></td>
      </tr>
      <tr v-if="!found.length">
        <td colspan="7" class="empty">
          <template v-if="loading">Loading…</template>
          <template v-else-if="search">No dashboard matches. <button class="link" @click="search = ''">Clear the search</button></template>
          <template v-else>No dashboards here yet. Make one, or install a <RouterLink to="/packs">starter pack</RouterLink>.</template>
        </td>
      </tr>
    </tbody>
  </table>
  <Pager v-model="page" :total="found.length" :size="SIZE" />

  <Modal help="dashboards#make-one" v-if="adding" title="New dashboard" v-model:error="error" @close="adding = false">
    <form class="form" @submit.prevent="create">
      <label class="full">Name <input v-model="form.name" required maxlength="200" placeholder="Trucks" autofocus /></label>
      <label class="full">
        Workspace
        <select v-model="form.workspaceId"><option v-for="t in editable" :key="t.ws.id" :value="t.ws.id">{{ '\u00a0\u00a0\u00a0'.repeat(t.depth) }}{{ t.ws.name }}</option></select>
      </label>
      <fieldset class="full choices">
        <legend>Start from</legend>
        <label><input v-model="form.starter" type="radio" value="device" /><span><strong>One page for many devices</strong><small>Viewers pick which device the tiles show.</small></span></label>
        <label><input v-model="form.starter" type="radio" value="empty" /><span><strong>An empty page</strong><small>Add your own tiles.</small></span></label>
      </fieldset>
      <template v-if="form.starter === 'device'">
        <label class="full">Devices with labels <input v-model="form.labels" required placeholder="kind=truck" /></label>
        <label class="full">Streams <input v-model="form.streams" required placeholder="speed, fuel" /></label>
      </template>
      <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit">Create dashboard</button></div>
    </form>
  </Modal>
</template>
