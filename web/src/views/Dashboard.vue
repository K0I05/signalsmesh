<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, formatLabels, parseLabels, type Dashboard, type Device, type Widget, type WidgetType } from '../api'
import ValueWidget from '../widgets/ValueWidget.vue'
import ChartWidget from '../widgets/ChartWidget.vue'
import TableWidget from '../widgets/TableWidget.vue'
import AlarmsWidget from '../widgets/AlarmsWidget.vue'
import DiagramWidget from '../widgets/DiagramWidget.vue'
import { parseRules, type Binding, type Click } from '../widgets/diagram'
import { SAMPLE_BINDINGS, SAMPLE_CLICKS, SAMPLE_SVG } from '../widgets/sampleDiagram'
import GaugeWidget from '../widgets/GaugeWidget.vue'
import StatusWidget from '../widgets/StatusWidget.vue'
import MapWidget from '../widgets/MapWidget.vue'
import ControlWidget from '../widgets/ControlWidget.vue'
import TileOptions from '../widgets/TileOptions.vue'
import TimeRange from '../components/TimeRange.vue'
import { browserZone, fixedRange, isFixed, isRange, resolveRange } from '../widgets/timerange'
import { readingName } from '../widgets/format'
import { debounce, useLive } from '../live'

const route = useRoute()
const router = useRouter()
const dash = ref<Dashboard | null>(null)
const error = ref('')
const editing = ref(false)
const dirty = ref(false)
const tick = ref(0)
const range = ref('24h')
const ROW = 64

// The time shown by charts and trails, in the dashboard's time zone or the
// viewer's own.
const zone = computed(() => dash.value?.spec.timezone || browserZone())
const timeWindow = computed(() => (void tick.value, resolveRange(range.value, zone.value)))
const beforeZoom = ref('')
function zoom(from: number, to: number) {
  if (!beforeZoom.value) beforeZoom.value = range.value
  range.value = fixedRange(from, to)
}
function unzoom() {
  if (beforeZoom.value) range.value = beforeZoom.value
  beforeZoom.value = ''
}
// Picking another range ends the zoom.
watch(range, (r) => {
  if (!isFixed(r)) beforeZoom.value = ''
})
const zones = (Intl as { supportedValuesOf?: (k: string) => string[] }).supportedValuesOf?.('timeZone') ?? []

// Devices each variable can pick from, and the current picks (kept in the URL).
const options = reactive<Record<string, Device[]>>({})
const picks = reactive<Record<string, string>>({})
const allDevices = ref<Device[]>([])
const names = computed(() => Object.fromEntries(allDevices.value.map((d) => [d.id, d.name])))

async function load() {
  error.value = ''
  try {
    const d = await api.dashboard(route.params.id as string)
    dash.value = d
    const asked = String(route.query.range ?? '')
    range.value = isRange(asked) ? asked : d.spec.range || '24h'
    dirty.value = false
    allDevices.value = await api.listDevices().catch(() => [])
    for (const v of d.spec.variables ?? []) {
      options[v.name] = await api.listDevices(v.labels).catch(() => [])
      const fromUrl = route.query['v.' + v.name] as string | undefined
      picks[v.name] = options[v.name].some((x) => x.id === fromUrl) ? fromUrl! : (options[v.name][0]?.id ?? '')
    }
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(
  () => ({ ...picks, range: range.value }),
  () => {
    const q: Record<string, string> = { range: range.value }
    for (const [k, v] of Object.entries(picks)) if (v) q['v.' + k] = v
    router.replace({ query: q })
  },
)

// Widgets reload when their devices change (live, from any server), and
// once a minute in case the live stream is unavailable.
let timer = 0
const refresh = debounce(() => {
  if (!editing.value) tick.value++
}, 800)
onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (!editing.value && document.visibilityState === 'visible') tick.value++
  }, 60000)
})
onUnmounted(() => clearInterval(timer))

