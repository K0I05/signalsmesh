<script setup lang="ts">
import { onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type MapRoad, type StretchMap } from '../api'
import { startMap } from '../map'
import { CONDITION, dayTime, km, mapColor } from '../road'
import { current } from '../workspace'
import RadarLayer from './RadarLayer.vue'

// All roads, coloured by what is expected on them at an hour.
const props = defineProps<{ data: StretchMap; time: number; road?: string; picked?: number | null }>()
const emit = defineEmits<{ pick: [road: string, stretch: number]; error: [msg: string] }>()

const el = ref<HTMLElement | null>(null)
const started = shallowRef<{ lib: typeof Leaflet; map: Leaflet.Map } | null>(null)
let alive = true
let lines: { road: MapRoad; i: number; line: Leaflet.Polyline }[] = []
let group: Leaflet.LayerGroup | null = null
let fitted = ''

const hourOf = (r: MapRoad) => Math.max(0, Math.min(24, Math.round((props.time - Date.parse(r.at ?? '')) / 3600_000)))
const state = (r: MapRoad, i: number) => props.data.conditions[Number(r.stretches[i]!.codes[hourOf(r)])] ?? 'dry'
function tip(r: MapRoad, i: number) {
  const s = r.stretches[i]!
  const h = hourOf(r)
  const box = document.createElement('div')
  const name = document.createElement('b')
  name.textContent = r.name
  const what = document.createElement('div')
  what.textContent = `Km ${km(s.from)} to ${km(s.to)}${s.bridge ? ', bridge' : ''}`
  const how = document.createElement('div')
  how.textContent = `${dayTime(Date.parse(r.at!) + h * 3600_000)}: ${CONDITION[state(r, i)]}, ${s.road[h]!.toFixed(1)} °C, chance of ice ${Math.round(s.ice[h]! * 100)} %`
  box.append(name, what, how)
  if (s.unsure) {
    const note = document.createElement('div')
    note.textContent = 'Less certain: no station near by'
    box.append(note)
  }
  return box
}
function build() {
  const it = started.value
  if (!it || !group) return
  group.clearLayers()
  lines = []
  const all: Leaflet.LatLngExpression[] = []
  for (const road of props.data.roads) {
    // A dark line below keeps light colours readable on a light map.
    if (road.stretches.length) it.lib.polyline(road.stretches.map((s) => s.line), { color: '#16212c', weight: 9, opacity: 0.75, interactive: false }).addTo(group)
    road.stretches.forEach((s, i) => {
      const line = it.lib.polyline(s.line, { weight: 6, opacity: 1, lineCap: 'butt', className: 'stretch-line' })
      line.bindTooltip(() => tip(road, i), { sticky: true }).on('click', () => emit('pick', road.id, i)).addTo(group!)
      lines.push({ road, i, line })
      all.push(...s.line)
    })
  }
  paint()
  const which = props.data.roads.map((r) => r.id + r.stretches.length).join()
  if (all.length && which !== fitted) {
    fitted = which
    it.map.fitBounds(it.lib.latLngBounds(all), { padding: [50, 50], maxZoom: 14, animate: false })
  }
}
function paint() {
  for (const { road, i, line } of lines) {
    const mine = road.id === props.road && i === props.picked
    line.setStyle({ color: mapColor(state(road, i)), weight: mine ? 11 : 6, dashArray: road.stretches[i]!.unsure ? '9 5' : undefined })
    if (mine) line.bringToFront()
  }
}
function go(road: string) {
  const all = lines.filter((l) => l.road.id === road).flatMap((l) => l.road.stretches[l.i]!.line)
  if (all.length) started.value!.map.fitBounds(started.value!.lib.latLngBounds(all), { padding: [50, 50], maxZoom: 14 })
}
defineExpose({ go })
onMounted(async () => {
  try {
    const it = await startMap(() => (alive ? el.value : null), api.mapSettings())
    if (!it) return
    if (!alive) return void it.map.remove()
    group = it.lib.layerGroup().addTo(it.map)
    started.value = it
    build()
  } catch (e) {
    emit('error', `The map could not start: ${(e as Error).message}`)
  }
})
onUnmounted(() => {
  alive = false
  const map = started.value?.map
  started.value = null
  map?.remove()
})
watch(() => props.data, build)
watch(() => [props.time, props.road, props.picked], paint)
</script>

<template>
  <div class="landing-map">
    <div ref="el" class="landing-map-box"></div>
    <RadarLayer v-if="started" :lib="started.lib" :map="started.map" :workspace="current" />
  </div>
</template>
