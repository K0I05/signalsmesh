<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import type { RadarFrame, RadarInfo, RadarPicture } from '../api'
import { FALLS, PICTURES, radarLayer, thin } from '../radar'
import { useReader } from '../reader'

// The weather radar on a map: the last hour, and where it is going in the
// next one. It starts with a button, or at once where the tile says so.
const props = defineProps<{ lib: typeof Leaflet; map: Leaflet.Map; always?: boolean; workspace?: string }>()
const reader = useReader()

const KEY = 'signalsmesh.radar'
const on = ref(props.always || localStorage.getItem(KEY) === 'on')
const info = ref<RadarInfo>()
const problem = ref('')
const gaps = ref(new Map<string, string>()) // pictures with squares that did not come, and why
const picture = ref<RadarPicture>('rain')
const at = ref('') // time of the picture shown; empty is the newest one
const playing = ref(false)
const legend = ref(false)

const frames = computed(() => thin((info.value?.frames ?? []).filter((f) => picture.value !== 'type' || !f.plain)))
const newest = computed(() => frames.value.filter((f) => !f.ahead).length - 1)
const index = computed(() => {
  const i = at.value ? frames.value.findIndex((f) => f.time === at.value) : -1
  return i < 0 ? newest.value : i
})
const shown = computed(() => frames.value[index.value])
const clock = (t: string) => new Date(t).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
const gap = computed(() => shown.value && gaps.value.get(keyOf(shown.value)))
const words = computed(() => {
  const f = shown.value
  if (!f) return ''
  const away = Math.round((Date.parse(f.time) - Date.parse(frames.value[newest.value]!.time)) / 60000)
  return f.ahead ? `in ${away} min, projected` : away ? `${-away} min before` : 'newest'
})

async function load() {
  try {
    const got = await reader.radar(props.workspace)
    info.value = got
    // Another workspace may have pictures of another service.
    if (got.pictures?.length && !got.pictures.includes(picture.value)) picture.value = got.pictures[0]!
    if (!gone) problem.value = got.enabled ? (got.problem ?? '') : ''
  } catch (e) {
    problem.value = (e as Error).message
  }
}

// ---- layers, one for each picture that was shown ----
const layers = new Map<string, Leaflet.GridLayer>()
let gone = false
const keyOf = (f: RadarFrame) => `${picture.value}/${f.id}`
function layerOf(f: RadarFrame) {
  const key = keyOf(f)
  let l = layers.get(key)
  if (!l) {
    l = radarLayer(props.lib, picture.value, f, info.value!, reader.radarTile, (missing, why) => (missing ? why && gaps.value.set(key, why) : gaps.value.delete(key))).addTo(props.map)
    layers.set(key, l)
  }
  return l
}
function draw() {
  if (gone) return
  const keep = new Set(on.value ? frames.value.map(keyOf) : [])
  for (const [key, l] of layers) {
    if (keep.has(key)) continue
    l.remove()
    layers.delete(key)
  }
  if (!on.value || !shown.value) return
  layerOf(shown.value)
  // While it plays the next one is fetched ahead.
  if (playing.value) layerOf(frames.value[(index.value + 1) % frames.value.length]!)
  for (const [key, l] of layers) l.setOpacity(key === keyOf(shown.value) ? 0.65 : 0)
}
watch([on, frames, index, playing], draw, { flush: 'post' })

// Others that lie still are taken off, so that moving the map asks only for
// what is seen.
function tidy() {
  if (playing.value || !shown.value) return
  for (const [key, l] of layers) {
    if (key === keyOf(shown.value)) continue
    l.remove()
    layers.delete(key)
  }
}
props.map.on('movestart', tidy)

const step = (i: number) => {
  const f = frames.value[i]
  at.value = f && i !== newest.value ? f.time : ''
}
let beat = 0
watch(playing, (p) => {
  clearInterval(beat)
  if (!p) return
  beat = window.setInterval(() => {
    const f = shown.value && layers.get(keyOf(shown.value))
    if (f?.isLoading()) return // wait for it
    step((index.value + 1) % frames.value.length)
  }, 700)
})
function toggle() {
  on.value = !on.value
  localStorage.setItem(KEY, on.value ? 'on' : 'off')
  playing.value = false
}
watch(() => props.workspace, () => on.value && load())
let timer = 0
watch(on, (v) => {
  clearInterval(timer)
  if (!v) return
  load()
  timer = window.setInterval(() => !document.hidden && load(), 60_000)
}, { immediate: true })
onUnmounted(() => {
  gone = true
  clearInterval(timer)
  clearInterval(beat)
  props.map.off('movestart', tidy)
  for (const l of layers.values()) l.remove()
})

const steps = computed(() => info.value?.scales[picture.value] ?? [])
const kinds = computed(() => [...new Set(steps.value.map((s) => s.kind!))].map((k) => ({ name: FALLS[k], colors: steps.value.filter((s) => s.kind === k).map((s) => s.color) })))
</script>

<template>
  <div class="radar" :class="{ on }">
    <button v-if="!always" type="button" class="radar-toggle" :aria-pressed="on" @click="toggle">Radar</button>
    <template v-if="on && info?.enabled && shown">
      <button type="button" class="radar-play" :aria-label="playing ? 'Pause' : 'Play'" @click="playing = !playing">{{ playing ? '❚❚' : '▶' }}</button>
      <input :key="frames.length" type="range" min="0" :max="frames.length - 1" :value="index" aria-label="Time of the radar picture" :aria-valuetext="`${clock(shown.time)}, ${words}`" @input="((playing = false), step(Number(($event.target as HTMLInputElement).value)))" />
      <span class="radar-time" :class="{ ahead: shown.ahead }"><b>{{ clock(shown.time) }}</b> {{ words }}</span>
      <select v-model="picture" aria-label="What the radar shows"><option v-for="k in info.pictures ?? []" :key="k" :value="k">{{ PICTURES[k].name }}</option></select>
      <button type="button" class="link" :aria-expanded="legend" @click="legend = !legend">Colours</button>
      <div v-if="legend" class="radar-legend">
        <template v-if="picture === 'type'"><p class="radar-scale"><span v-for="k in kinds" :key="k.name"><i v-for="c in k.colors" :key="c" :style="{ background: c }"></i>{{ k.name }}</span></p><p class="hint">Darker is heavier.</p></template>
        <template v-else>
          <p class="radar-scale"><span v-for="s in steps" :key="s.from"><i :style="{ background: s.color }"></i>{{ s.from }}</span> {{ PICTURES[picture].unit }}</p>
          <p v-if="picture === 'reflectivity'" class="hint">The stronger the echo, the more falls. This picture does not tell rain from snow.</p>
          <p v-else class="hint">{{ picture === 'rain' ? 'As if all of it were rain.' : 'As if all of it were snow.' }} “Rain or snow?” tells which it is. Between the steps, the colours blend.</p>
        </template>
        <p class="hint"><a :href="info.creditUrl" target="_blank" rel="noopener">{{ info.credit }}</a></p>
      </div>
    </template>
    <span v-else-if="on && info && !info.enabled" class="hint">{{ info.source === 'off' ? 'The radar is switched off in this workspace.' : 'This server does not use the weather radar.' }}</span>
    <span v-if="on && (problem || gap)" class="radar-problem" role="status">{{ problem || `Parts of this picture are missing: ${gap}` }}</span>
  </div>
</template>
