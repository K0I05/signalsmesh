<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type Device, type WasteArea, type WasteBin, type WasteSettings } from '../api'
import { pickStream } from '../building'
import { say } from '../dialogs'
import { PLACE_STREAMS, placeOf, type LatLon } from '../map'
import { toNumber } from '../widgets/format'
import { browserZone } from '../widgets/timerange'
import { scope } from '../workspace'
import LabelsInput from './LabelsInput.vue'
import Modal from './Modal.vue'
import WasteMap from './WasteMap.vue'

// A new area with waste bins, or the settings of one.
const props = defineProps<{ workspace: string; area?: WasteArea }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const s = props.area?.setup
type Num = number | ''
const name = ref(props.area?.name ?? '')
const start = ref<LatLon | null>(s?.start ?? null)
const form = ref({
  enabled: s?.enabled ?? true, bins: s?.bins, stream: s?.stream ?? '', reads: (s?.empty === undefined ? 'fill' : 'distance') as 'fill' | 'distance',
  empty: (s?.empty ?? '') as Num, full: (s?.full ?? '') as Num, limit: s?.limit ?? 80, ahead: s?.ahead ?? 1, tz: s?.tz ?? browserZone(),
})
const error = ref('')
const devices = ref<Device[]>([])
onMounted(async () => {
  try {
    devices.value = (await api.listDevices()).filter((d) => scope.value.has(d.ownerWorkspace))
  } catch (e) {
    error.value = (e as Error).message
  }
})
const chosen = computed(() => {
  const want = Object.entries(form.value.bins ?? {})
  return want.length ? devices.value.filter((d) => want.every(([k, v]) => d.labels?.[k] === v)) : []
})
// What the first of them sends, to choose from.
const streams = ref<string[]>([])
const value = ref<Record<string, unknown>>({})
const bins = ref<WasteBin[]>([]) // for the map
let run = 0
watch(() => chosen.value.map((d) => d.id).join(), async () => {
  const [mine, id] = [++run, chosen.value[0]?.id]
  if (!id) return void (bins.value = [])
  const [rows, places] = await Promise.all([api.latestMany({ devices: [id] }).catch(() => []), api.latestMany({ labels: form.value.bins, streams: PLACE_STREAMS }).catch(() => [])])
  if (mine !== run) return
  bins.value = places.flatMap((r) => {
    const at = placeOf(r.streams)
    return at ? [{ id: r.device.id, name: r.device.name, known: false, fill: 0, position: [at.lat, at.lon] as LatLon }] : []
  })
  value.value = Object.fromEntries(Object.entries(rows.find((r) => r.device.id === id)?.streams ?? {}).filter(([k, p]) => !k.startsWith('attr:') && toNumber(p.value) !== null).map(([k, p]) => [k, p.value]))
  streams.value = Object.keys(value.value).sort()
  if (!form.value.stream) {
    form.value.stream = pickStream(streams.value, [/fill|full/i, /level/i, /distance|range/i])
    guess()
  }
}, { immediate: true })
const guess = () => (form.value.reads = /distance|range/i.test(form.value.stream) ? 'distance' : 'fill')
// What the numbers make of the reading of the first bin, which shows a wrong one at once.
const now = computed(() => {
  const f = form.value
  const v = toNumber(value.value[f.stream])
  if (v === null || (f.reads === 'distance' && (f.empty === '' || f.full === '' || f.empty === f.full))) return null
  return Math.min(100, Math.max(0, f.reads === 'distance' ? ((Number(f.empty) - v) / (Number(f.empty) - Number(f.full))) * 100 : v))
})

const busy = ref(false)
let made = props.area?.id ?? '' // so that a second try does not add another one
async function save() {
  busy.value = true
  error.value = ''
  try {
    const f = form.value
    if (!f.bins) throw new Error('Give the labels that the sensors in the bins have, such as waste=waterfront.')
    const setup: WasteSettings = { enabled: f.enabled, bins: f.bins, stream: f.stream.trim(), limit: f.limit, ahead: f.ahead, start: start.value ?? undefined, tz: f.tz.trim(),
      ...(f.reads === 'distance' ? { empty: Number(f.empty), full: Number(f.full) } : {}) }
    if (setup.empty !== undefined && setup.empty === setup.full) throw new Error('An empty bin must read something else than a full one.')
    made ||= (await api.createAsset({ workspaceId: props.workspace, name: name.value.trim(), labels: { kind: 'waste-area' } })).id
    await api.putAttributes(made, 'server', { waste: setup })
    say(f.enabled ? 'Saved. The first look comes within a minute.' : 'Saved. These bins are not watched.')
    emit('saved', made)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="waste-bins#add-an-area" v-model:error="error" :title="area ? `${area.name}: settings` : 'Add an area'" wide @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label v-if="!area" class="full">Name <input v-model="name" required maxlength="200" placeholder="Waterfront" /></label>
      <label v-else class="check wide"><input v-model="form.enabled" type="checkbox" /> Watch these bins</label>
      <fieldset class="work-part">
        <legend>The bins</legend>
        <datalist id="waste-streams"><option v-for="x in streams" :key="x" :value="x" /></datalist>
        <label>Labels of their sensors <LabelsInput v-model="form.bins" placeholder="waste=waterfront" /></label>
        <p class="hint">{{ form.bins ? `${chosen.length} ${chosen.length === 1 ? 'device has' : 'devices have'} these labels.` : 'Give all bins that one truck empties the same label.' }}</p>
        <label>Stream <input v-model="form.stream" required list="waste-streams" placeholder="fill" @change="guess" /></label>
        <label>It reads <select v-model="form.reads"><option value="fill">how full the bin is, in %</option><option value="distance">the distance down to the waste</option></select></label>
        <template v-if="form.reads === 'distance'">
          <label>In an empty bin it reads <input v-model.number="form.empty" type="number" step="any" required placeholder="120" /></label>
          <label>In a full bin it reads <input v-model.number="form.full" type="number" step="any" required placeholder="20" /></label>
        </template>
        <p v-if="now !== null" class="hint">By these numbers {{ chosen[0]!.name }} is {{ Math.round(now) }} % full now. Is that right?</p>
      </fieldset>
      <fieldset class="work-part">
        <legend>The round</legend>
        <label>Empty a bin from (% full) <input v-model.number="form.limit" type="number" min="10" max="100" required /></label>
        <label>Also those that get there within (days) <input v-model.number="form.ahead" type="number" min="0" max="14" step="any" required /></label>
        <label>Time zone <input v-model="form.tz" required /></label>
      </fieldset>
      <div class="full">
        <div class="section-head"><span>Where the truck sets out</span><button v-if="start" type="button" class="link" @click="start = null">Remove</button></div>
        <WasteMap v-model="start" set :bins="bins" class="position-map" @error="(m) => (error = m)" />
        <p class="hint">Click on the map. The bins themselves are where their devices are: set that on the page of each device.</p>
      </div>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
