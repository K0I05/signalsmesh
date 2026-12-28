<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type TrackStep, type Trip, type Vehicle } from '../api'
import { when } from '../composables'
import { hasRole } from '../workspace'
import { download } from '../widgets/csv'
import { STATE, clock, compass, km, kindOf, long, ago, spread } from '../vehicles'
import FleetMap from './FleetMap.vue'
import Modal from './Modal.vue'

// One vehicle: what it does now, and what it did on a day.
const props = defineProps<{ vehicle: Vehicle }>()
const emit = defineEmits<{ close: []; edit: [] }>()
const canEdit = computed(() => hasRole(props.vehicle.device.ownerWorkspace, 'editor'))
const error = ref('')

const text = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const today = () => text(new Date())
// It opens on the last day there is something.
const day = ref(props.vehicle.at ? text(new Date(props.vehicle.at)) : today())
const start = computed(() => {
  const [y, m, d] = day.value.split('-').map(Number)
  return new Date(y!, m! - 1, d!)
})
function move(by: number) {
  const d = start.value
  day.value = text(new Date(d.getFullYear(), d.getMonth(), d.getDate() + by))
}
const trips = ref<Trip[]>([])
const track = ref<TrackStep[]>([])
const loading = ref(true)
const picked = ref<Trip | null>(null)
let run = 0
async function load(quiet = false) {
  if (!day.value) return
  const mine = ++run
  if (!quiet) loading.value = true
  try {
    const s = start.value
    const out = await api.trips(props.vehicle.device.id, s, new Date(s.getFullYear(), s.getMonth(), s.getDate() + 1))
    if (mine !== run) return
    if (JSON.stringify(out.track) !== JSON.stringify(track.value)) track.value = out.track
    trips.value = out.trips
    error.value = ''
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
  if (mine === run) loading.value = false
}
watch([day, () => props.vehicle.device.id], () => ((picked.value = null), load()), { immediate: true })
const timer = setInterval(() => document.hidden || day.value !== today() || load(true), 30000)
onUnmounted(() => clearInterval(timer))

// Trips and the stops between them.
const rows = computed(() => trips.value.flatMap((t, i) => {
  const next = trips.value[i + 1]
  return [{ trip: t, stop: '' }, ...(next ? [{ trip: null, stop: `Stood ${long(t.end, next.start)}` }] : [])]
}))
const sums = computed(() => trips.value.reduce((s, t) => ({ km: s.km + t.km, plowedKm: s.plowedKm + t.plowedKm, treatedKm: s.treatedKm + t.treatedKm, kg: s.kg + t.kg, litres: s.litres + t.litres }), { km: 0, plowedKm: 0, treatedKm: 0, kg: 0, litres: 0 }))
const works = computed(() => sums.value.plowedKm > 0 || sums.value.treatedKm > 0)
const save = () =>
  download(`${props.vehicle.device.name} trips ${day.value}`, [
    ['start', 'end', 'km', 'top speed km/h', 'plowed km', 'treated km', 'kg', 'litres', 'from latitude', 'from longitude', 'to latitude', 'to longitude'],
    ...trips.value.map((t) => [t.start, t.end, t.km, t.topSpeed, t.plowedKm, t.treatedKm, t.kg, t.litres, ...t.from, ...t.to]),
  ])
</script>

<template>
  <Modal :title="vehicle.device.name" side @close="emit('close')">
    <template #head><button v-if="canEdit" type="button" class="small secondary" @click="emit('edit')">Edit</button></template>
    <p class="veh-now">
      <span class="veh-pill" :class="vehicle.state">{{ STATE[vehicle.state].name }}</span>
      <template v-if="vehicle.state === 'moving'">{{ Math.round(vehicle.speed ?? 0) }} km/h<template v-if="vehicle.heading !== undefined">, going {{ compass(vehicle.heading) }}</template></template>
      <span v-if="vehicle.plow">Plow down</span>
      <span v-if="vehicle.spread">Spreading {{ vehicle.material }}<template v-if="vehicle.rate"> {{ Math.round(vehicle.rate) }} kg/km</template><template v-if="vehicle.liquid"> {{ Math.round(vehicle.liquid) }} L/km</template></span>
      <small v-if="vehicle.at" class="muted" :title="when(vehicle.at)">{{ ago(vehicle.at) }}</small>
    </p>
    <p class="hint">
      {{ [kindOf(vehicle.setup), vehicle.setup?.plate].filter(Boolean).join(', ') }}
      <RouterLink :to="{ path: '/devices', query: { device: vehicle.device.id } }">All its readings</RouterLink>
    </p>
    <p v-if="vehicle.tracker?.problem" class="notice card">Its tracker connects, but: {{ vehicle.tracker.problem }}</p>
    <div class="toolbar veh-day">
      <button type="button" class="small secondary" aria-label="Day before" @click="move(-1)">‹</button>
      <input v-model="day" type="date" :max="today()" aria-label="Day" required />
      <button type="button" class="small secondary" aria-label="Day after" :disabled="day >= today()" @click="move(1)">›</button>
      <button v-if="trips.length" type="button" class="link" @click="save">Download as CSV</button>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <FleetMap class="small-map" :track="track" :part="picked ? [picked.start, picked.end] : null" :vehicles="day === today() ? [vehicle] : []" @error="error = $event" />
    <ul v-if="track.length" class="track-legend">
      <li><i class="drive"></i>Driving</li>
      <template v-if="works"><li><i class="plow"></i>Plowing</li><li><i class="spread"></i>Spreading</li><li><i class="both"></i>Both</li></template>
      <li v-if="track.some((s) => s.gap)"><i class="gap"></i>No positions</li>
    </ul>
    <p v-if="loading" class="empty">Loading…</p>
    <template v-else-if="trips.length">
      <p>
        <strong>{{ km(sums.km) }} km</strong> in {{ trips.length }} {{ trips.length === 1 ? 'trip' : 'trips' }}<template v-if="works">,
          {{ km(sums.plowedKm) }} km plowed, {{ km(sums.treatedKm) }} km treated<template v-if="spread(sums)"> with {{ spread(sums) }}</template></template>.
      </p>
      <table>
        <thead><tr><th>Trip</th><th class="n">km</th><th class="n opt">Top speed</th><template v-if="works"><th class="n">Plowed</th><th class="n">Spread</th></template></tr></thead>
        <tbody>
          <template v-for="(r, i) in rows" :key="i">
            <tr v-if="r.trip" class="clickable" :class="{ on: picked?.start === r.trip.start }" @click="picked = picked?.start === r.trip.start ? null : r.trip">
              <td>
                <button type="button" class="link" :aria-pressed="picked?.start === r.trip.start">{{ clock(r.trip.start) }} to {{ r.trip.ongoing ? 'now' : clock(r.trip.end) }}</button>
                <small class="sub">{{ long(r.trip.start, r.trip.end) }}</small>
              </td>
              <td class="n">{{ km(r.trip.km) }}</td><td class="n opt">{{ Math.round(r.trip.topSpeed) }} km/h</td>
              <template v-if="works"><td class="n">{{ r.trip.plowedKm ? `${km(r.trip.plowedKm)} km` : '' }}</td><td class="n">{{ spread(r.trip) || (r.trip.treatedKm ? `${km(r.trip.treatedKm)} km` : '') }}</td></template>
            </tr>
            <tr v-else class="stop"><td :colspan="works ? 5 : 3">{{ r.stop }}</td></tr>
          </template>
        </tbody>
      </table>
    </template>
    <p v-else class="empty">{{ track.length ? 'It did not drive on this day.' : 'Nothing is known about this day.' }}</p>
  </Modal>
</template>
