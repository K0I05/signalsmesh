<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type ServedRoad, type TrackStep, type Vehicle } from '../api'
import { startMap, type LatLon } from '../map'
import { ROAD_STATE, STATE, clock, compass, roadState, servedAt, ago, type Work } from '../vehicles'

// Vehicles where they are now, the roads they serve, and the track of one.
const props = defineProps<{
  vehicles?: Vehicle[]
  roads?: ServedRoad[]
  work?: Work
  hours?: number
  picked?: string
  track?: TrackStep[]
  part?: [string, string] | null // of the track, to stand out
}>()
const emit = defineEmits<{ pick: [id: string]; road: [id: string]; error: [msg: string] }>()

const el = ref<HTMLElement | null>(null)
let lib: typeof Leaflet | null = null
let map: Leaflet.Map | null = null
let roads: Leaflet.LayerGroup | null = null
let track: Leaflet.LayerGroup | null = null
let marks: Leaflet.LayerGroup | null = null
const shown = new Map<string, { mark: Leaflet.Marker; look: string }>()
let alive = true
let fitted = false

// Elements, never HTML text: names come from other people.
function tip(title: string, ...lines: string[]) {
  const box = document.createElement('div')
  const b = document.createElement('b')
  b.textContent = title
  box.append(b)
  for (const text of lines.filter(Boolean)) {
    const line = document.createElement('div')
    line.textContent = text
    box.append(line)
  }
  return box
}
function icon(v: Vehicle) {
  const mark = document.createElement('span')
  const working = v.plow || v.spread
  mark.className = `veh ${v.state}${working ? ' working' : ''}${v.device.id === props.picked ? ' picked' : ''}`
  const moving = v.state === 'moving' && v.heading !== undefined
  mark.innerHTML = moving
    ? '<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 3.5 15 16l-5-3-5 3z"/></svg>'
    : '<svg viewBox="0 0 20 20" aria-hidden="true"><circle cx="10" cy="10" r="3.6"/></svg>'
  if (moving) (mark.firstElementChild as SVGElement).style.transform = `rotate(${v.heading}deg)`
  return lib!.divIcon({ className: 'mk', html: mark, iconSize: [28, 28] })
}
const about = (v: Vehicle) =>
  tip(
    v.device.name,
    v.state === 'moving' ? `${Math.round(v.speed ?? 0)} km/h${v.heading !== undefined ? `, going ${compass(v.heading)}` : ''}` : STATE[v.state].name,
    v.plow ? 'Plow down' : '',
    v.spread ? `Spreading${v.material ? ` ${v.material}` : ''}${v.rate ? `, ${Math.round(v.rate)} kg/km` : ''}` : '',
    v.at ? ago(v.at) : '',
  )

