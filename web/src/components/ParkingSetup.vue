<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type Device, type Parking, type ParkingSettings } from '../api'
import { DAYS, pickStream } from '../building'
import { say } from '../dialogs'
import type { LatLon } from '../map'
import { COUNTS } from '../parking'
import { toNumber } from '../widgets/format'
import { browserZone } from '../widgets/timerange'
import { scope } from '../workspace'
import LabelsInput from './LabelsInput.vue'
import Modal from './Modal.vue'
import ParkingMap from './ParkingMap.vue'

// A new street or lot to park, or the settings of one.
const props = defineProps<{ workspace: string; place?: Parking; others?: Parking[] }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const s = props.place?.setup
type Num = number | ''
const name = ref(props.place?.name ?? '')
const at = ref<LatLon | null>(props.place?.position ?? null)
const form = ref({
  enabled: s?.enabled ?? true, spaces: (s?.spaces ?? '') as Num, counts: s?.counts ?? ('spaces' as ParkingSettings['counts']),
  sensors: s?.sensors, device: s?.device ?? '', stream: s?.stream ?? (s ? '' : 'occupied'),
  gates: (s?.gates ?? [{ device: '', stream: '', out: false }, { device: '', stream: '', out: true }]).map((g) => ({ device: g.device, stream: g.stream, out: !!g.out })),
  counted: '' as Num, almost: s?.almost ?? 85, full: s?.full ?? 95,
  limited: !!s?.limit, limit: s?.limit ?? 120, from: s?.from ?? '08:00', to: s?.to ?? '18:00', days: s?.days?.length ? [...s.days] : [1, 2, 3, 4, 5, 6, 7], tz: s?.tz ?? browserZone(),
})
const counted = computed(() => form.value.counts === 'gates' && s?.counts === 'gates' ? s.counted : undefined)

const error = ref('')
const devices = ref<Device[]>([])
onMounted(async () => {
  try {
    devices.value = (await api.listDevices()).filter((d) => scope.value.has(d.ownerWorkspace)).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
  } catch (e) {
    error.value = (e as Error).message
  }
})
// Which sensors the labels mean.
const chosen = computed(() => {
  const want = Object.entries(form.value.sensors ?? {})
  return want.length ? devices.value.filter((d) => want.every(([k, v]) => d.labels?.[k] === v)) : []
})

const streams = ref<Record<string, string[]>>({})
const used = computed(() => (form.value.counts === 'spaces' ? [chosen.value[0]?.id ?? ''] : form.value.counts === 'gates' ? form.value.gates.map((g) => g.device) : [form.value.device]).filter((x, i, l) => x && l.indexOf(x) === i))
watch(() => [...used.value, '', ...form.value.gates.map((g) => g.device)].join(), async () => {
  const missing = used.value.filter((id) => !streams.value[id])
  if (missing.length) {
    const rows = await api.latestMany({ devices: missing }).catch(() => [])
    const got = { ...streams.value }
    for (const id of missing) got[id] = Object.entries(rows.find((r) => r.device.id === id)?.streams ?? {}).filter(([k, p]) => !k.startsWith('attr:') && (form.value.counts === 'spaces' || toNumber(p.value) !== null)).map(([k]) => k).sort()
    streams.value = got
  }
  const f = form.value
  for (const g of f.gates) if (g.device && !g.stream) g.stream = pickStream(streams.value[g.device] ?? [], g.out ? [/(^|_)(out|exit|left)/i] : [/(^|_)(in|entry|entered|came)(_|$)/i])
  if (f.device && !f.stream) f.stream = pickStream(streams.value[f.device] ?? [], f.counts === 'free' ? [/free|available|vacant/i] : [/taken|occupied|cars|count/i])
}, { immediate: true })
function counts() {
  form.value.stream = form.value.counts === 'spaces' ? 'occupied' : ''
}
function day(d: number, on: boolean) {
  form.value.days = on ? [...form.value.days, d].sort() : form.value.days.filter((x) => x !== d)
}

