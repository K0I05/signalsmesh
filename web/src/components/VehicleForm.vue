<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type Device, type Vehicle, type VehicleInput } from '../api'
import { confirm, copyText, say } from '../dialogs'
import { KINDS } from '../vehicles'
import { current, hasRole, nameOf } from '../workspace'
import Modal from './Modal.vue'

// Adds a vehicle, or changes one.
const props = defineProps<{ vehicle?: Vehicle; vehicles: Vehicle[]; trackers?: { addr?: string; tlsAddr?: string } }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const error = ref('')
const busy = ref(false)

const from = ref('') // an existing device, or a new one
const devices = ref<Device[]>([])
const name = ref(props.vehicle?.device.name ?? '')
const kind = ref(props.vehicle?.setup?.kind ?? 'plow')
const plate = ref(props.vehicle?.setup?.plate ?? '')
const imei = ref(props.vehicle?.tracker?.imei ?? '')
onMounted(async () => {
  if (props.vehicle) return
  try {
    const taken = new Set(props.vehicles.map((v) => v.device.id))
    devices.value = (await api.listDevices()).filter((d) => d.ownerWorkspace === current.value && !taken.has(d.id))
  } catch (e) {
    error.value = (e as Error).message
  }
})

const MEANS: Record<string, string> = {
  'plow.down': 'Plow down',
  'spreader.on': 'Spreader on',
  'spreader.rate': 'Spread rate, kg per km',
  'spreader.liquid_rate': 'Liquid rate, L per km',
  'road.temperature': 'Road temperature, °C',
  'air.temperature': 'Air temperature, °C',
  ignition: 'Engine on',
}
interface Row { id: number | ''; stream: string; other: string; scale: number | ''; offset: number | ''; invert: boolean; signed: boolean }
const row = (id: number | '', i?: VehicleInput): Row => ({
  id, stream: !i ? 'plow.down' : i.stream in MEANS ? i.stream : 'other', other: i && !(i.stream in MEANS) ? i.stream : '',
  scale: i?.scale ?? '', offset: i?.offset ?? '', invert: !!i?.invert, signed: !!i?.signed,
})
const rows = ref<Row[]>(Object.entries(props.vehicle?.setup?.inputs ?? {}).map(([id, i]) => row(Number(id), i)))
const contact = (r: Row) => ['plow.down', 'spreader.on', 'ignition'].includes(r.stream)
const last = (r: Row) => props.vehicle?.tracker?.values?.[String(r.id)]
// What the tracker sends that nobody gave a meaning yet.
const BUILT_IN = [16, 21, 66, 67, 239]
const unused = computed(() =>
  Object.entries(props.vehicle?.tracker?.values ?? {})
    .map(([id, v]) => ({ id: Number(id), v }))
    .filter(({ id }) => !BUILT_IN.includes(id) && !rows.value.some((r) => r.id === id)),
)

