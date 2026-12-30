<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  api, formatLabels, parseLabels,
  type Dashboard, type DashboardVariable, type Device, type PageLink, type SharedLink, type Widget, type WidgetType,
} from '../api'
import ValueWidget from '../widgets/ValueWidget.vue'
import ChartWidget from '../widgets/ChartWidget.vue'
import CategoryWidget from '../widgets/CategoryWidget.vue'
import TableWidget from '../widgets/TableWidget.vue'
import AlarmsWidget from '../widgets/AlarmsWidget.vue'
import ApprovalsWidget from '../widgets/ApprovalsWidget.vue'
import IncidentsWidget from '../widgets/IncidentsWidget.vue'
import DiagramWidget from '../widgets/DiagramWidget.vue'
import { parseRules, type Binding, type Click } from '../widgets/diagram'
import { SAMPLE_BINDINGS, SAMPLE_CLICKS, SAMPLE_SVG } from '../widgets/sampleDiagram'
import GaugeWidget from '../widgets/GaugeWidget.vue'
import StatusWidget from '../widgets/StatusWidget.vue'
import LoopWidget from '../widgets/LoopWidget.vue'
import MapWidget from '../widgets/MapWidget.vue'
import CameraWidget from '../widgets/CameraWidget.vue'
import ControlWidget from '../widgets/ControlWidget.vue'
import TileOptions from '../widgets/TileOptions.vue'
import LinkOptions from '../widgets/LinkOptions.vue'
import { labelsFor, usedVariables, valuesOf } from '../widgets/pickers'
import { download, type CsvTile } from '../widgets/csv'
import HelpButton from '../components/HelpButton.vue'
import AssetPanel from '../components/AssetPanel.vue'
import DevicePanel from '../components/DevicePanel.vue'
import PublicLinks from '../components/PublicLinks.vue'
import { matches, provideReader, visitorReader } from '../reader'
import TimeRange from '../components/TimeRange.vue'
import { browserZone, fixedRange, isFixed, isRange, resolveRange } from '../widgets/timerange'
import { readingName } from '../widgets/format'
import { regained } from '../connection'
import { provideStaleAfter } from '../stale'
import { debounce, useLive } from '../live'
import { confirm } from '../dialogs'

const DiagramEditor = defineAsyncComponent(() => import('../widgets/DiagramEditor.vue'))

// shared is set for a visitor on a public link: what the link opens.
const props = defineProps<{ shared?: { token: string; page: SharedLink } }>()
const reader = provideReader(props.shared && visitorReader(props.shared.token, () => props.shared!.page))
type Dev = Pick<Device, 'id' | 'name' | 'labels'>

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

// ---- Pages ----
const page = ref('')
const pages = computed(() => dash.value?.spec.pages ?? [])
const pageOf = (w: Widget) => w.page || pages.value[0]?.id || ''
const tiles = computed(() => (dash.value?.spec.widgets ?? []).filter((w) => pageOf(w) === page.value))
const tabs = computed(() => pages.value.filter((p) => editing.value || !p.hidden || p.id === page.value))
const pageOr = (id: unknown) => (pages.value.some((p) => p.id === id) ? String(id) : (pages.value.find((p) => !p.hidden)?.id ?? ''))
const pageName = (id?: string) => pages.value.find((p) => p.id === id)?.name ?? ''

// ---- Pickers ----
// What each variable offers, and what is picked (kept in the URL). Most pick
// a device; those with "by" pick a label value that later ones can use.
const options = reactive<Record<string, { id: string; name: string }[]>>({})
const picks = reactive<Record<string, string>>({})
const allDevices = ref<Dev[]>([])
const allAssets = ref<Dev[]>([]) // only when a map shows them
const names = computed(() => Object.fromEntries(allDevices.value.map((d) => [d.id, d.name])))
const vars = computed(() => dash.value?.spec.variables ?? [])
provideStaleAfter(computed(() => dash.value?.spec.staleAfter))
watch(regained, () => !editing.value && tick.value++)
// With several pages, only the pickers this page needs.
const pickers = computed(() => {
  if (pages.value.length < 2) return vars.value
  const used = usedVariables(tiles.value.map((w) => w.source), vars.value)
  return vars.value.filter((v) => used.has(v.name))
})

