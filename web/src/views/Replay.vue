<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Building, type LogLine, type Marker, type Need, type Overview, type Relations, type ReplayLine as Line, type SystemDetail, type SystemRow } from '../api'
import { useWorkspace } from '../composables'
import { around, links, MOST } from '../relations'
import { STATUS, STATUSES } from '../systems'
import { ago } from '../widgets/format'
import { browserZone, fmtTime, parseLocal, wall } from '../widgets/timerange'
import BuildingFloors from '../components/BuildingFloors.vue'
import HelpButton from '../components/HelpButton.vue'
import Icon from '../components/Icon.vue'
import LandingMap from '../components/LandingMap.vue'
import NeedsList from '../components/NeedsList.vue'
import RelationDiagram from '../components/RelationDiagram.vue'
import ReplayLine from '../components/ReplayLine.vue'
import ReplayThing from '../components/ReplayThing.vue'
import StatusDot from '../components/StatusDot.vue'
import SystemView from '../components/SystemView.vue'

// Any moment of the past: the map, the relationships and the floors as they
// were, what needed someone, and what people did.
const route = useRoute()
const router = useRouter()
const zone = browserZone()
const HOUR = 3600_000
const SPANS: [number, string][] = [[1, '1 hour'], [2, '2 hours'], [6, '6 hours'], [24, '24 hours'], [72, '3 days'], [168, '7 days'], [720, '30 days']]
const iso = (t: number) => new Date(t).toISOString().replace(/\.\d+Z$/, 'Z')
const text = (q: unknown) => (typeof q === 'string' ? q : '')

