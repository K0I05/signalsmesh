<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type Device, type Flood, type FloodSettings } from '../api'
import { pickStream } from '../building'
import { say } from '../dialogs'
import { metres } from '../flood'
import type { LatLon } from '../map'
import { toNumber } from '../widgets/format'
import { scope } from '../workspace'
import FloodMap from './FloodMap.vue'
import Modal from './Modal.vue'

// A new place to watch for high water, or the settings of one.
const props = defineProps<{ workspace: string; place?: Flood; others?: Flood[] }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const s = props.place?.setup
type Num = number | ''
const name = ref(props.place?.name ?? '')
const at = ref<LatLon | null>(props.place?.position ?? null)
const form = ref({
  enabled: s?.enabled ?? true, device: s?.device ?? '', stream: s?.stream ?? '', reads: s?.reads ?? ('level' as 'level' | 'distance'), unit: s?.unit ?? 'm', zero: (s?.zero ?? '') as Num,
  road: (s?.road ?? '') as Num, watch: (s?.watch ?? '') as Num, lead: s?.lead ?? 30,
  gauge: s?.rain?.device ?? '', rain: s?.rain?.stream ?? '', counts: s?.rain?.counts ?? ('rate' as 'rate' | 'amount' | 'counter'),
})
const UNITS: Record<string, number> = { m: 1, cm: 0.01, mm: 0.001, ft: 0.3048, in: 0.0254 }

const error = ref('')
const devices = ref<Device[]>([])
onMounted(async () => {
  try {
    devices.value = (await api.listDevices()).filter((d) => scope.value.has(d.ownerWorkspace)).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
  } catch (e) {
    error.value = (e as Error).message
  }
})

// The streams that a device has, to choose from, and what it says now.
const latest = ref<Record<string, Record<string, unknown>>>({})
watch(() => [form.value.device, form.value.gauge].join(), async () => {
  const missing = [...new Set([form.value.device, form.value.gauge])].filter((id) => id && !latest.value[id])
  if (missing.length) {
    const rows = await api.latestMany({ devices: missing }).catch(() => [])
    const got = { ...latest.value }
    for (const id of missing) got[id] = Object.fromEntries(Object.entries(rows.find((r) => r.device.id === id)?.streams ?? {}).filter(([k, p]) => !k.startsWith('attr:') && toNumber(p.value) !== null).map(([k, p]) => [k, p.value]))
    latest.value = got
  }
  const f = form.value
  if (f.device && !f.stream) {
    f.stream = pickStream(streams(f.device), [/^(water_?)?level/i, /level|stage|depth|height/i, /distance|range/i])
    guess()
  }
  if (f.gauge && !f.rain) {
    f.rain = pickStream(streams(f.gauge), [/rate|intensity/i, /rain|precip/i])
    if (f.rain) f.counts = /rate|intensity/i.test(f.rain) ? 'rate' : /total|counter/i.test(f.rain) ? 'counter' : 'amount'
  }
}, { immediate: true })
const streams = (id: string) => Object.keys(latest.value[id] ?? {}).sort()
function guess() {
  const f = form.value
  f.reads = /distance|range/i.test(f.stream) ? 'distance' : 'level'
  f.unit = /_(cm|mm|ft|in)$/i.exec(f.stream)?.[1]?.toLowerCase() ?? f.unit
}
// The height that the sensor reads now, which shows a wrong unit at once.
const now = computed(() => {
  const f = form.value
  const v = toNumber(latest.value[f.device]?.[f.stream])
  if (v === null || f.reads === 'distance' && f.zero === '') return null
  const m = v * UNITS[f.unit]!
  return f.reads === 'distance' ? Number(f.zero) - m : Number(f.zero || 0) + m
})