let optionsRun = 0
let loadedFor: Record<string, string> = {} // the labels each picker's options were read for
let wanted: Record<string, string> = {} // picks to make once their options are there
async function choose(want: Record<string, string> = {}) {
  Object.assign(wanted, want)
  const mine = ++optionsRun
  for (const v of vars.value) {
    const labels = labelsFor(v.labels, vars.value, picks)
    const key = JSON.stringify([labels, v.by])
    if (loadedFor[v.name] !== key) {
      const list: Dev[] = labels ? await reader.listDevices(labels).catch(() => []) : []
      if (mine !== optionsRun) return // a newer call takes over, with what is still wanted
      loadedFor[v.name] = key
      options[v.name] = v.by ? valuesOf(list, v.by) : list
    }
    const offers = (id?: string) => !!id && options[v.name]!.some((o) => o.id === id)
    if (offers(wanted[v.name])) picks[v.name] = wanted[v.name]!
    else if (!offers(picks[v.name])) picks[v.name] = options[v.name]![0]?.id ?? ''
    delete wanted[v.name]
  }
}
watch(() => JSON.stringify(picks), () => choose())

const picksIn = (q: typeof route.query) =>
  Object.fromEntries(Object.entries(q).flatMap(([k, v]) => (k.startsWith('v.') && typeof v === 'string' ? [[k.slice(2), v]] : [])))

async function load() {
  error.value = ''
  const asPicked = { ...picksIn(route.query), ...picks } // the address changes on the way
  try {
    const d = props.shared
      ? ({ id: '', ownerWorkspace: '', labels: {}, updatedAt: '', access: 'shared', canEdit: false, ...JSON.parse(JSON.stringify(props.shared.page.dashboard)) } as Dashboard)
      : await api.dashboard(route.params.id as string)
    dash.value = d
    const asked = String(route.query.range ?? '')
    range.value = isRange(asked) ? asked : d.spec.range || '24h'
    dirty.value = false
    page.value = pageOr(page.value || route.query.page)
    loadedFor = {}
    allDevices.value = await reader.listDevices().catch(() => [])
    allAssets.value = d.spec.widgets.some((w) => w.options?.assets) ? await reader.listAssets().catch(() => []) : []
    await choose(asPicked)
  } catch (e) {
    error.value = (e as Error).message
  }
}

// The address follows what is shown. Opening a page adds a step to go back
// to; other changes replace the present one. One at a time, or a quick
// second change would cancel the first.
let shownPage = ''
let ours = false // the address is changing because of us
let popped = false // the page is changing because of the address
let steps: Promise<unknown> = Promise.resolve()
watch(
  () => ({ ...picks, range: range.value, page: page.value }),
  () => {
    const query: Record<string, string> = { range: range.value }
    if (pages.value.length) query.page = page.value
    for (const v of vars.value) if (picks[v.name]) query['v.' + v.name] = picks[v.name]!
    const step = shownPage && page.value !== shownPage && !popped
    shownPage = page.value
    popped = false
    steps = steps.then(async () => {
      ours = true
      await (step ? router.push({ query }) : router.replace({ query }))
      ours = false
    })
  },
)
// Back and forward: show what the address says.
watch(
  () => route.query,
  (q) => {
    if (ours || !dash.value) return
    if (isRange(String(q.range ?? ''))) range.value = String(q.range)
    popped = pageOr(q.page) !== page.value
    page.value = pageOr(q.page)
    choose(picksIn(q))
  },
  { flush: 'sync' }, // while it still is known who changed it
)

// ---- Clicking through ----
// The picks that point at a device: itself, and its label values.
function picksFor(id: string): Record<string, string> {
  const d = allDevices.value.find((x) => x.id === id)
  const want: Record<string, string> = {}
  let placed = false
  for (const v of vars.value) {
    if (v.by) {
      if (d?.labels[v.by]) want[v.name] = d.labels[v.by]!
      continue
    }
    const labels = labelsFor(v.labels, vars.value, { ...picks, ...want })
    if (!placed && (d ? labels && matches(d.labels, labels) : options[v.name]?.some((o) => o.id === id))) {
      want[v.name] = id
      placed = true
    }
  }
  return want
}
async function go(link?: PageLink, id?: string, more: Record<string, string> = {}) {
  if (editing.value) return
  await choose({ ...(id ? picksFor(id) : {}), ...more, ...link?.set })
  if (link && link.page !== page.value && pages.value.some((p) => p.id === link.page)) {
    page.value = link.page
    window.scrollTo({ top: 0 })
  }
}
// A click on the map opens what was clicked, unless the tile opens a page or
// a picker follows the device.
const opened = ref<Device | null>(null)
async function goMap(w: Widget, r: Pick<Device, 'id' | 'kind'>) {
  const follows = r.kind !== 'asset' && Object.values(picksFor(r.id)).includes(r.id)
  if (editing.value || w.open || follows || props.shared) return go(w.open, r.id)
  try {
    opened.value = await api.getResource(r.id)
  } catch (e) {
    error.value = (e as Error).message
  }
}
const goGroup = (w: Widget, label: string, value: string) =>
  go(w.open, undefined, Object.fromEntries(vars.value.filter((v) => v.by === label).map((v) => [v.name, value])))
