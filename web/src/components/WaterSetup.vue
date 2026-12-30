<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type Crop, type Device, type Field, type Soil, type WaterSettings } from '../api'
import { say } from '../dialogs'
import { localDay } from '../farm'
import { scope } from '../workspace'
import Modal from './Modal.vue'

// What the server needs to count the water in the soil of a field, and to
// water it.
const props = defineProps<{ field: Field; crops: Crop[] }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const s: Partial<WaterSettings> = props.field.setup?.water ?? {}
const crop = props.crops.find((c) => c.id === props.field.setup?.crop)?.water
type Num = number | ''
const n = (v?: number): Num => v ?? ''
const f = ref({
  enabled: s.enabled ?? true, start: s.start ?? '', full: s.full ?? '', short: n(s.short), soil: s.soil ?? 'loam', holds: n(s.holds), fullAt: n(s.fullAt),
  own: !crop || !!(s.kc || s.root || s.share || s.days), kc: [...(s.kc ?? crop?.kc ?? ['', '', ''])] as Num[], root: n(s.root ?? crop?.root), share: n(s.share !== undefined ? Math.round(s.share * 100) : crop && Math.round(crop.share * 100)), days: [...(s.days ?? crop?.days ?? ['', '', '', ''])] as Num[],
  height: n(s.height || undefined), windAt: n(s.windAt), rain: s.rain ?? '', rainKind: s.rainKind ?? '', sun: s.sun ?? '',
  probe: s.probe ?? '', probeStream: s.probeStream ?? '', way: '', rate: n(s.rate), use: n(s.use ?? 75), most: n(s.most ?? 720), valve: s.valve ?? '', order: s.order ?? 'water', param: s.param ?? 'seconds', unit: s.unit ?? 's',
  pump: s.pump ?? '', meter: s.meter ?? '', counts: s.counts ?? '', in: s.in ?? 'm3',
})
// How much gets to the roots, by the way it is given.
const WAYS: Record<string, [string, number]> = { sprinkler: ['Sprinklers', 75], drip: ['Drip lines', 90], furrow: ['Furrows or flooding', 60] }
f.value.way = Object.entries(WAYS).find(([, v]) => v[1] === f.value.use)?.[0] ?? ''
watch(() => f.value.way, (w) => w && (f.value.use = WAYS[w]![1]))

const error = ref('')
const soils = ref<Soil[]>([])
const devices = ref<Device[]>([])
const streams = ref<Record<string, string[]>>({})
onMounted(async () => {
  try {
    const [a, b] = await Promise.all([api.soils(), api.listDevices()])
    soils.value = a
    devices.value = b.filter((d) => scope.value.has(d.ownerWorkspace)).sort((x, y) => x.name.localeCompare(y.name, undefined, { numeric: true }))
  } catch (e) {
    error.value = (e as Error).message
  }
})
// The number streams of a device, to choose from.
async function look(id: string) {
  if (!id || streams.value[id]) return
  const rows = await api.latestMany({ devices: [id] }).catch(() => [])
  streams.value[id] = Object.entries(rows[0]?.streams ?? {}).filter(([, p]) => typeof p.value === 'number').map(([k]) => k).sort()
}
watch(() => [f.value.probe, f.value.meter, props.field.setup?.station ?? ''], (l) => l.forEach(look), { immediate: true })
const soil = computed(() => soils.value.find((x) => x.id === f.value.soil))
const station = props.field.setup?.station ?? ''

