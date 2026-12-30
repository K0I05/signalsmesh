<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type Parking, type ParkingSpace } from '../api'
import { kindName, parkColor, says } from '../parking'
import { startMap, type LatLon } from '../map'

// Places to park on a map, with how many spaces are free, or the spaces of one.
// With v-model it is one place to set: a click moves it.
const props = defineProps<{ places?: Parking[]; spaces?: ParkingSpace[]; set?: boolean }>()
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
    const n = f.setup?.enabled && f.state ? f.state.free.toLocaleString() : '?'
    const size: [number, number] = [Math.max(28, 12 + 9 * n.length), 28]
    const dot = lib.marker(f.position, { title: '', alt: `${f.name}: ${s.title}`, keyboard: !props.set, icon: lib.divIcon({ className: 'park-pin', html: n, iconSize: size }) }).addTo(layer)
    dot.getElement()!.style.background = parkColor(f)
    dot.bindTooltip(text(f.name, s.title, s.text), { direction: 'top', offset: [0, -14] })
    if (!props.set) dot.on('click', () => emit('pick', f.id))
    all.push(f.position)
  }
  for (const x of props.spaces ?? []) {
    if (!x.position) continue
    const color = x.until ? '#c4252b' : x.taken === undefined ? '#829ab1' : x.taken ? '#257de0' : '#2e9e5b'
    lib.circleMarker(x.position, { radius: 8, color: '#fff', weight: 2, fillColor: color, fillOpacity: 1 }).addTo(layer)
      .bindTooltip(text(x.name, x.until ? 'Stays too long' : x.taken === undefined ? 'Not known' : x.taken ? 'Taken' : 'Free', ...(x.kind ? [kindName(x.kind)] : [])), { direction: 'top', offset: [0, -8] })
    all.push(x.position)
  }
  const mine = at.value
  if (props.set && mine) lib.circleMarker(mine, { radius: 11, color: '#fff', weight: 3, fillColor: '#257de0', fillOpacity: 1, interactive: false }).addTo(layer)
  const target = props.set && mine ? [mine] : all
  const key = props.set ? String(!!mine) : [...(props.places ?? []), ...(props.spaces ?? [])].map((f) => f.id).join()
  if (target.length && key !== fitted) {
    fitted = key
    map.fitBounds(lib.latLngBounds(target), { padding: [60, 60], maxZoom: props.spaces ? 19 : 16, animate: false })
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
watch([() => props.places, () => props.spaces, at], draw)
</script>

<template><div ref="el"></div></template>
