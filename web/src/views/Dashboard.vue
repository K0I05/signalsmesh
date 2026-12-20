<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, formatLabels, parseLabels, type Dashboard, type Device, type Widget, type WidgetType } from '../api'
import ValueWidget from '../widgets/ValueWidget.vue'
import ChartWidget from '../widgets/ChartWidget.vue'
import TableWidget from '../widgets/TableWidget.vue'
import AlarmsWidget from '../widgets/AlarmsWidget.vue'
import { rangeMs } from '../widgets/format'

const route = useRoute()
const router = useRouter()
const dash = ref<Dashboard | null>(null)
const error = ref('')
const editing = ref(false)
const dirty = ref(false)
const tick = ref(0)
const range = ref('24h')
const ROW = 64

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
    range.value = (route.query.range as string) || d.spec.range || '24h'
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

let timer = 0
onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (!editing.value && document.visibilityState === 'visible') tick.value++
  }, 15000)
})
onUnmounted(() => clearInterval(timer))

const devicesOf = (w: Widget): string[] => {
  if (w.source.deviceId) return [w.source.deviceId]
  if (w.source.variable) return picks[w.source.variable] ? [picks[w.source.variable]] : []
  if (w.source.labels) return allDevices.value.filter((d) => Object.entries(w.source.labels!).every(([k, v]) => d.labels[k] === v)).map((d) => d.id)
  return []
}
const gridRows = computed(() => Math.max(4, ...(dash.value?.spec.widgets ?? []).map((w) => w.y + w.h)) + (editing.value ? 3 : 0))
const style = (w: Widget) => ({ gridColumn: `${w.x + 1} / span ${w.w}`, gridRow: `${w.y + 1} / span ${w.h}` })

// A table row click picks that device in the first variable that offers it.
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
    source: type === 'value' || type === 'chart' ? (firstVar ? { variable: firstVar } : { deviceId: '' }) : {},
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
const unitText = opt('unit')
const fnText = opt('fn')
const noteText = opt('text')
const decimals = text(
  () => String(selected.value?.options?.decimals ?? ''),
  (v) => (selected.value!.options = { ...selected.value!.options, decimals: v === '' ? undefined : Number(v) }),
)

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
    d.spec.range = range.value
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
        <select v-model="range" aria-label="Time range">
          <option v-for="r in ['1h', '6h', '24h', '7d', '30d']" :key="r" :value="r">Last {{ r }}</option>
        </select>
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
      <button v-for="t in ['value', 'chart', 'table', 'alarms', 'text'] as WidgetType[]" :key="t" class="small" @click="addWidget(t)">{{ t }}</button>
      <span class="hint">Drag a tile's top bar to move it and its corner to resize it.</span>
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
          <span>{{ w.title || (w.type === 'text' ? '' : (w.streams ?? []).join(', ') || w.type) }}</span>
          <button v-if="editing" class="link" @pointerdown.stop @click.stop="removeWidget(w)">Remove</button>
        </header>
        <div class="tile-body">
          <ValueWidget v-if="w.type === 'value'" :widget="w" :device-id="devicesOf(w)[0] ?? ''" :tick="tick" />
          <ChartWidget v-else-if="w.type === 'chart'" :widget="w" :device-ids="devicesOf(w)" :names="names" :range-ms="rangeMs(range)" :tick="tick" />
          <TableWidget v-else-if="w.type === 'table'" :widget="w" :tick="tick" @pick="pickFromTable" />
          <AlarmsWidget v-else-if="w.type === 'alarms'" :workspace="dash.ownerWorkspace" :tick="tick" />
          <p v-else class="note">{{ w.options?.text }}</p>
        </div>
        <span v-if="editing" class="resize" @pointerdown.stop="startDrag($event, w, 'size')"></span>
      </section>
    </div>

    <aside v-if="editing && selected" class="card settings">
      <h2>{{ selected.type }} tile</h2>
      <label>Title <input v-model="selected.title" @input="dirty = true" /></label>
      <template v-if="selected.type === 'value' || selected.type === 'chart'">
        <label>
          Shows
          <select v-model="sourceMode">
            <option value="variable" :disabled="!dash.spec.variables?.length">The device picked above</option>
            <option value="device">One fixed device</option>
            <option v-if="selected.type === 'chart'" value="labels">Devices with labels (up to 10)</option>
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
      <label v-if="['value', 'chart', 'table'].includes(selected.type)">Streams <input v-model="streamsText" placeholder="speed, fuel" /></label>
      <label v-if="selected.type === 'chart'">
        Points show
        <select v-model="fnText">
          <option value="">Average</option>
          <option value="min">Minimum</option>
          <option value="max">Maximum</option>
          <option value="sum">Sum</option>
          <option value="last">Last value</option>
        </select>
      </label>
      <div v-if="['value', 'chart', 'table'].includes(selected.type)" class="row">
        <label>Unit <input v-model="unitText" size="5" /></label>
        <label>Decimals <input v-model="decimals" type="number" min="0" max="6" style="width: 5em" /></label>
      </div>
      <label v-if="selected.type === 'text'">Text <textarea v-model="noteText" rows="5"></textarea></label>
    </aside>
  </div>
  <p v-else-if="error" class="error">{{ error }}</p>
</template>
