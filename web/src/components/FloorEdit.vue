<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type Device, type Floor, type Room } from '../api'
import { COOL, drawing, inBuilding, middle, STUFFY, WARM } from '../building'
import { confirm, say } from '../dialogs'
import { scope } from '../workspace'
import FloorPlan from './FloorPlan.vue'
import Modal from './Modal.vue'

// A floor: its drawing, its rooms on it, and their devices.
const props = defineProps<{ building: string; floor?: Floor }>()
const emit = defineEmits<{ close: []; saved: [id?: string] }>()
type Num = number | ''
interface Draft { key: number; name: string; corners: [number, number][]; device: string; stream: string; low: Num; high: Num; setDevice: string; setStream: string; min: Num; max: Num; usual: Num; airDevice: string; airStream: string; airMax: Num }
let key = 0
const draft = (r?: Room): Draft => ({
  key: ++key, name: r?.name ?? '', corners: (r?.corners ?? []).map((c) => [...c]), device: r?.inside?.device ?? '', stream: r?.inside?.stream ?? '', low: r?.low ?? '', high: r?.high ?? '',
  setDevice: r?.setpoint?.device ?? '', setStream: r?.setpoint?.stream ?? '', min: r?.setpoint?.min ?? 16, max: r?.setpoint?.max ?? 23, usual: r?.setpoint?.usual ?? '',
  airDevice: r?.air?.device ?? '', airStream: r?.air?.stream ?? '', airMax: r?.airMax ?? '',
})
const name = ref(props.floor?.name ?? '')
const rooms = ref((props.floor?.rooms ?? []).map(draft))
const picture = ref<Blob | null>() // undefined: as it was
const on = ref(rooms.value[0]?.key ?? 0)
const room = computed(() => rooms.value.find((r) => r.key === on.value))
const error = ref('')

// ---- The drawing ----
async function choose(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  error.value = ''
  try {
    picture.value = await drawing(file)
  } catch (x) {
    error.value = (x as Error).message
  }
}
const has = computed(() => (picture.value === undefined ? !!props.floor?.drawnAt : !!picture.value))

// Dragging makes a rectangle. Clicks set corners one after the other, and one
// on the first closes the shape.
const NEAR = 0.015
const shape = ref<[number, number][]>([])
const start = ref<[number, number]>()
const pointer = ref<[number, number]>()
const spot = (e: PointerEvent): [number, number] => {
  const r = (e.currentTarget as Element).getBoundingClientRect()
  const cut = (v: number) => Math.round(Math.min(1, Math.max(0, v)) * 1e4) / 1e4
  return [cut((e.clientX - r.left) / r.width), cut((e.clientY - r.top) / r.height)]
}
const near = (a: [number, number], b: [number, number]) => Math.hypot(a[0] - b[0], a[1] - b[1]) < NEAR
function down(e: PointerEvent) {
  if (!room.value) add()
  ;(e.currentTarget as Element).setPointerCapture(e.pointerId)
  start.value = pointer.value = spot(e)
}
const box = ([x0, y0]: [number, number], [x1, y1]: [number, number]): [number, number][] => [[x0, y0], [x1, y0], [x1, y1], [x0, y1]]
function up(e: PointerEvent) {
  if (!start.value) return
  const from = start.value
  const to = spot(e)
  start.value = undefined
  if (!shape.value.length && !near(from, to)) room.value!.corners = box(from, to)
  else if (shape.value.length > 2 && near(shape.value[0]!, to)) finish()
  else if (shape.value.length < 60) shape.value.push(to)
}
function finish() {
  room.value!.corners = shape.value
  shape.value = []
}
const making = computed(() => (shape.value.length ? [...shape.value, ...(pointer.value ? [pointer.value] : [])] : start.value && pointer.value && !near(start.value, pointer.value) ? box(start.value, pointer.value) : []))
const path = (c: [number, number][]) => c.map(([x, y]) => `${x * 1000},${y * 1000}`).join(' ')
function pick(k: number) {
  shape.value = []
  on.value = k
}
function add() {
  rooms.value.push(draft())
  pick(rooms.value.at(-1)!.key)
}
function drop(k: number) {
  rooms.value = rooms.value.filter((r) => r.key !== k)
  pick(rooms.value[0]?.key ?? 0)
}

