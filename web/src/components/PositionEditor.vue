<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type Attribute } from '../api'
import { say } from '../dialogs'
import { PATH, onEarth, parsePath, startMap, type LatLon } from '../map'

// Where an asset is: a point, or a line such as a stretch of road. Kept in
// its server attributes latitude and longitude, or path.
const props = defineProps<{ resourceId: string; labels: Record<string, string>; canEdit: boolean }>()
const emit = defineEmits<{ saved: [] }>()

const el = ref<HTMLElement | null>(null)
const error = ref('')
const shape = ref<'line' | 'point'>('line')
const line = ref<LatLon[]>([])
const point = ref<LatLon | null>(null)
const dirty = ref(false)
const busy = ref(false)
const stored = ref<string[]>([]) // the position attributes there are now
const corners = computed(() => (shape.value === 'line' ? line.value : point.value ? [point.value] : []))
const complete = computed(() => corners.value.length >= (shape.value === 'line' ? 2 : 1))

let lib: typeof Leaflet | null = null
let map: Leaflet.Map | null = null
let layer: Leaflet.LayerGroup | null = null
let alive = true

function read(attrs: Attribute[]) {
  const mine = new Map(attrs.filter((a) => a.scope === 'server').map((a) => [a.key, a.value]))
  stored.value = [PATH, 'latitude', 'longitude'].filter((k) => mine.has(k))
  const lat = mine.get('latitude')
  const lon = mine.get('longitude')
  line.value = parsePath(mine.get(PATH)) ?? []
  point.value = onEarth(lat, lon) ? [lat as number, lon as number] : null
  shape.value = point.value && !line.value.length ? 'point' : 'line'
  dirty.value = false
}

const round = (p: Leaflet.LatLng): LatLon => {
  const w = p.wrap()
  return [Number(w.lat.toFixed(6)), Number(w.lng.toFixed(6))]
}
function change(to: LatLon[]) {
  if (shape.value === 'line') line.value = to
  else point.value = to.at(-1) ?? null
  dirty.value = true
  draw()
}
function draw(fit = false) {
  if (!lib || !map || !layer) return
  layer.clearLayers()
  const at = corners.value
  const drawn = shape.value === 'line' && at.length > 1 ? lib.polyline(at, { color: '#257de0', weight: 6, interactive: false }).addTo(layer) : null
  at.forEach((p, i) => {
    const m = lib!.marker(p, { draggable: props.canEdit, keyboard: false, icon: lib!.divIcon({ className: 'corner', iconSize: [16, 16] }) }).addTo(layer!)
    const moved = () => at.map((x, j) => (j === i ? round(m.getLatLng()) : x))
    m.on('drag', () => drawn?.setLatLngs(moved()))
    m.on('dragend', () => change(moved()))
  })
  if (fit && at.length) map.fitBounds(lib.latLngBounds(at), { padding: [40, 40], maxZoom: 15, animate: false })
}
function setShape(s: 'line' | 'point') {
  shape.value = s
  dirty.value = true
  draw()
}

async function save() {
  busy.value = true
  error.value = ''
  try {
    const values: Record<string, unknown> =
      shape.value === 'line' ? { [PATH]: line.value } : { latitude: point.value![0], longitude: point.value![1] }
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
    shared.map(([k, v]) => api.latestMany({ labels: { [k]: v }, streams: ['attr:latitude', 'attr:longitude', 'latitude', 'longitude'] }).catch(() => [])),
  )
  const found = new Map<string, { name: string; at: LatLon }>()
  for (const { device, streams } of lists.flat()) {
    const lat = streams.latitude?.value ?? streams['attr:latitude']?.value
    const lon = streams.longitude?.value ?? streams['attr:longitude']?.value
    if (onEarth(lat, lon)) found.set(device.id, { name: device.name, at: [lat as number, lon as number] })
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
        <button type="button" :aria-pressed="shape === 'point'" @click="setShape('point')">Point</button>
      </span>
      <span class="position-undo">
        <button v-if="shape === 'line'" type="button" class="link" :disabled="!line.length" @click="change(line.slice(0, -1))">Remove last corner</button>
        <button type="button" class="link" :disabled="!corners.length" @click="change([])">Start over</button>
      </span>
    </div>
    <div ref="el" class="position-map"></div>
    <p v-if="error" class="error">{{ error }}</p>
    <template v-if="canEdit">
      <p class="hint">{{ shape === 'line' ? 'Click along the road to add corners, and drag a corner to move it.' : 'Click where it is, or drag it.' }}</p>
      <button type="button" :disabled="busy || !dirty || !complete" @click="save">Save position</button>
    </template>
    <p v-else-if="!corners.length && !error" class="hint">No position yet.</p>
  </div>
</template>
