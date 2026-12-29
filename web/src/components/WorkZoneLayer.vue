<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, type MapWorkZone } from '../api'
import { EFFECTS, STATE, span, wordFor } from '../work'

// Work zones on a map: one's own, those that others share, and those of feeds.
const props = defineProps<{ lib: typeof Leaflet; map: Leaflet.Map; workspace: string }>()
const emit = defineEmits<{ pick: [id: string] }>()

const KEY = 'signalsmesh.workzones'
const on = ref(localStorage.getItem(KEY) !== 'off')
const count = ref<number>()
const more = ref(false)
const problem = ref('')
const layer = props.lib.layerGroup().addTo(props.map)
let run = 0
let drawn = ''

// Elements, never HTML text: the words come from other people.
function tip(z: MapWorkZone) {
  const box = document.createElement('div')
  box.className = 'work-tip'
  const say = (tag: string, text?: string) => {
    if (!text) return
    const e = document.createElement(tag)
    e.textContent = text
    box.append(e)
  }
  say('b', z.name)
  say('div', `Work ${STATE[z.state].name}${z.effect === 'unknown' ? '' : `. ${wordFor(EFFECTS, z.effect)}`}${z.workers ? '. Workers there' : ''}.`)
  say('div', span(z.starts, z.ends))
  if (z.description && z.description !== z.name) say('div', z.description.length > 160 ? `${z.description.slice(0, 160)}…` : z.description)
  if (z.from) say('small', z.id ? `Shared by ${z.from}` : `From ${z.from}`)
  return box
}
const middle = (z: MapWorkZone) => z.path[Math.floor((z.path.length - 1) / 2)]!
function draw(list: MapWorkZone[]) {
  const text = JSON.stringify(list)
  if (text === drawn) return
  drawn = text
  layer.clearLayers()
  for (const z of list) {
    const pick = () => z.id && emit('pick', z.id)
    const look = `${z.state}${z.effect === 'all-lanes-closed' ? ' shut' : ''}`
    props.lib.polyline(z.path, { weight: 8, className: `work-edge ${look}`, interactive: false }).addTo(layer)
    props.lib.polyline(z.path, { weight: 7, className: `work-line ${look}` }).bindTooltip(tip(z), { sticky: true }).on('click', pick).addTo(layer)
    const m = props.lib.marker(middle(z), { icon: props.lib.divIcon({ className: `work-pin ${look}`, iconSize: [22, 22] }), riseOnHover: true, keyboard: !!z.id }).bindTooltip(tip(z), { direction: 'top', offset: [0, -10] }).on('click', pick).addTo(layer)
    m.getElement()?.setAttribute('aria-label', `Work zone ${z.name}, ${STATE[z.state].name}`)
  }
}
async function read() {
  if (!on.value || !props.workspace) return
  const mine = ++run
  const b = props.map.getBounds()
  const wide = b.getEast() - b.getWest() >= 360
  const lon = (n: number) => Math.max(-180, Math.min(180, n))
  try {
    const got = await api.workZoneMap(props.workspace, [Math.max(-90, b.getSouth()), wide ? -180 : lon(b.getWest()), Math.min(90, b.getNorth()), wide ? 180 : lon(b.getEast())])
    if (mine !== run || !on.value) return
    count.value = got.items.length
    more.value = got.more
    problem.value = ''
    draw(got.items)
  } catch (e) {
    if (mine === run) problem.value = (e as Error).message
  }
}
function toggle() {
  on.value = !on.value
  localStorage.setItem(KEY, on.value ? 'on' : 'off')
  drawn = ''
  layer.clearLayers()
  read()
}
props.map.on('moveend', read)
const timer = setInterval(() => !document.hidden && read(), 30000)
watch(() => props.workspace, () => ((drawn = ''), layer.clearLayers(), read()), { immediate: true })
onUnmounted(() => {
  run++
  clearInterval(timer)
  props.map.off('moveend', read)
  layer.remove()
})
</script>

<template>
  <button type="button" class="radar-toggle" :aria-pressed="on" :title="more ? 'There are more than the map can show. Zoom in to see them.' : undefined" @click="toggle">
    Work zones{{ on && count ? ` (${count}${more ? '+' : ''})` : '' }}
  </button>
  <span v-if="on && problem" class="radar-problem" role="status">{{ problem }}</span>
</template>
