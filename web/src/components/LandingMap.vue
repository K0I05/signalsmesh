<script setup lang="ts">
import { onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type MapFilter, type MapPart, type Marker, type Need, type Status } from '../api'
import { onEarth, startMap } from '../map'
import { STATUS, STATUSES } from '../systems'
import AlertLayer from './AlertLayer.vue'
import RadarLayer from './RadarLayer.vue'
import WorkZoneLayer from './WorkZoneLayer.vue'

// The map of everything. The server joins what would lie on top of each other
// into groups, so it stays readable with thousands of devices.
const props = defineProps<{
  workspace: string
  filter: MapFilter
  tick?: number // a change reads it again
  at?: string // a past moment to show instead of now
  picked?: string // of a system, to mark it
  incidents?: Need[] // that are open, to mark where they are
  view?: { center?: number[]; zoom?: number; bounds?: number[] | null } // where to look; a change moves the map
}>()
const emit = defineEmits<{ pick: [m: Marker]; group: [items: Marker[]]; work: [id: string]; incident: [id: string]; error: [msg: string] }>()

const el = ref<HTMLElement | null>(null)
const more = ref(false)
let lib: typeof Leaflet | null = null
let map: Leaflet.Map | null = null
let layer: Leaflet.LayerGroup | null = null
let pins: Leaflet.LayerGroup | null = null
const started = shallowRef<{ lib: typeof Leaflet; map: Leaflet.Map } | null>(null)
let alive = true
let run = 0
let drawn = ''

// Elements, never HTML text: names come from other people.
function tip(m: { name?: string; label?: string; status: Status; type?: string }) {
  const box = document.createElement('div')
  const name = document.createElement('b')
  name.textContent = m.name ?? ''
  const what = document.createElement('div')
  what.textContent = m.label && m.label !== STATUS[m.status].name ? `${m.label}. ${STATUS[m.status].name}.` : `${STATUS[m.status].name}.`
  box.append(name, what)
  return box
}
function groupTip(m: Marker) {
  const box = document.createElement('div')
  const name = document.createElement('b')
  name.textContent = `${m.count} ${m.kind === 'system' ? 'systems' : 'devices'}`
  box.append(name)
  for (const s of STATUSES.filter((s) => m.statuses?.[s])) {
    const line = document.createElement('div')
    line.textContent = `${m.statuses![s]} ${STATUS[s].name.toLowerCase()}`
    box.append(line)
  }
  return box
}
// A group has a ring that shows how many of it are in which status.
function ring(m: Marker) {
  let at = 0
  const stops = STATUSES.filter((s) => m.statuses?.[s]).map((s) => {
    const from = at
    at += (m.statuses![s]! / m.count!) * 360
    return `var(--st-${s}) ${from}deg ${at}deg`
  })
  return `conic-gradient(${stops.join(', ')})`
}
function icon(m: Marker) {
  const mark = document.createElement('span')
  if (m.count) {
    const size = m.count < 10 ? 30 : m.count < 100 ? 36 : m.count < 1000 ? 42 : 50
    mark.className = `mk-group ${m.kind}`
    mark.style.background = ring(m)
    const n = document.createElement('b')
    n.textContent = m.count < 10000 ? String(m.count) : `${Math.round(m.count / 1000)}k`
    mark.append(n)
    return lib!.divIcon({ className: 'mk', html: mark, iconSize: [size, size] })
  }
  mark.className = `mk-one ${m.kind} st-${m.status}${m.id === props.picked ? ' picked' : ''}`
  if (m.kind === 'system') {
    mark.innerHTML = '<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 7.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 1 0 0-5M3.5 3.5h3v3h-3zM13.5 3.5h3v3h-3zM3.5 13.5h3v3h-3zM13.5 13.5h3v3h-3zM6.5 6.5l1.7 1.7M13.5 6.5l-1.7 1.7M6.5 13.5l1.7-1.7M13.5 13.5l-1.7-1.7"/></svg>'
    if (STATUS[m.status].sign) {
      const sign = document.createElement('i')
      sign.textContent = STATUS[m.status].sign
      mark.append(sign)
    }
  } else mark.textContent = STATUS[m.status].sign
  const size = m.kind === 'system' ? 34 : STATUS[m.status].sign ? 20 : 15
  return lib!.divIcon({ className: 'mk', html: mark, iconSize: [size, size], ...(m.kind === 'system' && { iconAnchor: [size / 2, size + 8] as [number, number], tooltipAnchor: [0, -size / 2 - 8] as [number, number] }) })
}
const weight = (s: Status) => STATUSES.length - STATUSES.indexOf(s)

