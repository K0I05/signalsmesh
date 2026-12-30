<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import type { MapAlert } from '../api'
import { useReader } from '../reader'
import { alertTip, keyOf, troubles } from '../weather'
import AlertDialog from './AlertDialog.vue'

// The areas of official weather alerts on a map, under everything else.
const props = defineProps<{ lib: typeof Leaflet; map: Leaflet.Map; workspace: string; always?: boolean }>()
const reader = useReader()

const KEY = 'signalsmesh.weatheralerts'
const PANE = 'alerts'
const on = ref(props.always || localStorage.getItem(KEY) !== 'off')
const enabled = ref(false)
const count = ref(0)
const more = ref(false)
const problem = ref('')
const picked = ref<{ source: string; id: string }>()
if (!props.map.getPane(PANE)) props.map.createPane(PANE).style.zIndex = '350'
const layer = props.lib.layerGroup().addTo(props.map)
let run = 0
let drawn = ''

function draw(list: MapAlert[]) {
  const text = JSON.stringify(list)
  if (text === drawn) return
  drawn = text
  layer.clearLayers()
  for (const a of [...list].reverse()) { // the worst on top
    const area = a.shape.map((p) => p.map((r) => r.map(([lon, lat]) => [lat, lon] as [number, number])))
    const p = props.lib.polygon(area, { pane: PANE, weight: 1.5, className: `wx-area wx-${a.level}` }).bindTooltip(alertTip(a), { sticky: true }).addTo(layer)
    if (!reader.visitor) p.on('click', () => (picked.value = { source: a.source, id: a.id }))
  }
}
async function read() {
  if (!on.value || (!props.workspace && !reader.visitor)) return
  const mine = ++run
  const b = props.map.getBounds()
  const wide = b.getEast() - b.getWest() >= 360
  const lon = (n: number) => Math.max(-180, Math.min(180, n))
  try {
    const got = await reader.weatherMap(props.workspace, [Math.max(-90, b.getSouth()), wide ? -180 : lon(b.getWest()), Math.min(90, b.getNorth()), wide ? 180 : lon(b.getEast())], Math.max(0, Math.min(22, Math.floor(props.map.getZoom()))))
    if (mine !== run || !on.value) return
    enabled.value = got.enabled
    count.value = new Set(got.items.map(keyOf)).size
    more.value = got.more
    problem.value = got.enabled ? troubles(got.sources).join(' ') : ''
    draw(got.enabled ? got.items : [])
  } catch (e) {
    if (mine === run) problem.value = (e as Error).message
  }
}
function toggle() {
  on.value = !on.value
  localStorage.setItem(KEY, on.value ? 'on' : 'off')
  run++
  drawn = ''
  layer.clearLayers()
  read()
}
props.map.on('moveend', read)
const timer = setInterval(() => !document.hidden && read(), 60_000)
watch(() => props.workspace, () => ((drawn = ''), layer.clearLayers(), read()), { immediate: true })
onUnmounted(() => {
  run++
  clearInterval(timer)
  props.map.off('moveend', read)
  layer.remove()
})
</script>

<template>
  <button v-if="!always" type="button" class="radar-toggle" :aria-pressed="on" :title="more ? 'There are more than the map can show. Zoom in to see them.' : undefined" @click="toggle">
    Weather alerts{{ on && enabled && count ? ` (${count}${more ? '+' : ''})` : '' }}
  </button>
  <RouterLink v-if="!always && on && !enabled && !problem" class="wx-setup" to="/weather?view=settings">not set up</RouterLink>
  <span v-if="on && problem" class="radar-problem" :class="{ 'wx-note': always }" role="status">{{ problem }}</span>
  <AlertDialog v-if="picked" :source="picked.source" :id="picked.id" @close="picked = undefined" />
</template>