const devicesOf = (w: Widget): string[] => {
  if (w.source.deviceId) return [w.source.deviceId]
  if (w.source.variable) return picks[w.source.variable] ? [picks[w.source.variable]] : []
  if (w.source.labels) return allDevices.value.filter((d) => Object.entries(w.source.labels!).every(([k, v]) => d.labels[k] === v)).map((d) => d.id)
  return []
}
// Everything the dashboard shows; alarm tiles follow every visible device.
const followed = computed(() => {
  const ws = dash.value?.spec.widgets ?? []
  const ids = new Set(ws.flatMap(devicesOf))
  if (ws.some((w) => w.type === 'alarms')) for (const d of allDevices.value) ids.add(d.id)
  return [...ids]
})
useLive(followed, refresh, refresh)
const gridRows = computed(() => Math.max(4, ...(dash.value?.spec.widgets ?? []).map((w) => w.y + w.h)) + (editing.value ? 3 : 0))
const style = (w: Widget) => ({ gridColumn: `${w.x + 1} / span ${w.w}`, gridRow: `${w.y + 1} / span ${w.h}`, order: w.y * 12 + w.x })

// A click on a table row, light or map marker picks that device in the first variable that offers it.
function pickFromTable(id: string) {
  for (const v of dash.value?.spec.variables ?? []) {
    if (options[v.name]?.some((d) => d.id === id)) {
      picks[v.name] = id
      return
    }
  }
}

// ---- Editing ----
const gridEl = ref<HTMLElement | null>(null)
const selected = ref<Widget | null>(null)
const overlaps = (a: Widget, b: Widget) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h
// Push widgets that overlap the moved one downwards, repeatedly.
function settle(moved: Widget) {
  const ws = dash.value!.spec.widgets
  const queue = [moved]
  for (let guard = 0; queue.length && guard < 500; guard++) {
    const m = queue.shift()!
    for (const o of ws) {
      if (o !== m && overlaps(o, m)) {
        o.y = m.y + m.h
        queue.push(o)
      }
    }
  }
  // Then let every tile float up into free space, top to bottom.
  for (const w of [...ws].sort((a, b) => a.y - b.y || a.x - b.x)) {
    while (w.y > 0 && !ws.some((o) => o !== w && overlaps(o, { ...w, y: w.y - 1 }))) w.y--
  }
  dirty.value = true
}
let drag: { w: Widget; mode: 'move' | 'size'; sx: number; sy: number; x: number; y: number; ww: number; h: number } | null = null
function startDrag(e: PointerEvent, w: Widget, mode: 'move' | 'size') {
  if (!editing.value) return
  e.preventDefault()
  selected.value = w
  drag = { w, mode, sx: e.clientX, sy: e.clientY, x: w.x, y: w.y, ww: w.w, h: w.h }
  window.addEventListener('pointermove', onDrag)
  window.addEventListener('pointerup', endDrag, { once: true })
}
function onDrag(e: PointerEvent) {
  if (!drag || !gridEl.value) return
  const col = gridEl.value.clientWidth / 12
  const dx = Math.round((e.clientX - drag.sx) / col)
  const dy = Math.round((e.clientY - drag.sy) / (ROW + 12))
  const w = drag.w
  if (drag.mode === 'move') {
    w.x = Math.min(Math.max(drag.x + dx, 0), 12 - w.w)
    w.y = Math.max(drag.y + dy, 0)
  } else {
    w.w = Math.min(Math.max(drag.ww + dx, 1), 12 - w.x)
    w.h = Math.min(Math.max(drag.h + dy, 1), 20)
  }
}
function endDrag() {
  window.removeEventListener('pointermove', onDrag)
  if (drag) settle(drag.w)
  drag = null
}