// ---- Its devices, those of this building first ----
const devices = ref<Device[]>([])
const inside = ref(new Set<string>())
const streams = ref<Record<string, string[]>>({})
const groups = computed(() => inBuilding(devices.value, inside.value))
async function know(ids: string[]) {
  const missing = [...new Set(ids)].filter((id) => id && !streams.value[id])
  if (!missing.length) return
  const rows = await api.latestMany({ devices: missing }).catch(() => [])
  streams.value = { ...streams.value, ...Object.fromEntries(missing.map((id) => [id, Object.keys(rows.find((r) => r.device.id === id)?.streams ?? {}).filter((k) => !k.startsWith('attr:')).sort()])) }
}
onMounted(async () => {
  try {
    inside.value = new Set(await api.contents(props.building).catch(() => []))
    devices.value = (await api.listDevices()).filter((d) => scope.value.has(d.ownerWorkspace)).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
    await know(rooms.value.flatMap((r) => [r.device, r.setDevice, r.airDevice]))
  } catch (e) {
    error.value = (e as Error).message
  }
})
const TEMPERATURE = /^(air_|room_)?temperature$/i
const SETPOINT = /^(?!.*(below|above|error|diff|fault)).*(set_?point|target|^set_)/i
const like = (id: string, ...res: RegExp[]) => res.map((x) => streams.value[id]?.find((s) => x.test(s))).find(Boolean) ?? ''
async function measured(r: Draft) {
  await know([r.device])
  r.stream = like(r.device, TEMPERATURE, /temp/i)
  // A thermostat has both.
  if (r.device && !r.setDevice && like(r.device, SETPOINT)) Object.assign(r, { setDevice: r.device, setStream: like(r.device, SETPOINT) })
}
async function breathes(r: Draft) {
  await know([r.airDevice])
  r.airStream = like(r.airDevice, /^co2$/i, /co2|carbon_dioxide/i)
}
async function settable(r: Draft) {
  await know([r.setDevice])
  r.setStream = like(r.setDevice, SETPOINT)
}

