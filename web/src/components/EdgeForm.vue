<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, parseLabels, type Device, type DeviceType, type EdgeDevice, type EdgeFileDevice, type EdgeNode, type EdgeResult } from '../api'
import { say } from '../dialogs'
import { PROTOCOLS, nodeState, pointHint, tidy, type Field, type Spec } from '../edge'
import { hasRole, tree } from '../workspace'
import EdgeField from './EdgeField.vue'
import JsonInput from './JsonInput.vue'
import Modal from './Modal.vue'

// Sets up a device that an edge node reads: which protocol, where, and what.
// file is one that it reads as its configuration file says; saving takes it over.
// pick is a device that is there already and is to be read from now on.
const props = defineProps<{ node: EdgeNode; device?: EdgeDevice; file?: EdgeFileDevice; pick?: Device; taken: string[]; secrets: boolean }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const error = ref('')
const section = ref(props.device?.section ?? props.file?.section ?? '')
const spec = ref<Spec>(JSON.parse(JSON.stringify(props.device?.spec ?? props.file?.spec ?? {})))
const protocol = computed(() => PROTOCOLS[section.value])
function choose(s: string) {
  section.value = s
  spec.value = JSON.parse(JSON.stringify(PROTOCOLS[s]!.start))
  result.value = null
  found.value = null
}
const shown = (fields: Field[], s: Spec, more: boolean) => fields.filter((f) => !!f.more === more && (!f.when || f.when(s, spec.value)))
const all = ref(false) // every setting as text
const wantsWrite = computed(() => !!spec.value.writable || (spec.value.points ?? []).some((p: Spec) => p.writable))
const allowed = computed(() => props.node.report?.allowWrites)

// ---- Points ----
const COLUMNS = computed(() => {
  const list = protocol.value?.points ?? []
  return list.slice(0, list.findIndex((f) => f.key === 'writable') + 1)
})
const EXTRA = computed(() => (protocol.value?.points ?? []).slice(COLUMNS.value.length))
const extra = (p: Spec) => EXTRA.value.filter((f) => !f.when || f.when(p, spec.value))
const open = ref<Spec | null>(null)
function addPoint() {
  const last = spec.value.points?.at(-1)
  const next: Spec = JSON.parse(JSON.stringify(protocol.value!.start.points[0]))
  if (last) for (const k of ['table', 'type']) if (last[k] !== undefined) next[k] = last[k]
  if (typeof last?.address === 'number') next.address = last.address + (/64/.test(last.type) ? 4 : /32/.test(last.type) ? 2 : 1)
  spec.value.points = [...(spec.value.points ?? []), next]
}
const dropPoint = (i: number) => spec.value.points.splice(i, 1)
const hints = computed<Record<string, string>>(() => pointHint(section.value, spec.value))

// ---- Which device ----
const mode = ref<'new' | 'there'>(props.pick ? 'there' : 'new')
const editable = computed(() => tree.value.filter((t) => hasRole(t.ws.id, 'admin')))
const within = computed(() => { // the workspace of the edge node and those inside it
  const list = editable.value
  const at = list.findIndex((t) => t.ws.id === props.node.workspaceId)
  if (at < 0) return []
  const end = list.findIndex((t, i) => i > at && t.depth <= list[at]!.depth)
  return list.slice(at, end < 0 ? undefined : end)
})
const form = ref({ name: '', labels: '', workspaceId: props.node.workspaceId, deviceTypeId: '', deviceId: props.pick?.id ?? '' })
const devices = ref<Device[]>([])
const types = ref<DeviceType[]>([])
const there = props.device ?? props.file
if (!there && !props.pick) api.listDevices().then((l) => (devices.value = l)).catch(() => {})
const choices = computed(() => {
  const ids = new Set(within.value.map((t) => t.ws.id))
  return devices.value.filter((d) => d.access === 'owner' && ids.has(d.ownerWorkspace) && d.id !== props.node.id && !props.taken.includes(d.id)).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
})
watch(() => form.value.workspaceId, async (ws) => {
  form.value.deviceTypeId = ''
  types.value = there ? [] : await api.deviceTypes(ws).catch(() => [])
}, { immediate: true })
// Panels and packs find equipment by the label kind.
let suggested = ''
watch(() => protocol.value?.kind?.(spec.value), (k) => {
  if (form.value.labels !== suggested) return
  form.value.labels = suggested = k ? `kind=${k}` : ''
})

