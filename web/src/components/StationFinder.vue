<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import type * as Leaflet from 'leaflet'
import { api, parseLabels, type FeedSource, type FeedStation } from '../api'
import { say } from '../dialogs'
import { startMap } from '../map'
import { hasRole, nameOf, tree } from '../workspace'
import Modal from './Modal.vue'

// Finds public weather, road, air and water stations on a map, and adds them as
// devices that the server keeps reading.
const props = defineProps<{ workspace: string }>()
const emit = defineEmits<{ close: []; added: [] }>()

const MOST = 200 // stations at once, as the server allows
const WIDEST = 12 // degrees of an area, as the server allows
const KIND: Record<string, string> = { 'weather-station': 'Weather', 'road-weather': 'Road weather', 'tide-gauge': 'Tide gauge', 'met-ocean': 'Buoy or coast', 'air-quality': 'Air quality', 'water-quality': 'Water quality', 'river-gauge': 'River level' }

const error = ref('')
const sources = ref<FeedSource[]>()
const from = ref('')
const source = computed(() => sources.value?.find((s) => s.id === from.value))
const ws = ref(props.workspace)
const editable = computed(() => tree.value.filter((t) => hasRole(t.ws.id, 'editor')))
const labels = ref('')
const stations = ref<FeedStation[]>()
const more = ref(false)
const word = ref('')
const shown = computed(() => {
  const w = word.value.trim().toLowerCase()
  return (stations.value ?? []).filter((s) => !w || `${s.name} ${s.id} ${s.owner ?? ''} ${KIND[s.kind] ?? ''}`.toLowerCase().includes(w))
})
const picked = ref<string[]>([])
const all = computed({
  get: () => shown.value.length > 0 && shown.value.every((s) => picked.value.includes(s.id)),
  set: (on: boolean) => {
    const ids = shown.value.map((s) => s.id)
    picked.value = on ? [...new Set([...picked.value, ...ids])] : picked.value.filter((id) => !ids.includes(id))
  },
})
const busy = ref<'' | 'find' | 'add'>('')
const wide = ref(true) // too much of the map to look for stations
let area = ''

const el = ref<HTMLElement | null>(null)
let lib: typeof Leaflet | null = null
let map: Leaflet.Map | null = null
let layer: Leaflet.LayerGroup | null = null
let alive = true

const visible = () => {
  const b = map!.getBounds()
  return [Math.max(b.getSouth(), -90), Math.max(b.getWest(), -180), Math.min(b.getNorth(), 90), Math.min(b.getEast(), 180)]
}
function moved() {
  const [s, w, n, e] = visible()
  wide.value = n - s > WIDEST || e - w > WIDEST
}

function draw() {
  if (!lib || !layer) return
  layer.clearLayers()
  for (const s of shown.value) {
    const on = picked.value.includes(s.id)
    const m = lib.circleMarker([s.lat, s.lon], { radius: on ? 9 : 7, weight: 2, className: `station-dot${on ? ' on' : ''}` }).addTo(layer)
    const tip = document.createElement('span')
    tip.textContent = s.name // never HTML: names come from others
    m.bindTooltip(tip)
    m.on('click', () => toggle(s.id))
  }
}
const toggle = (id: string) => (picked.value = picked.value.includes(id) ? picked.value.filter((x) => x !== id) : [...picked.value, id])
watch([shown, picked], draw)
watch(from, () => {
  stations.value = undefined
  picked.value = []
  more.value = false
})

async function find() {
  if (!map || busy.value) return
  busy.value = 'find'
  error.value = ''
  const id = from.value
  const here = visible().map((x) => x.toFixed(4)).join(',')
  try {
    const out = await api.feedStations(id, here)
    if (!alive || id !== from.value) return
    area = here
    stations.value = out.items
    more.value = out.more
    picked.value = []
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = ''
  }
}