const DEFAULTS: Record<WidgetType, Partial<Widget>> = {
  value: { w: 3, h: 2, streams: [] },
  chart: { w: 6, h: 4, streams: [] },
  table: { w: 12, h: 4, source: { labels: {} } },
  alarms: { w: 6, h: 3 },
  text: { w: 4, h: 2, options: { text: 'Notes' } },
  diagram: { w: 6, h: 5, streams: [], options: { bindings: [], clicks: [] } },
  gauge: { w: 3, h: 3, streams: [] },
  status: { w: 4, h: 2, streams: [] },
  map: { w: 6, h: 6, streams: [], source: { labels: {} } },
  control: { w: 4, h: 3, options: { controls: [{ label: '', kind: 'button', target: 'command', name: '' }] } },
}
const ONE_DEVICE: WidgetType[] = ['value', 'chart', 'diagram', 'gauge', 'status', 'control']
const BY_LABELS: WidgetType[] = ['chart', 'status', 'map'] // may also show every device with labels
const WITH_STREAMS: WidgetType[] = ['value', 'chart', 'table', 'gauge', 'status', 'map']
const TILES: Record<WidgetType, string> = {
  value: 'Values', chart: 'Chart', gauge: 'Gauge', status: 'Status', table: 'Table', map: 'Map',
  control: 'Controls', alarms: 'Alarms', diagram: 'Diagram', text: 'Text',
}
function heading(w: Widget) {
  if (w.title) return w.title
  if (w.type === 'text' || w.type === 'diagram') return ''
  return (w.type === 'control' ? '' : (w.streams ?? []).map(readingName).join(', ')) || TILES[w.type]
}
function addWidget(type: WidgetType) {
  const d = dash.value!
  const firstVar = d.spec.variables?.[0]?.name
  const w: Widget = {
    id: Math.random().toString(36).slice(2, 10),
    type,
    title: '',
    x: 0,
    y: gridRows.value - 3,
    w: 4,
    h: 2,
    source: ONE_DEVICE.includes(type) ? (firstVar ? { variable: firstVar } : { deviceId: '' }) : {},
    ...structuredClone(DEFAULTS[type]),
  } as Widget
  d.spec.widgets.push(w)
  settle(w)
  selected.value = w
}
function removeWidget(w: Widget) {
  const ws = dash.value!.spec.widgets
  ws.splice(ws.indexOf(w), 1)
  selected.value = null
  dirty.value = true
}

// Text fields of the selected widget's form, parsed on change.
const sourceMode = computed({
  get: () => (selected.value?.source.variable !== undefined ? 'variable' : selected.value?.source.labels !== undefined ? 'labels' : 'device'),
  set: (m: string) => {
    const w = selected.value!
    w.source = m === 'variable' ? { variable: dash.value!.spec.variables?.[0]?.name ?? '' } : m === 'labels' ? { labels: {} } : { deviceId: '' }
    dirty.value = true
  },
})
const text = (get: () => string, set: (v: string) => void) => computed({ get, set: (v: string) => (set(v), (dirty.value = true)) })
const streamsText = text(
  () => (selected.value?.streams ?? []).join(', '),
  (v) => (selected.value!.streams = v.split(',').map((s) => s.trim()).filter(Boolean)),
)
const labelsText = text(
  () => formatLabels(selected.value?.source.labels),
  (v) => (selected.value!.source.labels = parseLabels(v)),
)
const opt = (k: 'unit' | 'fn' | 'text') =>
  text(
    () => (selected.value?.options?.[k] as string) ?? '',
    (v) => (selected.value!.options = { ...selected.value!.options, [k]: v || undefined }),
  )
const timezoneText = computed({
  get: () => dash.value?.spec.timezone ?? '',
  set: (v: string) => {
    try {
      if (v) new Intl.DateTimeFormat('en', { timeZone: v })
      dash.value!.spec.timezone = v || undefined
      dirty.value = true
    } catch {
      /* keep typing */
    }
  },
})
const unitText = opt('unit')
const fnText = opt('fn')
const noteText = opt('text')
const decimals = text(
  () => String(selected.value?.options?.decimals ?? ''),
  (v) => (selected.value!.options = { ...selected.value!.options, decimals: v === '' ? undefined : Number(v) }),
)

