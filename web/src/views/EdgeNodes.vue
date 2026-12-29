<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, type Device, type EdgeNode } from '../api'
import { useWorkspace, when } from '../composables'
import { copyText } from '../dialogs'
import { NODE_STATE, configFile, nodeState, problems } from '../edge'
import { ago } from '../widgets/format'
import { hasChildren, nameOf } from '../workspace'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'

const router = useRouter()
const list = ref<EdgeNode[]>([])
const { current, error, ready, isAdmin, reload } = useWorkspace(async (ws) => {
  list.value = isAdmin.value ? await api.edgeNodes(ws) : []
})
const timer = setInterval(() => !document.hidden && !adding.value && ready.value && reload(), 15000)
onUnmounted(() => clearInterval(timer))

const adding = ref(false)
const wrong = ref('')
const mode = ref<'new' | 'there'>('new')
const form = ref({ name: '', deviceId: '' })
const devices = ref<Device[]>([])
const made = ref<{ node: EdgeNode; token?: string; server: string } | null>(null)
const choices = computed(() => devices.value.filter((d) => d.access === 'owner' && d.ownerWorkspace === current.value && !list.value.some((n) => n.id === d.id)))
function start() {
  made.value = null
  form.value = { name: '', deviceId: '' }
  adding.value = true
  api.listDevices().then((l) => (devices.value = l)).catch(() => {})
}
async function create() {
  wrong.value = ''
  try {
    made.value = await api.createEdgeNode(current.value, mode.value === 'new' ? { name: form.value.name } : { deviceId: form.value.deviceId })
    await reload()
  } catch (e) {
    wrong.value = (e as Error).message
  }
}
</script>

<template>
  <PageHead title="Edge nodes" scoped>
    An edge node is a small program, smedge, on a computer near your equipment. It reads PLCs, meters, signs, cameras and
    more in their own protocols, keeps the readings while the line is down, and sends them here. Set up here what it reads.
    <template #actions><button v-if="isAdmin" @click="start">Add edge node</button></template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="ready && !isAdmin" class="card notice">Only admins of this workspace can see and set up its edge nodes.</p>
  <table v-else class="card">
    <thead><tr><th>Name</th><th>State</th><th class="n">Equipment</th><th>Writing</th><th v-if="hasChildren" class="opt">Workspace</th></tr></thead>
    <tbody>
      <tr v-for="n in list" :key="n.id" class="clickable" @click="router.push(`/edge-nodes/${n.id}`)">
        <td><RouterLink class="name" :to="`/edge-nodes/${n.id}`" @click.stop>{{ n.name }}</RouterLink></td>
        <td :title="when(n.seenAt)">
          <i class="dot" :class="nodeState(n)"></i>{{ NODE_STATE[nodeState(n)] }}<template v-if="nodeState(n) === 'quiet'">, last {{ ago(n.seenAt) }}</template>
          <span v-if="n.report?.problem || problems(n)" class="pill failed">{{ problems(n) ? `${problems(n)} with a problem` : 'problem' }}</span>
        </td>
        <td class="n">{{ n.devices + (n.report?.file?.length ?? 0) }}</td>
        <td>{{ !n.report ? '–' : n.report.allowWrites ? 'allowed' : 'reads only' }}</td>
        <td v-if="hasChildren" class="opt">{{ nameOf(n.workspaceId) }}</td>
      </tr>
      <tr v-if="!list.length"><td :colspan="hasChildren ? 5 : 4" class="empty">{{ ready ? 'No edge nodes yet.' : 'Loading…' }}</td></tr>
    </tbody>
  </table>

  <Modal v-if="adding" :title="made ? `${made.node.name} was added` : 'Add an edge node'" :wide="!!made" v-model:error="wrong" @close="adding = false">
    <template v-if="made?.token">
      <p>Save this as <code>edge.yaml</code> on the computer. The token in it is not shown again.</p>
      <pre class="token">{{ configFile(made.server, made.token) }}</pre>
      <button class="small" @click="copyText(configFile(made!.server, made!.token!))">Copy</button>
      <p>Then start it there with <code>smedge run -config edge.yaml</code>. It shows here as connected within seconds.</p>
    </template>
    <template v-else-if="made">
      <p>Two things have to be in its configuration file. The <code>token</code> is there already if it reports its own state as this device:</p>
      <pre class="token">{{ configFile(made.server, 'smd_…').split('\n').filter((l) => /^(token|app| )/.test(l)).join('\n') }}</pre>
      <p>Start smedge again after that. What the file has stays as it is, and shows here too.</p>
    </template>
    <div v-if="made" class="modal-foot"><button @click="router.push(`/edge-nodes/${made!.node.id}`)">Set up its equipment</button></div>
    <form v-else class="form" @submit.prevent="create">
      <span class="segmented" role="group" aria-label="New or there already">
        <button type="button" :aria-pressed="mode === 'new'" @click="mode = 'new'">A new one</button>
        <button type="button" :aria-pressed="mode === 'there'" @click="mode = 'there'">One that runs already</button>
      </span>
      <label v-if="mode === 'new'" class="full">Name <input v-model="form.name" required maxlength="200" placeholder="Pump house" /></label>
      <label v-else class="full">
        Its own device
        <select v-model="form.deviceId" required><option value="" disabled>Choose</option><option v-for="d in choices" :key="d.id" :value="d.id">{{ d.name }}</option></select>
        <span class="hint">The one whose token is at the top of its configuration file. If there is none, add a new one and put its token there.</span>
      </label>
      <div class="modal-foot"><button type="submit">Add</button></div>
    </form>
  </Modal>
</template>
