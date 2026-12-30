<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type Crop, type Device, type Field, type FieldSettings } from '../api'
import { say } from '../dialogs'
import { deg, localDay, METHOD, WEATHER } from '../farm'
import { AREA, PLACE_STREAMS, placeOf, type LatLon } from '../map'
import { browserZone } from '../widgets/timerange'
import { scope } from '../workspace'
import FieldMap from './FieldMap.vue'
import Modal from './Modal.vue'

// A new field, or the settings of one.
const props = defineProps<{ workspace: string; field?: Field; crops: Crop[]; others?: Field[] }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const s = props.field?.setup
const name = ref(props.field?.name ?? '')
const area = ref<LatLon[]>(props.field?.area ?? [])
type Num = number | ''
const form = ref({
  enabled: s?.enabled ?? true, crop: s?.crop ?? 'apple', cropName: s?.cropName ?? '', stage: s?.stage ?? '', own: s?.some !== undefined,
  some: (s?.some ?? '') as Num, most: (s?.most ?? '') as Num, station: s?.station ?? '', stream: s?.stream ?? '', low: s?.low ?? 0, weather: s?.weather ?? '',
  tz: s?.tz ?? browserZone(), since: s?.since ?? '', method: s?.method ?? '', base: (s?.base ?? '') as Num, cap: (s?.cap ?? '') as Num,
})
const crop = computed(() => props.crops.find((c) => c.id === form.value.crop))
const groups = computed(() => [...new Set(props.crops.map((c) => c.group))].map((g) => ({ g, crops: props.crops.filter((c) => c.group === g) })))
const stage = computed(() => crop.value?.stages.find((x) => x.id === form.value.stage))
watch(() => form.value.crop, () => {
  form.value.stage = crop.value?.stages[0]?.id ?? ''
  form.value.own = !crop.value
  Object.assign(form.value, { method: '', base: '', cap: '' }) // what is usual for the new one
})
if (crop.value && !form.value.stage) form.value.stage = crop.value.stages[0]?.id ?? ''

const error = ref('')
const devices = ref<Device[]>([])
const near = ref<{ name: string; at: LatLon }[]>([])
onMounted(async () => {
  try {
    devices.value = (await api.listDevices()).filter((d) => scope.value.has(d.ownerWorkspace)).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
  } catch (e) {
    error.value = (e as Error).message
  }
})
// The map shows where the station is.
watch(() => [form.value.station, devices.value.length], async () => {
  const id = form.value.station
  const rows = id ? await api.latestMany({ devices: [id], streams: PLACE_STREAMS }).catch(() => []) : []
  near.value = rows.flatMap((r) => {
    const at = placeOf(r.streams)
    return at ? [{ name: r.device.name, at: [at.lat, at.lon] as LatLon }] : []
  })
}, { immediate: true })