// ---- diagram tiles ----
const diagramIds = reactive<Record<string, string[]>>({})
const dOpts = () => selected.value!.options as { svg?: string; bindings: Binding[]; clicks: Click[] }
function diagramChanged() {
  const w = selected.value!
  w.streams = [...new Set(dOpts().bindings.map((b) => b.stream).filter(Boolean))]
  w.options = { ...w.options }
  dirty.value = true
}
function readSvg(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (!f) return
  f.text().then((t) => {
    selected.value!.options = { ...selected.value!.options, svg: t }
    diagramChanged()
  })
}
function useSample() {
  selected.value!.options = { ...selected.value!.options, svg: SAMPLE_SVG, bindings: structuredClone(SAMPLE_BINDINGS), clicks: structuredClone(SAMPLE_CLICKS) }
  diagramChanged()
}
function addBinding() {
  ;(dOpts().bindings ??= []).push({ element: diagramIds[selected.value!.id]?.[0] ?? '', stream: '', action: 'text' })
  diagramChanged()
}
function addClick() {
  ;(dOpts().clicks ??= []).push({ element: diagramIds[selected.value!.id]?.[0] ?? '', command: '', confirm: true })
  diagramChanged()
}
function ruleError(b: Binding) {
  try {
    parseRules(b.rules)
    return ''
  } catch (e) {
    return (e as Error).message
  }
}
const paramsText = (c: Click) =>
  computed({
    get: () => (c.params ? JSON.stringify(c.params) : ''),
    set: (v: string) => {
      try {
        c.params = v.trim() ? JSON.parse(v) : undefined
        diagramChanged()
      } catch {
        /* keep typing */
      }
    },
  })

function addVariable() {
  const vs = (dash.value!.spec.variables ??= [])
  vs.push({ name: `device${vs.length ? vs.length + 1 : ''}`, title: 'Device', labels: {} })
  dirty.value = true
}
const varLabels = (i: number) =>
  text(
    () => formatLabels(dash.value!.spec.variables![i].labels),
    (v) => (dash.value!.spec.variables![i].labels = parseLabels(v)),
  )