const busy = ref(false)
let made = props.place?.id ?? '' // so that a second try does not add another one
async function save() {
  busy.value = true
  error.value = ''
  try {
    const f = form.value
    const setup: ParkingSettings = { enabled: f.enabled, spaces: Number(f.spaces), counts: f.counts, almost: f.almost, full: f.full, tz: f.tz.trim() }
    if (setup.almost! >= setup.full!) throw new Error('Almost full must be less than full.')
    if (f.counts === 'spaces') {
      if (!f.sensors) throw new Error('Give the labels that the sensors in the spaces have, such as parking=church-street.')
      Object.assign(setup, { sensors: f.sensors, stream: f.stream.trim() })
      if (f.limited) {
        if (!f.days.length) throw new Error('Choose the days on which the limit holds.')
        Object.assign(setup, { limit: f.limit, from: f.from, to: f.to, days: f.days.length === 7 ? undefined : f.days })
      }
    } else if (f.counts === 'gates') {
      if (!f.gates.some((g) => g.out) || !f.gates.some((g) => !g.out)) throw new Error('It needs a counter for cars that go in and one for those that go out.')
      if (f.counted === '' && !counted.value) throw new Error('Say how many cars are there now. The counters go on from there.')
      if (Number(f.counted) > setup.spaces) throw new Error('There are more cars than spaces.')
      setup.gates = f.gates.map((g) => ({ device: g.device, stream: g.stream.trim(), out: g.out || undefined }))
      setup.counted = f.counted === '' ? counted.value : { at: new Date().toISOString(), taken: f.counted }
    } else Object.assign(setup, { device: f.device, stream: f.stream.trim() })
    made ||= (await api.createAsset({ workspaceId: props.workspace, name: name.value.trim(), labels: { kind: 'parking' } })).id
    await api.putAttributes(made, 'server', { parking: setup, ...(at.value ? { latitude: at.value[0], longitude: at.value[1] } : {}) })
    say(f.enabled ? 'Saved. The first count comes within a minute.' : 'Saved. This place is not counted.')
    emit('saved', made)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="parking#add-a-place" v-model:error="error" :title="place ? `${place.name}: settings` : 'Add a place to park'" wide @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label v-if="!place">Name <input v-model="name" required maxlength="200" placeholder="Church Street" /></label>
      <label v-else class="check wide"><input v-model="form.enabled" type="checkbox" /> Count the cars here</label>
      <label>Spaces <input v-model.number="form.spaces" type="number" min="1" max="20000" required /></label>
      <fieldset class="work-part">
        <legend>What counts the cars</legend>
        <datalist v-for="id in used" :id="`park-streams-${id}`" :key="id"><option v-for="x in streams[id]" :key="x" :value="x" /></datalist>
        <label>Counted by <select v-model="form.counts" @change="counts"><option v-for="(text, k) in COUNTS" :key="k" :value="k">{{ text }}</option></select></label>
        <template v-if="form.counts === 'spaces'">
          <label>Labels of the sensors <LabelsInput v-model="form.sensors" placeholder="parking=church-street" /></label>
          <label>Stream <input v-model="form.stream" required :list="`park-streams-${used[0]}`" /></label>
          <p class="hint">{{ form.sensors ? `${chosen.length} ${chosen.length === 1 ? 'device has' : 'devices have'} these labels.` : 'Give all sensors of this place the same label.' }} The stream is 1 or “occupied” when a space is taken. Sensors with the label space=accessible, space=charging or space=loading are also counted by themselves.</p>
        </template>
        <template v-else-if="form.counts === 'gates'">
          <div v-for="(g, i) in form.gates" :key="i" class="full row-fields">
            <label>Counter <select v-model="g.device" required @change="g.stream = ''"><option value="" disabled>Choose</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
            <label>Stream <input v-model="g.stream" required :list="`park-streams-${g.device}`" /></label>
            <label>Cars <select v-model="g.out"><option :value="false">go in</option><option :value="true">go out</option></select></label>
            <button v-if="form.gates.length > 2" type="button" class="link" @click="form.gates.splice(i, 1)">Remove</button>
          </div>
          <p class="full"><button type="button" class="link" @click="form.gates.push({ device: '', stream: '', out: false })">Add a counter</button></p>
          <label>Cars there now <input v-model.number="form.counted" type="number" min="0" :required="!counted" :placeholder="counted ? 'Only after counting again' : ''" /></label>
          <p class="hint">Each counter goes up by one for each car. Count the cars yourself once, best when the place is empty.<template v-if="counted"> Last counted on {{ new Date(counted.at).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' }) }}: {{ counted.taken }}.</template></p>
        </template>
        <template v-else>
          <label>Device <select v-model="form.device" required @change="form.stream = ''"><option value="" disabled>Choose</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
          <label>Stream <input v-model="form.stream" required :list="`park-streams-${form.device}`" /></label>
          <p class="hint">A camera that counts, or the parking system you already have.</p>
        </template>
      </fieldset>
      <fieldset class="work-part">
        <legend>How full is full</legend>
        <label>Almost full from (% taken) <input v-model.number="form.almost" type="number" min="1" max="99" required /></label>
        <label>Full from (% taken) <input v-model.number="form.full" type="number" min="2" max="100" required /></label>
        <label>Time zone <input v-model="form.tz" required /></label>
      </fieldset>
      <fieldset v-if="form.counts === 'spaces'" class="work-part">
        <legend>How long a car may stay</legend>
        <label class="check wide"><input v-model="form.limited" type="checkbox" /> There is a limit</label>
        <template v-if="form.limited">
          <label>Minutes <input v-model.number="form.limit" type="number" min="5" max="10080" required /></label>
          <label>From <input v-model="form.from" required pattern="[0-2][0-9]:[0-5][0-9]" placeholder="08:00" /></label>
          <label>To <input v-model="form.to" required pattern="[0-2][0-9]:[0-5][0-9]" placeholder="18:00" /></label>
          <div class="full park-days"><label v-for="(d, i) in DAYS" :key="d" class="check"><input type="checkbox" :checked="form.days.includes(i + 1)" @change="day(i + 1, ($event.target as HTMLInputElement).checked)" /> {{ d.slice(0, 3) }}</label></div>
        </template>
      </fieldset>
      <div class="full">
        <div class="section-head"><span>Where it is</span><button v-if="at && !place" type="button" class="link" @click="at = null">Remove</button></div>
        <ParkingMap v-model="at" set class="position-map" :places="others" @error="(m) => (error = m)" />
        <p class="hint">Click on the map.</p>
      </div>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
