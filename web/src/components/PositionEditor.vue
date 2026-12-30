<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type Attribute } from '../api'
import { say } from '../dialogs'
import { AREA, PATH, PLACE_STREAMS, onEarth, parseArea, parsePath, placeOf, startMap, type LatLon } from '../map'

// Where an asset is: a point, a line such as a stretch of road, or an area
// such as a field. Kept in its server attributes latitude and longitude, path
// or area.
const props = defineProps<{ resourceId: string; labels: Record<string, string>; canEdit: boolean }>()
const emit = defineEmits<{ saved: [] }>()

const el = ref<HTMLElement | null>(null)
const error = ref('')
type Shape = 'line' | 'area' | 'point'
const shape = ref<Shape>('line')
const line = ref<LatLon[]>([])
const point = ref<LatLon | null>(null)
const dirty = ref(false)
const busy = ref(false)
const stored = ref<string[]>([]) // the position attributes there are now
const corners = computed(() => (shape.value !== 'point' ? line.value : point.value ? [point.value] : []))
const complete = computed(() => corners.value.length >= { line: 2, area: 3, point: 1 }[shape.value])

let lib: typeof Leaflet | null = null
let map: Leaflet.Map | null = null
let layer: Leaflet.LayerGroup | null = null
let alive = true

function read(attrs: Attribute[]) {
  const mine = new Map(attrs.filter((a) => a.scope === 'server').map((a) => [a.key, a.value]))
  stored.value = [PATH, AREA, 'latitude', 'longitude'].filter((k) => mine.has(k))
  const lat = mine.get('latitude')
  const lon = mine.get('longitude')
  const path = parsePath(mine.get(PATH))
  const area = parseArea(mine.get(AREA))
  line.value = path ?? area ?? []
  point.value = onEarth(lat, lon) ? [lat as number, lon as number] : null
  shape.value = path ? 'line' : area ? 'area' : point.value ? 'point' : props.labels.kind === 'field' ? 'area' : 'line'
  dirty.value = false
}

const round = (p: Leaflet.LatLng): LatLon => {
  const w = p.wrap()
  return [Number(w.lat.toFixed(6)), Number(w.lng.toFixed(6))]
}
function change(to: LatLon[]) {
  if (shape.value !== 'point') line.value = to
  else point.value = to.at(-1) ?? null
  dirty.value = true
  draw()
}
function draw(fit = false) {
  if (!lib || !map || !layer) return
  layer.clearLayers()
  const at = corners.value
  const drawn = at.length < 2 || shape.value === 'point' ? null
    : shape.value === 'area' ? lib.polygon(at, { color: '#257de0', weight: 3, interactive: false }).addTo(layer)
    : lib.polyline(at, { color: '#257de0', weight: 6, interactive: false }).addTo(layer)
  at.forEach((p, i) => {
    const m = lib!.marker(p, { draggable: props.canEdit, keyboard: false, icon: lib!.divIcon({ className: 'corner', iconSize: [16, 16] }) }).addTo(layer!)
    const moved = () => at.map((x, j) => (j === i ? round(m.getLatLng()) : x))
    m.on('drag', () => drawn?.setLatLngs(moved()))
    m.on('dragend', () => change(moved()))
  })
  if (fit && at.length) map.fitBounds(lib.latLngBounds(at), { padding: [40, 40], maxZoom: 15, animate: false })
}
function setShape(s: Shape) {
  shape.value = s
  dirty.value = true
  draw()
}

async function save() {
  busy.value = true
  error.value = ''
  try {
    const values: Record<string, unknown> =
      shape.value === 'line' ? { [PATH]: line.value } : shape.value === 'area' ? { [AREA]: line.value } : { latitude: point.value![0], longitude: point.value![1] }
    const out = await api.putAttributes(props.resourceId, 'server', values)
    for (const k of stored.value) if (!(k in values)) await api.deleteAttribute(props.resourceId, 'server', k)
    read(out.items.filter((a) => a.key in values))
    say('Position saved')
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  }
  busy.value = false
}

// An element, never HTML text: names come from other people.
function textBox(text: string) {
  const box = document.createElement('div')
  box.textContent = text
  return box
}
// Devices that share a label with the asset show where to draw.
async function neighbours(): Promise<{ name: string; at: LatLon }[]> {
  const shared = Object.entries(props.labels).filter(([k]) => k !== 'kind')
  const lists = await Promise.all(
    shared.map(([k, v]) => api.latestMany({ labels: { [k]: v }, streams: PLACE_STREAMS }).catch(() => [])),
  )
  const found = new Map<string, { name: string; at: LatLon }>()
  for (const { device, streams } of lists.flat()) {
    const at = placeOf(streams)
    if (at) found.set(device.id, { name: device.name, at: [at.lat, at.lon] })
  }
  return [...found.values()]
}

onMounted(async () => {
  try {
    const [started, attrs, near] = await Promise.all([
      startMap(() => (alive ? el.value : null), api.mapSettings()),
      api.attributes(props.resourceId),
      neighbours(),
    ])
    if (!started) return
    if (!alive) return void started.map.remove()
    lib = started.lib
    map = started.map
    layer = lib.layerGroup().addTo(map)
    read(attrs)
    for (const n of near) lib.circleMarker(n.at, { radius: 6, color: '#fff', weight: 2, fillColor: '#829ab1', fillOpacity: 1 }).bindTooltip(textBox(n.name)).addTo(map)
    if (near.length) map.fitBounds(lib.latLngBounds(near.map((n) => n.at)), { padding: [40, 40], maxZoom: 14, animate: false })
    draw(true)
    if (props.canEdit) map.on('click', (e) => change([...corners.value, round(e.latlng)]))
  } catch (e) {
    error.value = (e as Error).message
  }
})
onUnmounted(() => {
  alive = false
  map?.remove()
})
</script>

<template>
  <div class="position">
    <div v-if="canEdit" class="section-head">
      <span class="segmented" role="group" aria-label="Shape">
        <button type="button" :aria-pressed="shape === 'line'" @click="setShape('line')">Line</button>
        <button type="button" :aria-pressed="shape === 'area'" @click="setShape('area')">Area</button>
        <button type="button" :aria-pressed="shape === 'point'" @click="setShape('point')">Point</button>
      </span>
      <span class="position-undo">
        <button v-if="shape !== 'point'" type="button" class="link" :disabled="!line.length" @click="change(line.slice(0, -1))">Remove last corner</button>
        <button type="button" class="link" :disabled="!corners.length" @click="change([])">Start over</button>
      </span>
    </div>
    <div ref="el" class="position-map"></div>
    <p v-if="error" class="error">{{ error }}</p>
    <template v-if="canEdit">
      <p class="hint">{{ shape === 'line' ? 'Click along the road to add corners, and drag a corner to move it.' : shape === 'area' ? 'Click around the field to add corners, and drag a corner to move it.' : 'Click where it is, or drag it.' }}</p>
      <button type="button" :disabled="busy || !dirty || !complete" @click="save">Save position</button>
    </template>
    <p v-else-if="!corners.length && !error" class="hint">No position yet.</p>
  </div>
</template>