async function save() {
  error.value = ''
  try {
    const d = dash.value!
    // Fixed dates are for looking, not a default for everyone.
    if (!isFixed(range.value)) d.spec.range = range.value
    dash.value = await api.saveDashboard(d)
    dirty.value = false
    editing.value = false
    selected.value = null
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function cancel() {
  if (dirty.value && !window.confirm('Discard your changes?')) return
  editing.value = false
  selected.value = null
  await load()
}
</script>

<template>
  <div v-if="dash" class="dash" :class="{ editing }">
    <div class="dash-head">
      <h1>
        <input v-if="editing" v-model="dash.name" class="title-input" @input="dirty = true" />
        <template v-else>{{ dash.name }}</template>
        <span v-if="dash.access === 'shared'" class="pill shared">shared with you</span>
      </h1>
      <div class="dash-tools">
        <label v-for="v in dash.spec.variables ?? []" :key="v.name" class="inline">
          {{ v.title || v.name }}
          <select v-model="picks[v.name]">
            <option v-for="d in options[v.name]" :key="d.id" :value="d.id">{{ d.name }}</option>
            <option v-if="!options[v.name]?.length" value="" disabled>no devices match</option>
          </select>
        </label>
        <TimeRange v-model="range" :timezone="zone" />
        <button v-if="beforeZoom" class="link" @click="unzoom">Reset zoom</button>
        <template v-if="dash.canEdit">
          <button v-if="!editing" @click="editing = true">Edit</button>
          <template v-else>
            <button :disabled="!dirty" @click="save">Save</button>
            <button class="link" @click="cancel">Cancel</button>
          </template>
        </template>
      </div>
    </div>
    <p v-if="error" class="error">{{ error }} <button class="link" @click="load">Reload</button></p>

    <div v-if="editing" class="card form editbar">
      <span>Add</span>
      <button v-for="(name, t) in TILES" :key="t" class="small" @click="addWidget(t)">{{ name }}</button>
      <span class="hint">Drag a tile's top bar to move it and its corner to resize it.</span>
      <label class="inline zone">
        Time zone
        <input v-model="timezoneText" list="zones" placeholder="each viewer's own" size="18" />
        <datalist id="zones"><option v-for="z in zones" :key="z" :value="z" /></datalist>
      </label>
    </div>
    <div v-if="editing" class="card form editbar">
      <strong>Device pickers</strong>
      <span class="hint">One dashboard for many devices: viewers pick which device the tiles show.</span>
      <div v-for="(v, i) in dash.spec.variables ?? []" :key="i" class="picker">
        <input v-model="v.name" size="10" aria-label="Variable name" @input="dirty = true" />
        <input v-model="v.title" size="10" placeholder="Title" @input="dirty = true" />
        <input v-model="varLabels(i).value" placeholder="kind=truck" />
        <button class="link" @click="dash.spec.variables!.splice(i, 1), (dirty = true)">Remove</button>
      </div>
      <button class="small" @click="addVariable">Add picker</button>
    </div>

    <div ref="gridEl" class="grid" :style="{ gridTemplateRows: `repeat(${gridRows}, ${ROW}px)` }">
      <section
        v-for="w in dash.spec.widgets"
        :key="w.id"
        class="card tile"
        :class="{ selected: selected === w }"
        :style="style(w)"
        @click="editing && (selected = w)"
      >
        <header class="tile-head" @pointerdown="startDrag($event, w, 'move')">
          <span>{{ heading(w) }}</span>
          <button v-if="editing" class="link" @pointerdown.stop @click.stop="removeWidget(w)">Remove</button>
        </header>
        <div class="tile-body">
          <ValueWidget v-if="w.type === 'value'" :widget="w" :device-id="devicesOf(w)[0] ?? ''" :tick="tick" />
          <ChartWidget v-else-if="w.type === 'chart'" :widget="w" :device-ids="devicesOf(w)" :names="names" :window="timeWindow" :timezone="zone" :tick="tick" :editing="editing" @zoom="zoom" @unzoom="unzoom" />
          <GaugeWidget v-else-if="w.type === 'gauge'" :widget="w" :device-id="devicesOf(w)[0] ?? ''" :tick="tick" />
          <StatusWidget v-else-if="w.type === 'status'" :widget="w" :device-id="devicesOf(w)[0] ?? ''" :tick="tick" @pick="pickFromTable" />
          <MapWidget v-else-if="w.type === 'map'" :widget="w" :device-id="devicesOf(w)[0] ?? ''" :window="timeWindow" :timezone="zone" :tick="tick" @pick="pickFromTable" />
          <ControlWidget v-else-if="w.type === 'control'" :widget="w" :device-id="devicesOf(w)[0] ?? ''" :tick="tick" :editing="editing" />
          <TableWidget v-else-if="w.type === 'table'" :widget="w" :tick="tick" @pick="pickFromTable" />
          <AlarmsWidget v-else-if="w.type === 'alarms'" :workspace="dash.ownerWorkspace" :tick="tick" />
          <DiagramWidget
            v-else-if="w.type === 'diagram'"
            :widget="w"
            :device-id="devicesOf(w)[0] ?? ''"
            :tick="tick"
            :editing="editing"
            @ids="(ids) => (diagramIds[w.id] = ids)"
          />
          <p v-else class="note">{{ w.options?.text }}</p>
        </div>
        <span v-if="editing" class="resize" @pointerdown.stop="startDrag($event, w, 'size')"></span>
      </section>
    </div>

    <aside v-if="editing && selected" class="card settings">
      <h2>{{ TILES[selected.type] }} tile</h2>
      <label>Title <input v-model="selected.title" @input="dirty = true" /></label>
      <template v-if="ONE_DEVICE.includes(selected.type) || selected.type === 'map'">
        <label>
          Shows
          <select v-model="sourceMode">
            <option value="variable" :disabled="!dash.spec.variables?.length">The device picked above</option>
            <option value="device">One fixed device</option>
            <option v-if="BY_LABELS.includes(selected.type)" value="labels">Devices with labels{{ selected.type === 'chart' ? ' (up to 10)' : '' }}</option>
          </select>
        </label>
        <label v-if="sourceMode === 'variable'">
          Picker
          <select v-model="selected.source.variable" @change="dirty = true">
            <option v-for="v in dash.spec.variables" :key="v.name" :value="v.name">{{ v.title || v.name }}</option>
          </select>
        </label>
        <label v-else-if="sourceMode === 'device'">
          Device
          <select v-model="selected.source.deviceId" @change="dirty = true">
            <option v-for="d in allDevices" :key="d.id" :value="d.id">{{ d.name }}</option>
          </select>
        </label>
        <label v-else>Labels <input v-model="labelsText" placeholder="kind=truck" /></label>
      </template>
      <label v-if="selected.type === 'table'">Devices with labels <input v-model="labelsText" placeholder="kind=truck" /></label>
      <label v-if="WITH_STREAMS.includes(selected.type)">
        Streams <input v-model="streamsText" placeholder="speed, fuel" />
        <span v-if="selected.type !== 'chart'" class="hint">Write attr:name to show an attribute.</span>
      </label>
      <label v-if="selected.type === 'chart'">
        Points show
        <select v-model="fnText">
          <option value="">Average</option>
          <option value="min">Minimum</option>
          <option value="max">Maximum</option>
          <option value="sum">Sum</option>
          <option value="last">Last value</option>
          <option value="count">Number of readings</option>
        </select>
      </label>
      <div v-if="WITH_STREAMS.includes(selected.type)" class="row">
        <label>Unit <input v-model="unitText" size="5" /></label>
        <label>Decimals <input v-model="decimals" type="number" min="0" max="6" style="width: 5em" /></label>
      </div>
      <TileOptions :widget="selected" @change="dirty = true" />
      <label v-if="selected.type === 'text'">Text <textarea v-model="noteText" rows="5"></textarea></label>
      <template v-if="selected.type === 'diagram'">
        <label>Picture (SVG) <input type="file" accept=".svg,image/svg+xml" @change="readSvg" /></label>
        <button class="small" type="button" @click="useSample">Start from a sample</button>
        <p class="hint">
          Draw in any editor (Inkscape, draw.io) and give the parts you want to animate an id. Scripts and links are removed.
        </p>
        <div class="row">
          <label>Unit <input v-model="unitText" size="5" /></label>
          <label>Decimals <input v-model="decimals" type="number" min="0" max="6" style="width: 5em" /></label>
        </div>
        <h3>Live values</h3>
        <div v-for="(b, i) in dOpts().bindings" :key="'b' + i" class="binding">
          <select v-model="b.element" aria-label="Element" @change="diagramChanged">
            <option v-for="id in diagramIds[selected.id] ?? []" :key="id" :value="id">#{{ id }}</option>
          </select>
          <input v-model="b.stream" placeholder="stream" size="10" @input="diagramChanged" />
          <select v-model="b.action" aria-label="Action" @change="diagramChanged">
            <option value="text">shows the value</option>
            <option value="fill">fill colour</option>
            <option value="stroke">outline colour</option>
            <option value="visible">visible when</option>
            <option value="level">fills like a tank</option>
            <option value="spin">spins when</option>
          </select>
          <input v-if="b.action === 'text'" v-model="b.unit" placeholder="unit" size="4" @input="diagramChanged" />
          <template v-if="b.action === 'level'">
            <input v-model.number="b.min" type="number" placeholder="min" style="width: 5em" @input="diagramChanged" />
            <input v-model.number="b.max" type="number" placeholder="max" style="width: 5em" @input="diagramChanged" />
          </template>
          <input
            v-if="b.action !== 'text'"
            v-model="b.rules"
            :placeholder="b.action === 'visible' || b.action === 'spin' ? '= true (blank: when on)' : '> 80 red, < 10 #36c, default gray'"
            @input="diagramChanged"
          />
          <button class="link" @click="dOpts().bindings.splice(i, 1), diagramChanged()">Remove</button>
          <span v-if="ruleError(b)" class="error">{{ ruleError(b) }}</span>
        </div>
        <button class="small" type="button" @click="addBinding">Add live value</button>
        <h3>Click to send a command</h3>
        <div v-for="(c, i) in dOpts().clicks" :key="'c' + i" class="binding">
          <select v-model="c.element" aria-label="Element" @change="diagramChanged">
            <option v-for="id in diagramIds[selected.id] ?? []" :key="id" :value="id">#{{ id }}</option>
          </select>
          <input v-model="c.command" placeholder="command" size="10" @input="diagramChanged" />
          <input v-model="paramsText(c).value" placeholder='{"state": "on"}' size="14" />
          <label class="check"><input v-model="c.confirm" type="checkbox" @change="diagramChanged" /> ask first</label>
          <button class="link" @click="dOpts().clicks.splice(i, 1), diagramChanged()">Remove</button>
        </div>
        <button class="small" type="button" @click="addClick">Add click action</button>
      </template>
    </aside>
  </div>
  <p v-else-if="error" class="error">{{ error }}</p>
</template>
