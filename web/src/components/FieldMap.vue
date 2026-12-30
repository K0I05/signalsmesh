<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type Field } from '../api'
import { levelColor, says } from '../farm'
import { startMap, type LatLon } from '../map'

// Fields on a map, coloured by the frost that is expected. With v-model it is
// one field to draw: a click adds a corner, and corners can be dragged.
const props = defineProps<{ fields?: Field[]; near?: { name: string; at: LatLon }[] }>()
const emit = defineEmits<{ pick: [id: string]; error: [msg: string] }>()
const corners = defineModel<LatLon[]>()

const el = ref<HTMLElement | null>(null)
let lib: typeof Leaflet | null = null
let map: Leaflet.Map | null = null
let layer: Leaflet.LayerGroup | null = null
let alive = true
let fitted = ''

function text(...lines: string[]) {
  const box = document.createElement('div') // names come from other people, so never HTML
  lines.forEach((l, i) => {
    const d = document.createElement(i ? 'div' : 'b')
    d.textContent = l
    box.append(d)
  })
  return box
}
const round = (p: Leaflet.LatLng): LatLon => {
  const w = p.wrap()
  return [Number(w.lat.toFixed(6)), Number(w.lng.toFixed(6))]
}
function draw() {
  if (!lib || !map || !layer) return
  layer.clearLayers()
  const all: LatLon[] = []
  for (const f of props.fields ?? []) {
    if (!f.area) continue
    const s = says(f)
    const drawn = lib.polygon(f.area, { color: '#fff', weight: 2, fillColor: levelColor(f), fillOpacity: 0.7, className: 'w-map-line' }).addTo(layer)
    if (!corners.value) drawn.bindTooltip(text(f.name, s.title), { sticky: true }).on('click', () => emit('pick', f.id))
    all.push(...f.area)
  }
  for (const n of props.near ?? []) {
    lib.circleMarker(n.at, { radius: 6, color: '#fff', weight: 2, fillColor: '#257de0', fillOpacity: 1 }).bindTooltip(text(n.name)).addTo(layer)
    if (corners.value) all.push(n.at)
  }
  const mine = corners.value
  if (mine) {
    const shape = mine.length > 1 ? lib.polygon(mine, { color: '#257de0', weight: 3, interactive: false }).addTo(layer) : null
    mine.forEach((p, i) => {
      const m = lib!.marker(p, { draggable: true, keyboard: false, icon: lib!.divIcon({ className: 'corner', iconSize: [16, 16] }) }).addTo(layer!)
      const moved = () => mine.map((x, j) => (j === i ? round(m.getLatLng()) : x))
      m.on('drag', () => shape?.setLatLngs(moved()))
      m.on('dragend', () => (corners.value = moved()))
    })
  }
  const target = mine?.length ? mine : all
  const key = mine ? String(target.length > 0) : (props.fields ?? []).map((f) => f.id).join()
  if (target.length && key !== fitted) {
    fitted = key
    map.fitBounds(lib.latLngBounds(target), { padding: [40, 40], maxZoom: 16, animate: false })
  }
}
onMounted(async () => {
  try {
    const it = await startMap(() => (alive ? el.value : null), api.mapSettings())
    if (!it) return
    if (!alive) return void it.map.remove()
    ;({ lib, map } = it)
    layer = lib.layerGroup().addTo(map)
    draw()
    map.on('click', (e) => corners.value && (corners.value = [...corners.value, round(e.latlng)]))
  } catch (e) {
    emit('error', `The map could not start: ${(e as Error).message}`)
  }
})
onUnmounted(() => {
  alive = false
  map?.remove()
})
watch([() => props.fields, () => props.near, corners], draw)
</script>

<template><div ref="el"></div></template>
