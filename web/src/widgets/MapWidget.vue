<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { useRouter } from 'vue-router'
import { api, type Incident, type LatestRow, type Widget } from '../api'
import { match, parseRules, type Rule } from './diagram'
import { ago, colorOf, fmt, readingName, toNumber } from './format'
import { reading, timeCells, timeHead, type Csv } from './csv'
import { useReader } from '../reader'
import { useStale } from '../stale'
import { bucketSeconds, type TimeWindow } from './timerange'
import AlertLayer from '../components/AlertLayer.vue'
import RadarLayer from '../components/RadarLayer.vue'
import { AREA, PATH, parseArea, PLACE_STREAMS, onEarth, parsePath, placeOf, startMap, type LatLon } from '../map'

const reader = useReader()
const router = useRouter()
const props = defineProps<{ workspace?: string; widget: Widget; deviceId: string; window: TimeWindow; timezone: string; tick: number }>()
const emit = defineEmits<{ pick: [resource: LatestRow['device']] }>()
const el = ref<HTMLElement | null>(null)
const error = ref('')
const count = ref<{ placed: number; total: number; more?: boolean } | null>(null)
const L = shallowRef<typeof Leaflet | null>(null)
let map: Leaflet.Map | null = null
const shownOn = shallowRef<Leaflet.Map | null>(null) // the same, for the radar
let layer: Leaflet.LayerGroup | null = null
let fitted = '' // the devices the view was last fitted to

// The streams the tile names for the position, if it does.
const own = computed(() => {
  const o = props.widget.options
  return o?.lat && o.lon ? ([o.lat, o.lon] as [string, string]) : null
})
const rules = computed<Rule[]>(() => {
  try {
    return parseRules(props.widget.options?.rules)
  } catch {
    return []
  }
})
function place(r: LatestRow) {
  if (!own.value) return placeOf(r.streams, props.widget.options?.trail)
  const [lat, lon] = own.value.map((k) => toNumber(r.streams[k]?.value))
  return lat !== null && lon !== null && onEarth(lat, lon) ? { lat: lat!, lon: lon!, by: own.value } : null
}

// How a point or line looks: by the first rule that fits its first stream,
// or gray when that reading is too old to go by.
const STALE = '#829ab1'
const PLAIN = '#257de0'
const old = useStale(() => props.widget.options?.staleAfter)
function lookOf(r: LatestRow) {
  const first = props.widget.streams?.[0]
  const p = first ? r.streams[first] : undefined
  // Where the tile itself gives an age, that counts for attributes too.
  if (p && old(props.widget.options?.staleAfter ? first!.replace('attr:', '') : first!, p.ts)) return { color: STALE, label: 'No recent data' }
  return first ? match(rules.value, p?.value) : undefined
}
// What the colours mean, when the rules say so in words.
const legend = computed(() => {
  const named = rules.value.filter((r) => r.label && r.color).map((r) => ({ color: r.color!, label: r.label! }))
  return named.length && old.after.value ? [...named, { color: STALE, label: 'No recent data' }] : named
})

// Where a device has been: its last position in each bucket of the period.
async function trail(id: string, by: readonly [string, string]): Promise<[number, number][]> {
  if (by[0].startsWith('attr:')) return [] // attributes keep no history
  const w = props.window
  const q = { from: w.from, to: w.to, bucket: `${bucketSeconds('', w.to - w.from, 300)}s`, fn: 'last', tz: props.timezone }
  const [lat, lon] = await Promise.all(by.map((s) => reader.buckets(id, s, q).then((r) => r.buckets)))
  const at = new Map(lon!.map((b) => [b.ts, b.value]))
  return lat!.filter((b) => at.has(b.ts)).map((b) => [b.value, at.get(b.ts)!])
}

