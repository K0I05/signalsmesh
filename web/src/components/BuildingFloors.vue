<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Floor, type Floors, type RoomNow } from '../api'
import { amount, comfort, COMFORT, COOL, middle, stuffy, STUFFY, WARM } from '../building'
import { clock } from '../approval'
import { say } from '../dialogs'
import { ago } from '../widgets/format'
import { instant, wall } from '../widgets/timerange'
import ApprovalCard from './ApprovalCard.vue'
import FloorEdit from './FloorEdit.vue'
import FloorPlan from './FloorPlan.vue'
import LiveCard from './LiveCard.vue'
import Modal from './Modal.vue'

// The floors of a building with their rooms as they are now, and asking for
// another temperature.
const props = defineProps<{ building: string; tz: string; at?: string }>() // at: a past moment to show instead of now
const got = ref<Floors>()
const error = ref('')
let gone = false
async function load() {
  const at = props.at
  try {
    const f = await api.floors(props.building, at)
    if (!gone && at === props.at) (got.value = f), (error.value = '')
  } catch (e) {
    error.value = (e as Error).message
  }
}
load()
watch(() => props.at, load)
const timer = setInterval(() => !document.hidden && !props.at && load(), 10_000)
onUnmounted(() => ((gone = true), clearInterval(timer)))

const floorId = ref('')
const floor = computed(() => got.value?.items.find((f) => f.id === floorId.value) ?? got.value?.items[0])
const picked = ref('')
watch(() => floor.value?.id, () => (picked.value = ''))
const room = computed(() => floor.value?.rooms.find((r) => r.name === picked.value))
const placed = computed(() => (floor.value?.rooms ?? []).filter((r) => r.corners?.length).map((r) => ({ r, at: middle(r.corners!), is: comfort(r, got.value!.inUse) })))
const path = (r: RoomNow) => r.corners!.map(([x, y]) => `${x * 1000},${y * 1000}`).join(' ')
const deg = (v?: number) => (v === undefined ? '–' : `${v.toFixed(1)} °C`)
const waits = (f: Floor) => f.rooms.filter((r) => r.asked).length
const says = (r: RoomNow) => `${r.name}: ${deg(r.temperature)}, ${COMFORT[comfort(r, got.value!.inUse)].toLowerCase()}${stuffy(r) ? ', needs fresh air' : ''}`

// ---- Another temperature ----
const asking = ref(false)
const form = ref({ value: 21, ends: true, until: '', reason: '' })
const two = (n: number) => String(n).padStart(2, '0')
function local(t: number) {
  const w = wall(t, props.tz)
  return `${w.y}-${two(w.m)}-${two(w.d)}T${two(w.h)}:${two(w.mi)}`
}
function ask() {
  const r = room.value!
  form.value = { value: r.set ?? r.setpoint!.usual ?? 21, ends: true, until: local(Math.ceil((Date.now() + 3 * 36e5) / 36e5) * 36e5), reason: '' }
  asking.value = true
}
const failed = ref('')
const busy = ref(false)
async function send() {
  busy.value = true
  failed.value = ''
  try {
    const f = form.value
    const [y, m, d, h, mi] = f.until.split(/\D/).map(Number)
    await api.askSetpoint(props.building, { floor: floor.value!.id, room: room.value!.name, value: f.value, reason: f.reason, until: f.ends ? new Date(instant(props.tz, y!, m!, d!, h!, mi!)).toISOString() : undefined })
    say('Asked. Nothing changes until somebody approves it.')
    asking.value = false
    await load()
  } catch (e) {
    failed.value = (e as Error).message
  } finally {
    busy.value = false
  }
}