const busy = ref(false)
let made = props.floor?.id ?? ''
const num = (v: Num) => (v === '' ? undefined : v)
async function save() {
  busy.value = true
  error.value = ''
  try {
    made = (await api.saveFloor(props.building, made, { name: name.value, rooms: rooms.value.map((r): Room => ({
      name: r.name, corners: r.corners.length ? r.corners : undefined, inside: r.device ? { device: r.device, stream: r.stream.trim() } : undefined, low: num(r.low), high: num(r.high),
      setpoint: r.setDevice ? { device: r.setDevice, stream: r.setStream.trim(), min: Number(r.min), max: Number(r.max), usual: num(r.usual) } : undefined,
      air: r.airDevice ? { device: r.airDevice, stream: r.airStream.trim() } : undefined, airMax: num(r.airMax),
    })) })).id
    if (picture.value !== undefined) await api.drawFloor(props.building, made, picture.value)
    say('Saved')
    emit('saved', made)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function remove() {
  if (!(await confirm(`Delete ${props.floor!.name}?`, { text: 'Its drawing and its rooms go. The devices stay.', action: 'Delete', danger: true }))) return
  try {
    await api.deleteFloor(props.building, props.floor!.id)
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <Modal v-model:error="error" wide help="buildings#put-rooms-on-a-drawing" :title="floor ? `${floor.name}: its rooms` : 'Add a floor'" @close="emit('close')">
    <datalist v-for="(l, id) in streams" :id="`floor-${id}`" :key="id"><option v-for="x in l" :key="x" :value="x" /></datalist>
    <form class="form build-form" @submit.prevent="save">
      <label>Name of the floor <input v-model="name" required maxlength="100" placeholder="Ground floor" /></label>
      <label>Drawing <input type="file" accept="image/*,.svg" @change="choose" /><span class="hint">SVG, PNG or JPEG. Leave it out to draw the rooms on squared paper. <button v-if="has" type="button" class="link" @click="picture = null">Remove the drawing</button></span></label>
      <div class="full">
        <FloorPlan :building="building" :floor="floor" :own="picture" class="drawing">
          <svg viewBox="0 0 1000 1000" preserveAspectRatio="none" role="img" aria-label="Draw the chosen room here" @pointerdown.prevent="down" @pointermove="pointer = spot($event)" @pointerup="up" @pointercancel="start = undefined">
            <polygon v-for="r in rooms" :key="r.key" :points="path(r.corners)" class="rest" :class="{ on: r.key === on }" />
            <polyline v-if="making.length" :points="path(making)" class="making" />
          </svg>
          <template v-for="r in rooms" :key="r.key"><span v-if="r.corners.length" class="floor-room" :class="{ on: r.key === on }" :style="{ left: `${middle(r.corners)[0] * 100}%`, top: `${middle(r.corners)[1] * 100}%` }"><small>{{ r.name || 'New room' }}</small></span></template>
          <i v-for="(c, i) in shape" :key="i" class="floor-corner" :style="{ left: `${c[0] * 100}%`, top: `${c[1] * 100}%` }"></i>
        </FloorPlan>
        <p class="hint">{{ shape.length ? 'Click the next corner, and the first one again to finish.' : `Drag from one corner to the other to mark ${room?.name || 'a room'}. For a room with more corners, click them one after the other.` }}
          <button v-if="shape.length > 2" type="button" class="link" @click="finish">Finish</button> <button v-if="shape.length" type="button" class="link" @click="shape = []">Start again</button></p>
      </div>
      <fieldset class="work-part">
        <legend>Rooms</legend>
        <div class="floor-tabs"><button v-for="r in rooms" :key="r.key" type="button" class="secondary" :aria-pressed="r.key === on" @click="pick(r.key)">{{ r.name || 'New room' }}</button> <button type="button" class="link" @click="add">Add a room</button></div>
        <div v-if="room" :key="room.key" class="build-row">
          <label>Name <input v-model="room.name" required maxlength="100" placeholder="Council chamber" /></label>
          <label>Its temperature comes from <select v-model="room.device" @change="measured(room)"><option value="">Not measured</option><optgroup v-for="g in groups" :key="g.name" :label="g.name"><option v-for="d in g.list" :key="d.id" :value="d.id">{{ d.name }}</option></optgroup></select></label>
          <template v-if="room.device">
            <label>Stream <input v-model="room.stream" required :list="`floor-${room.device}`" size="14" /></label>
            <label>Too cold below (°C) <input v-model.number="room.low" type="number" min="-40" max="60" step="any" :placeholder="String(COOL)" style="width: 90px" /></label>
            <label>Too warm above (°C) <input v-model.number="room.high" type="number" min="-40" max="60" step="any" :placeholder="String(WARM)" style="width: 90px" /></label>
          </template>
          <label>Its setpoint is changed on <select v-model="room.setDevice" @change="settable(room)"><option value="">Nobody can change it here</option><optgroup v-for="g in groups" :key="g.name" :label="g.name"><option v-for="d in g.list" :key="d.id" :value="d.id">{{ d.name }}</option></optgroup></select></label>
          <template v-if="room.setDevice">
            <label>Stream <input v-model="room.setStream" required :list="`floor-${room.setDevice}`" size="14" placeholder="setpoint" /></label>
            <label>Lowest (°C) <input v-model.number="room.min" type="number" min="-40" max="60" step="any" required style="width: 80px" /></label>
            <label>Highest (°C) <input v-model.number="room.max" type="number" min="-40" max="60" step="any" required style="width: 80px" /></label>
            <label>Usually (°C) <input v-model.number="room.usual" type="number" :min="Number(room.min)" :max="Number(room.max)" step="any" placeholder="as it was" style="width: 90px" /></label>
          </template>
          <label>Its CO₂ comes from <select v-model="room.airDevice" @change="breathes(room)"><option value="">{{ room.device ? 'the same device' : 'Not measured' }}</option><optgroup v-for="g in groups" :key="g.name" :label="g.name"><option v-for="d in g.list" :key="d.id" :value="d.id">{{ d.name }}</option></optgroup></select></label>
          <label v-if="room.airDevice">Stream <input v-model="room.airStream" required :list="`floor-${room.airDevice}`" size="14" placeholder="co2" /></label>
          <label v-if="room.airDevice || room.device">Needs fresh air above (ppm) <input v-model.number="room.airMax" type="number" min="500" max="10000" step="any" :placeholder="String(STUFFY)" style="width: 100px" /></label>
          <button type="button" class="link" @click="drop(room.key)">Remove room</button>
        </div>
        <p class="hint">Nobody can ask for a temperature below the lowest or above the highest. After a change for some hours it goes back to the usual one.</p>
      </fieldset>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button> <button v-if="floor" type="button" class="link danger" @click="remove">Delete this floor</button></div>
    </form>
  </Modal>
</template>
