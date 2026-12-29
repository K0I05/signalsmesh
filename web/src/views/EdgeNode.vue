<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, type EdgeDevice, type EdgeFileDevice, type EdgeNode } from '../api'
import { when } from '../composables'
import { confirm, say } from '../dialogs'
import { NODE_STATE, addressOf, nodeState, protocolName } from '../edge'
import { ago } from '../widgets/format'
import { hasChildren, loadWorkspaces, nameOf } from '../workspace'
import EdgeForm from '../components/EdgeForm.vue'
import EdgeSettings from '../components/EdgeSettings.vue'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'

const route = useRoute()
const id = computed(() => String(route.params.id))
const node = ref<EdgeNode>()
const list = ref<EdgeDevice[]>([])
const file = ref<EdgeFileDevice[]>([])
const secrets = ref(true)
const error = ref('')
const editing = ref<EdgeDevice | 'new' | null>(null)
const ofFile = ref<EdgeFileDevice | null>(null) // the one that is open
async function load() {
  try {
    const r = await api.edgeNode(id.value)
    node.value = r.node
    list.value = r.items
    file.value = r.file ?? []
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
  else ofFile.value = file.value.find((x) => x.deviceId && x.deviceId === route.query.device) ?? null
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
  const how = d.fromFile
    ? { text: 'The edge node reads it as its configuration file says again. Changes that were made here go. The device and its history stay.', action: 'Give it back' }
    : { text: 'Its connection settings go. The device and its history stay.', action: 'Stop and remove' }
  if (await confirm(d.fromFile ? `Give ${d.deviceName} back to the file?` : `Stop reading ${d.deviceName}?`, how)) await run(() => api.removeEdgeDevice(d), `${d.deviceName} was removed from this edge node.`)
}

// ---- What the configuration file has ----
const fileRows = computed(() => {
  const status = new Map((report.value?.file ?? []).map((f) => [f.name, f]))
  if (file.value.length) return file.value.map((f) => ({ of: f, name: f.deviceName ?? f.name, kind: protocolName(f.section), address: addressOf(f.spec), is: status.get(f.name) }))
  return [...status.values()].map((f) => ({ of: undefined, name: f.name, kind: f.kind, address: f.address, is: f }))
})
const takeable = computed(() => file.value.filter((f) => f.canTake))
const writes = (f: EdgeFileDevice) => !!f.spec?.writable || (f.spec?.points ?? []).some((p: { writable?: boolean }) => p.writable)
const why = (f: EdgeFileDevice) => (f.rules?.length ? `the warning rule ${f.rules.join(', ')} in the file uses it` : f.reason)
const taking = ref(false)
async function takeAll() {
  const all = takeable.value
  const shut = report.value?.allowWrites ? [] : all.filter(writes)
  const text = `They keep their settings and history, and can be changed here from then on. The file stays as it is, and each can be given back.${shut.length ? ` ${shut.length === 1 ? `${shut[0]!.deviceName} can` : `${shut.length} of them can`} be written to now, and will only be read until the edge computer allows writing for the app.` : ''}`
  if (!(await confirm(all.length === 1 ? `Take over ${all[0]!.deviceName}?` : `Take over all ${all.length} devices?`, { text, action: 'Take over', danger: false }))) return
  taking.value = true
  const failed: string[] = []
  for (const f of all) {
    try {
      await api.addEdgeDevice(node.value!.id, { section: f.section, spec: f.spec!, deviceId: f.deviceId, fromFile: true })
    } catch (e) {
      failed.push(`${f.deviceName}: ${(e as Error).message}`)
    }
  }
  taking.value = false
  await load()
  if (failed.length) error.value = `Not taken over: ${failed.join('; ')}`
  else say(all.length === 1 ? `${all[0]!.deviceName} is set up in the app now.` : `${all.length} devices are set up in the app now.`)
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
          <td><RouterLink class="name" :to="{ path: '/devices', query: { device: d.id } }">{{ d.deviceName }}</RouterLink><div v-if="d.fromFile" class="hint">taken over from the file</div></td>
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
            <button class="small secondary" @click="remove(d)">{{ d.fromFile ? 'Give back' : 'Remove' }}</button>
          </div></td>
        </tr>
        <tr v-if="!list.length"><td colspan="5" class="empty">Nothing is set up here yet.</td></tr>
      </tbody>
    </table>

    <template v-if="fileRows.length || report?.rules?.length">
      <div class="edge-file-head">
        <h2>From its configuration file</h2>
        <button v-if="takeable.length" class="secondary" :disabled="taking" @click="takeAll">{{ taking ? 'Taking over…' : takeable.length === 1 ? 'Take it over' : `Take over all ${takeable.length}` }}</button>
      </div>
      <p v-if="file.length" class="hint">
        Press <strong>Edit</strong> to change one here: the app then takes it over, and the file stays as it is. Equipment that a warning rule of the file uses
        can only be changed in the file, and so can the rules.
      </p>
      <p v-else class="hint">These are set up in the file on the edge computer. To see their settings and change them here, update smedge there.</p>
      <table class="card">
        <thead><tr><th>Equipment</th><th>Protocol</th><th class="opt">Address</th><th>State</th><th></th></tr></thead>
        <tbody>
          <tr v-for="f in fileRows" :key="f.kind + f.name + (f.of?.name ?? '')">
            <td>
              <RouterLink v-if="f.of?.deviceId" class="name" :to="{ path: '/devices', query: { device: f.of.deviceId } }">{{ f.name }}</RouterLink><template v-else>{{ f.name }}</template>
              <div v-if="f.of && f.of.name !== f.name" class="hint">{{ f.of.name }} in the file</div>
            </td>
            <td>{{ f.kind }}</td><td class="opt"><code>{{ f.address }}</code></td>
            <td><span class="pill edge-state" :class="f.is?.lastError ? 'failed' : f.is?.lastPoll ? 'succeeded' : 'waiting'">{{ f.is?.lastError ? 'problem' : f.is?.lastPoll ? 'works' : 'not read yet' }}</span><div v-if="f.is?.lastError" class="hint">{{ f.is.lastError }}</div></td>
            <td><div v-if="f.of" class="actions edge-acts"><button class="small" :class="{ secondary: !f.of.canTake }" @click="ofFile = f.of">{{ f.of.canTake ? 'Edit' : 'Show' }}</button></div></td>
          </tr>
          <tr v-for="r in report?.rules ?? []" :key="r"><td>{{ r }}</td><td>warning rule</td><td class="opt"></td><td></td><td></td></tr>
        </tbody>
      </table>
    </template>
    <EdgeForm v-if="ofFile?.canTake" :key="ofFile.deviceId" :node="node" :file="ofFile" :taken="[]" :secrets="secrets" @close="ofFile = null" @saved="load" />
    <Modal v-else-if="ofFile" :title="`How ${ofFile.deviceName ?? ofFile.name} is read`" wide @close="ofFile = null">
      <p class="card notice">This can only be changed in the configuration file on the edge computer: {{ why(ofFile) }}.</p>
      <p class="facts"><strong>{{ protocolName(ofFile.section) }}</strong></p>
      <EdgeSettings :section="ofFile.section" :spec="ofFile.spec ?? {}" />
    </Modal>
    <EdgeForm v-if="editing" :key="editing === 'new' ? '' : editing.id" :node="node" :device="editing === 'new' ? undefined : editing" :taken="list.map((d) => d.id)" :secrets="secrets" @close="editing = null" @saved="load" />
  </template>
</template>
