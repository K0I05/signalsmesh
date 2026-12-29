<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type ServedRoad, type Vehicle, type VehicleState } from '../api'
import { useWorkspace, when } from '../composables'
import { ROAD_STATE, STATE, STATES, km, kindOf, roadState, servedAt, ago, spread, type RoadState, type Work } from '../vehicles'
import { hasChildren, nameOf } from '../workspace'
import FleetMap from '../components/FleetMap.vue'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'
import RoadServicePanel from '../components/RoadServicePanel.vue'
import VehicleForm from '../components/VehicleForm.vue'
import VehiclePanel from '../components/VehiclePanel.vue'

const route = useRoute()
const router = useRouter()
const vehicles = ref<Vehicle[]>([])
const trackers = ref<{ addr?: string; tlsAddr?: string }>()
const roads = ref<ServedRoad[]>([])
const sums = ref<ServedRoad['sums'] | null>(null)
const now = ref(Date.now())
let roadsOf = ''
let roadsAt = 0
const tab = computed({
  get: () => (route.query.tab === 'roads' ? 'roads' : 'vehicles'),
  set: (t: string) => void router.replace({ query: t === 'roads' ? { tab: 'roads' } : {} }).then(reload),
})
const { current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  // The record of the roads changes slowly.
  const old = ws !== roadsOf || Date.now() - roadsAt > (tab.value === 'roads' ? 25000 : 300000)
  const [v, r] = await Promise.all([api.vehicles(ws), old ? api.roadService(ws) : null])
  if (ws !== current.value) return
  ;[vehicles.value, trackers.value, now.value] = [v.items, v.trackers, Date.now()]
  if (r) [roads.value, sums.value, roadsOf, roadsAt] = [r.items, r.sums, ws, Date.now()]
})
const timer = setInterval(() => !document.hidden && reload(), 10000)
onUnmounted(() => clearInterval(timer))

const search = ref('')
const state = ref<VehicleState | ''>('')
const fits = (...texts: (string | undefined)[]) => {
  const text = texts.join(' ').toLowerCase()
  return search.value.toLowerCase().split(/[\s,]+/).filter(Boolean).every((w) => text.includes(w))
}
const labels = (d: { labels: Record<string, string> }) => Object.entries(d.labels).map(([k, v]) => `${k}=${v}`).join(' ')
const matching = computed(() => vehicles.value.filter((v) => fits(v.device.name, v.setup?.plate, kindOf(v.setup), v.material, labels(v.device))))
const counts = computed(() => STATES.map((s) => ({ s, n: matching.value.filter((v) => v.state === s).length })).filter((x) => x.n || x.s === state.value))
const found = computed(() =>
  matching.value
    .filter((v) => !state.value || v.state === state.value)
    .sort((a, b) => STATES.indexOf(a.state) - STATES.indexOf(b.state) || a.device.name.localeCompare(b.device.name, undefined, { numeric: true })),
)

// How long a road may wait is a matter of the agency and the storm, so each
// person sets it for the page.
const KEY = 'signalsmesh.roadhours'
const hours = ref(Number(localStorage.getItem(KEY)) || 4)
watch(hours, (h) => localStorage.setItem(KEY, String(h)))
const work = ref<Work>('plowed')
const ORDER: RoadState[] = ['never', 'late', 'ok']
const stateOf = (r: ServedRoad) => roadState(r, work.value, hours.value, now.value)
const foundRoads = computed(() =>
  roads.value
    .filter((r) => fits(r.road.name, r.lastVehicle, labels(r.road)))
    .map((r) => ({ ...r, state: stateOf(r) }))
    .sort((a, b) => ORDER.indexOf(a.state) - ORDER.indexOf(b.state) || (servedAt(a, work.value) ?? '').localeCompare(servedAt(b, work.value) ?? '') || a.road.name.localeCompare(b.road.name, undefined, { numeric: true })),
)
const inTime = computed(() => foundRoads.value.filter((r) => r.state === 'ok').length)
const SIZE = 50
const page = ref(0)
watch([search, state, tab, current, work], () => (page.value = 0))

const map = ref<InstanceType<typeof FleetMap> | null>(null)
const open = (key: 'vehicle' | 'road', id?: string) => router.push({ query: { ...(tab.value === 'roads' && { tab: 'roads' }), ...(id && { [key]: id }) } })
const vehicle = computed(() => vehicles.value.find((v) => v.device.id === route.query.vehicle))
const road = computed(() => roads.value.find((r) => r.road.id === route.query.road))
const editing = ref<Vehicle | 'new' | null>(null)
async function saved(id: string) {
  editing.value = null
  await reload()
  if (!id) return void open('vehicle')
  const v = vehicles.value.find((x) => x.device.id === id)
  await nextTick()
  if (v?.lat !== undefined) map.value?.go([[v.lat, v.lon!]])
}
</script>

