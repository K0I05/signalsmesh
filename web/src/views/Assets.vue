<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, parseLabels, type Device } from '../api'
import { hasRole, nameOf, tree } from '../workspace'
import { useWorkspace } from '../composables'
import AssetPanel from '../components/AssetPanel.vue'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'
import ScopeTabs, { type Scope } from '../components/ScopeTabs.vue'

const route = useRoute()
const router = useRouter()
const assets = ref<Device[]>([])
const { current, error, ready, reload } = useWorkspace(async () => void (assets.value = await api.assets()))
const editable = computed(() => tree.value.filter((t) => hasRole(t.ws.id, 'editor')))

const where = ref<Scope>('here')
const inScope = ref<Device[]>([])
const search = ref('')
const found = computed(() => {
  const words = search.value.toLowerCase().split(/[\s,]+/).filter(Boolean)
  return inScope.value.filter((a) => {
    const text = [a.name, ...Object.entries(a.labels).map(([k, v]) => `${k}=${v}`)].join(' ').toLowerCase()
    return words.every((w) => text.includes(w))
  })
})
const SIZE = 50
const page = ref(0)
watch([search, where, current], () => (page.value = 0))
const rows = computed(() => found.value.slice(page.value * SIZE, (page.value + 1) * SIZE))

const selected = computed(() => assets.value.find((a) => a.id === route.query.asset))
const start = ref<'position' | undefined>()
function open(a: Device) {
  start.value = undefined
  router.push({ query: { asset: a.id } })
}
const close = () => router.replace({ query: {} })

const adding = ref(false)
const form = ref({ workspaceId: '', name: '', labels: '' })
function startAdding() {
  form.value = { workspaceId: hasRole(current.value, 'editor') ? current.value : (editable.value[0]?.ws.id ?? ''), name: '', labels: '' }
  adding.value = true
}
async function create() {
  error.value = ''
  try {
    const f = form.value
    const a = await api.createAsset({ workspaceId: f.workspaceId, name: f.name, labels: parseLabels(f.labels) })
    await reload()
    adding.value = false
    start.value = 'position' // the next thing to say about it
    router.push({ query: { asset: a.id } })
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <PageHead title="Assets">
    Things that are not devices themselves, such as a site, a building or a stretch of road. Flows and calculations can keep
    results for a group of devices on them, and maps show them as a point, a line or an area.
    <template v-if="editable.length" #actions><button @click="startAdding">Add asset</button></template>
  </PageHead>
  <div class="toolbar">
    <ScopeTabs v-model="where" :items="assets" @shown="inScope = $event" />
    <input v-model="search" type="search" placeholder="Search by name or label, like kind=road-segment" aria-label="Search assets" />
  </div>
  <p v-if="error && !adding" class="error">{{ error }}</p>
  <table class="card">
    <thead><tr><th>Name</th><th>Labels</th><th class="opt">Workspace</th></tr></thead>
    <tbody>
      <tr v-for="a in rows" :key="a.id" class="clickable" @click="open(a)">
        <td><button class="link name">{{ a.name }}</button></td>
        <td><span v-for="(v, k) in a.labels" :key="k" class="tag">{{ k }}={{ v }}</span></td>
        <td class="opt">{{ nameOf(a.ownerWorkspace) }}</td>
      </tr>
      <tr v-if="!rows.length"><td colspan="3" class="empty">{{ !ready ? 'Loading…' : search ? 'No asset matches.' : 'No assets here yet.' }}</td></tr>
    </tbody>
  </table>
  <Pager v-model="page" :total="found.length" :size="SIZE" />

  <AssetPanel v-if="selected" :key="selected.id" :asset="selected" :start="start" @close="close" @changed="reload" />
  <Modal help="devices#device-types-and-assets" v-if="adding" title="Add an asset" v-model:error="error" @close="adding = false">
    <form class="form" @submit.prevent="create">
      <label class="full">Name <input v-model="form.name" required maxlength="200" placeholder="Highway 102, exit 12 to 13" autofocus /></label>
      <label class="full">
        Workspace
        <select v-model="form.workspaceId">
          <option v-for="t in editable" :key="t.ws.id" :value="t.ws.id">{{ '\u00a0\u00a0\u00a0'.repeat(t.depth) }}{{ t.ws.name }}</option>
        </select>
      </label>
      <label class="full">Labels <input v-model="form.labels" placeholder="kind=road-segment, corridor=highway-102, segment=102-east" /><span class="hint">Calculations and maps find assets by their labels.</span></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit" :disabled="!form.name">Add asset</button></div>
    </form>
  </Modal>
</template>
