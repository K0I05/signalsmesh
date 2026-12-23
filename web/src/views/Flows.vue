<script setup lang="ts">
import { computed, nextTick, ref, shallowRef } from 'vue'
import { api, formatLabels, type AlarmRule, type AutomationSpec, type CalcSpec, type Device, type Flow, type FlowSpec, type Processor } from '../api'
import { useWorkspace, when } from '../composables'
import FlowBuilder from '../flows/FlowBuilder.vue'
import FlowMapView from '../flows/FlowMapView.vue'
import { buildMap, type Who } from '../flows/graph'
import { WIND_EXTRA, blankForm, describe, toForm, type FlowForm } from '../flows/spec'

const flows = ref<Flow[]>([])
const rules = ref<AlarmRule[]>([])
const calculations = ref<Processor<CalcSpec>[]>([])
const automations = ref<Processor<AutomationSpec>[]>([])
const devices = ref<Device[]>([])
const names = ref(new Map<string, string>())
let loadedFor = ''
const { workspaces, current, error, canEdit, attempt, reload } = useWorkspace(async (ws) => {
  if (loadedFor !== ws) {
    loadedFor = ws
    close()
    picked.value = ''
  }
  const [f, r, c, a, d] = await Promise.all([
    api.flows(ws),
    api.alarmRules(ws).catch(() => []),
    api.calculations.list(ws).catch(() => []),
    api.automations.list(ws).catch(() => []),
    api.listDevices().catch(() => []),
  ])
  if (ws !== current.value) return
  ;[flows.value, rules.value, calculations.value, automations.value, devices.value] = [f, r, c, a, d]
  for (const x of d) names.value.set(x.id, x.name)
  // Assets are not in the device list; ask for the ones flows use.
  const ids = [...new Set(f.flatMap((x) => [x.spec.output.resourceId, x.spec.source.deviceId]))].filter((id): id is string => !!id && !names.value.has(id))
  for (const x of await Promise.all(ids.slice(0, 50).map((id) => api.getResource(id).catch(() => null)))) if (x) names.value.set(x.id, x.name)
})

const view = ref<'map' | 'list'>('map')
const search = ref('')
const picked = ref('')
const notice = ref('')

// ---- Building ----
const building = shallowRef<{ key: number; form: FlowForm; flow: Flow | null } | null>(null)
const draft = shallowRef<Flow | null>(null)
let builds = 0
const top = ref<HTMLElement | null>(null)
function build(form: FlowForm, flow: Flow | null = null) {
  if (building.value && !window.confirm('Drop the flow you are building and start on this one?')) return
  notice.value = ''
  building.value = { key: ++builds, form, flow }
  picked.value = flow ? `flow:${flow.id}` : 'flow:draft'
  nextTick(() => top.value?.scrollIntoView({ block: 'start', behavior: 'smooth' }))
}
function close() {
  building.value = null
  draft.value = null
  if (picked.value === 'flow:draft') picked.value = ''
}
async function saved() {
  close()
  await reload()
}
const reading = (from: { who: Who; stream: string }) => ({
  pick: from.who.id ? ('one' as const) : ('labels' as const),
  deviceId: from.who.id ?? '',
  labels: formatLabels(from.who.labels),
  stream: from.stream,
})
const start = (from: { who: Who; stream: string }) =>
  build({ ...blankForm(), ...reading(from), ...(from.who.shared ? { shared: true, across: 'group' as const } : {}) })
function connect(from: { who: Who; stream: string }, id: string) {
  const f = flows.value.find((x) => x.id === id)
  if (f) build({ ...toForm(f.name, f.spec), ...reading(from), ...(from.who.shared ? { shared: true, across: 'group' as const } : {}) }, f)
  else notice.value = 'Save the new flow first, or change what it reads in the builder above.'
}

// ---- Map ----
const map = computed(() =>
  buildMap({
    flows: flows.value,
    draft: draft.value,
    rules: rules.value,
    calculations: calculations.value,
    automations: automations.value,
    labelsOf: new Map(devices.value.map((d) => [d.id, d.labels])),
    names: names.value,
  }),
)
const node = computed(() => map.value.nodes.find((n) => n.key === picked.value))
const chosen = computed(() => (node.value?.kind === 'flow' ? flows.value.find((f) => f.id === node.value!.id) : undefined))
const PAGES = { calculation: '/calculations', automation: '/automations', alarm: '/alarms' } as Record<string, string>

// ---- Saved flows ----
const toggle = (f: Flow) => attempt(() => api.updateFlow({ ...f, enabled: !f.enabled }))
const run = (f: Flow) => attempt(() => api.runFlow(f.id))
async function backfill(f: Flow) {
  const d = window.prompt('Recompute windows from which date? (YYYY-MM-DD)', new Date(Date.now() - 7 * 864e5).toISOString().slice(0, 10))
  if (d) await attempt(() => api.backfillFlow(f.id, new Date(d).toISOString()))
}
async function remove(f: Flow) {
  if (!window.confirm(`Delete the flow ${f.name}? Results already written stay.`)) return
  if ((await attempt(() => api.deleteFlow(f.id))) && building.value?.flow?.id === f.id) close()
}
const from = (s: FlowSpec) => (s.source.deviceId ? (names.value.get(s.source.deviceId) ?? `device ${s.source.deviceId.slice(0, 8)}`) : formatLabels(s.source.labels))
const listed = computed(() => {
  const q = search.value.trim().toLowerCase()
  return flows.value.filter((f) => !q || `${f.name} ${describe(f.spec)} ${from(f.spec)} ${f.spec.output.stream}`.toLowerCase().includes(q))
})
</script>

