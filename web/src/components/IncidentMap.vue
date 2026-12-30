<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type Incident } from '../api'
import { AREA, PATH, PLACE_STREAMS, onEarth, parseArea, parsePath, placeOf, startMap, type LatLon } from '../map'

// Where an incident is, among the devices and road segments that share a
// label with it. While placing, a click says where.
const props = defineProps<{ incident: Incident; placing: boolean; uses: string[] }>()
const emit = defineEmits<{ place: [LatLon] }>()

const el = ref<HTMLElement | null>(null)
const error = ref('')
let lib: typeof Leaflet | null = null
let map: Leaflet.Map | null = null
let around: Leaflet.LayerGroup | null = null
let own: Leaflet.LayerGroup | null = null
let alive = true
let run = 0

// An element, never HTML text: names come from other people.
function textBox(text: string) {
  const box = document.createElement('div')
  box.textContent = text
  return box
}
function here() {
  if (!lib || !map || !own) return
  own.clearLayers()
  const { lat, lon, title } = props.incident
  if (!onEarth(lat, lon)) return
  lib.marker([lat!, lon!], { keyboard: false, icon: lib.divIcon({ className: 'incident-pin', html: '<b>!</b>', iconSize: [28, 28] }) }).bindTooltip(textBox(title)).addTo(own)
}
async function neighbours(fit = false) {
  const mine = ++run
  const lists = await Promise.all(
    Object.entries(props.incident.labels).map(([k, v]) =>
      api.latestMany({ labels: { [k]: v }, streams: [...PLACE_STREAMS, `attr:${PATH}`, `attr:${AREA}`], assets: true }).catch(() => []),
    ),
  )
  if (mine !== run || !lib || !map || !around) return
  around.clearLayers()
  const bounds = lib.latLngBounds([])
  for (const { device, streams } of new Map(lists.flat().map((r) => [r.device.id, r])).values()) {
    const path = device.kind === 'asset' ? parsePath(streams[`attr:${PATH}`]?.value) : null
    const { lat, lon } = placeOf(streams) ?? {}
    const area = !path && device.kind === 'asset' ? parseArea(streams[`attr:${AREA}`]?.value) : null
    if (area) lib.polygon(area, { color: '#829ab1', weight: 2, fillOpacity: 0.25 }).bindTooltip(textBox(device.name), { sticky: true }).addTo(around)
    else if (path) lib.polyline(path, { color: '#829ab1', weight: 6, opacity: 0.8 }).bindTooltip(textBox(device.name), { sticky: true }).addTo(around)
    else if (onEarth(lat, lon))
      lib.circleMarker([lat as number, lon as number], { radius: 7, color: '#fff', weight: 2, fillOpacity: 1, fillColor: props.uses.includes(device.id) ? '#f2a600' : '#829ab1' })
        .bindTooltip(textBox(device.name)).addTo(around)
    else continue
    bounds.extend(path ? lib.latLngBounds(path) : [lat as number, lon as number])
  }
  // The view is set once, so that someone who moved the map keeps their place.
  const { lat, lon } = props.incident
  if (onEarth(lat, lon)) bounds.extend([lat!, lon!])
  if (fit && bounds.isValid()) map.fitBounds(bounds, { padding: [30, 30], maxZoom: 14, animate: false })
}
onMounted(async () => {
  try {
    const started = await startMap(() => (alive ? el.value : null), api.mapSettings())
    if (!started) return
    if (!alive) return void started.map.remove()
    lib = started.lib
    map = started.map
    around = lib.layerGroup().addTo(map)
    own = lib.layerGroup().addTo(map)
    here()
    map.on('click', (e) => {
      const w = e.latlng.wrap()
      if (props.placing) emit('place', [Number(w.lat.toFixed(6)), Number(w.lng.toFixed(6))])
    })
    await neighbours(true)
  } catch (e) {
    error.value = `The map could not start: ${(e as Error).message}`
  }
})
onUnmounted(() => {
  alive = false
  map?.remove()
  map = null
})
watch(() => [props.incident.lat, props.incident.lon, props.incident.title], () => here())
watch(() => JSON.stringify([props.incident.labels, props.uses]), () => neighbours())
</script>

<template>
  <!-- Leaflet keeps classes of its own on the map's element, which a changing :class there would remove. -->
  <div :class="{ placing }"><div ref="el" class="incident-map"></div></div>
  <p v-if="error" class="error">{{ error }}</p>
</template>