function setup() {
  const inputs: Record<string, VehicleInput> = {}
  for (const r of rows.value) {
    if (String(r.id) in inputs) throw new Error(`Number ${r.id} is there twice.`)
    inputs[String(r.id)] = {
      stream: r.stream === 'other' ? r.other.trim() : r.stream,
      ...(!contact(r) && r.scale !== '' && { scale: r.scale }), ...(!contact(r) && r.offset !== '' && { offset: r.offset }),
      ...(contact(r) && r.invert && { invert: true }), ...(!contact(r) && r.signed && { signed: true }),
    }
  }
  return { kind: kind.value, ...(plate.value.trim() && { plate: plate.value.trim() }), ...(rows.value.length && { inputs }) }
}
const token = ref('')
const made = ref('')
async function save() {
  busy.value = true
  error.value = ''
  try {
    const value = setup()
    let id = props.vehicle?.device.id ?? (from.value || made.value)
    if (!id) {
      // Trucks stand for a night or a weekend, and are not in trouble then.
      const out = await api.createDevice({ workspaceId: current.value, name: name.value.trim(), labels: { kind: 'vehicle', quiet_after: '2d' } })
      made.value = id = out.device.id // if a later step fails, trying again goes on with it
      token.value = out.token
    } else if (props.vehicle && name.value.trim() !== props.vehicle.device.name) await api.updateDevice(id, { name: name.value.trim() })
    await api.putAttributes(id, 'server', { vehicle: value })
    const number = imei.value.replace(/\s/g, '')
    if (number && number !== props.vehicle?.tracker?.imei) await api.setTracker(id, number)
    else if (!number && props.vehicle?.tracker) await api.deleteTracker(id)
    say(props.vehicle ? 'Vehicle saved' : 'Vehicle added')
    if (token.value && !number) return // it needs the token, which is shown now
    emit('saved', id)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const finished = computed(() => !!token.value && !busy.value && !error.value)
async function remove() {
  const v = props.vehicle!
  if (!(await confirm(`Take ${v.device.name} off the vehicles?`, { text: 'The device and its readings stay. Its passes over roads stay in the record too, but no new ones are added.', action: 'Take off' }))) return
  try {
    if (v.tracker) await api.deleteTracker(v.device.id)
    await api.deleteAttribute(v.device.id, 'server', 'vehicle')
    emit('saved', '')
  } catch (e) {
    error.value = (e as Error).message
  }
}
const host = location.hostname
const port = (addr?: string) => addr?.split(':').at(-1)
</script>

<template>
  <Modal help="vehicles#add-a-vehicle" v-model:error="error" :title="vehicle ? `Edit ${vehicle.device.name}` : 'Add vehicle'" wide @close="finished ? emit('saved', made) : emit('close')">
    <template v-if="finished">
      <p>{{ name }} is added. Send its positions with this token, which is not shown again:</p>
      <code class="token">{{ token }}</code>
      <p class="hint">It needs the readings <code>latitude</code> and <code>longitude</code>, and can have <code>speed</code> in km/h, <code>heading</code>, <code>ignition</code>, <code>plow.down</code>, <code>spreader.on</code> and <code>spreader.rate</code>. For a tracker with an IMEI, edit the vehicle and put it in.</p>
      <div class="modal-foot"><button type="button" class="secondary" @click="copyText(token)">Copy</button><button type="button" @click="emit('saved', made)">Done</button></div>
    </template>
    <form v-else class="form" @submit.prevent="save">
      <label v-if="!vehicle && devices.length">Device
        <select v-model="from"><option value="">A new one</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select>
      </label>
      <label v-if="vehicle || !from">Name <input v-model="name" required maxlength="200" placeholder="Plow 12" /></label>
      <label>Kind <select v-model="kind"><option v-for="(label, k) in KINDS" :key="k" :value="k">{{ label }}</option></select></label>
      <label>Plate or number <input v-model="plate" maxlength="64" size="12" /></label>
      <label class="wide">IMEI of its tracker, if it connects to this server
        <input v-model="imei" inputmode="numeric" pattern="\s*(\d\s*){15}" title="15 digits" placeholder="15 digits, on its label" />
      </label>
      <p class="hint full">
        <template v-if="trackers">
          Set the tracker (Teltonika, Codec 8 or 8 Extended, TCP) to send to <code>{{ host }}</code>,
          <template v-if="trackers.addr">port <code>{{ port(trackers.addr) }}</code></template><template v-if="trackers.addr && trackers.tlsAddr">, or </template><template v-if="trackers.tlsAddr">port <code>{{ port(trackers.tlsAddr) }}</code> with TLS</template>.
        </template>
        <template v-else>This server does not listen for trackers: its administrator can set <code>SIGNALSMESH_TRACKER_ADDR</code>.</template>
        Other makes come in through Traccar, on the page <RouterLink to="/integrations">Integrations</RouterLink>.
      </p>
      <fieldset v-if="imei || rows.length" class="full veh-inputs">
        <legend>What is wired to the tracker</legend>
        <p class="hint full">The number is the one that the tracker's maker gives the input (its AVL ID). On many Teltonika trackers, 1 is the first digital input and 9 the first analog one.</p>
        <div v-for="(r, i) in rows" :key="i" class="binding full">
          <input v-model.number="r.id" type="number" min="1" max="65535" required aria-label="Number" class="num" placeholder="1" />
          <select v-model="r.stream" aria-label="Meaning"><option v-for="(label, k) in MEANS" :key="k" :value="k">{{ label }}</option><option value="other">Another reading</option></select>
          <input v-if="r.stream === 'other'" v-model="r.other" required pattern="[A-Za-z0-9_.\-]{1,64}" placeholder="hopper.level" aria-label="Reading" />
          <label v-if="contact(r)" class="check"><input v-model="r.invert" type="checkbox" /> on when the input is 0</label>
          <template v-else>
            × <input v-model.number="r.scale" type="number" step="any" placeholder="1" aria-label="Multiplied by" class="num" />
            + <input v-model.number="r.offset" type="number" step="any" placeholder="0" aria-label="Plus" class="num" />
            <label class="check"><input v-model="r.signed" type="checkbox" /> can be below 0</label>
          </template>
          <small v-if="last(r) !== undefined" class="muted">last {{ last(r) }}</small>
          <button type="button" class="link" @click="rows.splice(i, 1)">Remove</button>
        </div>
        <button type="button" class="small secondary" @click="rows.push(row(''))">Add input</button>
        <p v-if="unused.length" class="hint full">It also sends: <button v-for="u in unused" :key="u.id" type="button" class="chip" title="Give it a meaning" @click="rows.push(row(u.id))">{{ u.id }} <small>= {{ u.v }}</small></button></p>
      </fieldset>
      <p v-if="!vehicle" class="hint full">It is added to {{ nameOf(current) }}.</p>
      <div class="modal-foot">
        <button v-if="vehicle && hasRole(vehicle.device.ownerWorkspace, 'editor')" type="button" class="danger" @click="remove">Take off the vehicles</button>
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy">{{ busy ? 'Saving…' : 'Save' }}</button>
      </div>
    </form>
  </Modal>
</template>