async function add() {
  busy.value = 'add'
  error.value = ''
  try {
    const out = await api.addFeedStations(ws.value, from.value, { area, stations: picked.value, labels: parseLabels(labels.value) })
    const had = out.had ? ` ${out.had} ${out.had === 1 ? 'was' : 'were'} there already.` : ''
    say(`${out.items.length} station${out.items.length === 1 ? '' : 's'} added to ${nameOf(ws.value)}.${had} Readings come within a minute.`)
    emit('added')
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
  }
  busy.value = ''
}

onMounted(async () => {
  try {
    sources.value = await api.feedSources()
    from.value = sources.value[0]?.id ?? ''
  } catch (e) {
    error.value = (e as Error).message
  }
  if (!sources.value?.length) return
  const started = await startMap(() => el.value, api.mapSettings())
  if (!started || !alive) return
  ;({ lib, map } = started)
  layer = lib.layerGroup().addTo(map)
  // Where the devices of this workspace are, or else North America.
  const mine = props.workspace ? await api.overview(props.workspace).catch(() => null) : null
  if (!alive || !map) return
  const b = mine?.totals.bounds
  if (b) map.fitBounds([[b[0], b[1]], [b[2], b[3]]], { maxZoom: 8, padding: [40, 40], animate: false })
  else map.setView([47, -90], 3.5, { animate: false })
  map.on('moveend', moved)
  moved()
})
onUnmounted(() => {
  alive = false
  map?.remove()
})
</script>

<template>
  <Modal help="public-stations#add-some" title="Add public stations" wide v-model:error="error" @close="emit('close')">
    <p v-if="sources && !sources.length" class="hint">Public stations are switched off on this server.</p>
    <template v-else>
      <div class="form">
        <label class="wide">
          From
          <select v-model="from"><option v-for="s in sources" :key="s.id" :value="s.id">{{ s.name }}</option></select>
        </label>
        <p v-if="source" class="hint full">{{ source.about }} Read every {{ Math.round(source.every / 60) }} minutes.</p>
      </div>
      <div class="station-map">
        <div ref="el" class="position-map"></div>
        <button type="button" :disabled="wide || !!busy || !from" @click="find">{{ busy === 'find' ? 'Looking…' : wide ? 'Zoom in to find stations' : 'Find stations here' }}</button>
      </div>
      <template v-if="stations">
        <p v-if="!stations.length" class="hint">No stations in this part of the map.</p>
        <template v-else>
          <input v-model="word" type="search" placeholder="Search in these stations" aria-label="Search in these stations" />
          <p v-if="more" class="hint">There are more than {{ stations.length }}. Zoom in to see the others.</p>
          <div class="station-list">
            <table>
              <thead>
                <tr><th class="tick"><input v-model="all" type="checkbox" aria-label="Select all in the list" /></th><th>Name</th><th>Kind</th><th class="opt">Run by</th></tr>
              </thead>
              <tbody>
                <tr v-for="s in shown" :key="s.id" class="clickable" @click="toggle(s.id)">
                  <td class="tick" @click.stop><input v-model="picked" type="checkbox" :value="s.id" :aria-label="'Select ' + s.name" /></td>
                  <td>{{ s.name }}</td>
                  <td>{{ KIND[s.kind] ?? s.kind }}</td>
                  <td class="opt">{{ s.owner }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="form">
            <label class="wide">
              Workspace
              <select v-model="ws"><option v-for="t in editable" :key="t.ws.id" :value="t.ws.id">{{ '\u00a0\u00a0\u00a0'.repeat(t.depth) }}{{ t.ws.name }}</option></select>
            </label>
            <label class="wide">More labels <input v-model="labels" placeholder="region=north" /></label>
            <p class="hint full">They get the label <code>kind</code>, so rules and dashboards for your own stations of that kind cover them too. Write <code>kind=public-weather</code> above to keep them apart.</p>
          </div>
        </template>
      </template>
      <div class="modal-foot">
        <span v-if="picked.length > MOST" class="hint">At most {{ MOST }} at a time.</span>
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="button" :disabled="!picked.length || picked.length > MOST || !!busy || !ws" @click="add">{{ busy === 'add' ? 'Adding…' : picked.length === 1 ? 'Add 1 station' : `Add ${picked.length || ''} stations` }}</button>
      </div>
    </template>
  </Modal>
</template>