const busy = ref(false)
const num = (v: Num) => (v === '' ? undefined : v)
async function save() {
  busy.value = true
  error.value = ''
  try {
    const x = f.value
    const water: WaterSettings = {
      enabled: x.enabled, start: x.start, full: x.full || undefined, short: num(x.short), soil: x.soil, holds: num(x.holds), fullAt: num(x.fullAt),
      ...(x.own ? { kc: x.kc.map(Number) as WaterSettings['kc'], root: num(x.root), share: x.share === '' ? undefined : x.share / 100, days: x.days.map(Number) as WaterSettings['days'] } : {}),
      height: num(x.height), windAt: num(x.windAt), rain: x.rain || undefined, rainKind: x.rainKind || undefined, sun: x.sun || undefined, probe: x.probe || undefined, probeStream: x.probe ? x.probeStream : undefined,
      rate: num(x.rate), use: num(x.use), most: num(x.most), valve: x.valve || undefined, order: x.order.trim(), param: x.param.trim(), unit: x.unit, pump: x.pump.trim() || undefined, meter: x.meter || undefined, counts: x.meter ? x.counts : undefined, in: x.in,
    }
    await api.putAttributes(props.field.id, 'server', { field: { ...props.field.setup!, water } })
    say(x.enabled ? 'Saved. The count follows within a few minutes.' : 'Saved. The water of this field is not counted.')
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal v-model:error="error" help="irrigation#set-up-a-field" :title="`${field.name}: water`" wide @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label class="check wide"><input v-model="f.enabled" type="checkbox" /> Count the water in the soil of this field</label>
      <label>{{ crop?.lives ? 'Growth began on' : 'Planted on' }} <input v-model="f.start" type="date" :required="f.enabled" /></label>
      <label>Soil <select v-model="f.soil"><option v-for="x in soils" :key="x.id" :value="x.id">{{ x.name }}</option></select></label>
      <p v-if="soil" class="hint full">{{ soil.name }} holds about {{ soil.holds }} mm of water that plants can use in each metre of depth. {{ crop ? `Roots of this crop reach about ${crop.root} m deep.` : '' }} The count begins with soil that is full, as after a wet spring.</p>
      <fieldset class="work-part water-part">
        <legend>Where the count begins, if the soil was not full then</legend>
        <label>In the morning of <input v-model="f.full" type="date" :max="localDay()" /></label>
        <label>were missing (mm) <input v-model.number="f.short" type="number" min="0" max="500" step="any" placeholder="0" /></label>
      </fieldset>
      <fieldset class="work-part water-part">
        <legend>How the field gets water</legend>
        <label>With <select v-model="f.way"><option v-for="(w, k) in WAYS" :key="k" :value="k">{{ w[0] }}</option><option value="">Other</option></select></label>
        <label>Gets to the roots (%) <input v-model.number="f.use" type="number" min="20" max="100" step="any" required /></label>
        <label>Gives (mm/h) <input v-model.number="f.rate" type="number" min="0.1" max="100" step="any" :required="!!f.valve" /></label>
        <p class="hint">Put a few cups in the field for an hour and measure how high the water stands in them. That is mm/h.</p>
        <label>Valve <select v-model="f.valve"><option value="">None, I water by hand</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
        <template v-if="f.valve">
          <label>Longest watering (minutes) <input v-model.number="f.most" type="number" min="1" max="1440" step="1" required /></label>
          <label>Pump it shares <input v-model="f.pump" maxlength="200" placeholder="North pump" /></label>
          <label>Water meter <select v-model="f.meter"><option value="">None</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
          <template v-if="f.meter">
            <label>Its counter <input v-model="f.counts" list="water-counts" required placeholder="water_total" /></label><datalist id="water-counts"><option v-for="x in streams[f.meter]" :key="x" :value="x" /></datalist>
            <label>in <select v-model="f.in"><option value="m3">m³</option><option value="L">litres</option><option value="gal">US gallons</option></select></label>
          </template>
          <p class="hint">Fields with the same pump name are watered one after another. The server only sends orders that a person made.</p>
        </template>
      </fieldset>
      <fieldset class="work-part water-part">
        <legend>A probe in the soil, to compare with</legend>
        <label>Probe <select v-model="f.probe"><option value="">None</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
        <template v-if="f.probe"><label>Its water content, % of volume <input v-model="f.probeStream" list="water-probe" required placeholder="soil_moisture" /></label><datalist id="water-probe"><option v-for="x in streams[f.probe]" :key="x" :value="x" /></datalist></template>
      </fieldset>
      <details class="full" :open="!crop"><summary>Crop, soil and station in detail</summary>
        <div class="form">
          <label v-if="crop" class="check wide"><input v-model="f.own" type="checkbox" /> Use my own values for the crop</label>
          <template v-if="f.own">
            <label v-for="(t, i) in ['Uses when young', 'in full growth', 'at the end']" :key="t">{{ t }} (× lawn) <input v-model.number="f.kc[i]" type="number" min="0.05" max="1.5" step="any" required /></label>
            <label v-for="(t, i) in ['Days young', 'growing', 'in full growth', 'ripening']" :key="t">{{ t }} <input v-model.number="f.days[i]" type="number" min="0" max="366" step="1" required /></label>
            <label>Roots reach (m) <input v-model.number="f.root" type="number" min="0.1" max="3" step="any" required /></label>
            <label>May use of the water (%) <input v-model.number="f.share" type="number" min="10" max="80" step="any" required /></label>
          </template>
          <label>Soil holds (mm per m) <input v-model.number="f.holds" type="number" min="20" max="400" step="any" :placeholder="String(soil?.holds ?? '')" /></label>
          <label>Full at (% of volume) <input v-model.number="f.fullAt" type="number" min="5" max="80" step="any" :placeholder="String(soil?.full ?? '')" /></label>
          <label>Height above the sea (m) <input v-model.number="f.height" type="number" min="-450" max="5000" step="any" placeholder="0" /></label>
          <template v-if="station">
            <label>Wind is measured at (m) <input v-model.number="f.windAt" type="number" min="0.5" max="100" step="any" placeholder="2" /></label>
            <label>Rain gauge stream <input v-model="f.rain" list="water-station" placeholder="found by its name" /></label><datalist id="water-station"><option v-for="x in streams[station]" :key="x" :value="x" /></datalist>
            <label>It sends <select v-model="f.rainKind"><option value="">Found by its name</option><option value="amount">mm since the reading before</option><option value="total">a counter that goes up</option><option value="hour">mm in the last hour</option><option value="rate">mm/h</option></select></label>
            <label>Sunlight stream (W/m²) <input v-model="f.sun" list="water-station" placeholder="found by its name" /></label>
          </template>
          <template v-if="f.valve">
            <label>Command of the valve <input v-model="f.order" required maxlength="64" /></label>
            <label>What it calls the time <input v-model="f.param" required maxlength="64" /></label>
            <label>in <select v-model="f.unit"><option value="s">seconds</option><option value="min">minutes</option></select></label>
          </template>
        </div>
      </details>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
