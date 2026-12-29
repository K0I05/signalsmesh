<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api } from '../api'
import { startMap, type LatLon } from '../map'

// The stretch of road of a work zone. With edit, clicks add corners in the
// direction of travel.
const props = defineProps<{ workspace: string; edit?: boolean }>()
const line = defineModel<LatLon[]>({ required: true })

const el = ref<HTMLElement | null>(null)
const error = ref('')
let lib: typeof Leaflet | null = null
let map: Leaflet.Map | null = null
let layer: Leaflet.LayerGroup | null = null
let alive = true

const round = (p: Leaflet.LatLng): LatLon => {
  const w = p.wrap()
  return [Number(w.lat.toFixed(6)), Number(w.lng.toFixed(6))]
}
// An element, never HTML text: names come from other people.
function textBox(text: string) {
  const box = document.createElement('div')
  box.textContent = text
  return box
}
function draw() {
  if (!lib || !map || !layer) return
  layer.clearLayers()
  const at = line.value
  const drawn = at.length > 1 ? lib.polyline(at, { weight: 7, className: 'work-line', interactive: false }).addTo(layer) : null
  if (!props.edit) return
  at.forEach((p, i) => {
    const m = lib!.marker(p, { draggable: true, keyboard: false, icon: lib!.divIcon({ className: `corner${i ? '' : ' first'}`, iconSize: [16, 16] }) }).addTo(layer!)
    const moved = () => at.map((x, j) => (j === i ? round(m.getLatLng()) : x))
    m.on('drag', () => drawn?.setLatLngs(moved()))
    m.on('dragend', () => (line.value = moved()))
  })
}
// What is around, so that people see where to draw.
async function around() {
  const o = await api.overview(props.workspace).catch(() => null)
  const b = o?.totals.bounds
  if (!lib || !map || !b) return
  const [s, w, n, e] = b as [number, number, number, number]
  if (line.value.length < 2) map.fitBounds([[s, w], [n, e]], { padding: [30, 30], maxZoom: 13, animate: false })
  const part = await api.overviewMap(props.workspace, {}, [s, w, n, e], 22).catch(() => null)
  if (!part || !map || !lib) return
  for (const l of part.lines) lib.polyline(l.points, { color: '#829ab1', weight: 5, opacity: 0.6 }).bindTooltip(textBox(l.name), { sticky: true }).addTo(map).bringToBack()
  for (const m of part.markers) {
    if (m.name) lib.circleMarker([m.lat, m.lon], { radius: 5, color: '#fff', weight: 2, fillColor: '#829ab1', fillOpacity: 1 }).bindTooltip(textBox(m.name)).addTo(map)
  }
}

onMounted(async () => {
  try {
    const started = await startMap(() => (alive ? el.value : null), api.mapSettings())
    if (!started) return
    if (!alive) return void started.map.remove()
    lib = started.lib
    map = started.map
    map.options.zoomSnap = 1 // whole steps, so that streets and names stay sharp
    layer = lib.layerGroup().addTo(map)
    draw()
    if (line.value.length > 1) map.fitBounds(lib.latLngBounds(line.value), { padding: [40, 40], maxZoom: 15, animate: false })
    if (props.edit) map.on('click', (e) => (line.value = [...line.value, round(e.latlng)]))
    await around()
  } catch (e) {
    error.value = `The map could not start: ${(e as Error).message}`
  }
})
onUnmounted(() => {
  alive = false
  map?.remove()
  map = null
})
watch(line, draw)
</script>

<template>
  <div>
    <div v-if="edit" class="position-undo">
      <button type="button" class="link" :disabled="!line.length" @click="line = line.slice(0, -1)">Remove last corner</button>
      <button type="button" class="link" :disabled="line.length < 2" @click="line = [...line].reverse()">Turn around</button>
      <button type="button" class="link" :disabled="!line.length" @click="line = []">Start over</button>
    </div>
    <div :class="{ placing: edit }"><div ref="el" class="work-map"></div></div>
    <p v-if="error" class="error">{{ error }}</p>
  </div>
</template>