<template>
  <PageHead title="Vehicles" scoped>
    Where trucks and other vehicles are, what they did, and when each road was last plowed and treated.
    <template v-if="canEdit" #actions><button v-if="tab === 'vehicles'" @click="editing = 'new'">Add vehicle</button></template>
  </PageHead>
  <div class="tabs" role="tablist">
    <button type="button" role="tab" :aria-selected="tab === 'vehicles'" @click="tab = 'vehicles'">Vehicles <small>{{ vehicles.length }}</small></button>
    <button type="button" role="tab" :aria-selected="tab === 'roads'" @click="tab = 'roads'">Road service <small>{{ roads.length }}</small></button>
  </div>
  <p v-if="error" class="error">{{ error }}</p>

  <div v-if="tab === 'vehicles' ? vehicles.length : roads.length" class="toolbar">
    <span v-if="tab === 'vehicles'" class="chips">
      <button v-for="c in counts" :key="c.s" type="button" class="chip" :class="{ on: state === c.s }" :aria-pressed="state === c.s" @click="state = state === c.s ? '' : c.s">
        <i class="veh-dot" :class="c.s"></i>{{ STATE[c.s].name }} <small>{{ c.n }}</small>
      </button>
    </span>
    <template v-else>
      <span class="segmented" role="group" aria-label="Work">
        <button type="button" :aria-pressed="work === 'plowed'" @click="work = 'plowed'">Plowed</button>
        <button type="button" :aria-pressed="work === 'treated'" @click="work = 'treated'">Treated</button>
      </span>
      <label class="inline veh-hours">at least every <select v-model="hours"><option v-for="h in [1, 2, 3, 4, 6, 8, 12, 24]" :key="h" :value="h">{{ h }} h</option></select></label>
    </template>
    <input v-model="search" type="search" :placeholder="tab === 'vehicles' ? 'Name, plate or label' : 'Road, vehicle or label'" aria-label="Search" />
  </div>
  <template v-if="tab === 'vehicles' ? vehicles.length : roads.length">
    <div class="fleet-box">
      <FleetMap
        :key="current + tab" ref="map" :vehicles="tab === 'vehicles' ? found : vehicles" :roads="tab === 'roads' ? foundRoads : []" :work="work" :hours="hours"
        :picked="vehicle?.device.id ?? road?.road.id" @pick="(id) => open('vehicle', id)" @road="(id) => open('road', id)" @error="error = $event"
      />
      <ul v-if="tab === 'vehicles' && found.some((v) => v.plow || v.spread)" class="w-map-legend"><li><i class="veh-ring"></i>Plowing or spreading</li></ul>
      <ul v-if="tab === 'roads'" class="w-map-legend"><li v-for="s in (['ok', 'late', 'never'] as const)" :key="s"><i class="road-key" :class="s"></i>{{ ROAD_STATE[s] }}</li></ul>
    </div>
  </template>

  <template v-if="tab === 'vehicles'">
    <table v-if="vehicles.length" class="card">
      <thead><tr><th>Vehicle</th><th>State</th><th>Work</th><th class="opt">Last position</th><th v-if="hasChildren" class="opt">Workspace</th></tr></thead>
      <tbody>
        <tr v-for="v in found.slice(page * SIZE, (page + 1) * SIZE)" :key="v.device.id" class="clickable" @click="open('vehicle', v.device.id)">
          <td><RouterLink class="name" :to="{ query: { vehicle: v.device.id } }" @click.stop>{{ v.device.name }}</RouterLink><small class="sub">{{ [kindOf(v.setup), v.setup?.plate, v.device.access === 'shared' ? 'shared with you' : ''].filter(Boolean).join(', ') }}</small></td>
          <td :title="STATE[v.state].hint"><i class="veh-dot" :class="v.state"></i>{{ v.state === 'moving' ? `${Math.round(v.speed ?? 0)} km/h` : STATE[v.state].name }}</td>
          <td>{{ [v.plow ? 'Plow down' : '', v.spread ? `Spreading${v.material ? ` ${v.material}` : ''}${v.rate ? ` ${Math.round(v.rate)} kg/km` : ''}` : ''].filter(Boolean).join(', ') }}<small v-if="v.problem || v.tracker?.problem" class="sub bad-text">{{ v.problem || v.tracker?.problem }}</small></td>
          <td class="opt" :title="when(v.at)">{{ v.at ? ago(v.at, now) : v.tracker?.seenAt ? `Tracker heard ${ago(v.tracker.seenAt, now)}, no position yet` : v.tracker ? 'Tracker not heard yet' : '' }}</td>
          <td v-if="hasChildren" class="opt">{{ nameOf(v.device.ownerWorkspace) || 'shared with you' }}</td>
        </tr>
        <tr v-if="!found.length"><td colspan="5" class="empty">No vehicle matches.</td></tr>
      </tbody>
    </table>
    <p v-else-if="!ready" class="empty">Loading…</p>
    <section v-else class="card start">
      <h2>Add the first vehicle</h2>
      <p>There are three ways to get its position:</p>
      <ul>
        <li><strong>A Teltonika GPS tracker</strong> connects to this server itself. Add the vehicle with the IMEI on the tracker's label. Contacts for the plow and the spreader can be wired to it.</li>
        <li><strong>Other trackers, and phones,</strong> come in through <a href="https://www.traccar.org" rel="noopener" target="_blank">Traccar</a>, a free server that knows hundreds of makes. Add it on the page <RouterLink to="/integrations">Integrations</RouterLink>, and its vehicles come by themselves.</li>
        <li><strong>Anything that can send</strong> <code>latitude</code> and <code>longitude</code> over HTTP or MQTT, like any other device.</li>
      </ul>
      <button v-if="canEdit" type="button" @click="editing = 'new'">Add vehicle</button>
    </section>
    <Pager v-model="page" :total="found.length" :size="SIZE" />
  </template>
  <template v-else>
    <template v-if="roads.length">
      <p>
        <strong>{{ inTime }} of {{ foundRoads.length }}</strong> roads were {{ work }} in the last {{ hours === 1 ? 'hour' : `${hours} hours` }}.
        <template v-if="sums?.passes">In 24 hours: {{ km(sums.plowedKm) }} km plowed, {{ km(sums.treatedKm) }} km treated{{ spread(sums) ? ` with ${spread(sums)}` : '' }}.</template>
      </p>
      <table class="card">
        <thead><tr><th>Road</th><th>Plowed</th><th>Treated</th><th class="n opt" title="In the last 24 hours">Passes</th><th class="n opt" title="In the last 24 hours">Spread</th><th class="opt">Last vehicle</th></tr></thead>
        <tbody>
          <tr v-for="r in foundRoads.slice(page * SIZE, (page + 1) * SIZE)" :key="r.road.id" class="clickable" @click="open('road', r.road.id)">
            <td><i class="road-key" :class="r.state" :title="ROAD_STATE[r.state]"></i><RouterLink class="name" :to="{ query: { tab: 'roads', road: r.road.id } }" @click.stop>{{ r.road.name }}</RouterLink><small class="sub">{{ km(r.service.length / 1000) }} km</small></td>
            <td :title="when(r.plowedAt)">{{ r.plowedAt ? ago(r.plowedAt, now) : r.service.along.plowedShare || r.service.against?.plowedShare ? 'in part' : '' }}</td>
            <td :title="when(r.treatedAt)">{{ r.treatedAt ? ago(r.treatedAt, now) : r.service.along.treatedShare || r.service.against?.treatedShare ? 'in part' : '' }}</td>
            <td class="n opt">{{ r.sums.passes || '' }}</td><td class="n opt">{{ spread(r.sums) }}</td>
            <td class="opt">{{ r.lastVehicle }}<small v-if="r.lastPass" class="sub">{{ ago(r.lastPass, now) }}</small></td>
          </tr>
          <tr v-if="!foundRoads.length"><td colspan="6" class="empty">No road matches.</td></tr>
        </tbody>
      </table>
      <p class="hint">A road counts once 80 % of it was served, in both directions unless it is one-way.</p>
      <Pager v-model="page" :total="foundRoads.length" :size="SIZE" />
    </template>
    <p v-else-if="!ready" class="empty">Loading…</p>
    <section v-else class="card start">
      <h2>Add the first road</h2>
      <p>A road is an asset with the label <code>kind=road-segment</code> and a line on the map. Add it on the page <RouterLink to="/assets">Assets</RouterLink>, and draw it in the tab Position. From then on the passes of all vehicles of this workspace are kept, with what they plowed and spread.</p>
    </section>
  </template>

  <VehiclePanel v-if="vehicle && !editing" :key="vehicle.device.id" :vehicle="vehicle" @close="open('vehicle')" @edit="editing = vehicle" />
  <RoadServicePanel v-if="road" :key="road.road.id" :road="road" :hours="hours" @close="open('road')" />
  <VehicleForm v-if="editing" :vehicle="editing === 'new' ? undefined : editing" :vehicles="vehicles" :trackers="trackers" @close="editing = null" @saved="saved" />
</template>
