<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { type LatestRow, type Widget } from '../api'
import { match, parseRules, type Rule } from './diagram'
import { ago, colorOf, fmt, readingName, toNumber } from './format'
import { reading, timeCells, timeHead, type Csv } from './csv'
import { useReader } from '../reader'
import { bucketSeconds, type TimeWindow } from './timerange'

const reader = useReader()
const props = defineProps<{ widget: Widget; deviceId: string; window: TimeWindow; timezone: string; tick: number }>()
const emit = defineEmits<{ pick: [deviceId: string] }>()
const el = ref<HTMLElement | null>(null)
const error = ref('')
const count = ref<{ placed: number; total: number } | null>(null)
const L = shallowRef<typeof Leaflet | null>(null)
let map: Leaflet.Map | null = null
let layer: Leaflet.LayerGroup | null = null
let watcher: ResizeObserver | null = null
let fitted = '' // the devices the view was last fitted to
const PAIRS = [['latitude', 'longitude'], ['lat', 'lon'], ['lat', 'lng'], ['attr:latitude', 'attr:longitude'], ['attr:lat', 'attr:lon'], ['attr:lat', 'attr:lng']]

const pairs = computed(() => {
  const o = props.widget.options
  return o?.lat && o.lon ? [[o.lat, o.lon]] : PAIRS
})
const rules = computed<Rule[]>(() => {
  try {
    return parseRules(props.widget.options?.rules)
  } catch {
    return []
  }
})
function place(r: LatestRow) {
  for (const [a, b] of pairs.value) {
    const lat = toNumber(r.streams[a!]?.value)
    const lon = toNumber(r.streams[b!]?.value)
    if (lat !== null && lon !== null && Math.abs(lat) <= 90 && Math.abs(lon) <= 180) return { lat, lon, by: [a!, b!] as const }
  }
  return null
}

// Where a device has been: its last position in each bucket of the period.
async function trail(id: string, by: readonly [string, string]): Promise<[number, number][]> {
  if (by[0].startsWith('attr:')) return [] // attributes keep no history
  const w = props.window
  const q = { from: w.from, to: w.to, bucket: `${bucketSeconds('', w.to - w.from, 300)}s`, fn: 'last', tz: props.timezone }
  const [lat, lon] = await Promise.all(by.map((s) => reader.buckets(id, s, q).then((r) => r.buckets)))
  const at = new Map(lon!.map((b) => [b.ts, b.value]))
  return lat!.filter((b) => at.has(b.ts)).map((b) => [b.value, at.get(b.ts)!])
}