// Tiles that open their page wherever they are clicked. Others have parts to
// click or drag, so their title opens it.
const WHOLE: WidgetType[] = ['value', 'gauge', 'text']
const opens = (w: Widget) => !!w.open && !editing.value

// ---- Download ----
const parts: Record<string, CsvTile | null> = {}
const keep = (id: string) => (el: unknown) => void (parts[id] = el as CsvTile | null)
const busyCsv = ref('')
async function saveCsv(w: Widget, all = false, menu?: Event) {
  const open = (menu?.currentTarget as HTMLElement | undefined)?.closest('details')
  const t = parts[w.id]
  if (!t?.csv) return
  busyCsv.value = w.id
  error.value = ''
  try {
    const rows = all && t.everything ? await t.everything() : t.csv()
    download([dash.value!.name, heading(w)].filter(Boolean).join(' - '), rows)
  } catch (e) {
    error.value = (e as Error).message
  }
  busyCsv.value = ''
  if (open) open.open = false
}

// Widgets reload when their devices change (live, from any server), and
// once a minute in case the live stream is unavailable.
let timer = 0
const refresh = debounce(() => {
  if (!editing.value) tick.value++
}, 800)
// The tile settings panel floats over the grid: Escape, its close button or a click
// on an empty part of the grid puts it away. The drawing board handles its own keys.
function closeSettings() {
  selected.value = null
}
function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape' && editing.value && selected.value && !board.value) closeSettings()
}
onMounted(() => {
  window.addEventListener('keydown', onKey)
  load()
  timer = window.setInterval(() => {
    if (!editing.value && document.visibilityState === 'visible') tick.value++
  }, 60000)
})
onUnmounted(() => {
  window.removeEventListener('keydown', onKey)
  clearInterval(timer)
})
// A public dashboard is read again now and then: follow its layout.
watch(
  () => props.shared?.page,
  (now, old) => (JSON.stringify(now?.dashboard) === JSON.stringify(old?.dashboard) ? tick.value++ : load()),
)

// Tiles as they are shown, with what is picked put into their labels.
const shownTiles = computed(() =>
  Object.fromEntries(
    tiles.value.map((w) => {
      const labels = w.source.labels
      return [w.id, labels && Object.values(labels).some((v) => v.startsWith('$')) ? { ...w, source: { labels: labelsFor(labels, vars.value, picks) ?? {} } } : w]
    }),
  ),
)

const devicesOf = (tile: Widget): string[] => {
  const w = shownTiles.value[tile.id] ?? tile
  if (w.source.deviceId) return [w.source.deviceId]
  if (w.source.variable) return picks[w.source.variable] ? [picks[w.source.variable]] : []
  if (w.source.labels) return Object.keys(w.source.labels).length ? allDevices.value.filter((d) => matches(d.labels, w.source.labels!)).map((d) => d.id) : []
  return []
}
const single = (w: Widget) => devicesOf(w)[0] ?? ''
// Everything the page shows; alarm tiles follow every visible device.
const followed = computed(() => {
  if (props.shared) return [] // visitors are not sent live changes; the timer above reloads
  const ws = tiles.value
  const ids = new Set(ws.flatMap(devicesOf))
  for (const w of ws) {
    const labels = shownTiles.value[w.id]?.source.labels
    if (['map', 'table'].includes(w.type) && w.options?.assets && labels && Object.keys(labels).length)
      for (const a of allAssets.value) if (matches(a.labels, labels)) ids.add(a.id)
  }
  if (ws.some((w) => ['alarms', 'approvals', 'incidents'].includes(w.type))) for (const d of allDevices.value) ids.add(d.id)
  return [...ids]
})
useLive(followed, refresh, refresh)
const gridRows = computed(() => Math.max(4, ...tiles.value.map((w) => w.y + w.h)) + (editing.value ? 3 : 0))
const style = (w: Widget) => ({ gridColumn: `${w.x + 1} / span ${w.w}`, gridRow: `${w.y + 1} / span ${w.h}`, order: w.y * 12 + w.x })

