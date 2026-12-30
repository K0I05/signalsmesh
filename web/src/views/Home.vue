<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Device, type MapFilter, type MapView, type Marker, type Need, type Overview, type Status, type SystemDetail, type SystemRow } from '../api'
import { useWorkspace } from '../composables'
import { STATUS, STATUSES, filterOf, isFiltered, queryOf, type Query } from '../systems'
import { currentWorkspace, hasRole, nameOf, pick, scope } from '../workspace'
import HelpButton from '../components/HelpButton.vue'
import AssetPanel from '../components/AssetPanel.vue'
import DevicePanel from '../components/DevicePanel.vue'
import LandingMap from '../components/LandingMap.vue'
import NeedsList from '../components/NeedsList.vue'
import OverviewSummary from '../components/OverviewSummary.vue'
import StatusDot from '../components/StatusDot.vue'
import SystemView from '../components/SystemView.vue'
import ViewsMenu from '../components/ViewsMenu.vue'

// The page people start on: a map of all systems and devices, and beside it
// what needs someone. The summary has the counts and lists without a map.
const route = useRoute()
const router = useRouter()

const over = ref<Overview>()
const systems = ref<SystemRow[]>([])
const tick = ref(0)
const filter = computed<MapFilter>(() => filterOf(route.query))
const filtered = computed(() => isFiltered(filter.value))
let run = 0
const { current, error, ready, reload } = useWorkspace(async (ws) => {
  const mine = ++run
  const [o, l] = await Promise.all([api.overview(ws, filter.value), side.value === 'systems' ? api.systems(ws, filter.value) : null])
  if (mine !== run) return
  over.value = o
  if (l) systems.value = l
  tick.value++
})
const timer = setInterval(() => !document.hidden && shown.value === 'map' && reload(), 10000)
onUnmounted(() => clearInterval(timer))
function setFilter(f: MapFilter, more: Query = {}) {
  router.replace({ query: { ...queryOf(f), ...more } as never })
}
watch(() => JSON.stringify(filter.value), () => ready.value && reload())

// ---- map or summary ----
const KEY = 'signalsmesh.overview'
const wanted = ref(localStorage.getItem(KEY) ?? '')
function choose(v: 'map' | 'summary') {
  wanted.value = v
  localStorage.setItem(KEY, v)
  if (v === 'map') reload()
}
const sum = (n?: Partial<Record<Status, number>>) => Object.values(n ?? {}).reduce((a, b) => a + b, 0)
const incidents = computed(() => (over.value?.needs ?? []).filter((n) => n.kind === 'incident' && n.lat !== undefined && n.lon !== undefined))
const anything = computed(() => over.value && (incidents.value.length || sum(over.value.totals.systems) + sum(over.value.totals.devices) + sum(over.value.totals.assets) > 0 || filtered.value))
// Without anything that has a place, a map says nothing.
const shown = computed(() => (!over.value ? '' : !anything.value ? 'summary' : wanted.value || (over.value.totals.placed || incidents.value.length || filtered.value ? 'map' : 'summary')))

// ---- where the map looks ----
const mapEl = ref<InstanceType<typeof LandingMap>>()
const view = ref<{ center?: number[]; zoom?: number; bounds?: number[] | null }>({})
let fitted = '' // what the map was last fitted to
watch(over, (o) => {
  // A label or a type picks a part of the map; a status or a word does not.
  const what = JSON.stringify([current.value, filter.value.labels, filter.value.systemType, filter.value.deviceType])
  if (!o || what === fitted) return
  fitted = what
  if (saved) {
    view.value = saved
    saved = null
  } else if (o.totals.bounds) view.value = { bounds: o.totals.bounds }
  else if (incidents.value.length) {
    // Those who only follow an incident of others look at where it is.
    const [lat, lon] = [incidents.value.map((n) => n.lat!), incidents.value.map((n) => n.lon!)]
    view.value = { bounds: [Math.min(...lat), Math.min(...lon), Math.max(...lat), Math.max(...lon)] }
  } else fitted = ''
})
let saved: { center: number[]; zoom?: number } | null = null
function showView(v: MapView | null, first: boolean) {
  if (first && (!v || filtered.value)) return // an address with a filter says what to show
  const { center, zoom, ...f } = v?.spec ?? {}
  saved = center ? { center, zoom } : null
  fitted = ''
  if (JSON.stringify(filterOf(queryOf(f))) === JSON.stringify(filter.value)) {
    // Only the place differs, so nothing else makes the map move.
    if (over.value) reload()
  } else setFilter(f)
}
const viewNow = () => ({ ...filter.value, ...mapEl.value?.where() })

