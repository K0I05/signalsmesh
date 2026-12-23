<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, parseLabels, type Device, type Flow, type FlowPreview, type LatestRow } from '../api'
import { fmtAxis } from '../widgets/format'
import PreviewChart from './PreviewChart.vue'
import { FNS, WIND_EXTRA, outputFor, toSpec, windowsOf, type FlowForm } from './spec'

// Builds one flow as a row of blocks, and shows what it would write for
// the latest readings before it is saved.
const props = defineProps<{ workspace: string; initial: FlowForm; flow: Flow | null; devices: Device[]; names: Map<string, string> }>()
const emit = defineEmits<{ draft: [f: Flow | null]; saved: []; cancel: [] }>()

const form = ref<FlowForm>({ ...props.initial })
const error = ref('')
const saving = ref(false)
type Block = 'devices' | 'reading' | 'work' | 'check' | 'result'
const block = ref<Block>(form.value.labels || form.value.deviceId ? (form.value.stream ? 'work' : 'reading') : 'devices')

const windows = computed(() => windowsOf(form.value))
const output = computed(() => outputFor(form.value, windows.value[0] ?? ''))
const editing = computed(() => !!props.flow)

// ---- Devices and their streams ----
const rows = ref<LatestRow[]>([])
const looked = ref(false)
let look = 0
async function findDevices() {
  const f = form.value
  const mine = ++look
  const labels = parseLabels(f.labels)
  const some = f.pick === 'one' ? !!f.deviceId : Object.values(labels).some(Boolean)
  // One by one, because lists leave out assets.
  const one = async (id: string): Promise<LatestRow[]> => {
    const [device, streams] = await Promise.all([api.getResource(id), api.latest(id)])
    return [{ device, access: device.access ?? 'owner', streams }]
  }
  const found = some ? await (f.pick === 'one' ? one(f.deviceId) : api.latestMany({ labels })).catch(() => []) : []
  if (mine !== look) return
  rows.value = found
  looked.value = some
}
let lookTimer = 0
watch(() => [form.value.pick, form.value.labels, form.value.deviceId], () => {
  clearTimeout(lookTimer)
  lookTimer = window.setTimeout(findDevices, 300)
}, { immediate: true })
const streams = computed(() => {
  const out = new Map<string, { n: number; value: unknown }>()
  for (const r of rows.value) for (const [s, p] of Object.entries(r.streams)) out.set(s, { n: (out.get(s)?.n ?? 0) + 1, value: out.get(s)?.value ?? p.value })
  return [...out].sort(([a], [b]) => a.localeCompare(b))
})
const show = (v: unknown) => (typeof v === 'number' ? fmtAxis(v) : typeof v === 'object' ? '…' : String(v))

// ---- What is still missing, by block ----
const missing = computed(() => {
  const f = form.value
  const out: Partial<Record<Block | 'name', string>> = {}
  if (f.pick === 'one' ? !f.deviceId : !Object.values(parseLabels(f.labels)).some(Boolean)) out.devices = 'Choose devices'
  if (!f.stream) out.reading = 'Choose a stream'
  else if (f.fn === 'wind' && !f.direction) out.reading = 'Choose the direction stream'
  if (!windows.value.length) out.work = 'Set a window'
  else if (f.fn === 'time_in_state' && !f.state) out.work = 'Set the state'
  if (f.across === 'group' && !f.resourceId) out.result = 'Choose where to write'
  if (!f.name.trim()) out.name = 'Give the flow a name'
  return out
})
const previewable = computed(() => {
  const { devices, reading, work } = missing.value
  return !devices && !reading && !work
})
const firstMissing = computed(() => Object.values(missing.value)[0] ?? '')

