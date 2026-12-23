<script setup lang="ts">
import { computed, nextTick, ref, shallowRef } from 'vue'
import { useRoute } from 'vue-router'
import {
  api, formatLabels, type AlarmRule, type AutomationSpec, type CalcSpec, type Device, type Flow, type FlowSpec, type Processor, type ResourceSelector,
} from '../api'
import { useWorkspace, when } from '../composables'
import AlarmBuilder from '../flows/AlarmBuilder.vue'
import FlowBuilder from '../flows/FlowBuilder.vue'
import FlowMapView from '../flows/FlowMapView.vue'
import InsideHint from '../components/InsideHint.vue'
import MakeMenu from '../flows/MakeMenu.vue'
import ProcessorBuilder from '../flows/ProcessorBuilder.vue'
import { blankAlarm, describeAlarm, toAlarmForm, type AlarmForm } from '../flows/alarm'
import { ALARM, buildMap, ofSelector, overlap, streamName, type Draft, type Made, type MapNode, type Use } from '../flows/graph'
import { WIND_EXTRA, blankForm, describe, toForm, type FlowForm } from '../flows/spec'
import { blankAutomation, blankCalculation } from '../processing'
import { confirm, ask, daysAgo } from '../dialogs'
import PageHead from '../components/PageHead.vue'

const flows = ref<Flow[]>([])
const rules = ref<AlarmRule[]>([])
const calculations = ref<Processor<CalcSpec>[]>([])
const automations = ref<Processor<AutomationSpec>[]>([])
const devices = ref<Device[]>([])
const names = ref(new Map<string, string>())
const query = useRoute().query
let toEdit = String(query.edit ?? '') // "alarm:<id>", from another page
let loadedFor = ''
let opened = false // ?new=alarm starts a builder once
const { current, error, ready, canEdit, attempt, reload } = useWorkspace(async (ws) => {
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
  // Assets are not in the device list; ask for the ones used here.
  const used = [
    ...f.flatMap((x) => [x.spec.output.resourceId, x.spec.source.deviceId]), ...r.map((x) => x.spec.source.deviceId), ...[...c, ...a].map((x) => x.spec.source.resourceId),
  ]
  const ids = [...new Set(used)].filter((id): id is string => !!id && !names.value.has(id))
  for (const x of await Promise.all(ids.slice(0, 50).map((id) => api.getResource(id).catch(() => null)))) if (x) names.value.set(x.id, x.name)
  const n = toEdit && canEdit.value && map.value.nodes.find((x) => x.key === toEdit)
  toEdit = ''
  if (n) edit(n)
  else if (query.new && canEdit.value && !building.value && !opened) make(String(query.new) as Made)
  opened = true
}, String(query.workspace ?? ''))
const own = computed(() => devices.value.filter((d) => d.access === 'owner'))

const view = ref<'map' | 'list'>('map')
const search = ref('')
const picked = ref('')
const notice = ref('')
const choosing = ref(false)

// ---- Building ----
type Building =
  | { kind: 'flow'; form: FlowForm; was: Flow | null }
  | { kind: 'alarm'; form: AlarmForm; was: AlarmRule | null }
  | { kind: 'calculation'; name: string; spec: CalcSpec; was: Processor<CalcSpec> | null }
  | { kind: 'automation'; name: string; spec: AutomationSpec; was: Processor<AutomationSpec> | null }
const building = shallowRef<(Building & { key: number }) | null>(null)
const draft = shallowRef<Draft | null>(null)
let builds = 0
const top = ref<InstanceType<typeof PageHead> | null>(null)
async function build(b: Building) {
  if (building.value && !(await confirm('Drop what you are building and start on this one?', { action: 'Drop it' }))) return
  notice.value = ''
  draft.value = null
  building.value = { ...b, key: ++builds }
  picked.value = `${b.kind}:${b.was?.id ?? 'draft'}`
  nextTick(() => (top.value?.$el as HTMLElement | undefined)?.scrollIntoView({ block: 'start', behavior: 'smooth' }))
}
function close() {
  building.value = null
  draft.value = null
  if (picked.value.endsWith(':draft')) picked.value = ''
}
async function saved() {
  close()
  await reload()
}
const setDraft = <K extends Made>(kind: K, item: unknown) => (draft.value = item ? ({ kind, item } as Draft) : null)