// ---- filters ----
const FIRST = 2
const allLabels = ref(false)
const facets = computed(() => {
  const list = over.value?.facets.labels ?? []
  const used = filter.value.labels ?? {}
  return allLabels.value ? list : list.filter((f, i) => i < FIRST || used[f.key] !== undefined)
})
function setLabel(key: string, value: string) {
  const labels = { ...filter.value.labels }
  if (value) labels[key] = value
  else delete labels[key]
  setFilter({ ...filter.value, labels: Object.keys(labels).length ? labels : undefined })
}
const type = computed(() => (filter.value.systemType ? `s:${filter.value.systemType}` : filter.value.deviceType ? `d:${filter.value.deviceType}` : ''))
const setType = (v: string) => setFilter({ ...filter.value, systemType: v.startsWith('s:') ? v.slice(2) : undefined, deviceType: v.startsWith('d:') ? v.slice(2) : undefined })
function toggle(s: Status) {
  const now = filter.value.statuses ?? []
  setFilter({ ...filter.value, statuses: now.includes(s) ? now.filter((x) => x !== s) : [...now, s] })
}
const words = ref('')
watch(() => filter.value.q, (q) => (words.value = q ?? ''), { immediate: true })
const counts = computed(() =>
  STATUSES.map((s) => ({ s, systems: over.value?.totals.systems[s] ?? 0, devices: over.value?.totals.devices[s] ?? 0, on: filter.value.statuses?.includes(s) })).filter((x) => x.systems || x.devices || x.on),
)

// ---- beside the map ----
const side = ref<'needs' | 'systems'>('needs')
watch(side, () => reload())
const RANK = (y: SystemRow) => STATUSES.indexOf(y.status)
const listed = computed(() => [...systems.value].sort((a, b) => RANK(a) - RANK(b) || a.name.localeCompare(b.name, undefined, { numeric: true })))
const group = ref<Marker[] | null>(null)
const systemId = computed(() => (typeof route.query.system === 'string' ? route.query.system : ''))
const system = ref<SystemDetail>()
const showSystem = (id: string) => router.push({ query: { ...route.query, system: id } })
function back() {
  const { system: _, ...query } = route.query
  router.replace({ query })
}
const opened = ref<Device | null>(null)
async function openThing(kind: string, id: string) {
  if (kind === 'system') return showSystem(id)
  error.value = ''
  try {
    opened.value = await api.getResource(id)
  } catch (e) {
    error.value = (e as Error).message
  }
}
function pickMarker(m: Marker) {
  if (m.id) openThing(m.kind, m.id)
}
function pickNeed(n: Need) {
  if (n.kind === 'approval') return router.push('/approvals')
  if (n.kind === 'incident') return router.push(`/incidents/${n.id}`)
  if (n.kind === 'calibration') {
    if (n.workspaceId !== current.value && nameOf(n.workspaceId)) pick(n.workspaceId)
    return router.push({ path: '/calibrations', query: { state: 'due' } })
  }
  if (n.kind === 'quiet') {
    if (n.workspaceId !== current.value && nameOf(n.workspaceId)) pick(n.workspaceId)
    return router.push({ path: '/devices', query: { status: 'quiet' } })
  }
  mapEl.value?.go(n.lat, n.lon)
  openThing(n.kind, n.id!)
}
const unplaced = computed(() => (over.value?.totals.unplaced.devices ?? 0) + (over.value?.totals.unplaced.systems ?? 0))
const mayAdd = computed(() => [...scope.value].some((id) => hasRole(id, 'editor')))
</script>