const fnName = computed(() => FNS.find(([v]) => v === form.value.fn)?.[1].replace(/ \(.*| of a counter.*|:.*/, '') ?? form.value.fn)
const blocks = computed(() => {
  const f = form.value
  const n = rows.value.length
  const sending = rows.value.filter((r) => r.streams[f.stream]).length
  const where = f.pick === 'one' ? (props.names.get(f.deviceId) ?? f.deviceId.slice(0, 8)) : f.labels
  return [
    { id: 'devices', title: 'Devices', main: where, sub: looked.value ? (f.pick === 'one' ? 'One device or asset' : `${n === 500 ? '500 or more' : n} match`) : '' },
    { id: 'reading', title: 'Reading', main: f.fn === 'wind' && f.direction ? `${f.stream}, ${f.direction}` : f.stream, sub: !f.stream || !n ? '' : f.pick === 'one' ? (sending ? 'Has readings' : 'No readings yet') : `${sending} of ${n} send it` },
    { id: 'work', title: 'Work out', main: fnName.value, sub: windows.value.length ? `every ${windows.value.join(', ')}` : '' },
    {
      id: 'check', title: 'Spot anomalies', main: f.detect && !f.period ? `Score ${f.threshold} or more` : 'Off',
      sub: f.detect && !f.period ? (f.seasonal === 'daily' ? 'vs earlier days' : f.seasonal === 'weekly' ? 'vs earlier weeks' : 'vs the windows before') : 'Optional',
    },
    { id: 'result', title: 'Result', main: output.value, sub: f.across === 'group' ? `on ${props.names.get(f.resourceId) ?? (f.resourceId.slice(0, 8) || '…')}` : f.pick === 'one' ? 'on the same device' : 'on each device' },
  ] as { id: Block; title: string; main: string; sub: string }[]
})

// ---- Preview ----
const preview = ref<FlowPreview | null>(null)
const previewError = ref('')
const loading = ref(false)
const device = ref('')
const stream = ref('')
const wanted = computed(() => {
  if (!previewable.value) return ''
  const s = toSpec(form.value, windows.value[0]!, props.flow?.spec)
  // The place of a group's result does not change the numbers.
  return JSON.stringify({ ...s, output: { stream: s.output.stream } })
})
let run = 0
let timer = 0
async function load() {
  const mine = ++run
  if (!wanted.value) {
    preview.value = null
    previewError.value = ''
    loading.value = false
    return
  }
  loading.value = true
  try {
    const p = await api.previewFlow(props.workspace, JSON.parse(wanted.value))
    if (mine !== run) return
    preview.value = p
    previewError.value = ''
    if (form.value.across === 'group') device.value = ''
    else if (!p.inputs.some((d) => d.id === device.value)) device.value = p.inputs[0]?.id ?? ''
    if (!resultStreams.value.includes(stream.value)) stream.value = output.value
  } catch (e) {
    if (mine !== run) return
    preview.value = null
    previewError.value = (e as Error).message
  }
  loading.value = false
}
watch(wanted, () => {
  clearTimeout(timer)
  timer = window.setTimeout(load, 400)
}, { immediate: true })
const resultStreams = computed(() => {
  const all = new Set(preview.value?.results.flatMap((r) => Object.keys(r.streams ?? {})) ?? [])
  return [output.value, ...[...all].filter((s) => s !== output.value).sort()]
})
const texts = computed(() => [...new Set(preview.value?.inputs.flatMap((i) => i.texts ?? []) ?? [])])
const zone = computed(() => (form.value.period && form.value.timezone) || Intl.DateTimeFormat().resolvedOptions().timeZone)
const table = computed(() => {
  const p = preview.value
  const r = p?.results.find((x) => !device.value || x.id === device.value)
  return (r?.streams?.[stream.value] ?? []).slice().reverse()
})
const chartZone = computed(() => {
  try {
    new Intl.DateTimeFormat(undefined, { timeZone: zone.value })
    return zone.value
  } catch {
    return 'UTC'
  }
})
const stale = computed(() => {
  const p = preview.value
  if (!p?.windows.length) return false
  const last = p.windows.length - 1
  return Date.now() - new Date(p.to).getTime() > 3 * (new Date(p.windows[last]!).getTime() - new Date(p.windows[last - 1]!).getTime()) + 3600e3
})

// The map shows the flow while it is being built.
watch(form, () => {
  const spec = toSpec(form.value, windows.value[0] ?? '', props.flow?.spec)
  emit('draft', { id: props.flow?.id ?? 'draft', workspaceId: props.workspace, name: form.value.name, spec, enabled: props.flow?.enabled ?? true, lastError: '' })
}, { immediate: true, deep: true })
onUnmounted(() => {
  clearTimeout(timer)
  clearTimeout(lookTimer)
  run++
  look++
  emit('draft', null)
})

async function newAsset() {
  const name = window.prompt('Name of the asset that will hold the group results', form.value.name || 'Group results')
  if (!name) return
  error.value = ''
  try {
    const a = await api.createAsset({ workspaceId: props.workspace, name })
    props.names.set(a.id, a.name)
    form.value.resourceId = a.id
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function save() {
  if (firstMissing.value || saving.value) return
  const f = form.value
  error.value = ''
  saving.value = true
  const all = windows.value
  try {
    if (props.flow) {
      await api.updateFlow({ id: props.flow.id, enabled: props.flow.enabled, name: f.name, spec: toSpec(f, all[0]!, props.flow.spec) })
    } else {
      const todo = all.map((w) => ({ window: w, name: all.length > 1 ? `${f.name} ${w}` : f.name, spec: toSpec(f, w) }))
      while (todo.length) {
        try {
          await api.createFlow(props.workspace, { name: todo[0]!.name, spec: todo[0]!.spec })
        } catch (e) {
          // Leave only what is still to do, so a second try does not repeat the rest.
          if (todo.length < all.length) {
            f.window = todo.map((t) => t.window).join(', ')
            if (todo.length === 1) Object.assign(f, { name: todo[0]!.name, output: todo[0]!.spec.output.stream })
          }
          throw e
        }
        todo.shift()
      }
    }
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  }
  saving.value = false
}
const tooMany = computed(() => editing.value && windows.value.length > 1)
</script>

<template>
  <form class="card builder" novalidate @submit.prevent="save">
    <div class="builder-head">
      <input v-model="form.name" class="grow" aria-label="Name" placeholder="Name of the flow, such as Hourly energy" />
      <button type="submit" :disabled="!!firstMissing || saving || tooMany">
        {{ editing ? 'Save changes' : windows.length > 1 ? `Create ${windows.length} flows` : 'Create flow' }}
      </button>
      <button type="button" class="secondary" @click="emit('cancel')">Cancel</button>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <p v-else-if="tooMany" class="error">A saved flow has one window. Create a new flow for the others.</p>

    <div class="blocks" role="tablist" aria-label="Steps of the flow">
      <template v-for="(b, i) in blocks" :key="b.id">
        <span v-if="i" class="arrow" aria-hidden="true">→</span>
        <button
          type="button" role="tab" class="block" :class="{ on: block === b.id, todo: missing[b.id], idle: b.id === 'check' && !(form.detect && !form.period) }"
          :aria-selected="block === b.id" @click="block = b.id"
        >
          <small>{{ b.title }}</small>
          <strong :title="b.main">{{ missing[b.id] ?? b.main }}</strong>
          <span>{{ b.sub || '\u00a0' }}</span>
        </button>
      </template>
    </div>

    <div class="block-fields form" role="tabpanel">
      <template v-if="block === 'devices'">
        <label>
          Read
          <select v-model="form.pick">
            <option value="labels">Devices with labels</option>
            <option value="one">One device or asset</option>
          </select>
        </label>
        <label v-if="form.pick === 'labels'" class="wide">Labels <input v-model="form.labels" placeholder="site=hangar-7, kind=meter" /></label>
        <label v-else class="wide">
          Device
          <select v-model="form.deviceId">
            <option value="" disabled>Choose…</option>
            <option v-if="form.deviceId && !devices.some((d) => d.id === form.deviceId)" :value="form.deviceId">{{ names.get(form.deviceId) ?? form.deviceId }}</option>
            <option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option>
          </select>
        </label>
        <p v-if="looked && form.pick === 'labels'" class="hint full">
          <template v-if="rows.length">{{ rows.slice(0, 8).map((r) => r.device.name).join(', ') }}{{ rows.length > 8 ? ` and ${rows.length - 8} more` : '' }}</template>
          <template v-else>No device you can see has these labels yet.</template>
        </p>
      </template>

      <template v-else-if="block === 'reading'">
        <label>{{ form.fn === 'wind' ? 'Speed stream' : 'Stream' }} <input v-model="form.stream" :placeholder="form.fn === 'wind' ? 'wind_speed' : 'energy'" /></label>
        <label v-if="form.fn === 'wind'">Direction stream (degrees) <input v-model="form.direction" placeholder="wind_direction" /></label>
        <div v-if="streams.length" class="full chips">
          <span class="hint">These devices send:</span>
          <button v-for="[s, v] in streams.slice(0, 60)" :key="s" type="button" class="chip" :class="{ on: s === form.stream || (form.fn === 'wind' && s === form.direction) }" @click="form.fn === 'wind' && form.stream && s !== form.stream && !form.direction ? (form.direction = s) : (form.stream = s)">
            {{ s }} <small>{{ show(v.value) }}</small>
          </button>
        </div>
      </template>

      <template v-else-if="block === 'work'">
        <label>
          Function
          <select v-model="form.fn"><option v-for="[v, l] in FNS" :key="v" :value="v">{{ l }}</option></select>
        </label>
        <label v-if="form.fn === 'time_in_state'">
          State <input v-model="form.state" placeholder="running" list="flow-states" />
          <datalist id="flow-states"><option v-for="t in texts" :key="t" :value="t" /></datalist>
        </label>
        <label>
          Window
          <select v-model="form.period">
            <option value="">Fixed length</option>
            <option value="day">Calendar day</option>
            <option value="week">Calendar week</option>
            <option value="month">Calendar month</option>
            <option value="quarter">Calendar quarter</option>
            <option value="year">Calendar year</option>
          </select>
        </label>
        <label v-if="!form.period">Length <input v-model="form.window" size="12" :placeholder="editing ? '15m' : '15m or 2m, 10m, 1h'" /></label>
        <label v-else>Time zone <input v-model="form.timezone" placeholder="UTC" /></label>
        <label>Wait for late data <input v-model="form.grace" size="6" placeholder="1m" /></label>
        <label class="check"><input v-model="form.partial" type="checkbox" :disabled="form.detect && !form.period" /> Show the window in progress</label>
        <p v-if="windows.length > 1 && !editing" class="hint full">
          Creates {{ windows.length }} flows, writing <code>{{ windows.map((w) => outputFor(form, w)).join(', ') }}</code>. The preview shows the first.
        </p>
      </template>

      <template v-else-if="block === 'check'">
        <p v-if="form.period" class="hint full">Anomalies need a window of fixed length, not a calendar one.</p>
        <template v-else>
          <label class="check"><input v-model="form.detect" type="checkbox" :disabled="form.partial" /> Flag anomalies</label>
          <p v-if="form.partial" class="hint full">Turn off "Show the window in progress" first: anomalies compare complete windows.</p>
          <template v-if="form.detect">
            <label>
              Compare with
              <select v-model="form.seasonal">
                <option value="">the windows just before</option>
                <option value="daily">the same time on earlier days</option>
                <option value="weekly">the same time in earlier weeks</option>
              </select>
            </label>
            <label>Flag at score <input v-model="form.threshold" type="number" step="0.5" min="0.5" max="50" /></label>
            <p class="hint full">
              Also writes <code>{{ output || 'output' }}.score</code> (how unusual, in standard deviations) and
              <code>{{ output || 'output' }}.anomaly</code> (1 or 0). Add an alarm rule on either.
            </p>
          </template>
        </template>
      </template>

      <template v-else>
        <label>
          Result
          <select v-model="form.across">
            <option value="device">Per device</option>
            <option value="group">One for the group</option>
          </select>
        </label>
        <label>Output stream <input v-model="form.output" :placeholder="output || 'energy_sum_1h'" /></label>
        <template v-if="form.across === 'group'">
          <label class="wide">
            Write results to (resource ID)
            <span class="picker"><input v-model="form.resourceId" /><button type="button" class="small" @click="newAsset">New asset</button></span>
          </label>
          <label class="check"><input v-model="form.shared" type="checkbox" /> Include devices other workspaces share with this one</label>
        </template>
        <p v-if="form.fn === 'wind'" class="hint full">
          <code>{{ output || 'wind_10m' }}</code> is the average speed. Also writes <code>{{ WIND_EXTRA.join(', ') }}</code>: lowest and highest speed,
          direction at the highest speed, spread, average direction (weighted by speed, and not weighted), its spread both ways, and vector speed.
        </p>
      </template>
    </div>

    <div class="builder-preview">
      <div class="preview-head">
        <strong>Preview</strong>
        <span class="hint">Works on stored readings. Nothing is written until you save.</span>
        <span v-if="loading" class="hint" role="status">Working it out…</span>
        <template v-if="preview?.windows.length">
          <label v-if="form.across !== 'group' && preview.inputs.length > 1" class="inline">
            Device
            <select v-model="device"><option v-for="d in preview.inputs" :key="d.id" :value="d.id">{{ d.name }}</option></select>
          </label>
          <label v-if="resultStreams.length > 1" class="inline">
            Show
            <select v-model="stream"><option v-for="s in resultStreams" :key="s" :value="s">{{ s }}</option></select>
          </label>
        </template>
      </div>
      <p v-if="previewError" class="error">{{ previewError }}</p>
      <p v-else-if="!previewable" class="hint">Choose devices, a stream and a window to see the result here.</p>
      <template v-else-if="preview">
        <p v-if="!preview.matched" class="hint">No device in this workspace has these labels yet, so there is nothing to show. You can still save the flow.</p>
        <p v-else-if="!preview.sending" class="hint">None of the {{ preview.matched }} devices has sent <code>{{ form.stream }}</code> yet. You can still save the flow.</p>
        <div v-else :class="{ fading: loading }">
          <PreviewChart :preview="preview" :stream="stream" :input-name="form.stream" :device="device" :anomalies="form.detect" :timezone="chartZone" />
          <p class="hint">
            <template v-if="stale">The last readings are from {{ new Date(preview.to).toLocaleString() }}, so the preview ends there. </template>
            <template v-if="form.across === 'group'">
              Combines {{ preview.used }}{{ preview.used < preview.sending ? ` of ${preview.sending}` : '' }} devices<template v-if="preview.inputs.length < preview.used">, with readings of the first {{ preview.inputs.length }} drawn</template>.
            </template>
            <template v-else-if="preview.used < preview.sending">Shows the first {{ preview.used }} of {{ preview.sending }} devices. </template>
            <template v-if="form.detect && !form.period">Red dots are anomalies. Scores need five earlier windows to compare with.</template>
          </p>
          <details v-if="table.length">
            <summary class="hint">Results as a table</summary>
            <div class="preview-table">
              <table><tbody><tr v-for="p in table" :key="p.ts"><td>{{ new Date(p.ts).toLocaleString(undefined, { timeZone: chartZone }) }}</td><td>{{ Number(p.value.toPrecision(6)) }}</td></tr></tbody></table>
            </div>
          </details>
        </div>
      </template>
    </div>
    <p v-if="firstMissing" class="hint">Still needed: {{ Object.values(missing).join(', ').toLowerCase() }}.</p>
    <p v-else-if="editing" class="hint">Changes apply from the next window on. Use Backfill to work out past windows again.</p>
  </form>
</template>