// ---- the time that is looked at ----
const span = ref(SPANS.some(([h]) => h === Number(route.query.span)) ? Number(route.query.span) : route.query.at ? 6 : 24)
const end = ref(Date.now())
const at = ref(0) // the moment, 0 until one is chosen
const from = computed(() => end.value - span.value * HOUR)
const moment = computed(() => iso(at.value))
// Frames the time around a moment, with more after it than before.
function frame(t: number) {
  end.value = Math.min(Date.now(), t + span.value * HOUR * 0.65)
}
const whole = (t: number) => Math.floor(t / 10_000) * 10_000
// A link names the moment when something began, so it opens just after it.
const after = (t: number) => Math.ceil(t / 10_000) * 10_000
function seek(t: number) {
  at.value = whole(Math.max(from.value, Math.min(end.value, t)))
}
const asked = Date.parse(text(route.query.at))
if (asked && asked < Date.now()) {
  at.value = after(asked)
  frame(asked)
}
function setSpan(h: number) {
  const latest = Date.now() - end.value < 60_000
  span.value = h
  if (latest && at.value > Date.now() - h * HOUR) end.value = Date.now()
  else frame(at.value)
}
function shift(by: number) {
  const s = span.value * HOUR
  end.value = Math.min(Date.now(), end.value + by * s)
  seek(at.value + by * s)
}
const two = (n: number) => String(n).padStart(2, '0')
const field = computed(() => {
  const w = wall(at.value, zone)
  return `${w.y}-${two(w.m)}-${two(w.d)}T${two(w.h)}:${two(w.mi)}`
})
function typed(e: Event) {
  const t = parseLocal((e.target as HTMLInputElement).value, zone)
  if (Number.isNaN(t) || t > Date.now()) return
  if (t < from.value || t > end.value) frame(t)
  at.value = t
}
const spoken = computed(() => fmtTime(at.value, zone, { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))

// ---- what it was like ----
const line = ref<Line>()
const over = ref<Overview>()
const log = ref<LogLine[]>([])
const systems = ref<SystemRow[]>([])
const rel = ref<Relations>()
const buildings = ref<Building[]>([])
const loading = ref(false)
let run = 0
const { current, error, reload } = useWorkspace(async (ws) => {
  const [l, b] = await Promise.all([api.replay(ws, from.value, end.value), api.buildings(ws).then((x) => x.items).catch(() => [])])
  if (ws !== current.value) return
  line.value = l
  buildings.value = b.filter((x) => x.floors)
  if (!at.value) {
    // Nobody said when, so it starts at the last serious alarm.
    const last = l.alarms.filter((a) => ['critical', 'major'].includes(a.severity) && Date.parse(a.raisedAt) >= from.value).at(-1)
    at.value = whole(last ? Date.parse(last.raisedAt) + 60_000 : end.value - (span.value * HOUR) / 2)
  } else await look()
})
let lines = 0
watch([from, end], async () => {
  const mine = ++lines
  const l = await api.replay(current.value, from.value, end.value).catch((e) => ((error.value = (e as Error).message), undefined))
  if (mine === lines && l) line.value = l
})
async function look() {
  const ws = current.value
  const t = moment.value
  if (!ws || !at.value) return
  const mine = ++run
  loading.value = true
  try {
    const [o, l, y, r] = await Promise.all([
      api.overview(ws, {}, t),
      side.value === 'log' ? api.log(ws, { from: iso(from.value), to: iso(at.value + 1000), limit: '60' }).then((x) => x.items) : null,
      side.value === 'systems' ? api.systems(ws, {}, t) : null,
      view.value === 'relations' ? api.relations(ws, false, t) : null,
    ])
    if (mine !== run) return
    over.value = o
    if (l) log.value = l
    if (y) systems.value = y
    if (r) rel.value = r
    error.value = ''
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  } finally {
    if (mine === run) loading.value = false
  }
}
let wait = 0
let settled: Promise<unknown> = Promise.resolve()
watch(at, (_, before) => {
  clearTimeout(wait)
  if (playing.value || !before) settled = look()
  else wait = window.setTimeout(() => (settled = look(), keep()), 150)
})
// The address says the moment, so that it can be sent to somebody.
function keep() {
  router.replace({ query: { ...route.query, at: moment.value, span: String(span.value) } })
}
watch(span, () => at.value && keep())
watch(() => route.query.at, (q) => {
  const t = Date.parse(text(q))
  if (!t || after(t) === at.value || playing.value) return
  if (t < from.value || t > end.value) frame(t)
  at.value = after(t)
})

// ---- playing ----
const SPEEDS: [number, string][] = [[1, '1 min each second'], [5, '5 min each second'], [15, '15 min each second'], [60, '1 hour each second']]
const speed = ref(5)
const playing = ref(false)
const FRAME = 500
let gone = false
onUnmounted(() => ((gone = true), clearTimeout(wait), (playing.value = false)))
async function play() {
  if (playing.value) return void (playing.value = false)
  if (at.value >= whole(end.value)) at.value = whole(from.value)
  playing.value = true
  while (playing.value && !gone) {
    const start = Date.now()
    at.value = Math.min(whole(end.value), at.value + speed.value * 60_000 * (FRAME / 1000))
    await new Promise((r) => setTimeout(r, 0)) // the watchers see it first
    await Promise.all([settled, mapEl.value?.settled()])
    await new Promise((r) => setTimeout(r, Math.max(50, FRAME - (Date.now() - start))))
    if (at.value >= whole(end.value)) playing.value = false
  }
  if (!gone) keep()
}
const jumps = computed(() => {
  const all = [...(line.value?.alarms ?? []).flatMap((a) => [a.raisedAt, a.clearedAt]), ...(line.value?.incidents ?? []).flatMap((i) => [i.openedAt, i.closedAt])]
  // A moment holds what happened up to it, so it is the first one after.
  const times = all.flatMap((t) => (t ? [whole(Date.parse(t)) + 10_000] : []))
  return [...new Set(times)].filter((t) => t >= from.value && t <= end.value).sort((a, b) => a - b)
})
const next = computed(() => jumps.value.find((t) => t > at.value))
const previous = computed(() => jumps.value.filter((t) => t < at.value).at(-1))
function go(t?: number) {
  playing.value = false
  if (t !== undefined) seek(t)
}

// ---- where to look ----
const view = ref<'map' | 'relations' | 'floors'>('map')
const mapEl = ref<InstanceType<typeof LandingMap>>()
const area = ref<{ bounds?: number[] | null }>({})
let fitted = ''
watch(over, async (o) => {
  const ws = current.value
  if (!o || fitted === ws) return
  fitted = ws
  // Where nothing had a place yet, the map opens on where things are today.
  const bounds = o.totals.bounds ?? (await api.overview(ws, {}).catch(() => undefined))?.totals.bounds
  if (bounds && ws === current.value) area.value = { bounds }
})
const incidents = computed(() => (over.value?.needs ?? []).filter((n) => n.kind === 'incident' && n.lat !== undefined && n.lon !== undefined))
const counts = computed(() => STATUSES.map((s) => ({ s, systems: over.value?.totals.systems[s] ?? 0, devices: over.value?.totals.devices[s] ?? 0 })).filter((x) => x.systems || x.devices))
const building = ref('')
const house = computed(() => buildings.value.find((b) => b.id === building.value) ?? buildings.value[0])

const thing = computed(() => text(route.query.thing))
const systemId = computed(() => text(route.query.system))
const system = ref<SystemDetail>()
const group = ref<Marker[] | null>(null)
const open = (kind: string, id: string) => {
  group.value = null
  // A thing that was opened from its system goes back to it.
  router.push({ query: { at: moment.value, span: String(span.value), system: kind === 'system' ? id : systemId.value || undefined, thing: kind === 'system' ? undefined : id } })
}
const back = () => router.push({ query: { at: moment.value, span: String(span.value), system: (thing.value && systemId.value) || undefined } })
const all = computed(() => links(rel.value?.items ?? [], at.value))
const shownLinks = computed(() => (new Set(all.value.flatMap((l) => [l.from, l.to])).size > MOST && thing.value ? around(all.value, thing.value) : all.value))
const boxes = computed(() => new Set(shownLinks.value.flatMap((l) => [l.from, l.to])).size)

// ---- beside it ----
const side = ref<'needs' | 'log' | 'systems'>('needs')
watch([side, view], look)
watch(buildings, (b) => !b.length && view.value === 'floors' && (view.value = 'map'))
watch(current, () => ((over.value = undefined), (rel.value = undefined), (building.value = ''), (thing.value || systemId.value) && router.push({ query: { at: moment.value, span: String(span.value) } })))
const listed = computed(() => [...systems.value].sort((a, b) => STATUSES.indexOf(a.status) - STATUSES.indexOf(b.status) || a.name.localeCompare(b.name, undefined, { numeric: true })))
function pickNeed(n: Need) {
  mapEl.value?.go(n.lat, n.lon)
  if (n.kind === 'incident') return router.push(`/incidents/${n.id}`)
  if (n.id && ['system', 'device', 'asset'].includes(n.kind)) open(n.kind, n.id)
}
const clock = (t: string) => new Date(t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
const dayOf = (t: string) => new Date(t).toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })
</script>