// Assets can be drawn as a line, or as an area.
function drawn(r: LatestRow): { path: LatLon[] | null; area: boolean } {
  if (r.device.kind !== 'asset') return { path: null, area: false }
  const path = parsePath(r.streams[`attr:${PATH}`]?.value)
  return path ? { path, area: false } : { path: parseArea(r.streams[`attr:${AREA}`]?.value), area: true }
}
const located = shallowRef<{ r: LatestRow; at: ReturnType<typeof place>; path: LatLon[] | null; area: boolean }[]>([])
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
      streams: [...new Set([...shownStreams, ...(own.value ?? PLACE_STREAMS), ...(props.widget.options?.assets ? [`attr:${PATH}`, `attr:${AREA}`] : [])])] as string[],
      assets: props.widget.options?.assets && !!src.labels,
    })
    const all = rows
      .map((r) => ({ r, at: place(r), ...drawn(r) }))
      // Most assets have no place of their own, which is nothing to point out.
      .filter((x) => x.r.device.kind !== 'asset' || x.at || x.path)
    const lines = all.filter((x): x is typeof x & { path: LatLon[] } => !!x.path)
    const placed = all.filter((x): x is typeof x & { at: NonNullable<ReturnType<typeof place>> } => !!x.at && !x.path)
    const trails = props.widget.options?.trail ? await Promise.all(placed.slice(0, 10).map((p) => trail(p.r.device.id, p.at.by).catch(() => []))) : []
    const incidents = props.widget.options?.incidents && props.workspace && !reader.visitor ? await api.incidents(props.workspace).catch(() => []) : []
    if (mine !== run || !map || !layer) return
    error.value = ''
    located.value = all
    count.value = { placed: placed.length + lines.length, total: all.length, more: rows.more }
    layer.clearLayers()
    const bounds = L.value.latLngBounds([])
    for (const { r, path, area } of lines) {
      const look = lookOf(r)
      if (area) {
        const field = L.value.polygon(path, { color: '#fff', weight: 2, fillColor: look?.color ?? STALE, fillOpacity: 0.65, className: 'w-map-line' }).addTo(layer)
        field.bindTooltip(tip(r, look), { sticky: true })
        field.on('click', () => emit('pick', r.device))
        bounds.extend(L.value.latLngBounds(path))
        continue
      }
      L.value.polyline(path, { color: '#fff', weight: 11, opacity: 0.9, interactive: false }).addTo(layer)
      const line = L.value.polyline(path, { color: look?.color ?? STALE, weight: 7, className: 'w-map-line' }).addTo(layer)
      line.bindTooltip(tip(r, look), { sticky: true })
      line.on('click', () => emit('pick', r.device))
      bounds.extend(L.value.latLngBounds(path))
    }
    trails.forEach((t, i) => {
      if (t.length < 2) return
      L.value!.polyline(t, { color: '#fff', weight: 5, opacity: 0.8, interactive: false }).addTo(layer!)
      L.value!.polyline(t, { color: colorOf(i), weight: 3, interactive: false }).addTo(layer!)
      bounds.extend(L.value!.latLngBounds(t))
    })
    placed.forEach(({ r, at }, i) => {
      const hit = lookOf(r)
      const m = L.value!.circleMarker([at.lat, at.lon], {
        radius: 8, color: '#fff', weight: 2, fillOpacity: 1,
        fillColor: hit?.color ?? (props.widget.options?.trail && i < 10 ? colorOf(i) : PLAIN),
      })
      m.bindTooltip(tip(r, hit), { direction: 'top', offset: [0, -8] })
      m.on('click', () => emit('pick', r.device))
      m.addTo(layer!)
      bounds.extend([at.lat, at.lon])
    })
    for (const i of incidents) if (onEarth(i.lat, i.lon)) incident(i)
    // Fit the view when the set of devices changes, not on every reading,
    // so a viewer who moved the map keeps their place.
    const key = JSON.stringify([[...lines, ...placed].map((p) => p.r.device.id), props.widget.options?.trail && props.window.key])
    if (bounds.isValid() && key !== fitted) {
      // The legend lies over the top of the map.
      map.fitBounds(bounds, { paddingTopLeft: [28, legend.value.length ? 60 : 28], paddingBottomRight: [28, 28], maxZoom: 15, animate: false })
      fitted = key
    }
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
// Open incidents of the workspace lie on top, and a click opens them.
function incident(i: Incident) {
  const m = L.value!.marker([i.lat!, i.lon!], { title: i.title, icon: L.value!.divIcon({ className: 'incident-pin', html: '<b>!</b>', iconSize: [28, 28] }) })
  const box = document.createElement('div')
  box.textContent = `Incident ${i.number}: ${i.title}`
  m.bindTooltip(box, { direction: 'top', offset: [0, -14] })
  m.on('click', () => router.push(`/incidents/${i.id}`))
  m.addTo(layer!)
}
// Built as elements, never as HTML text: names come from other people.
function tip(r: LatestRow, hit?: Pick<Rule, 'label'>) {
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
  const seen = Object.entries(r.streams).filter(([s]) => !s.startsWith('attr:')).map(([, p]) => p.ts).sort().pop()
  if (seen) line(ago(seen))
  return box
}

let alive = true
onMounted(async () => {
  try {
    const started = await startMap(() => (alive ? el.value : null), reader.mapSettings())
    if (!started) return
    L.value = started.lib
    map = started.map
    layer = started.lib.layerGroup().addTo(map)
    shownOn.value = map
    load()
  } catch (e) {
    error.value = `The map could not start: ${(e as Error).message}`
  }
})
onUnmounted(() => {
  alive = false
  run++
  shownOn.value = null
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
      [props.widget.options?.assets ? 'Device or asset' : 'Device', 'Latitude', 'Longitude', ...streams.map(readingName), ...timeHead(props.timezone)],
      ...located.value.map(({ r, at, path }) => [
        r.device.name, at?.lat ?? path?.[0]?.[0], at?.lon ?? path?.[0]?.[1], ...streams.map((s) => reading(r.streams[s]?.value)),
        ...timeCells(Object.values(r.streams).map((p) => p.ts).sort().pop(), props.timezone),
      ]),
    ]
  },
})
</script>

<template>
  <div class="w-map">
    <div ref="el" class="w-map-box"></div>
    <RadarLayer v-if="widget.options?.radar && L && shownOn" :lib="L" :map="shownOn" :workspace="workspace" always />
    <AlertLayer v-if="widget.options?.alerts && L && shownOn" :lib="L" :map="shownOn" :workspace="workspace ?? ''" always />
    <ul v-if="legend.length" class="w-map-legend">
      <li v-for="l in legend" :key="l.label"><i :style="{ background: l.color }"></i>{{ l.label }}</li>
    </ul>
    <p v-if="error" class="w-map-note error">{{ error }}</p>
    <p v-else-if="!deviceId && !Object.keys(widget.source.labels ?? {}).length" class="w-map-note">{{ widget.source.labels ? 'Choose the labels of the devices to show.' : 'Pick a device above.' }}</p>
    <p v-else-if="count?.more" class="w-map-note">Only the first 500 devices are shown. Narrow the labels to see the others.</p>
    <p v-else-if="count && count.placed < count.total" class="w-map-note">
      {{ count.placed ? `${count.total - count.placed} of ${count.total} devices have no position` : 'No positions yet. Send latitude and longitude, or set them as attributes.' }}
    </p>
    <p v-else-if="count && !count.total" class="w-map-note">No devices match.</p>
  </div>
</template>