// ---- Editing ----
const gridEl = ref<HTMLElement | null>(null)
const selected = ref<Widget | null>(null)
const overlaps = (a: Widget, b: Widget) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h
// Push widgets that overlap the moved one downwards, repeatedly.
function settle(moved: Widget) {
  const ws = tiles.value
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

const deviceVar = computed(() => vars.value.find((v) => v.by === undefined)?.name)
const DEFAULTS: Record<WidgetType, Partial<Widget>> = {
  value: { w: 3, h: 2, streams: [] },
  chart: { w: 6, h: 4, streams: [] },
  table: { w: 12, h: 4, source: { labels: {} } },
  alarms: { w: 6, h: 3 },
  approvals: { w: 6, h: 3 },
  incidents: { w: 6, h: 3 },
  text: { w: 4, h: 2, options: { text: 'Notes' } },
  diagram: { w: 6, h: 5, streams: [], options: { bindings: [], clicks: [] } },
  gauge: { w: 3, h: 3, streams: [] },
  status: { w: 4, h: 2, streams: [] },
  map: { w: 6, h: 6, streams: [], source: { labels: {} } },
  camera: { w: 4, h: 4 },
  loop: { w: 8, h: 5, options: { loop: { value: '', setpoint: '', change: [] } } },
  control: { w: 4, h: 3, options: { controls: [{ label: '', kind: 'button', target: 'command', name: '', confirm: true, ttl: '1m' }] } },
}
const ONE_DEVICE: WidgetType[] = ['value', 'chart', 'diagram', 'gauge', 'status', 'control', 'loop', 'camera']
const BY_LABELS: WidgetType[] = ['chart', 'status', 'map', 'camera'] // may also show every device with labels
const WITH_STREAMS: WidgetType[] = ['value', 'chart', 'table', 'gauge', 'status', 'map']
const TILES: Record<WidgetType, string> = {
  value: 'Values', chart: 'Chart', gauge: 'Gauge', status: 'Status', table: 'Table', map: 'Map',
  camera: 'Camera', control: 'Controls', loop: 'Control loop', alarms: 'Alarms', approvals: 'Approvals', incidents: 'Incidents', diagram: 'Diagram', text: 'Text',
}
function heading(w: Widget) {
  if (w.title) return w.title
  if (w.type === 'camera' && !w.source.labels) return names.value[single(w)] ?? TILES.camera
  if (w.type === 'text' || w.type === 'diagram') return ''
  if (w.type === 'gauge' && w.options?.style === 'wind') return 'Wind'
  return (w.type === 'control' || w.type === 'loop' ? '' : (w.streams ?? []).map(readingName).join(', ')) || TILES[w.type]
}
const newId = () => Math.random().toString(36).slice(2, 10)
function addWidget(type: WidgetType, more: Partial<Widget> = {}) {
  const d = dash.value!
  const firstVar = deviceVar.value
  const w: Widget = {
    id: newId(),
    type,
    page: page.value || undefined,
    title: '',
    x: 0,
    y: gridRows.value - 3,
    w: 4,
    h: 2,
    source: ONE_DEVICE.includes(type) ? (firstVar ? { variable: firstVar } : { deviceId: '' }) : {},
    ...structuredClone(DEFAULTS[type]),
    ...more,
  } as Widget
  d.spec.widgets.push(w)
  settle(w)
  selected.value = w
}
// A wind dial starts with the wind that its device already sends.
const WIND = [['wind_speed', 'wind_direction', 'wind_gust'], ['wind_2m', 'wind_2m.dir', 'wind_2m.max'], ['wind_10m', 'wind_10m.dir', 'wind_10m.max'], ['wind_avg_speed', 'wind_avg_direction', 'wind_gust']]
async function addWind() {
  addWidget('gauge', { streams: WIND[0]!.slice(0, 2), options: { style: 'wind' } })
  const w = selected.value!
  const id = single(w)
  const has = id ? ((await reader.latestMany({ devices: [id] }).catch(() => []))[0]?.streams ?? {}) : {}
  const set = WIND.find(([speed, dir]) => has[speed!] && has[dir!])
  if (set) w.streams = set.filter((s) => has[s])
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
    w.source = m === 'variable' ? { variable: deviceVar.value ?? '' } : m === 'labels' ? { labels: {} } : { deviceId: '' }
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
const setStale = (v: string) => {
  dash.value!.spec.staleAfter = v.trim() || undefined
  dirty.value = true
}
const unitText = opt('unit')
const fnText = opt('fn')
const noteText = opt('text')
function nameReading(stream: string, name: string) {
  const w = selected.value!
  const names = { ...w.options?.names, [stream]: name.trim() }
  if (!names[stream]) delete names[stream]
  w.options = { ...w.options, names: Object.keys(names).length ? names : undefined }
  dirty.value = true
}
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
  ;(dOpts().clicks ??= []).push({ element: diagramIds[selected.value!.id]?.[0] ?? '', command: '', confirm: true, ttl: '1m' })
  diagramChanged()
}
function addPageClick() {
  const to = pages.value.find((p) => p.id !== page.value)
  if (to) (dOpts().clicks ??= []).push({ element: diagramIds[selected.value!.id]?.[0] ?? '', page: to.id })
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

const board = ref(false) // the drawing board is open
function saveBoard(o: { svg: string; bindings: Binding[]; clicks: Click[] }) {
  selected.value!.options = { ...selected.value!.options, ...o }
  diagramChanged()
  board.value = false
}

// ---- pages ----
function addPage() {
  const ps = (dash.value!.spec.pages ??= [])
  if (!ps.length) {
    const first = { id: newId(), name: 'Overview' }
    ps.push(first)
    for (const w of dash.value!.spec.widgets) w.page = first.id
  }
  const p = { id: newId(), name: `Page ${ps.length + 1}` }
  ps.push(p)
  openTab(p.id)
  dirty.value = true
}
function openTab(id: string) {
  page.value = id
  selected.value = null
}
const here = computed(() => pages.value.find((p) => p.id === page.value))
function movePage(by: number) {
  const ps = dash.value!.spec.pages!
  const i = ps.indexOf(here.value!)
  if (!ps[i + by]) return
  ps.splice(i + by, 0, ...ps.splice(i, 1))
  dirty.value = true
}
async function removePage() {
  const spec = dash.value!.spec
  const gone = here.value!
  if (tiles.value.length && !(await confirm(`Remove the page ${gone.name} and its ${tiles.value.length} tiles?`, { action: 'Remove' }))) return
  spec.widgets = spec.widgets.filter((w) => pageOf(w) !== gone.id)
  spec.pages = spec.pages!.filter((p) => p !== gone)
  const single = spec.pages.length < 2
  if (single) spec.pages = undefined
  else if (spec.pages.every((p) => p.hidden)) spec.pages[0]!.hidden = undefined
  for (const w of spec.widgets) {
    if (single) w.page = undefined
    if (single || w.open?.page === gone.id) w.open = undefined
    const clicks = w.options?.clicks as Click[] | undefined
    if (clicks) w.options!.clicks = clicks.filter((c) => !c.page || (!single && c.page !== gone.id))
  }
  openTab(pageOr(''))
  dirty.value = true
}

// ---- pickers ----
function setPicks(v: DashboardVariable, by: boolean) {
  v.by = by ? 'building' : undefined
  dirty.value = true
}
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

// ---- public links ----
const publishing = ref(false)
const isAdmin = ref(false)
async function findRole() {
  if (props.shared) return
  const ws = await api.listWorkspaces().catch(() => [])
  isAdmin.value = ws.some((w) => w.id === dash.value?.ownerWorkspace && ['owner', 'admin'].includes(w.role ?? ''))
}
watch(() => dash.value?.ownerWorkspace, findRole)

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
  if (dirty.value && !(await confirm('Discard your changes?', { action: 'Discard' }))) return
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
        <span v-if="dash.access === 'shared' && !shared" class="pill shared">shared with you</span>
        <span v-if="dash.public" class="pill shared" title="A public link shows this dashboard">public</span>
        <HelpButton v-if="!shared" />
      </h1>
      <div class="dash-tools">
        <label v-for="v in pickers" :key="v.name" class="inline">
          {{ v.title || v.name }}
          <select v-model="picks[v.name]">
            <option v-for="d in options[v.name]" :key="d.id" :value="d.id">{{ d.name }}</option>
            <option v-if="!options[v.name]?.length" value="" disabled>{{ v.by ? 'nothing to pick' : 'no devices match' }}</option>
          </select>
        </label>
        <TimeRange v-model="range" :timezone="zone" />
        <button v-if="beforeZoom" class="link" @click="unzoom">Reset zoom</button>
        <button v-if="isAdmin && !editing" class="secondary" :aria-expanded="publishing" @click="publishing = !publishing">Share</button>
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

    <PublicLinks v-if="publishing" :dashboard="dash" @close="publishing = false" @changed="(p) => (dash!.public = p)" />

    <nav v-if="pages.length > 1 || editing" class="dash-pages" aria-label="Pages">
      <button v-for="p in tabs" :key="p.id" type="button" :class="{ on: p.id === page, hidden: p.hidden }" :aria-current="p.id === page ? 'page' : undefined" @click="openTab(p.id)">
        {{ p.name || 'Untitled' }}
      </button>
      <button v-if="editing" type="button" class="add" @click="addPage">+ Add page</button>
    </nav>
    <div v-if="editing && here" class="card form editbar">
      <strong>This page</strong>
      <input v-model="here.name" maxlength="100" aria-label="Page name" @input="dirty = true" />
      <label class="check"><input v-model="here.hidden" type="checkbox" @change="dirty = true" /> Only open by clicking through</label>
      <button class="link" @click="movePage(-1)">Move left</button>
      <button class="link" @click="movePage(1)">Move right</button>
      <button class="link" @click="removePage">Remove page</button>
    </div>

    <div v-if="editing" class="card form editbar">
      <span>Add</span>
      <button v-for="(name, t) in TILES" :key="t" class="small" @click="addWidget(t)">{{ name }}</button>
      <button class="small" @click="addWidget('chart', { options: { style: 'category' } })">Category bars</button>
      <button class="small" @click="addWind">Wind dial</button>
      <span class="hint">Drag a tile's top bar to move it and its corner to resize it.</span>
      <label class="inline zone">
        Time zone
        <input v-model="timezoneText" list="zones" placeholder="each viewer's own" size="18" />
        <datalist id="zones"><option v-for="z in zones" :key="z" :value="z" /></datalist>
      </label>
      <label class="inline" title="Tiles show an older reading as old, unless they give an age of their own">
        Readings are old after
        <input :value="dash.spec.staleAfter" size="6" placeholder="never" @change="setStale(($event.target as HTMLInputElement).value)" />
      </label>
    </div>
    <div v-if="editing" class="card form editbar">
      <strong>Pickers</strong>
      <span class="hint">
        One dashboard for many devices: viewers pick which device the tiles show. A picker can also pick a label value, such as a
        building; write $name for it in the labels of tiles and of the pickers after it.
      </span>
      <div v-for="(v, i) in dash.spec.variables ?? []" :key="i" class="picker">
        <input v-model="v.name" size="10" aria-label="Variable name" @input="dirty = true" />
        <input v-model="v.title" size="10" placeholder="Title" @input="dirty = true" />
        <select aria-label="Picks" :value="v.by === undefined ? 'device' : 'label'" @change="setPicks(v, ($event.target as HTMLSelectElement).value === 'label')">
          <option value="device">picks one of the devices with</option>
          <option value="label">picks a value of the label</option>
        </select>
        <template v-if="v.by !== undefined"><input v-model="v.by" size="10" aria-label="Label" @input="dirty = true" /> of devices with</template>
        <input v-model="varLabels(i).value" placeholder="kind=truck" aria-label="Labels" />
        <button class="link" @click="dash.spec.variables!.splice(i, 1), (dirty = true)">Remove</button>
      </div>
      <button class="small" @click="addVariable">Add picker</button>
    </div>

    <div ref="gridEl" class="grid" :style="{ gridTemplateRows: `repeat(${gridRows}, ${ROW}px)` }" @click.self="editing && closeSettings()">
      <section
        v-for="w in tiles"
        :key="w.id"
        class="card tile"
        :class="{ selected: selected === w, opens: opens(w) && WHOLE.includes(w.type) }"
        :style="style(w)"
        @click="editing && (selected = w)"
      >
        <header class="tile-head" @pointerdown="startDrag($event, w, 'move')">
          <button v-if="opens(w)" type="button" class="tile-open" :title="`Open ${pageName(w.open!.page)}`" @click.stop="go(w.open, single(w))">
            {{ heading(w) || pageName(w.open!.page) }} <span aria-hidden="true">›</span>
          </button>
          <span v-else>{{ heading(w) }}</span>
          <button v-if="editing" class="link" @pointerdown.stop @click.stop="removeWidget(w)">Remove</button>
          <details v-else-if="w.type === 'chart'" class="tile-csv" @click.stop>
            <summary title="Download the data">CSV</summary>
            <div class="card">
              <button type="button" class="link" :disabled="!!busyCsv" @click="saveCsv(w, false, $event)">Points as drawn</button>
              <button type="button" class="link" :disabled="!!busyCsv" @click="saveCsv(w, true, $event)">{{ busyCsv === w.id ? 'Preparing…' : 'Every reading' }}</button>
            </div>
          </details>
          <button v-else-if="w.type !== 'text' && w.type !== 'control' && w.type !== 'loop' && w.type !== 'camera'" type="button" class="tile-csv" title="Download the data" @click.stop="saveCsv(w)">CSV</button>
        </header>
        <div class="tile-body" @click="opens(w) && WHOLE.includes(w.type) && go(w.open, single(w))">
          <ValueWidget v-if="w.type === 'value'" :ref="keep(w.id)" :widget="w" :device-id="single(w)" :name="names[single(w)] ?? ''" :timezone="zone" :tick="tick" />
          <CategoryWidget v-else-if="w.type === 'chart' && w.options?.style === 'category'" :ref="keep(w.id)" :widget="w" :device-ids="devicesOf(w)" :names="names" :window="timeWindow" :timezone="zone" :tick="tick" :editing="editing" @zoom="zoom" @unzoom="unzoom" />
          <ChartWidget v-else-if="w.type === 'chart'" :ref="keep(w.id)" :widget="w" :device-ids="devicesOf(w)" :names="names" :window="timeWindow" :timezone="zone" :tick="tick" :editing="editing" @zoom="zoom" @unzoom="unzoom" />
          <GaugeWidget v-else-if="w.type === 'gauge'" :ref="keep(w.id)" :widget="w" :device-id="single(w)" :name="names[single(w)] ?? ''" :timezone="zone" :tick="tick" />
          <StatusWidget v-else-if="w.type === 'status'" :ref="keep(w.id)" :widget="shownTiles[w.id]!" :device-id="single(w)" :timezone="zone" :tick="tick" @pick="(id) => go(w.open, id)" />
          <MapWidget v-else-if="w.type === 'map'" :ref="keep(w.id)" :workspace="dash.ownerWorkspace" :widget="shownTiles[w.id]!" :device-id="single(w)" :window="timeWindow" :timezone="zone" :tick="tick" @pick="(r) => goMap(w, r)" />
          <p v-else-if="w.type === 'control' && shared" class="muted">Controls are only for people who sign in.</p>
          <ControlWidget v-else-if="w.type === 'control'" :widget="w" :device-id="single(w)" :name="names[single(w)] ?? ''" :tick="tick" :editing="editing" />
          <LoopWidget v-else-if="w.type === 'loop'" :widget="w" :device-id="single(w)" :name="names[single(w)] ?? ''" :window="timeWindow" :timezone="zone" :tick="tick" :editing="editing" :shared="!!shared" @zoom="zoom" @unzoom="unzoom" />
          <CameraWidget v-else-if="w.type === 'camera'" :device-ids="devicesOf(w)" :names="names" :many="!!w.source.labels" :live="!!w.options?.live" :timezone="zone" :tick="tick" :editing="editing" />
          <TableWidget v-else-if="w.type === 'table'" :ref="keep(w.id)" :widget="shownTiles[w.id]!" :timezone="zone" :tick="tick" @pick="(id) => go(w.open, id)" @group="(label, value) => goGroup(w, label, value)" />
          <AlarmsWidget v-else-if="w.type === 'alarms'" :ref="keep(w.id)" :workspace="dash.ownerWorkspace" :timezone="zone" :tick="tick" />
          <p v-else-if="w.type === 'approvals' && shared" class="muted">Approvals are only for people who sign in.</p>
          <ApprovalsWidget v-else-if="w.type === 'approvals'" :workspace="dash.ownerWorkspace" :tick="tick" />
          <p v-else-if="w.type === 'incidents' && shared" class="muted">Incidents are only for people who sign in.</p>
          <IncidentsWidget v-else-if="w.type === 'incidents'" :workspace="dash.ownerWorkspace" :tick="tick" />
          <DiagramWidget
            v-else-if="w.type === 'diagram'"
            :ref="keep(w.id)"
            :widget="w"
            :device-id="single(w)"
            :name="names[single(w)] ?? ''"
            :timezone="zone"
            :tick="tick"
            :editing="editing"
            @ids="(ids) => (diagramIds[w.id] = ids)"
            @open="(link) => go(link, single(w))"
          />
          <p v-else class="note">{{ w.options?.text }}</p>
        </div>
        <span v-if="editing" class="resize" @pointerdown.stop="startDrag($event, w, 'size')"></span>
      </section>
    </div>

    <AssetPanel v-if="opened?.kind === 'asset'" :key="opened.id" :asset="opened" @close="opened = null" @changed="tick++" />
    <DevicePanel v-else-if="opened" :key="opened.id" :device="opened" @close="opened = null" @changed="tick++" />
    <aside v-if="editing && selected" class="card settings">
      <div class="settings-head">
        <h2>{{ TILES[selected.type] }} tile</h2>
        <button type="button" class="link close" aria-label="Close tile settings" title="Close (Esc)" @click="closeSettings">×</button>
      </div>
      <label>Title <input v-model="selected.title" @input="dirty = true" /></label>
      <template v-if="ONE_DEVICE.includes(selected.type) || selected.type === 'map'">
        <label>
          Shows
          <select v-model="sourceMode">
            <option value="variable" :disabled="!deviceVar">The device picked above</option>
            <option value="device">One fixed device</option>
            <option v-if="BY_LABELS.includes(selected.type)" value="labels">Devices with labels{{ selected.type === 'chart' ? ' (up to 10)' : '' }}</option>
          </select>
        </label>
        <label v-if="sourceMode === 'variable'">
          Picker
          <select v-model="selected.source.variable" @change="dirty = true">
            <option v-for="v in vars.filter((v) => !v.by)" :key="v.name" :value="v.name">{{ v.title || v.name }}</option>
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
      <label v-if="WITH_STREAMS.includes(selected.type) && !(selected.type === 'gauge' && selected.options?.style === 'wind')">
        Streams <input v-model="streamsText" placeholder="speed, fuel" />
        <span v-if="selected.type !== 'chart'" class="hint">Write attr:name to show an attribute.</span>
      </label>
      <fieldset v-if="(selected.type === 'table' || selected.type === 'value') && selected.streams?.length" class="stack">
        <legend>Names to show</legend>
        <label v-for="s in selected.streams" :key="s">{{ readingName(s) }} <input :value="selected.options?.names?.[s]" :placeholder="readingName(s)" maxlength="60" @change="nameReading(s, ($event.target as HTMLInputElement).value)" /></label>
      </fieldset>
      <label v-if="selected.type === 'chart' && selected.options?.style !== 'category'">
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
      <fieldset v-if="pages.length > 1" class="stack">
        <legend>When clicked</legend>
        <LinkOptions :link="selected.open" :pages="pages.filter((p) => p.id !== page)" :variables="vars" from="from what was clicked" @change="(l) => ((selected!.open = l), (dirty = true))" />
      </fieldset>
      <label v-if="selected.type === 'text'">Text <textarea v-model="noteText" rows="5"></textarea></label>
      <template v-if="selected.type === 'diagram'">
        <button type="button" @click="board = true">Open the drawing board</button>
        <label>Or use a picture (SVG) <input type="file" accept=".svg,image/svg+xml" @change="readSvg" /></label>
        <button class="small" type="button" @click="useSample">Start from a sample</button>
        <p class="hint">
          The drawing board has ready-made tanks, pumps, valves and more. A picture from another editor (Inkscape, draw.io) works
          too: give the parts you want to animate an id. Scripts and links are removed.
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
            <option value="flow">flows when</option>
          </select>
          <input v-if="b.action === 'text'" v-model="b.unit" placeholder="unit" size="4" @input="diagramChanged" />
          <template v-if="b.action === 'level'">
            <input v-model.number="b.min" type="number" placeholder="min" style="width: 5em" @input="diagramChanged" />
            <input v-model.number="b.max" type="number" placeholder="max" style="width: 5em" @input="diagramChanged" />
          </template>
          <input
            v-if="b.action !== 'text'"
            v-model="b.rules"
            :placeholder="['visible', 'spin', 'flow'].includes(b.action) ? '= true (blank: when on)' : '> 80 red, < 10 #36c, default gray'"
            @input="diagramChanged"
          />
          <button class="link" @click="dOpts().bindings.splice(i, 1), diagramChanged()">Remove</button>
          <span v-if="ruleError(b)" class="error">{{ ruleError(b) }}</span>
        </div>
        <button class="small" type="button" @click="addBinding">Add live value</button>
        <h3>Clicks</h3>
        <div v-for="(c, i) in dOpts().clicks" :key="'c' + i" class="binding">
          <select v-model="c.element" aria-label="Element" @change="diagramChanged">
            <option v-for="id in diagramIds[selected.id] ?? []" :key="id" :value="id">#{{ id }}</option>
          </select>
          <LinkOptions
            v-if="c.page"
            :link="{ page: c.page, set: c.set }"
            :pages="pages.filter((p) => p.id !== page)"
            :variables="vars"
            from="as picked"
            @change="(l) => ((dOpts().clicks[i] = l ? { element: c.element, ...l } : { element: c.element, command: '', confirm: true, ttl: '1m' }), diagramChanged())"
          />
          <template v-else>
            <input v-model="c.command" placeholder="command" size="10" @input="diagramChanged" />
            <input v-model="paramsText(c).value" placeholder='{"state": "on"}' size="14" />
            <label class="check"><input v-model="c.confirm" type="checkbox" @change="diagramChanged" /> ask first</label>
            <label class="inline" title="A command that the device has not collected by then is dropped">give up after <input v-model="c.ttl" size="4" placeholder="1h" @input="c.ttl ||= undefined, diagramChanged()" /></label>
          </template>
          <button class="link" @click="dOpts().clicks.splice(i, 1), diagramChanged()">Remove</button>
        </div>
        <button class="small" type="button" @click="addClick">Add a command</button>
        <button v-if="pages.length > 1" class="small" type="button" @click="addPageClick">Add a page to open</button>
      </template>
    </aside>
    <DiagramEditor
      v-if="board && selected"
      :svg="selected.options?.svg ?? ''"
      :bindings="dOpts().bindings ?? []"
      :clicks="dOpts().clicks ?? []"
      :pages="pages.filter((p) => p.id !== page)"
      :variables="vars"
      :device-id="single(selected)"
      @save="saveBoard"
      @cancel="board = false"
    />
  </div>
  <p v-else-if="error" class="error">{{ error }}</p>
</template>
