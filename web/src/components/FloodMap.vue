<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type Flood } from '../api'
import { floodColor, says } from '../flood'
import { startMap, type LatLon } from '../map'

// Places on a map, coloured by their water. With v-model it is one place to
// set: a click moves it.
const props = defineProps<{ places?: Flood[]; set?: boolean }>()
const emit = defineEmits<{ pick: [id: string]; error: [msg: string] }>()
const at = defineModel<LatLon | null>()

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
function draw() {
  if (!lib || !map || !layer) return
  layer.clearLayers()
  const all: LatLon[] = []
  for (const f of props.places ?? []) {
    if (!f.position) continue
    const s = says(f)
    const dot = lib.circleMarker(f.position, { radius: 11, color: '#fff', weight: 2, fillColor: floodColor(f), fillOpacity: 1 }).addTo(layer)
    dot.bindTooltip(text(f.name, s.title), { direction: 'top', offset: [0, -8] })
    if (!props.set) dot.on('click', () => emit('pick', f.id))
    all.push(f.position)
  }
  const mine = at.value
  if (props.set && mine) lib.circleMarker(mine, { radius: 11, color: '#fff', weight: 3, fillColor: '#257de0', fillOpacity: 1, interactive: false }).addTo(layer)
  const target = props.set && mine ? [mine] : all
  const key = props.set ? String(!!mine) : (props.places ?? []).map((f) => f.id).join()
  if (target.length && key !== fitted) {
    fitted = key
    map.fitBounds(lib.latLngBounds(target), { padding: [60, 60], maxZoom: 15, animate: false })
  }
}
onMounted(async () => {
  try {
    const it = await startMap(() => (alive ? el.value : null), api.mapSettings())
    if (!it) return
    if (!alive) return void it.map.remove()
    ;({ lib, map } = it)
    layer = lib.layerGroup().addTo(map)
    if (props.set && at.value) fitted = ''
    draw()
    map.on('click', (e) => {
      if (!props.set) return
      const w = e.latlng.wrap()
      fitted = 'true' // it stays where the person looks
      at.value = [Number(w.lat.toFixed(6)), Number(w.lng.toFixed(6))]
    })
  } catch (e) {
    emit('error', `The map could not start: ${(e as Error).message}`)
  }
})
onUnmounted(() => {
  alive = false
  map?.remove()
})
watch([() => props.places, at], draw)
</script>

<template><div ref="el"></div></template>