const busy = ref(false)
let made = props.field?.id ?? '' // so that a second try does not add another one
const num = (v: Num) => (v === '' ? undefined : v)
async function save() {
  busy.value = true
  error.value = ''
  try {
    const f = form.value
    if (area.value.length && area.value.length < 3) throw new Error('The field needs three corners or more on the map.')
    if (!area.value.length && !near.value.length) throw new Error('Draw the field on the map: click around it.')
    made ||= (await api.createAsset({ workspaceId: props.workspace, name: name.value.trim(), labels: { kind: 'field' } })).id
    const setup: FieldSettings = {
      enabled: f.enabled, crop: f.crop, cropName: f.crop === 'other' ? f.cropName.trim() || undefined : undefined, stage: crop.value ? f.stage || undefined : undefined,
      stageOn: f.stage && f.stage === s?.stage ? s.stageOn : localDay(), some: f.own ? num(f.some) : undefined, most: f.own ? num(f.most) : undefined,
      station: f.station || undefined, stream: f.stream.trim() || undefined, low: f.low || undefined, weather: f.weather || undefined, tz: f.tz, since: f.since || undefined,
      method: f.method || undefined, base: num(f.base), cap: num(f.cap), water: f.crop === s?.crop ? s?.water : s?.water && { ...s.water, kc: undefined, root: undefined, share: undefined, days: undefined, enabled: s.water.enabled && !!crop.value },
    }
    await api.putAttributes(made, 'server', { field: setup, ...(area.value.length ? { [AREA]: area.value } : {}) })
    say(f.enabled ? 'Saved. The outlook comes within a few minutes.' : 'Saved. This field is not watched.')
    emit('saved', made)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const limit = (v?: number) => (v === undefined ? 'not known' : deg(v))
</script>

<template>
  <Modal help="fields-and-frost#add-a-field" v-model:error="error" :title="field ? `${field.name}: settings` : 'Add a field'" wide @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label v-if="!field" class="full">Name <input v-model="name" required maxlength="200" placeholder="North block" /></label>
      <label v-else class="check wide"><input v-model="form.enabled" type="checkbox" /> Look after this field: its frost, its warmth and its water</label>
      <div class="full">
        <div class="section-head"><span>Where it is</span>
          <span class="position-undo"><button type="button" class="link" :disabled="!area.length" @click="area = area.slice(0, -1)">Remove last corner</button> <button type="button" class="link" :disabled="!area.length" @click="area = []">Start over</button></span></div>
        <FieldMap v-model="area" class="position-map" :fields="others" :near="near" @error="(m) => (error = m)" />
        <p class="hint">Click around the field to add corners, and drag a corner to move it.</p>
      </div>
      <label>Crop
        <select v-model="form.crop"><optgroup v-for="x in groups" :key="x.g" :label="x.g"><option v-for="c in x.crops" :key="c.id" :value="c.id">{{ c.name }}</option></optgroup><option value="other">Another crop, with my own limits</option></select>
      </label>
      <label v-if="crop?.stages.length">Growth stage <select v-model="form.stage"><option v-for="x in crop.stages" :key="x.id" :value="x.id">{{ x.name }}</option></select></label>
      <label v-else-if="!crop">Its name <input v-model="form.cropName" maxlength="100" placeholder="Haskap" /></label>
      <p v-if="crop && !form.own" class="hint full">{{ !crop.stages.length ? '' : stage?.some === undefined ? 'This stage needs no frost watch.' : `The first damage comes at ${limit(stage.some)}, heavy damage at ${limit(stage.most)}.` }} {{ crop.note }} From <a :href="crop.url" target="_blank" rel="noopener">{{ crop.source }}</a>.</p>
      <label v-if="crop" class="check wide"><input v-model="form.own" type="checkbox" /> Use my own limits</label>
      <template v-if="form.own">
        <label>First damage at (°C) <input v-model.number="form.some" type="number" min="-40" max="10" step="any" :required="!!crop" /></label>
        <label>Heavy damage at (°C) <input v-model.number="form.most" type="number" min="-40" max="10" step="any" placeholder="not known" /></label>
      </template>
      <fieldset class="work-part">
        <legend>What measures there</legend>
        <label>Weather station <select v-model="form.station"><option value="">None, the forecast alone</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
        <label>Low spots get colder by (°C) <input v-model.number="form.low" type="number" min="0" max="8" step="any" /></label>
        <p class="hint">On a clear night without wind, cold air collects in low ground. Put a thermometer there for a night or two and compare it with the station. Clouds and wind make the difference smaller by themselves.</p>
      </fieldset>
      <fieldset class="work-part">
        <legend>Warmth since a day</legend>
        <label>Count from <input v-model="form.since" type="date" /></label>
        <label>How <select v-model="form.method"><option value="">Usual for this crop</option><option v-for="(t, k) in METHOD" :key="k" :value="k">{{ t }}</option></select></label>
        <template v-if="form.method !== 'chu'">
          <label>Base (°C) <input v-model.number="form.base" type="number" min="-10" max="25" step="any" :placeholder="String(crop?.base ?? 5)" /></label>
          <label>Cap (°C) <input v-model.number="form.cap" type="number" min="15" max="45" step="any" :placeholder="form.base === '' && crop?.cap ? String(crop.cap) : 'none'" /></label>
        </template>
      </fieldset>
      <label>Weather forecast from <select v-model="form.weather"><option value="">Choose for me</option><option v-for="(t, k) in WEATHER" :key="k" :value="k">{{ t }}</option></select></label>
      <label>Time zone <input v-model="form.tz" required /></label>
      <label v-if="form.station" class="full">Stream with the air temperature <input v-model="form.stream" placeholder="found by its name: temperature, drybulb, dry_bulb or air_temperature" /></label>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