function draw(part: MapPart) {
  more.value = !!part.more
  const text = JSON.stringify(part) + props.picked
  if (!lib || !map || !layer || text === drawn) return
  drawn = text
  layer.clearLayers()
  for (const l of part.lines) {
    const shape = l.area ? lib.polygon(l.points, { weight: 3, className: `mk-line mk-area st-${l.status}` }) : lib.polyline(l.points, { weight: 7, opacity: 0.85, className: `mk-line st-${l.status}` })
    shape
      .bindTooltip(tip(l), { sticky: true }).on('click', () => emit('pick', { ...l, kind: 'asset', lat: 0, lon: 0 })).addTo(layer)
  }
  for (const m of part.markers) {
    const mark = lib.marker([m.lat, m.lon], { icon: icon(m), zIndexOffset: weight(m.status) * 1000 + (m.kind === 'system' ? 500 : 0), riseOnHover: true })
    mark.bindTooltip(m.count ? groupTip(m) : tip(m), { direction: 'top', offset: [0, -12] })
    mark.on('click', () => click(m)).addTo(layer)
    const label = m.count ? `${m.count} ${m.kind === 'system' ? 'systems' : 'devices'}, the most urgent: ${STATUS[m.status].name}` : `${m.name}: ${m.label || STATUS[m.status].name}`
    mark.getElement()?.setAttribute('aria-label', label)
  }
}
let pinned = ''
function drawIncidents() {
  const list = (props.incidents ?? []).filter((n) => onEarth(n.lat, n.lon))
  const text = JSON.stringify(list.map((n) => [n.id, n.name, n.label, n.lat, n.lon]))
  if (!lib || !pins || text === pinned) return
  pinned = text
  pins.clearLayers()
  for (const n of list) {
    const m = lib.marker([n.lat!, n.lon!], { icon: lib.divIcon({ className: 'incident-pin', html: '<b>!</b>', iconSize: [28, 28] }), zIndexOffset: 9000, riseOnHover: true })
      .bindTooltip(tip({ name: n.name, label: `Open incident${n.label ? `, ${n.label}` : ''}`, status: n.status }), { direction: 'top', offset: [0, -14] })
      .on('click', () => emit('incident', n.id!)).addTo(pins)
    m.getElement()?.setAttribute('aria-label', `Incident: ${n.name}`)
  }
}
function click(m: Marker) {
  if (!m.count) return emit('pick', m)
  if (m.items) return emit('group', m.items)
  const [s, w, n, e] = m.bounds!
  map!.fitBounds([[s, w], [n, e]], { padding: [60, 60], maxZoom: 18 })
}

let last: Promise<void> = Promise.resolve()
const read = () => (last = readNow())
async function readNow() {
  if (!map || !props.workspace) return
  const mine = ++run
  const b = map.getBounds()
  const wide = b.getEast() - b.getWest() >= 360
  const lon = (n: number) => Math.max(-180, Math.min(180, n))
  const box = [Math.max(-90, b.getSouth()), wide ? -180 : lon(b.getWest()), Math.min(90, b.getNorth()), wide ? 180 : lon(b.getEast())]
  try {
    const part = await api.overviewMap(props.workspace, props.filter, box, Math.max(0, Math.min(22, Math.floor(map.getZoom()))), props.at)
    if (mine === run && alive) draw(part)
  } catch (e) {
    if (mine === run && alive) emit('error', (e as Error).message)
  }
}
function look() {
  const v = props.view
  if (!map || !v) return
  if (v.center?.length === 2) map.setView([v.center[0]!, v.center[1]!], v.zoom ?? 12, { animate: false })
  else if (v.bounds) {
    const [s, w, n, e] = v.bounds as [number, number, number, number]
    map.fitBounds([[s, w], [n, e]], { padding: [40, 40], maxZoom: 14, animate: false })
  }
}
// where says what the map shows now, to save it.
function where() {
  const c = map?.getCenter().wrap()
  return c ? { center: [Number(c.lat.toFixed(5)), Number(c.lng.toFixed(5))], zoom: Math.round(map!.getZoom()) } : {}
}
// go moves the map to one thing.
function go(lat?: number, lon?: number) {
  if (map && onEarth(lat, lon)) map.setView([lat!, lon!], Math.max(map.getZoom(), 13))
}
defineExpose({ where, go, settled: () => last })

onMounted(async () => {
  try {
    const it = await startMap(() => (alive ? el.value : null), api.mapSettings())
    if (!it) return
    if (!alive) return void it.map.remove()
    lib = it.lib
    map = it.map
    map.options.zoomSnap = 1 // whole steps, so that streets and names stay sharp
    layer = lib.layerGroup().addTo(map)
    pins = lib.layerGroup().addTo(map)
    look()
    drawIncidents()
    map.on('moveend', read)
    started.value = it
    await read()
  } catch (e) {
    emit('error', `The map could not start: ${(e as Error).message}`)
  }
})
onUnmounted(() => {
  alive = false
  started.value = null
  map?.remove()
  map = null
})
watch(() => props.incidents, drawIncidents)
watch(() => props.view, () => (look(), read()))
watch(() => [JSON.stringify(props.filter), props.workspace, props.tick, props.at, props.picked], read)
</script>

<template>
  <div class="landing-map">
    <div ref="el" class="landing-map-box"></div>
    <div v-if="started && !at" class="map-layers">
      <div class="radar"><WorkZoneLayer :lib="started.lib" :map="started.map" :workspace="workspace" @pick="(id) => emit('work', id)" /></div>
      <div class="radar"><AlertLayer :lib="started.lib" :map="started.map" :workspace="workspace" /></div>
      <RadarLayer :lib="started.lib" :map="started.map" :workspace="workspace" />
    </div>
    <p v-if="more" class="w-map-note">There is more here than the map can show. Zoom in, or filter.</p>
  </div>
</template>