// ---- Tests and searches on the edge node ----
const busy = ref<'' | 'test' | 'find'>('')
const result = ref<EdgeResult | null>(null)
const found = ref<EdgeResult['found'] | null>(null)
const connected = computed(() => nodeState(props.node) === 'live')
let gone = false
onUnmounted(() => (gone = true))
async function job(kind: string): Promise<EdgeResult | null> {
  error.value = ''
  try {
    const { id } = await api.startEdgeJob(props.node.id, kind === 'test' ? { kind, section: section.value, spec: tidy(section.value, spec.value), deviceId: props.device?.id ?? props.file?.deviceId, fromFile: !!props.file } : { kind })
    while (!gone) {
      await new Promise((r) => setTimeout(r, 1000))
      const { job, late } = await api.edgeJob(props.node.id, id)
      if (job.result) return job.result
      if (late) throw new Error('The edge node did not answer. Is it running, and can it reach this server?')
    }
  } catch (e) {
    error.value = (e as Error).message
  }
  return null
}
async function test() {
  busy.value = 'test'
  result.value = null
  result.value = await job('test')
  busy.value = ''
}
async function find() {
  busy.value = 'find'
  found.value = null
  const r = await job(protocol.value!.find!)
  if (r?.errors?.length) error.value = r.errors.join('. ')
  else if (r) found.value = r.found ?? []
  busy.value = ''
}
function take(f: { name: string; spec: Spec }) {
  Object.assign(spec.value, f.spec)
  form.value.name ||= f.name
  found.value = null
}
const values = computed(() => Object.entries(result.value?.values ?? {}).sort(([a], [b]) => a.localeCompare(b, undefined, { numeric: true })))
const text = (v: unknown) => {
  const t = typeof v === 'object' ? JSON.stringify(v) : String(v)
  return t.length > 80 ? t.slice(0, 77) + '…' : t
}

const saving = ref(false)
async function save() {
  error.value = ''
  saving.value = true
  const f = form.value
  const it = { section: section.value, spec: tidy(section.value, spec.value) }
  try {
    if (props.device) await api.updateEdgeDevice({ id: props.device.id, nodeId: props.node.id, ...it })
    else if (props.file) await api.addEdgeDevice(props.node.id, { ...it, deviceId: props.file.deviceId, fromFile: true })
    else if (mode.value === 'there') await api.addEdgeDevice(props.node.id, { ...it, deviceId: f.deviceId })
    else await api.addEdgeDevice(props.node.id, { ...it, name: f.name, workspaceId: f.workspaceId, labels: parseLabels(f.labels), deviceTypeId: f.deviceTypeId || undefined })
    say(connected.value ? 'Saved. The edge node takes it over within seconds.' : 'Saved. The edge node takes it over when it connects again.')
    emit('saved')
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
    document.querySelector('.modal-body')?.scrollTo({ top: 0 })
  }
  saving.value = false
}
</script>