<template>
  <div v-if="shown !== 'map'" class="landing-summary">
    <header class="page-head">
      <div>
        <p v-if="currentWorkspace" class="page-scope">{{ currentWorkspace.name }}</p>
        <h1>Overview <HelpButton /></h1>
      </div>
      <div v-if="anything" class="page-actions">
        <span class="segmented" role="group" aria-label="Show"><button type="button" aria-pressed="false" @click="choose('map')">Map</button><button type="button" aria-pressed="true">Summary</button></span>
      </div>
    </header>
    <p v-if="error" class="error">{{ error }}</p>
    <OverviewSummary v-if="shown || (ready && !error)" />
  </div>

  <div v-else class="landing">
    <header class="landing-bar">
      <h1>Overview <HelpButton /></h1>
      <div class="landing-filters">
        <select :value="type" aria-label="What to show" @change="setType(($event.target as HTMLSelectElement).value)">
          <option value="">Systems and devices</option>
          <optgroup v-if="over?.facets.systemTypes.length" label="Systems">
            <option v-for="t in over.facets.systemTypes" :key="t.value" :value="`s:${t.value}`">{{ t.value }} ({{ t.count }})</option>
          </optgroup>
          <optgroup v-if="over?.facets.deviceTypes.length" label="Devices">
            <option v-for="t in over.facets.deviceTypes" :key="t.value" :value="`d:${t.value}`">{{ t.value }} ({{ t.count }})</option>
          </optgroup>
        </select>
        <select v-for="f in facets" :key="f.key" :value="filter.labels?.[f.key] ?? ''" :aria-label="f.key" @change="setLabel(f.key, ($event.target as HTMLSelectElement).value)">
          <option value="">Any {{ f.key.replace(/[._-]/g, ' ') }}</option>
          <option v-for="v in f.values" :key="v.value" :value="v.value">{{ v.value }} ({{ v.count }})</option>
        </select>
        <button v-if="(over?.facets.labels.length ?? 0) > FIRST" type="button" class="link" @click="allLabels = !allLabels">{{ allLabels ? 'Fewer' : 'More' }} filters</button>
        <input v-model="words" type="search" placeholder="Name" aria-label="Only with this in the name" @change="setFilter({ ...filter, q: words.trim() || undefined })" />
        <button v-if="filtered" type="button" class="link" @click="setFilter({})">Clear</button>
      </div>
      <RouterLink class="link" to="/replay" title="Go back to any moment">Replay</RouterLink>
      <ViewsMenu :workspace="current" :now="viewNow" @show="showView" />
      <span class="segmented" role="group" aria-label="Show"><button type="button" aria-pressed="true">Map</button><button type="button" aria-pressed="false" @click="choose('summary')">Summary</button></span>
    </header>
    <p v-if="error" class="error landing-error" role="alert">{{ error }}</p>
    <div class="landing-body">
      <div class="landing-main">
        <LandingMap ref="mapEl" :workspace="current" :filter="filter" :tick="tick" :picked="systemId" :view="view" @pick="pickMarker" @group="(l) => ((group = l), systemId && back())" @error="(m) => (error = m)" :incidents="incidents" @incident="(id) => router.push(`/incidents/${id}`)" @work="(id) => router.push({ path: '/work-zones', query: { zone: id } })" />
        <div class="landing-counts" role="group" aria-label="Only with this status">
          <button v-for="c in counts" :key="c.s" type="button" :aria-pressed="!!c.on" :title="STATUS[c.s].about" @click="toggle(c.s)">
            <StatusDot :status="c.s" /><b>{{ STATUS[c.s].name }}</b>
            <span v-if="c.systems">{{ c.systems.toLocaleString() }} system{{ c.systems === 1 ? '' : 's' }}</span>
            <span v-if="c.devices || !c.systems">{{ c.devices.toLocaleString() }} device{{ c.devices === 1 ? '' : 's' }}</span>
          </button>
        </div>
      </div>
      <aside class="landing-side" aria-label="Beside the map">
        <template v-if="systemId">
          <div class="landing-side-head">
            <button type="button" class="link" @click="back">‹ Back</button>
            <RouterLink :to="`/systems/${systemId}`">Full page</RouterLink>
          </div>
          <h2>{{ system?.id === systemId ? system.name : '' }}</h2>
          <SystemView :id="systemId" @loaded="(y) => (system = y)" @changed="reload" />
        </template>
        <template v-else-if="group">
          <div class="landing-side-head"><button type="button" class="link" @click="group = null">‹ Back</button></div>
          <h2>At this place</h2>
          <ul class="needs">
            <li v-for="m in group" :key="m.id">
              <button type="button" @click="pickMarker(m)"><StatusDot :status="m.status" /><span class="grow-name"><strong>{{ m.name }}</strong><span>{{ [m.type, m.label].filter(Boolean).join(' · ') }}</span></span></button>
            </li>
          </ul>
        </template>
        <template v-else>
          <div class="tabs" role="tablist">
            <button type="button" role="tab" :aria-selected="side === 'needs'" @click="side = 'needs'">Needs attention <small>{{ over?.needsCount || '' }}</small></button>
            <button type="button" role="tab" :aria-selected="side === 'systems'" @click="side = 'systems'">Systems <small>{{ sum(over?.totals.systems) || '' }}</small></button>
          </div>
          <NeedsList v-if="side === 'needs'" :needs="over?.needs ?? []" :count="over?.needsCount ?? 0" :ready="!!over" :filtered="filtered" @pick="pickNeed" />
          <ul v-else class="needs">
            <li v-for="y in listed.slice(0, 300)" :key="y.id">
              <button type="button" @click="(mapEl?.go(y.lat, y.lon), showSystem(y.id))">
                <StatusDot :status="y.status" />
                <span class="grow-name"><strong>{{ y.name }}</strong><span>{{ [y.label || STATUS[y.status].name, y.type].filter(Boolean).join(' · ') }}</span></span>
              </button>
            </li>
            <li v-if="listed.length > 300" class="empty pad">and {{ listed.length - 300 }} more. Filter to see them.</li>
            <li v-if="!listed.length" class="empty pad">{{ filtered ? 'No system fits the filter.' : 'No systems yet. A system is equipment that does one job, such as a high wind warning, shown as one item.' }}
              <RouterLink v-if="mayAdd && !filtered" to="/systems">Set one up</RouterLink></li>
          </ul>
          <p v-if="unplaced" class="hint pad">{{ unplaced.toLocaleString() }} not on the map: nothing says where {{ unplaced === 1 ? 'it is' : 'they are' }}. Give a device a position under Attributes, or let it send latitude and longitude.</p>
        </template>
      </aside>
    </div>
    <AssetPanel v-if="opened?.kind === 'asset'" :key="opened.id" :asset="opened" @close="opened = null" @changed="reload" />
    <DevicePanel v-else-if="opened" :key="opened.id" :device="opened" @close="opened = null" @changed="reload" />
  </div>
</template>