const located = shallowRef<{ r: LatestRow; at: ReturnType<typeof place> }[]>([])
let run = 0
async function load() {
  if (!map || !L.value) return
  const mine = ++run
  const src = props.widget.source
  if (src.labels ? !Object.keys(src.labels).length : !props.deviceId) {
    layer!.clearLayers()
    located.value = []
    count.value = null
    return
  }
  try {
    const shownStreams = props.widget.streams ?? []
    const rows = await reader.latestMany({
      ...(src.labels ? { labels: src.labels } : { devices: [props.deviceId] }),
      streams: [...new Set([...shownStreams, ...pairs.value.flat()])] as string[],
    })
    const all = rows.map((r) => ({ r, at: place(r) }))
    const placed = all.filter((x): x is { r: LatestRow; at: NonNullable<ReturnType<typeof place>> } => !!x.at)
    const trails = props.widget.options?.trail ? await Promise.all(placed.slice(0, 10).map((p) => trail(p.r.device.id, p.at.by).catch(() => []))) : []
    if (mine !== run || !map || !layer) return
    error.value = ''
    located.value = all
    count.value = { placed: placed.length, total: rows.length }
    layer.clearLayers()
    const bounds = L.value.latLngBounds([])
    trails.forEach((t, i) => {
      if (t.length < 2) return
      L.value!.polyline(t, { color: '#fff', weight: 5, opacity: 0.8, interactive: false }).addTo(layer!)
      L.value!.polyline(t, { color: colorOf(i), weight: 3, interactive: false }).addTo(layer!)
      bounds.extend(L.value!.latLngBounds(t))
    })
    placed.forEach(({ r, at }, i) => {
      const first = shownStreams[0]
      const hit = first ? match(rules.value, r.streams[first]?.value) : undefined
      const m = L.value!.circleMarker([at.lat, at.lon], {
        radius: 8, color: '#fff', weight: 2, fillOpacity: 1,
        fillColor: hit?.color ?? (props.widget.options?.trail && i < 10 ? colorOf(i) : '#257de0'),
      })
      m.bindTooltip(tip(r, hit), { direction: 'top', offset: [0, -8] })
      m.on('click', () => emit('pick', r.device.id))
      m.addTo(layer!)
      bounds.extend([at.lat, at.lon])
    })
    // Fit the view when the set of devices changes, not on every reading,
    // so a viewer who moved the map keeps their place.
    const key = JSON.stringify([placed.map((p) => p.r.device.id), props.widget.options?.trail && props.window.key])
    if (bounds.isValid() && key !== fitted) {
      map.fitBounds(bounds, { padding: [28, 28], maxZoom: 15, animate: false })
      fitted = key
    }
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
// Built as elements, never as HTML text: names come from other people.
function tip(r: LatestRow, hit?: Rule) {
  const box = document.createElement('div')
  const name = document.createElement('b')
  name.textContent = r.device.name
  box.append(name)
  const line = (t: string) => {
    const d = document.createElement('div')
    d.textContent = t
    box.append(d)
  }
  if (hit?.label) line(hit.label)
  for (const s of props.widget.streams ?? []) line(`${readingName(s)}: ${fmt(r.streams[s]?.value, props.widget)}`)
  const seen = Object.values(r.streams).map((p) => p.ts).sort().pop()
  if (seen) line(ago(seen))
  return box
}

let alive = true
onMounted(async () => {
  try {
    const [mod, set] = await Promise.all([import('leaflet'), reader.mapSettings(), import('leaflet/dist/leaflet.css')])
    if (!alive || !el.value) return
    const lib = ((mod as { default?: typeof Leaflet }).default ?? mod) as typeof Leaflet
    L.value = lib
    map = lib.map(el.value, { zoomSnap: 0.5, worldCopyJump: true }).setView([20, 0], 1.5)
    map.attributionControl.setPrefix('<a href="https://leafletjs.com">Leaflet</a>')
    if (set.tiles) {
      // The credit may hold a link: it comes from the server's own settings.
      lib.tileLayer(set.tiles, { maxZoom: 19, attribution: set.attribution }).addTo(map)
    }
    layer = lib.layerGroup().addTo(map)
    watcher = new ResizeObserver(() => map?.invalidateSize())
    watcher.observe(el.value)
    load()
  } catch (e) {
    error.value = `The map could not start: ${(e as Error).message}`
  }
})
onUnmounted(() => {
  alive = false
  run++
  watcher?.disconnect()
  map?.remove()
  map = null
})
watch(
  () =>
    JSON.stringify([
      props.deviceId, props.tick, props.widget.source, props.widget.streams, props.widget.options,
      props.widget.options?.trail && [props.window.key, props.timezone],
    ]),
  load,
)

defineExpose({
  csv: (): Csv => {
    const streams = props.widget.streams ?? []
    return [
      ['Device', 'Latitude', 'Longitude', ...streams.map(readingName), ...timeHead(props.timezone)],
      ...located.value.map(({ r, at }) => [
        r.device.name, at?.lat, at?.lon, ...streams.map((s) => reading(r.streams[s]?.value)),
        ...timeCells(Object.values(r.streams).map((p) => p.ts).sort().pop(), props.timezone),
      ]),
    ]
  },
})
</script>

<template>
  <div class="w-map">
    <div ref="el" class="w-map-box"></div>
    <p v-if="error" class="w-map-note error">{{ error }}</p>
    <p v-else-if="!deviceId && !Object.keys(widget.source.labels ?? {}).length" class="w-map-note">{{ widget.source.labels ? 'Choose the labels of the devices to show.' : 'Pick a device above.' }}</p>
    <p v-else-if="count && count.placed < count.total" class="w-map-note">
      {{ count.placed ? `${count.total - count.placed} of ${count.total} devices have no position` : 'No positions yet. Send latitude and longitude, or set them as attributes.' }}
    </p>
    <p v-else-if="count && !count.total" class="w-map-note">No devices match.</p>
  </div>
</template>