const copy = <T,>(v: T): T => JSON.parse(JSON.stringify(v))
// What a new or changed definition reads, taken from a stream on the map.
const reading = (u: Use) => ({
  pick: u.who.id ? ('one' as const) : ('labels' as const),
  deviceId: u.who.id ?? '',
  labels: formatLabels(u.who.labels),
  stream: u.stream,
})
const selector = (u: Use): ResourceSelector => (u.who.id ? { resourceId: u.who.id } : { kind: u.who.kind ?? 'device', labels: u.who.labels })
const group = (u: Use) => (u.who.shared ? { shared: true, across: 'group' as const } : {})
const plain = (s: string) => /^[A-Za-z_]\w*$/.test(s) // can be used in a formula as it is
const inputName = (s: string) => s.replace(/\W/g, '_').replace(/^(?=\d)/, '_')

function make(kind: Made, u?: Use) {
  choosing.value = false
  switch (kind) {
    case 'flow':
      return build({ kind, form: { ...blankForm(), ...(u ? { ...reading(u), ...group(u) } : {}) }, was: null })
    case 'alarm':
      return build({ kind, form: { ...blankAlarm(), ...(u ? reading(u) : {}) }, was: null })
    case 'calculation': {
      const spec = blankCalculation()
      if (u) {
        spec.source = selector(u)
        spec.outputs = [{ stream: '', expr: inputName(u.stream) }]
        if (!plain(u.stream)) spec.inputs = { [inputName(u.stream)]: { stream: u.stream } }
      }
      return build({ kind, name: '', spec, was: null })
    }
    case 'automation': {
      const spec = blankAutomation()
      if (u) {
        spec.source = selector(u)
        if (u.stream === ALARM) Object.assign(spec, { on: 'alarm', when: "event.kind == 'raised'" })
        else {
          spec.streams = [u.stream]
          if (!plain(u.stream)) spec.inputs = { [inputName(u.stream)]: { stream: u.stream } }
        }
      }
      return build({ kind, name: '', spec, was: null })
    }
  }
}
function connect(u: Use, n: MapNode) {
  notice.value = ''
  if (n.draft) return void (notice.value = 'Save it first, or change what it reads in the builder above.')
  if (n.kind === 'flow') {
    const was = flows.value.find((x) => x.id === n.id)!
    return build({ kind: 'flow', form: { ...toForm(was.name, was.spec), ...reading(u), ...group(u) }, was })
  }
  if (n.kind === 'alarm') {
    const was = rules.value.find((x) => x.id === n.id)!
    return build({ kind: 'alarm', form: { ...toAlarmForm(was.name, was.spec), ...reading(u) }, was })
  }
  // Calculations and automations keep their devices and get one more input.
  const was = (n.kind === 'calculation' ? calculations.value : automations.value).find((x) => x.id === n.id)!
  if (n.reads.some((r) => r.stream === u.stream)) return void (notice.value = `${n.title} already reads ${streamName(u.stream)}.`)
  if (!overlap(u.who, ofSelector(was.spec.source), labelsOf.value))
    return void (notice.value = `${n.title} runs on other devices than ${streamName(u.stream)}. Edit it to read another device with an input.`)
  const spec = copy(was.spec)
  if (u.stream === ALARM) return void (notice.value = `${n.title} starts on data. Make a new automation from the alarm instead.`)
  if (n.kind === 'automation' && (spec as AutomationSpec).on !== 'alarm' && (spec as AutomationSpec).streams) (spec as AutomationSpec).streams!.push(u.stream)
  spec.inputs = { ...spec.inputs, [inputName(u.stream)]: { stream: u.stream } }
  build({ kind: n.kind, name: was.name, spec, was } as Building)
}
function edit(n: { kind: string; id: string }) {
  const by = <T extends { id: string }>(l: T[]) => copy(l.find((x) => x.id === n.id)!)
  if (n.kind === 'flow') {
    const was = by(flows.value)
    build({ kind: 'flow', form: toForm(was.name, was.spec), was })
  } else if (n.kind === 'alarm') {
    const was = by(rules.value)
    build({ kind: 'alarm', form: toAlarmForm(was.name, was.spec), was })
  } else if (n.kind === 'calculation') {
    const was = by(calculations.value)
    build({ kind: 'calculation', name: was.name, spec: was.spec, was })
  } else if (n.kind === 'automation') {
    const was = by(automations.value)
    build({ kind: 'automation', name: was.name, spec: was.spec, was })
  }
}