const busy = ref(false)
let made = props.place?.id ?? '' // so that a second try does not add another one
const num = (v: Num) => (v === '' ? undefined : v)
async function save() {
  busy.value = true
  error.value = ''
  try {
    const f = form.value
    const setup: FloodSettings = {
      enabled: f.enabled, device: f.device, stream: f.stream.trim(), reads: f.reads, unit: f.unit, zero: num(f.zero), road: Number(f.road), watch: num(f.watch), lead: f.lead,
      rain: f.gauge ? { device: f.gauge, stream: f.rain.trim(), counts: f.counts } : undefined,
    }
    if (setup.watch !== undefined && setup.watch >= setup.road) throw new Error('High water must be lower than the road.')
    if (f.reads === 'distance' && Number(f.zero) <= setup.road) throw new Error('A sensor that looks down hangs above the road, so its height must be more than that of the road.')
    made ||= (await api.createAsset({ workspaceId: props.workspace, name: name.value.trim(), labels: { kind: 'flood-point' } })).id
    await api.putAttributes(made, 'server', { flood: setup, ...(at.value ? { latitude: at.value[0], longitude: at.value[1] } : {}) })
    say(f.enabled ? 'Saved. The first look comes within a minute.' : 'Saved. This place is not watched.')
    emit('saved', made)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="floods#add-a-place" v-model:error="error" :title="place ? `${place.name}: settings` : 'Add a place'" wide @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label v-if="!place" class="full">Name <input v-model="name" required maxlength="200" placeholder="Mill Brook culvert" /></label>
      <label v-else class="check wide"><input v-model="form.enabled" type="checkbox" /> Watch the water here</label>
      <fieldset class="work-part">
        <legend>What measures the water</legend>
        <datalist v-for="id in [form.device, form.gauge].filter((x, i, l) => x && l.indexOf(x) === i)" :id="`flood-streams-${id}`" :key="id"><option v-for="x in streams(id)" :key="x" :value="x" /></datalist>
        <label>Sensor <select v-model="form.device" required @change="form.stream = ''"><option value="" disabled>Choose</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
        <label>Stream <input v-model="form.stream" required :list="`flood-streams-${form.device}`" @change="guess" /></label>
        <label>It reads <select v-model="form.reads"><option value="level">the height of the water</option><option value="distance">the distance down to the water</option></select></label>
        <label>in <select v-model="form.unit"><option v-for="(_, u) in UNITS" :key="u">{{ u }}</option></select></label>
      </fieldset>
      <fieldset class="work-part">
        <legend>Heights, in metres</legend>
        <label>{{ form.reads === 'distance' ? 'The sensor hangs at' : 'The sensor counts from' }} <input v-model.number="form.zero" type="number" step="any" :required="form.reads === 'distance'" :placeholder="form.reads === 'distance' ? '4.0' : '0'" /></label>
        <label>Water reaches the road at <input v-model.number="form.road" type="number" step="any" required placeholder="2.0" /></label>
        <label>High water from <input v-model.number="form.watch" type="number" step="any" :placeholder="form.road === '' ? '0.5 m below the road' : (Number(form.road) - 0.5).toFixed(2)" /></label>
        <label>Warn before it reaches the road (minutes) <input v-model.number="form.lead" type="number" min="5" max="360" required /></label>
        <p class="hint">Measure them all from one mark, such as the bed of the stream. For the road, take its lowest spot.<template v-if="now !== null"> By these numbers the water stands at {{ now.toFixed(2) }} m now{{ form.road === '' ? '' : now < Number(form.road) ? `, ${metres(Number(form.road) - now)} below the road` : ', which is on the road' }}. Is that right?</template></p>
      </fieldset>
      <fieldset class="work-part">
        <legend>Rain</legend>
        <label>Rain gauge <select v-model="form.gauge" @change="form.rain = ''"><option value="">None</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
        <template v-if="form.gauge">
          <label>Stream <input v-model="form.rain" required :list="`flood-streams-${form.gauge}`" /></label>
          <label>It counts <select v-model="form.counts"><option value="rate">how fast it falls, mm/h</option><option value="amount">mm since the last reading</option><option value="counter">mm in all, going up</option></select></label>
        </template>
      </fieldset>
      <div class="full">
        <div class="section-head"><span>Where it is</span><button v-if="at && !place" type="button" class="link" @click="at = null">Remove</button></div>
        <FloodMap v-model="at" set class="position-map" :places="others" @error="(m) => (error = m)" />
        <p class="hint">Click on the map.</p>
      </div>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