<template>
  <div class="landing replay">
    <header class="landing-bar">
      <h1>Replay <HelpButton /></h1>
      <span class="landing-filters">
        <span class="segmented" role="group" aria-label="Show">
          <button type="button" :aria-pressed="view === 'map'" @click="view = 'map'">Map</button>
          <button type="button" :aria-pressed="view === 'relations'" @click="view = 'relations'">Relationships</button>
          <button v-if="buildings.length" type="button" :aria-pressed="view === 'floors'" @click="view = 'floors'">Floors</button>
        </span>
        <select v-if="view === 'floors' && buildings.length > 1" v-model="building" aria-label="Building"><option value="">{{ buildings[0]!.name }}</option><option v-for="b in buildings.slice(1)" :key="b.id" :value="b.id">{{ b.name }}</option></select>
      </span>
      <label class="replay-when">Go to <input type="datetime-local" :value="at ? field : ''" @change="typed" /></label>
      <select :value="span" aria-label="Time on the line" @change="setSpan(Number(($event.target as HTMLSelectElement).value))"><option v-for="[h, n] in SPANS" :key="h" :value="h">{{ n }}</option></select>
    </header>
    <p v-if="error" class="error landing-error" role="alert">{{ error }}</p>
    <div class="replay-top">
      <div class="replay-keys">
        <button type="button" class="secondary" :disabled="previous === undefined" title="To the alarm or incident before" aria-label="To the alarm or incident before" @click="go(previous)">⏮</button>
        <button type="button" class="replay-play" :aria-label="playing ? 'Pause' : 'Play'" @click="play">{{ playing ? 'Pause' : 'Play' }}</button>
        <button type="button" class="secondary" :disabled="next === undefined" title="To the next alarm or incident" aria-label="To the next alarm or incident" @click="go(next)">⏭</button>
        <strong class="replay-now" aria-live="off">{{ at ? spoken : '' }}</strong>
        <small v-if="at" class="muted">{{ ago(moment) }}</small>
        <span class="replay-more">
          <select v-model.number="speed" aria-label="Speed"><option v-for="[n, w] in SPEEDS" :key="n" :value="n">{{ w }}</option></select>
          <button type="button" class="link" @click="(playing = false, shift(-1))">‹ Earlier</button>
          <button type="button" class="link" :disabled="end > Date.now() - 60_000" @click="(playing = false, shift(1))">Later ›</button>
        </span>
      </div>
      <ReplayLine v-if="at" :from="from" :to="end" :at="at" :line="line" :step="speed * 60_000" @seek="(t) => ((playing = false), seek(t))" />
    </div>
    <div v-if="at" class="landing-body">
      <div class="landing-main" :class="{ 'replay-page': view !== 'map' }">
        <template v-if="view === 'map'">
          <LandingMap ref="mapEl" :workspace="current" :filter="{}" :at="moment" :picked="systemId" :view="area" :incidents="incidents" @pick="(m) => m.id && open(m.kind, m.id)" @group="(l) => (back(), (group = l))" @incident="(id) => router.push(`/incidents/${id}`)" @error="(m) => (error = m)" />
          <div class="landing-counts replay-counts"><span v-for="c in counts" :key="c.s" :title="STATUS[c.s].about"><StatusDot :status="c.s" /><b>{{ STATUS[c.s].name }}</b> <span v-if="c.systems">{{ c.systems.toLocaleString() }} system{{ c.systems === 1 ? '' : 's' }}</span> <span v-if="c.devices || !c.systems">{{ c.devices.toLocaleString() }} device{{ c.devices === 1 ? '' : 's' }}</span></span></div>
        </template>
        <template v-else-if="view === 'relations'">
          <p v-if="!rel" class="empty">Loading…</p>
          <p v-else-if="!shownLinks.length" class="empty">No relationships held at that time.</p>
          <p v-else-if="boxes > MOST" class="card notice">{{ boxes }} things are too many for one diagram. Pick one on the map first to see what hung together with it.</p>
          <RelationDiagram v-else :links="shownLinks" :things="rel.things" :picked="thing" :affected="[]" @pick="(id) => open('thing', id)" />
        </template>
        <BuildingFloors v-else-if="house" :key="house.id" :building="house.id" :tz="house.setup?.tz || zone" :at="moment" />
      </div>
      <aside class="landing-side" aria-label="What was going on">
        <template v-if="systemId && !thing">
          <div class="landing-side-head"><button type="button" class="link" @click="back">‹ Back</button><RouterLink :to="`/systems/${systemId}`">As it is now</RouterLink></div>
          <h2>{{ system?.id === systemId ? system.name : '' }}</h2>
          <SystemView :id="systemId" :at="moment" @loaded="(y) => (system = y)" @open="(id) => open('thing', id)" />
        </template>
        <template v-else-if="thing">
          <div class="landing-side-head"><button type="button" class="link" @click="back">‹ Back</button><RouterLink :to="`/devices/${thing}`">As it is now</RouterLink></div>
          <ReplayThing :id="thing" :at="moment" :from="from" :to="end" @pick="(id) => open('thing', id)" @seek="(t) => go(t + 10_000)" />
        </template>
        <template v-else-if="group">
          <div class="landing-side-head"><button type="button" class="link" @click="group = null">‹ Back</button></div>
          <h2>At this place</h2>
          <ul class="needs"><li v-for="m in group" :key="m.id"><button type="button" @click="m.id && open(m.kind, m.id)"><StatusDot :status="m.status" /><span class="grow-name"><strong>{{ m.name }}</strong><span>{{ [m.type, m.label].filter(Boolean).join(' · ') }}</span></span></button></li></ul>
        </template>
        <template v-else>
          <div class="tabs" role="tablist">
            <button type="button" role="tab" :aria-selected="side === 'needs'" @click="side = 'needs'">Needed attention <small>{{ over?.needsCount || '' }}</small></button>
            <button type="button" role="tab" :aria-selected="side === 'log'" @click="side = 'log'">What happened</button>
            <button type="button" role="tab" :aria-selected="side === 'systems'" @click="side = 'systems'">Systems</button>
          </div>
          <NeedsList v-if="side === 'needs'" :needs="over?.needs ?? []" :count="over?.needsCount ?? 0" :ready="!!over" :filtered="false" :at="moment" @pick="pickNeed" />
          <template v-else-if="side === 'log'">
            <ul class="needs replay-log">
              <li v-for="l in log" :key="l.id"><button type="button" title="Go to this moment" @click="go(whole(Date.parse(l.at)) + 10_000)">
                <span class="replay-clock"><b>{{ clock(l.at) }}</b><small>{{ dayOf(l.at) }}</small></span>
                <span class="grow-name"><strong><i v-if="l.severity" class="pill" :class="`sev-${l.severity}`">{{ l.status || l.kind }}</i><i v-else class="pill">{{ l.kind }}</i> {{ l.text }}</strong><span>{{ [l.deviceName, l.by].filter(Boolean).join(', ') }}</span></span>
              </button></li>
              <li v-if="!log.length" class="empty pad">Nothing yet at that time.</li>
            </ul>
          </template>
          <ul v-else class="needs">
            <li v-for="y in listed.slice(0, 300)" :key="y.id"><button type="button" @click="(mapEl?.go(y.lat, y.lon), open('system', y.id))"><StatusDot :status="y.status" /><span class="grow-name"><strong>{{ y.name }}</strong><span>{{ [y.label || STATUS[y.status].name, y.type].filter(Boolean).join(' · ') }}</span></span></button></li>
            <li v-if="!listed.length" class="empty pad">No systems.</li>
          </ul>
        </template>
      </aside>
    </div>
    <p v-else-if="!error" class="empty pad"><Icon name="replay" /> Loading…</p>
  </div>
</template>