// ---- Map ----
const labelsOf = computed(() => new Map(devices.value.map((d) => [d.id, d.labels])))
const map = computed(() =>
  buildMap({
    flows: flows.value,
    draft: draft.value,
    rules: rules.value,
    calculations: calculations.value,
    automations: automations.value,
    labelsOf: labelsOf.value,
    names: names.value,
  }),
)
const node = computed(() => map.value.nodes.find((n) => n.key === picked.value))
const chosen = computed(() => (node.value?.kind === 'flow' ? flows.value.find((f) => f.id === node.value!.id) : undefined))
const rule = computed(() => (node.value?.kind === 'alarm' ? rules.value.find((r) => r.id === node.value!.id) : undefined))
const processor = computed(() => [...calculations.value, ...automations.value].find((p) => p.id === node.value?.id))
const PAGES = { calculation: '/calculations', automation: '/automations', alarm: '/alarms' } as Record<string, string>
const LINKS = { calculation: 'All calculations', automation: 'Runs and all automations', alarm: 'Alarms' } as Record<string, string>

// ---- Saved ones ----
const LISTS = { flow: flows, alarm: rules, calculation: calculations, automation: automations }
function toggleNode(n: MapNode) {
  const x = (LISTS[n.kind as Made].value as { id: string; enabled: boolean }[]).find((i) => i.id === n.id)!
  const next = { ...x, enabled: !x.enabled }
  if (n.kind === 'flow') return toggle(x as Flow)
  if (n.kind === 'alarm') return attempt(() => api.updateAlarmRule(next as AlarmRule))
  if (n.kind === 'calculation') return attempt(() => api.calculations.update(next as Processor<CalcSpec>))
  return attempt(() => api.automations.update(next as Processor<AutomationSpec>))
}
async function removeNode(n: MapNode) {
  if (n.kind === 'flow') return remove(chosen.value!)
  if (!(await confirm(`Delete the ${n.kind === 'alarm' ? 'rule' : n.kind} ${n.title}?`, { text: n.kind === 'alarm' ? 'Its alarm history goes too.' : 'Values already written stay.' }))) return
  const call = n.kind === 'alarm' ? api.deleteAlarmRule : n.kind === 'calculation' ? api.calculations.remove : api.automations.remove
  if ((await attempt(() => call(n.id))) && building.value?.was?.id === n.id) close()
}
const toggle = (f: Flow) => attempt(() => api.updateFlow({ ...f, enabled: !f.enabled }))
const run = (f: Flow) => attempt(() => api.runFlow(f.id))
async function backfill(f: Flow) {
  const d = await ask(`Backfill ${f.name}`, { text: 'Works out the windows again from this date.', label: 'From', type: 'date', value: daysAgo(7), action: 'Backfill' })
  if (d) await attempt(() => api.backfillFlow(f.id, new Date(d).toISOString()))
}
async function remove(f: Flow) {
  if (!(await confirm(`Delete the flow ${f.name}?`, { text: 'Results already written stay.' }))) return
  if ((await attempt(() => api.deleteFlow(f.id))) && building.value?.was?.id === f.id) close()
}
const from = (s: FlowSpec) => (s.source.deviceId ? (names.value.get(s.source.deviceId) ?? `device ${s.source.deviceId.slice(0, 8)}`) : formatLabels(s.source.labels))
const listed = computed(() => {
  const q = search.value.trim().toLowerCase()
  return flows.value.filter((f) => !q || `${f.name} ${describe(f.spec)} ${from(f.spec)} ${f.spec.output.stream}`.toLowerCase().includes(q))
})
</script>