// ---- Setting them up ----
const editing = ref<Floor | 'new'>()
async function saved(id?: string) {
  editing.value = undefined
  await load()
  if (id) floorId.value = id
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="got && (floor || got.canEdit)">
    <div class="section-head floor-head">
      <h2>Rooms</h2>
      <span v-if="got.items.length > 1" class="segmented"><button v-for="f in got.items" :key="f.id" type="button" :aria-pressed="f.id === floor!.id" @click="floorId = f.id">{{ f.name }}<template v-if="waits(f)"> ({{ waits(f) }})</template></button></span>
      <span v-if="got.canEdit" class="floor-edit"><button v-if="floor" type="button" class="link" @click="editing = floor">Edit {{ got.items.length > 1 ? 'this floor' : floor.name }}</button> <button type="button" class="link" @click="editing = 'new'">Add a floor</button></span>
    </div>
    <p v-if="!floor" class="hint">Put the drawing of a floor here, mark its rooms on it, and see at once which one is too cold. People can then ask for another temperature in a room, and somebody else approves it.</p>
    <div v-else class="floor">
      <div>
        <FloorPlan :building="building" :floor="floor">
          <svg viewBox="0 0 1000 1000" preserveAspectRatio="none" aria-hidden="true">
            <polygon v-for="p in placed" :key="p.r.name" :points="path(p.r)" :class="[p.is, { on: p.r.name === picked }]" @click="picked = p.r.name" />
          </svg>
          <button v-for="p in placed" :key="p.r.name" type="button" class="floor-room" :class="[p.is, { on: p.r.name === picked }]" :style="{ left: `${p.at[0] * 100}%`, top: `${p.at[1] * 100}%` }" :aria-label="says(p.r)" :aria-pressed="p.r.name === picked" @click="picked = p.r.name">
            <small>{{ p.r.name }}</small><strong v-if="p.r.inside">{{ deg(p.r.temperature) }}</strong>
            <span v-if="p.r.alarm || p.r.asked || stuffy(p.r)" class="floor-flags"><i v-if="stuffy(p.r)" class="pill waiting">stuffy</i><i v-if="p.r.alarm" class="pill" :class="`sev-${p.r.alarm}`">alarm</i><i v-if="p.r.asked" class="pill waiting">asked</i></span>
          </button>
        </FloorPlan>
        <p class="road-legend"><template v-if="got.inUse"><span><i class="b full floor-cold"></i> Too cold</span><span><i class="b full floor-good"></i> Comfortable</span><span><i class="b full floor-warm"></i> Too warm</span></template><span v-else><i class="b full floor-rest"></i> The building {{ at ? 'was not in use then' : 'is not in use now' }}, so its rooms are not judged</span></p>
      </div>
      <div class="floor-side">
        <template v-if="room">
          <p class="winter-back"><button type="button" class="link" @click="picked = ''">‹ All rooms</button></p>
          <h3>{{ room.name }}</h3>
          <dl class="floor-facts">
            <dt>{{ at ? 'Then' : 'Now' }}</dt><dd v-if="room.inside"><RouterLink :to="`/devices/${room.inside.device}`">{{ deg(room.temperature) }}</RouterLink> <small v-if="room.at">{{ room.old ? 'old, ' : '' }}{{ ago(room.at, at) }}</small></dd><dd v-else>not measured</dd>
            <template v-if="room.setpoint"><dt>Set to</dt><dd><RouterLink :to="`/devices/${room.setpoint.device}`">{{ deg(room.set) }}</RouterLink> <small v-if="room.setpoint.usual !== undefined && room.setpoint.usual !== room.set">usually {{ deg(room.setpoint.usual) }}</small></dd></template>
            <template v-if="room.inside"><dt>Comfortable</dt><dd>{{ room.low ?? COOL }} to {{ room.high ?? WARM }} °C</dd></template>
            <template v-if="room.co2 !== undefined"><dt>CO₂</dt><dd><RouterLink :to="`/devices/${(room.air ?? room.inside)!.device}`">{{ amount(room.co2) }} ppm</RouterLink> <small>{{ stuffy(room) ? 'needs fresh air, ' : '' }}up to {{ amount(room.airMax ?? STUFFY) }} is good</small></dd></template>
          </dl>
          <p v-if="room.alarm"><RouterLink :to="`/devices/${(room.inside ?? room.setpoint)!.device}`"><span class="pill floor-alarm" :class="`sev-${room.alarm}`">{{ room.alarm }}</span> It {{ at ? 'had' : 'has' }} an open alarm</RouterLink></p>
          <ApprovalCard v-if="room.asked" :approval="room.asked" @done="load" />
          <LiveCard v-if="room.changed" :approval="room.changed" @done="load" />
          <button v-if="room.setpoint && !room.asked && !at" type="button" @click="ask">Ask for another temperature</button>
          <p v-if="!room.setpoint && !at" class="hint">Its temperature cannot be changed from here.</p>
        </template>
        <table v-else>
          <thead><tr><th>Room</th><th class="n">{{ at ? 'Then' : 'Now' }}</th><th class="n">Set to</th></tr></thead>
          <tbody>
            <tr v-for="r in floor.rooms" :key="r.name" class="clickable" @click="picked = r.name">
              <td><button type="button" class="link" @click.stop="picked = r.name">{{ r.name }}</button><small v-if="r.asked" class="sub">{{ r.asked.params?.value }} °C asked for</small><small v-else-if="r.changed?.backAt" class="sub">until {{ clock(r.changed.backAt) }}</small></td>
              <td class="n"><i v-if="r.inside" class="floor-dot" :class="comfort(r, got.inUse)" :title="COMFORT[comfort(r, got.inUse)]"></i>{{ r.inside ? deg(r.temperature) : '' }}</td>
              <td class="n">{{ r.setpoint ? deg(r.set) : '' }}</td>
            </tr>
            <tr v-if="!floor.rooms.length"><td colspan="3" class="empty">No rooms on this floor yet.</td></tr>
          </tbody>
        </table>
      </div>
    </div>
  </template>
  <p v-else-if="got" class="empty">No floor of this building has been set up.</p>

  <Modal v-if="asking && room && floor" v-model:error="failed" help="buildings#ask-for-another-temperature" :title="`${room.name}: another temperature`" @close="asking = false">
    <form class="form" @submit.prevent="send">
      <label>Temperature (°C) <input v-model.number="form.value" type="number" :min="room.setpoint!.min" :max="room.setpoint!.max" step="0.5" required /><span class="hint">From {{ room.setpoint!.min }} to {{ room.setpoint!.max }}. It is set to {{ deg(room.set) }} now.</span></label>
      <label>For how long <select v-model="form.ends"><option :value="true">Until a time, then back</option><option :value="false">For good</option></select></label>
      <label v-if="form.ends">Until <input v-model="form.until" type="datetime-local" required /><span class="hint">Then it goes back to {{ room.changed?.undo?.value ?? deg(room.setpoint!.usual ?? room.set) }}{{ room.changed ? ' °C' : '' }} by itself.</span></label>
      <label class="full">Why <input v-model="form.reason" maxlength="500" placeholder="Council meeting at 7" /></label>
      <p class="hint full">This only asks. The thermostat is changed when somebody who may send commands to it approves.</p>
      <div class="full"><button type="submit" :disabled="busy">Ask</button> <button type="button" class="secondary" @click="asking = false">Cancel</button></div>
    </form>
  </Modal>
  <FloorEdit v-if="editing" :building="building" :floor="editing === 'new' ? undefined : editing" @close="editing = undefined" @saved="saved" />
</template>
