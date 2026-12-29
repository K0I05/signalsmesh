<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, type EdgeDevice, type EdgeNode } from '../api'
import { when } from '../composables'
import { confirm, say } from '../dialogs'
import { NODE_STATE, addressOf, nodeState, protocolName } from '../edge'
import { ago } from '../widgets/format'
import { hasChildren, loadWorkspaces, nameOf } from '../workspace'
import EdgeForm from '../components/EdgeForm.vue'
import PageHead from '../components/PageHead.vue'

const route = useRoute()
const id = computed(() => String(route.params.id))
const node = ref<EdgeNode>()
const list = ref<EdgeDevice[]>([])
const secrets = ref(true)
const error = ref('')
const editing = ref<EdgeDevice | 'new' | null>(null)
async function load() {
  try {
    const r = await api.edgeNode(id.value)
    node.value = r.node
    list.value = r.items
    secrets.value = r.secrets
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
onMounted(async () => {
  await Promise.all([load(), loadWorkspaces().catch(() => {})])
  const d = list.value.find((x) => x.id === route.query.device)
  if (d) editing.value = d
})
watch(id, load)
const timer = setInterval(() => !document.hidden && load(), 5000)
onUnmounted(() => clearInterval(timer))

const report = computed(() => node.value?.report)
const live = computed(() => !!node.value && nodeState(node.value) === 'live')
const waiting = computed(() => !!report.value && report.value.revision !== node.value!.revision && !report.value.problem)

// How one device from the app does.
function state(d: EdgeDevice): { mark: string; text: string; why?: string } {
  const r = report.value?.devices[d.id]
  if (!d.enabled) return { mark: 'paused', text: 'paused' }
  if (!r) return { mark: 'waiting', text: live.value ? 'being taken over' : 'waits for the edge node' }
  if (r.problem) return { mark: 'failed', text: 'not read', why: r.problem }
  if (r.lastError) return { mark: 'failed', text: 'problem', why: r.lastError }
  if (!live.value) return { mark: 'waiting', text: 'unknown' }
  return r.lastPoll ? { mark: 'succeeded', text: 'works' } : { mark: 'waiting', text: 'not read yet' }
}
async function run(fn: () => Promise<unknown>, done: string) {
  try {
    await fn()
    say(done)
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
const toggle = (d: EdgeDevice) => run(() => api.updateEdgeDevice({ id: d.id, nodeId: d.nodeId, enabled: !d.enabled }), d.enabled ? `${d.deviceName} is not read any more until you resume it.` : `${d.deviceName} is read again.`)
async function remove(d: EdgeDevice) {
  if (await confirm(`Stop reading ${d.deviceName}?`, { text: 'Its connection settings go. The device and its history stay.', action: 'Stop and remove' })) await run(() => api.removeEdgeDevice(d), `${d.deviceName} was removed from this edge node.`)
}
</script>

<template>
  <p class="edge-back"><RouterLink to="/edge-nodes">Edge nodes</RouterLink></p>
  <PageHead v-if="node" :title="node.name">
    <span :title="when(node.seenAt)"><i class="dot" :class="nodeState(node)"></i>{{ NODE_STATE[nodeState(node)] }}<template v-if="nodeState(node) === 'quiet'">, last {{ ago(node.seenAt) }}</template></span>
    <template v-if="report"> · {{ report.allowWrites ? 'may write to equipment' : 'reads only' }} · smedge {{ report.version }}</template>
    <template v-if="hasChildren"> · {{ nameOf(node.workspaceId) }}</template>
    · <RouterLink :to="{ path: '/devices', query: { device: node.id } }">Its own readings</RouterLink>
    <template #actions><button @click="editing = 'new'">Add equipment</button></template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>

  <template v-if="node">
    <p v-if="nodeState(node) === 'never'" class="card notice">
      This edge node has not connected yet. Its configuration file needs its <code>token</code> and a line <code>app: {}</code>, and smedge has to be
      as new as this server. If the token is lost, make a new one under Settings of <RouterLink :to="{ path: '/devices', query: { device: node.id } }">its device</RouterLink>.
      You can set up its equipment already.
    </p>
    <p v-if="report?.problem" class="card notice">{{ report.problem }}</p>
    <p v-else-if="waiting && live" class="hint">The edge node is taking over the last change.</p>
    <p v-if="report && !report.allowWrites" class="hint">
      Nothing that is set up here can write to equipment, because the edge computer does not allow it. To change that, set <code>allowWrites: true</code> under <code>app</code> in its configuration file and start it again.
    </p>

    <table class="card">
      <thead><tr><th>Equipment</th><th>Protocol</th><th class="opt">Address</th><th>State</th><th></th></tr></thead>
      <tbody>
        <tr v-for="d in list" :key="d.id">
          <td><RouterLink class="name" :to="{ path: '/devices', query: { device: d.id } }">{{ d.deviceName }}</RouterLink></td>
          <td>{{ protocolName(d.section) }}</td>
          <td class="opt"><code>{{ addressOf(d.spec) }}</code></td>
          <td>
            <span class="pill edge-state" :class="state(d).mark">{{ state(d).text }}</span>
            <span v-if="d.enabled && report?.devices[d.id]?.lastPoll" class="hint" :title="when(report.devices[d.id]!.lastPoll)"> read {{ ago(report.devices[d.id]!.lastPoll) }}</span>
            <div v-if="state(d).why" class="hint">{{ state(d).why }}</div>
          </td>
          <td><div class="actions edge-acts">
            <button class="small" @click="editing = d">Edit</button>
            <button class="small secondary" @click="toggle(d)">{{ d.enabled ? 'Pause' : 'Resume' }}</button>
            <button class="small secondary" @click="remove(d)">Remove</button>
          </div></td>
        </tr>
        <tr v-if="!list.length"><td colspan="5" class="empty">Nothing is set up here yet.</td></tr>
      </tbody>
    </table>

    <template v-if="report?.file?.length || report?.rules?.length">
      <h2>From its configuration file</h2>
      <p class="hint">These are set up in the file on the edge computer and can only be changed there.</p>
      <table class="card">
        <thead><tr><th>Name</th><th>Protocol</th><th class="opt">Address</th><th>State</th></tr></thead>
        <tbody>
          <tr v-for="f in report.file ?? []" :key="f.kind + f.name">
            <td>{{ f.name }}</td><td>{{ f.kind }}</td><td class="opt"><code>{{ f.address }}</code></td>
            <td><span class="pill edge-state" :class="f.lastError ? 'failed' : f.lastPoll ? 'succeeded' : 'waiting'">{{ f.lastError ? 'problem' : f.lastPoll ? 'works' : 'not read yet' }}</span><div v-if="f.lastError" class="hint">{{ f.lastError }}</div></td>
          </tr>
          <tr v-for="r in report.rules ?? []" :key="r"><td>{{ r }}</td><td>warning rule</td><td class="opt"></td><td></td></tr>
        </tbody>
      </table>
    </template>
    <EdgeForm v-if="editing" :key="editing === 'new' ? '' : editing.id" :node="node" :device="editing === 'new' ? undefined : editing" :taken="list.map((d) => d.id)" :secrets="secrets" @close="editing = null" @saved="load" />
  </template>
</template>
