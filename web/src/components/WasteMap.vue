<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type WasteBin } from '../api'
import { startMap, type LatLon } from '../map'
import { binColor, when } from '../waste'

// Bins on a map, those of a round with their number and the way between them.
// With set, a click says where the truck sets out.
const props = defineProps<{ bins?: WasteBin[]; stops?: string[]; limit?: number; set?: boolean }>()
const emit = defineEmits<{ pick: [id: string]; error: [msg: string] }>()
const start = defineModel<LatLon | null>()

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
  const all: LatLon[] = start.value ? [start.value] : []
  const stops = props.stops ?? []
  const by = new Map((props.bins ?? []).map((b) => [b.id, b]))
  const way = stops.map((id) => by.get(id)?.position).filter((p): p is LatLon => !!p)
  if (way.length) lib.polyline([...(start.value ? [start.value] : []), ...way, start.value ?? way[0]!], { color: '#257de0', weight: 3, dashArray: '6 6', interactive: false }).addTo(layer)
  for (const b of props.bins ?? []) {
    if (!b.position) continue
    all.push(b.position)
    const n = stops.indexOf(b.id) + 1
    const mark = n
      ? lib.marker(b.position, { alt: `Stop ${n}: ${b.name}`, zIndexOffset: 100, icon: lib.divIcon({ className: 'waste-pin', html: String(n), iconSize: n > 99 ? [32, 32] : [26, 26] }) }).addTo(layer)
      : lib.circleMarker(b.position, { radius: 7, color: '#fff', weight: 2, fillColor: binColor(b, props.limit), fillOpacity: 1 }).addTo(layer)
    if (n) (mark as Leaflet.Marker).getElement()!.style.background = binColor(b, props.limit)
    mark.bindTooltip(b.known ? text(b.name, `${Math.round(b.fill)} % full`, `To be emptied: ${when(b, { limit: props.limit })}`) : text(b.name, 'No readings'), { direction: 'top', offset: [0, -10] })
    if (!props.set) mark.on('click', () => emit('pick', b.id))
  }
  if (start.value) lib.marker(start.value, { alt: 'Start', keyboard: false, icon: lib.divIcon({ className: 'waste-pin waste-start', html: 'S', iconSize: [24, 24] }) }).bindTooltip('Here the truck sets out').addTo(layer)
  const key = [...by.keys()].join()
  if (all.length && key !== fitted) {
    fitted = key
    map.fitBounds(lib.latLngBounds(all), { padding: [40, 40], maxZoom: 16, animate: false })
  }
}
onMounted(async () => {
  try {
    const it = await startMap(() => (alive ? el.value : null), api.mapSettings())
    if (!it) return
    if (!alive) return void it.map.remove()
    ;({ lib, map } = it)
    layer = lib.layerGroup().addTo(map)
    fitted = '-'
    draw()
    map.on('click', (e) => {
      if (!props.set) return
      const w = e.latlng.wrap()
      start.value = [Number(w.lat.toFixed(6)), Number(w.lng.toFixed(6))]
    })
  } catch (e) {
    emit('error', `The map could not start: ${(e as Error).message}`)
  }
})
onUnmounted(() => {
  alive = false
  map?.remove()
})
watch([() => props.bins, () => props.stops, start], draw)
</script>

<template><div ref="el"></div></template>