function drawVehicles() {
  if (!lib || !marks) return
  const seen = new Set<string>()
  for (const v of props.vehicles ?? []) {
    if (v.lat === undefined || v.lon === undefined) continue
    seen.add(v.device.id)
    const look = [v.state, Math.round(v.heading ?? -1), v.plow, v.spread, v.device.id === props.picked].join()
    const old = shown.get(v.device.id)
    if (old) {
      old.mark.setLatLng([v.lat, v.lon]).setTooltipContent(about(v))
      if (old.look !== look) old.mark.setIcon(icon(v))
      old.look = look
      continue
    }
    const mark = lib.marker([v.lat, v.lon], { icon: icon(v), riseOnHover: true, title: '', alt: v.device.name })
      .bindTooltip(about(v), { direction: 'top', offset: [0, -14] })
      .on('click', () => emit('pick', v.device.id))
      .addTo(marks)
    shown.set(v.device.id, { mark, look })
  }
  for (const [id, { mark }] of shown) {
    if (seen.has(id)) continue
    mark.remove()
    shown.delete(id)
  }
}
function drawRoads() {
  if (!lib || !roads) return
  roads.clearLayers()
  const work = props.work ?? 'plowed'
  for (const r of props.roads ?? []) {
    const state = roadState(r, work, props.hours ?? 4)
    const at = servedAt(r, work)
    lib.polyline(r.path, { weight: r.road.id === props.picked ? 9 : 6, opacity: 0.85, className: `road-line ${state}` })
      .bindTooltip(tip(r.road.name, at ? `${work === 'plowed' ? 'Plowed' : 'Treated'} ${ago(at)}` : ROAD_STATE.never), { sticky: true })
      .on('click', () => emit('road', r.road.id))
      .addTo(roads)
  }
}
function drawTrack() {
  if (!lib || !track) return
  track.clearLayers()
  const steps = props.track ?? []
  // Lines of the same work, one after the other. A gap is dashed.
  const look = (s: TrackStep) => (s.plow && s.spread ? 'both' : s.plow ? 'plow' : s.spread ? 'spread' : 'drive')
  const inPart = (s: TrackStep) => !props.part || (s.t >= props.part[0] && s.t <= props.part[1])
  let line: LatLon[] = []
  let as = ''
  const end = () => {
    if (line.length > 1) lib!.polyline(line, { weight: 4, className: `track ${as}`, interactive: false }).addTo(track!)
  }
  steps.forEach((s, i) => {
    const before = steps[i - 1]
    const now = `${s.gap ? 'gap' : before ? look(before) : ''}${inPart(s) && (!before || inPart(before)) ? '' : ' dim'}`
    if (before && now !== as) {
      end()
      line = [[before.lat, before.lon]]
      as = now
    }
    line.push([s.lat, s.lon])
  })
  end()
  const dots = steps.filter(inPart)
  const every = Math.max(1, Math.ceil(dots.length / 400))
  dots.forEach((s, i) => {
    if (i % every) return
    lib!.circleMarker([s.lat, s.lon], { radius: 5, stroke: false, className: 'track-dot' })
      .bindTooltip(tip(clock(s.t), s.speed !== undefined ? `${Math.round(s.speed)} km/h` : '', s.plow ? 'Plow down' : '', s.spread ? 'Spreading' : ''), { direction: 'top' })
      .addTo(track!)
  })
}
function fit(points: LatLon[]) {
  if (map && lib && points.length) map.fitBounds(lib.latLngBounds(points), { padding: [40, 40], maxZoom: 15, animate: false })
}
const everything = (): LatLon[] => [
  ...(props.vehicles ?? []).flatMap((v): LatLon[] => (v.lat === undefined || v.lon === undefined ? [] : [[v.lat, v.lon]])),
  ...(props.roads ?? []).flatMap((r) => r.path),
]
function first() {
  if (fitted || !map) return
  const at = props.track ? props.track.map((s): LatLon => [s.lat, s.lon]) : everything()
  if (!at.length) return
  fitted = true
  fit(at)
}
// go moves the map to one vehicle or road.
function go(points: LatLon[]) {
  if (points.length === 1) map?.setView(points[0]!, Math.max(map.getZoom(), 14))
  else fit(points)
}
defineExpose({ go })

onMounted(async () => {
  try {
    const started = await startMap(() => (alive ? el.value : null), api.mapSettings())
    if (!started) return
    if (!alive) return void started.map.remove()
    ;({ lib, map } = started)
    roads = lib.layerGroup().addTo(map)
    track = lib.layerGroup().addTo(map)
    marks = lib.layerGroup().addTo(map)
    drawRoads()
    drawTrack()
    drawVehicles()
    first()
  } catch (e) {
    emit('error', `The map could not start: ${(e as Error).message}`)
  }
})
onUnmounted(() => {
  alive = false
  map?.remove()
  map = null
})
watch(() => [props.vehicles, props.picked], () => (drawVehicles(), first()))
watch(() => [props.roads, props.work, props.hours, props.picked], () => (drawRoads(), first()))
watch(() => [props.track, props.part], () => drawTrack())
watch(() => props.track, () => ((fitted = false), first()))
</script>

<template><div ref="el" class="fleet-map"></div></template>