<template>
  <Modal :title="device || file ? `How ${device?.deviceName ?? file?.deviceName} is read` : pick ? `Read ${pick.name} through ${node.name}` : 'Add equipment'" wide v-model:error="error" @close="emit('close')">
    <div v-if="!section" class="edge-choice">
      <p>What does it speak?</p>
      <button v-for="(p, k) in PROTOCOLS" :key="k" type="button" @click="choose(String(k))"><strong>{{ p.name }}</strong><small>{{ p.about }}</small></button>
    </div>

    <form v-else class="form edge-form" @submit.prevent="save">
      <p v-if="file" class="card notice full">
        These settings come from the configuration file of the edge node. When you save, the app takes this device over and the edge node leaves
        that part of its file alone. You can give it back later: then it is read as the file says again.
      </p>
      <template v-if="!device && !file">
        <p class="full facts"><strong>{{ protocol!.name }}</strong> <button type="button" class="link" @click="section = ''">Choose another</button></p>
        <p v-if="pick" class="hint full">It keeps its history. If it sends data by itself too, stop that first.</p>
        <div v-else class="full">
          <span class="segmented" role="group" aria-label="Which device">
            <button type="button" :aria-pressed="mode === 'new'" @click="mode = 'new'">A new device</button>
            <button type="button" :aria-pressed="mode === 'there'" @click="mode = 'there'">One that is there</button>
          </span>
        </div>
        <template v-if="mode === 'new'">
          <label>Name <input v-model="form.name" required maxlength="200" placeholder="boiler-room" /></label>
          <label v-if="within.length > 1">Workspace <select v-model="form.workspaceId"><option v-for="t in within" :key="t.ws.id" :value="t.ws.id">{{ t.ws.name }}</option></select></label>
          <label>Labels <input v-model="form.labels" placeholder="site=hangar-7" /></label>
          <label v-if="types.length">Type <select v-model="form.deviceTypeId"><option value="">None</option><option v-for="t in types" :key="t.id" :value="t.id">{{ t.name }}</option></select></label>
        </template>
        <label v-else-if="!pick" class="full">
          Device
          <select v-model="form.deviceId" required><option value="" disabled>Choose</option><option v-for="d in choices" :key="d.id" :value="d.id">{{ d.name }}</option></select>
          <span class="hint">It keeps its history. If something else still sends data for it, stop that first.</span>
        </label>
      </template>

      <h3 class="full edge-head">
        Connection
        <button v-if="protocol!.find" type="button" class="small secondary" :disabled="!!busy || !connected" @click="find">{{ busy === 'find' ? 'Looking…' : 'Find on its network' }}</button>
        <button type="button" class="link" @click="all = !all">{{ all ? 'Back to the form' : 'All settings as text' }}</button>
      </h3>
      <div v-if="found" class="full">
        <p v-if="!found.length" class="hint">Nothing answered. Equipment behind a router has to be typed in.</p>
        <table v-else><tbody><tr v-for="(f, i) in found" :key="i"><td>{{ f.name }}</td><td><code>{{ f.spec.address ?? f.spec.onvif }}</code></td><td class="actions"><button type="button" class="small" @click="take(f)">Use this</button></td></tr></tbody></table>
      </div>

      <label v-if="all" class="full">
        <JsonInput v-model="spec" :rows="18" />
        <span class="hint">The same names as in the configuration file of the edge node, as JSON.</span>
      </label>
      <template v-else>
        <EdgeField v-for="f in shown(protocol!.fields, spec, false)" :key="section + f.key" :field="f" :spec="spec" />
        <p v-if="!secrets && protocol!.fields.some((f) => f.kind === 'secret')" class="hint full">
          This server can't keep passwords, as it has no <code>SIGNALSMESH_SECRET_KEY</code>. Write <code>${SMEDGE_NAME}</code> instead, and set that variable on the edge computer.
        </p>
        <details v-if="shown(protocol!.fields, spec, true).length" class="full">
          <summary>More settings</summary>
          <div class="form"><EdgeField v-for="f in shown(protocol!.fields, spec, true)" :key="section + f.key" :field="f" :spec="spec" /></div>
        </details>

        <template v-if="protocol!.points">
          <h3 class="full">What to read</h3>
          <div class="full edge-points">
            <table>
              <thead><tr><th v-for="f in COLUMNS" :key="f.key" :title="f.hint">{{ f.label }}</th><th></th></tr></thead>
              <tbody v-for="(p, i) in spec.points" :key="i">
                <tr>
                  <td v-for="f in COLUMNS" :key="f.key"><EdgeField bare :field="f" :spec="p" :placeholder="hints[f.key]" /></td>
                  <td class="nowrap">
                    <button type="button" class="small secondary" :aria-expanded="open === p" @click="open = open === p ? null : p">More</button>
                    <button type="button" class="link edge-drop" :aria-label="`Remove ${p.stream || 'this point'}`" title="Remove" @click="dropPoint(Number(i))">×</button>
                  </td>
                </tr>
                <tr v-if="open === p"><td :colspan="COLUMNS.length + 1"><div class="form"><EdgeField v-for="f in extra(p)" :key="f.key" :field="f" :spec="p" /></div></td></tr>
              </tbody>
            </table>
            <button type="button" class="small secondary" @click="addPoint">Add a line</button>
          </div>
        </template>
      </template>

      <p v-if="wantsWrite && allowed === false" class="notice card full">
        The computer of this edge node only allows reading, so nothing is written to this equipment. To change that, set
        <code>allowWrites: true</code> under <code>app</code> in its configuration file and start it again.
      </p>

      <div v-if="busy === 'test' || result" class="full edge-result" aria-live="polite">
        <p v-if="busy === 'test'">The edge node tries it. This takes up to a minute.</p>
        <template v-else-if="result">
          <p v-if="!result.errors?.length" class="edge-good">It answers.{{ values.length || result.lines?.length ? '' : ' There was nothing to read yet.' }}</p>
          <p v-for="(e, i) in result.errors" :key="i" class="error">{{ e }}</p>
          <p v-for="(l, i) in result.lines" :key="i" class="hint">{{ l }}</p>
          <table v-if="values.length"><tbody><tr v-for="[k, v] in values" :key="k"><td><code>{{ k }}</code></td><td>{{ text(v) }}</td></tr></tbody></table>
        </template>
      </div>
      <p v-if="!connected" class="hint full">The edge node is not connected now, so this can't be tested. You can save it all the same.</p>
      <div class="modal-foot">
        <button type="button" class="secondary" :disabled="!!busy || !connected" @click="test">{{ busy === 'test' ? 'Testing…' : 'Test connection' }}</button>
        <button type="submit" :disabled="saving">{{ device ? 'Save' : file ? 'Save and take over' : 'Add' }}</button>
      </div>
    </form>
  </Modal>
</template>