<template>
  <PageHead ref="top" title="Flows" scoped>
    See where data comes from, what is worked out from it and who is told. A flow turns samples into averages, totals and other
    figures over time, and writes them as a new stream that dashboards, alarm rules, calculations and automations can use.
  </PageHead>
  <div class="flows-bar">
    <span class="segmented" role="group" aria-label="View">
      <button type="button" :aria-pressed="view === 'map'" @click="view = 'map'">Map</button>
      <button type="button" :aria-pressed="view === 'list'" @click="view = 'list'">List</button>
    </span>
    <input v-model="search" type="search" placeholder="Find a flow or stream" aria-label="Find a flow or stream" />
    <span v-if="canEdit" class="newmenu">
      <button type="button" aria-haspopup="menu" :aria-expanded="choosing" @pointerdown.stop @click="choosing = !choosing">New…</button>
      <MakeMenu v-if="choosing" @make="make" @close="choosing = false" />
    </span>
  </div>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="notice" class="error" role="status">{{ notice }}</p>

  <template v-if="building && canEdit">
    <FlowBuilder
      v-if="building.kind === 'flow'" :key="building.key" :workspace="current" :initial="building.form" :flow="building.was" :devices="devices" :names="names"
      @draft="setDraft('flow', $event)" @saved="saved" @cancel="close"
    />
    <AlarmBuilder
      v-else-if="building.kind === 'alarm'" :key="building.key" :workspace="current" :initial="building.form" :rule="building.was" :devices="own" :names="names"
      @draft="setDraft('alarm', $event)" @saved="saved" @cancel="close"
    />
    <ProcessorBuilder
      v-else-if="building.kind === 'calculation'" :key="building.key" kind="calculation" :workspace="current" :initial="building.spec" :name="building.name" :saved="building.was" :devices="own"
      @draft="setDraft('calculation', $event)" @saved="saved" @cancel="close"
    />
    <ProcessorBuilder
      v-else :key="building.key" kind="automation" :workspace="current" :initial="building.spec" :name="building.name" :saved="building.was" :devices="own"
      @draft="setDraft('automation', $event)" @saved="saved" @cancel="close"
    />
  </template>

  <template v-if="view === 'map'">
    <template v-if="map.nodes.length">
      <FlowMapView
        :map="map" :picked="picked" :can-edit="canEdit" :search="search"
        @pick="(picked = $event), (notice = '')" @start="(u, kind) => make(kind, u)" @connect="connect" @refuse="notice = $event"
      />
      <p v-if="!node" class="hint">
        Lines show which stream feeds what. Click a card for details.
        <template v-if="canEdit">Click a <b>+</b> to make something from that stream, or drag it onto another card to connect them.</template>
      </p>
    </template>
    <p v-else class="card notice">Nothing here yet. <template v-if="canEdit">Press New, choose what to make, and watch the result take shape before you save it.</template></p>
    <InsideHint v-if="ready && !map.nodes.length" />

    <div v-if="node && !node.draft" class="card detail flow-detail">
      <h2>{{ node.title }} <span v-if="node.off" class="pill paused">paused</span></h2>
      <template v-if="chosen">
        <p>{{ describe(chosen.spec) }}, from {{ from(chosen.spec) }}.</p>
        <p class="hint">
          Last run {{ when(chosen.lastRunAt) || 'not yet' }}<template v-if="chosen.watermark">, done up to {{ when(chosen.watermark) }}</template>.
          <template v-if="chosen.spec.output.resourceId">Written on {{ names.get(chosen.spec.output.resourceId) ?? chosen.spec.output.resourceId }}.</template>
        </p>
        <p v-if="chosen.lastError" class="error">{{ chosen.lastError }}</p>
      </template>
      <template v-else-if="rule">
        <p>Raises a {{ rule.spec.severity }} alarm when {{ describeAlarm(rule.spec) }}.</p>
        <p class="hint">Tells {{ [rule.spec.notify.webhook ? 'a webhook' : '', ...(rule.spec.notify.emails ?? [])].filter(Boolean).join(', ') || 'nobody by email or webhook' }}.</p>
      </template>
      <template v-else-if="processor">
        <p v-if="node.outs.length">Writes {{ node.outs.map((o) => streamName(o.stream)).join(', ') }}.</p>
        <p class="hint">Last run {{ when(processor.lastRunAt) || 'not yet' }}<template v-if="processor.runs">, {{ processor.runs.toLocaleString() }} in all</template>.</p>
        <p v-if="processor.lastError" class="error">{{ processor.lastError }}</p>
      </template>
      <p v-else class="hint">{{ node.detail }}. Sends {{ node.outs.map((o) => o.stream).join(', ') }}.</p>
      <div class="actions">
        <template v-if="canEdit && node.kind !== 'source'">
          <button class="small" @click="edit(node)">Edit</button>
          <template v-if="chosen">
            <button class="small" @click="run(chosen)">Run now</button>
            <button class="small" @click="backfill(chosen)">Backfill</button>
          </template>
          <button class="small" @click="toggleNode(node)">{{ node.off ? 'Resume' : 'Pause' }}</button>
          <button class="danger small" @click="removeNode(node)">Delete</button>
        </template>
        <RouterLink v-if="PAGES[node.kind]" :to="PAGES[node.kind]!">{{ LINKS[node.kind] }}</RouterLink>
      </div>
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
          <button class="small" @click="edit({ kind: 'flow', id: f.id })">Edit</button>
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