<template>
  <h1 ref="top">Flows</h1>
  <p class="flows-intro">
    A flow turns raw samples into fixed or calendar windows: per device, or one result for a whole labelled group. Results are
    written as a new stream, so dashboards, alarms and other flows use them like any other data.
  </p>
  <div class="flows-bar">
    <label class="inline">
      Workspace
      <select v-model="current"><option v-for="w in workspaces" :key="w.id" :value="w.id">{{ w.name }}</option></select>
    </label>
    <span class="segmented" role="group" aria-label="View">
      <button type="button" :aria-pressed="view === 'map'" @click="view = 'map'">Map</button>
      <button type="button" :aria-pressed="view === 'list'" @click="view = 'list'">List</button>
    </span>
    <input v-model="search" type="search" placeholder="Find a flow or stream" aria-label="Find a flow or stream" />
    <button v-if="canEdit" type="button" @click="build(blankForm())">New flow</button>
  </div>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="notice" class="error" role="status">{{ notice }}</p>

  <FlowBuilder
    v-if="building && canEdit" :key="building.key" :workspace="current" :initial="building.form" :flow="building.flow" :devices="devices" :names="names"
    @draft="draft = $event" @saved="saved" @cancel="close"
  />

  <template v-if="view === 'map'">
    <template v-if="map.nodes.length">
      <FlowMapView
        :map="map" :picked="picked" :can-edit="canEdit" :search="search"
        @pick="(picked = $event), (notice = '')" @start="start" @connect="connect" @refuse="notice = $event"
      />
      <p v-if="!node" class="hint">
        Lines show which stream feeds what. Click a card for details.
        <template v-if="canEdit">Click a <b>+</b> to start a flow from that stream, or drag it onto a flow to make the flow read it.</template>
      </p>
    </template>
    <p v-else class="card notice">No flows yet. <template v-if="canEdit">Press New flow, choose some devices, and watch the result take shape before you save it.</template></p>

    <div v-if="node && !node.draft" class="card detail flow-detail">
      <h2>{{ node.title }} <span v-if="node.off" class="pill paused">paused</span></h2>
      <template v-if="chosen">
        <p>{{ describe(chosen.spec) }}, from {{ from(chosen.spec) }}.</p>
        <p class="hint">
          Last run {{ when(chosen.lastRunAt) || 'not yet' }}<template v-if="chosen.watermark">, done up to {{ when(chosen.watermark) }}</template>.
          <template v-if="chosen.spec.output.resourceId">Written on {{ names.get(chosen.spec.output.resourceId) ?? chosen.spec.output.resourceId }}.</template>
        </p>
        <p v-if="chosen.lastError" class="error">{{ chosen.lastError }}</p>
        <div v-if="canEdit" class="actions">
          <button class="small" @click="build(toForm(chosen.name, chosen.spec), chosen)">Edit</button>
          <button class="small" @click="run(chosen)">Run now</button>
          <button class="small" @click="backfill(chosen)">Backfill</button>
          <button class="small" @click="toggle(chosen)">{{ chosen.enabled ? 'Pause' : 'Resume' }}</button>
          <button class="danger small" @click="remove(chosen)">Delete</button>
        </div>
      </template>
      <template v-else>
        <p>{{ node.detail }}<template v-if="node.outs.length">: {{ node.outs.map((o) => o.stream).join(', ') }}</template></p>
        <p v-if="node.error" class="error">{{ node.error }}</p>
        <RouterLink v-if="PAGES[node.kind]" :to="PAGES[node.kind]!">Open {{ PAGES[node.kind]!.slice(1) }}</RouterLink>
      </template>
    </div>
  </template>

  <table v-else class="card">
    <thead><tr><th>Flow</th><th>From</th><th>Output</th><th>Last run</th><th></th></tr></thead>
    <tbody>
      <tr v-for="f in listed" :key="f.id">
        <td>
          {{ f.name }} <span v-if="!f.enabled" class="pill">paused</span>
          <div class="hint">{{ describe(f.spec) }}</div>
        </td>
        <td>{{ from(f.spec) }}</td>
        <td>
          {{ f.spec.output.stream }}
          <div v-if="f.spec.aggregate.fn === 'wind'" class="hint">+ {{ WIND_EXTRA.join(', ') }}</div>
          <div v-if="f.spec.detect" class="hint">
            + .score, .anomaly{{ f.spec.detect.seasonal ? ` (vs ${f.spec.detect.seasonal === 'daily' ? 'earlier days' : 'earlier weeks'})` : '' }}
          </div>
        </td>
        <td>
          {{ when(f.lastRunAt) || 'not yet' }}
          <div v-if="f.watermark" class="hint">done up to {{ when(f.watermark) }}</div>
          <div v-if="f.lastError" class="error">{{ f.lastError }}</div>
        </td>
        <td class="actions" v-if="canEdit">
          <button class="small" @click="build(toForm(f.name, f.spec), f)">Edit</button>
          <button class="small" @click="run(f)">Run now</button>
          <button class="small" @click="backfill(f)">Backfill</button>
          <button class="small" @click="toggle(f)">{{ f.enabled ? 'Pause' : 'Resume' }}</button>
          <button class="danger small" @click="remove(f)">Delete</button>
        </td>
      </tr>
      <tr v-if="!listed.length"><td colspan="5" class="empty">{{ flows.length ? 'No flow matches.' : 'No flows yet.' }}</td></tr>
    </tbody>
  </table>
</template>
