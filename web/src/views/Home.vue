<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Alarm, type Approval, type Dashboard, type Device } from '../api'
import { PULSE, countAlarms, openIncidents, waitingApprovals, pulseOf, starred } from '../attention'
import { useWorkspace, when } from '../composables'
import { SEVERITIES } from '../flows/alarm'
import { hasChildren, hasRole, pick, scope, tree } from '../workspace'
import { ago } from '../widgets/format'
import { mapsOf } from '../overview'
import PageHead from '../components/PageHead.vue'
import OverviewMap from '../components/OverviewMap.vue'
import OverviewMapsForm from '../components/OverviewMapsForm.vue'

const devices = ref<Device[]>([])
const alarms = ref<Alarm[]>([])
const dashboards = ref<Dashboard[]>([])
const live = ref<Approval[]>([]) // what automations did that is in effect
const { workspaces, current, error, ready, canEdit, attempt, reload } = useWorkspace(async (ws) => {
  const [d, a, b, l] = await Promise.all([api.listDevices({}, true), api.alarms(ws, { open: true, below: true, limit: 1000 }), api.dashboards(),
    api.approvals(ws, { live: true, below: true }).catch(() => [])])
  if (ws !== current.value) return
  ;[devices.value, alarms.value, dashboards.value, live.value] = [d, a, b, l]
})
const timer = setInterval(() => !document.hidden && reload(), 60000)
onUnmounted(() => clearInterval(timer))

const mine = computed(() => devices.value.filter((d) => scope.value.has(d.ownerWorkspace)))
const shared = computed(() => devices.value.filter((d) => d.access === 'shared').length)
const by = (list: Device[]) => {
  const n = { live: 0, quiet: 0, never: 0 }
  for (const d of list) n[pulseOf(d)]++
  return n
}
const pulse = computed(() => by(mine.value))
const quiet = computed(() =>
  mine.value.filter((d) => pulseOf(d) === 'quiet').sort((a, b) => b.lastSeen!.localeCompare(a.lastSeen!)),
)
const worstFirst = computed(() =>
  [...alarms.value].sort((a, b) => SEVERITIES.indexOf(b.severity) - SEVERITIES.indexOf(a.severity) || b.raisedAt.localeCompare(a.raisedAt)),
)
const bySeverity = computed(() =>
  [...SEVERITIES].reverse().map((s) => ({ s, n: alarms.value.filter((a) => a.severity === s).length })).filter((x) => x.n),
)
const boards = computed(() => {
  const list = dashboards.value.filter((d) => scope.value.has(d.ownerWorkspace) || starred.value.includes(d.id))
  return [...list].sort((a, b) => Number(starred.value.includes(b.id)) - Number(starred.value.includes(a.id)) || b.updatedAt.localeCompare(a.updatedAt))
})
const inside = computed(() =>
  tree.value
    .filter((t) => t.ws.id !== current.value && scope.value.has(t.ws.id))
    .map(({ ws }) => {
      const list = mine.value.filter((d) => d.ownerWorkspace === ws.id)
      return { ws, total: list.length, ...by(list), alarms: alarms.value.filter((a) => a.workspaceId === ws.id).length }
    }),
)
async function ack(a: Alarm) {
  await attempt(() => api.ackAlarm(a.id), 'Alarm acknowledged')
  countAlarms()
}
// Someone in no workspace can still have devices shared with them.
watch(ready, async () => {
  if (!current.value) devices.value = await api.listDevices().catch(() => [])
})
// Maps that dashboards of this workspace put here. The first one is shown
// until another is picked.
const maps = computed(() => mapsOf(dashboards.value, current.value))
const chosen = computed(() => maps.value.filter((m) => m.widget.options?.overview))
const mapKey = ref('')
const map = computed(() => chosen.value.find((m) => m.key === mapKey.value) ?? chosen.value[0])
const canChoose = computed(() => maps.value.some((m) => m.board.canEdit))
const choosing = ref(false)
const parts = computed(() => (['live', 'quiet', 'never'] as const).filter((k) => pulse.value[k]))
</script>

<template>
  <PageHead title="Overview" scoped>
    <template v-if="ready && mine.length && !map && canChoose" #actions><button class="secondary" @click="choosing = true">Show a map here</button></template>
  </PageHead>
  <OverviewMapsForm v-if="choosing" :boards="dashboards" @close="choosing = false" @saved="reload" />
  <p v-if="error" class="error">{{ error }}</p>

  <section v-if="ready && !error && !mine.length" class="card start">
    <h2>{{ workspaces.length ? 'Connect your first device' : 'Start with a workspace' }}</h2>
    <ol>
      <li :class="{ done: workspaces.length }">
        <strong>Create a workspace</strong> for your company, a client or a site.
        <RouterLink v-if="!workspaces.length" class="button small" :to="{ path: '/workspaces', query: { new: '1' } }">Create a workspace</RouterLink>
      </li>
      <li>
        <strong>Add a device.</strong> You get a token that it sends its readings with, over HTTP or MQTT.
        <RouterLink v-if="canEdit" class="button small" :to="{ path: '/devices', query: { new: '1' } }">Add a device</RouterLink>
      </li>
      <li>
        <strong>Or bring in data you already have</strong> from The Things Stack, ChirpStack or any webhook, with an
        <RouterLink to="/integrations">integration</RouterLink>.
      </li>
      <li>
        <strong>Install a <RouterLink to="/packs">starter pack</RouterLink></strong> to get dashboards and alarm rules for common jobs.
      </li>
    </ol>
    <p v-if="shared" class="hint">
      {{ shared }} device{{ shared === 1 ? ' is' : 's are' }} shared with you: <RouterLink :to="{ path: '/devices', query: { scope: 'shared' } }">see them</RouterLink>.
    </p>
  </section>

  <template v-else-if="ready && mine.length">
    <p v-if="openIncidents" class="card notice">
      <strong>{{ openIncidents === 1 ? 'One incident is' : `${openIncidents} incidents are` }} open.</strong>{{ ' ' }}
      <RouterLink to="/incidents">See {{ openIncidents === 1 ? 'it' : 'them' }}</RouterLink>
    </p>
    <p v-if="waitingApprovals" class="card notice">
      <strong>{{ waitingApprovals === 1 ? 'One action waits' : `${waitingApprovals} actions wait` }} for approval.</strong>{{ ' ' }}
      <RouterLink to="/approvals">Review {{ waitingApprovals === 1 ? 'it' : 'them' }}</RouterLink>
    </p>
    <p v-if="live.length" class="card notice">
      <strong>{{ live.length === 1 ? 'One automatic action is' : `${live.length} automatic actions are` }} in effect.</strong>{{ ' ' }}
      <RouterLink :to="{ path: '/approvals', query: { view: 'live' } }">See {{ live.length === 1 ? 'it' : 'them' }}</RouterLink>
    </p>
    <OverviewMap v-if="map" :key="map.key" :board="map.board" :widget="map.widget" :devices="devices">
      <select v-if="chosen.length > 1" aria-label="Map" :value="map.key" @change="mapKey = ($event.target as HTMLSelectElement).value">
        <option v-for="m in chosen" :key="m.key" :value="m.key">{{ m.name }}</option>
      </select>
      <h2 v-else>{{ map.widget.title || map.board.name }}</h2>
      <template #actions><button v-if="canChoose" class="link" @click="choosing = true">Choose maps</button></template>
    </OverviewMap>
    <div class="stats">
      <RouterLink to="/devices" class="card stat">
        <span>Devices</span><b>{{ mine.length.toLocaleString() }}</b>
        <span class="pulsebar" role="img" :aria-label="parts.map((k) => `${pulse[k]}: ${PULSE[k]}`).join('; ')">
          <i v-for="k in parts" :key="k" :class="k" :style="{ flex: pulse[k] }"></i>
        </span>
        <small>{{ pulse.live }} sending data</small>
      </RouterLink>
      <RouterLink :to="{ path: '/devices', query: { status: 'quiet' } }" class="card stat">
        <span title="No data for an hour, or for what the label quiet_after of a device says">Quiet</span><b>{{ pulse.quiet }}</b>
        <small>{{ pulse.never ? `and ${pulse.never} never sent data` : 'every device has sent data at least once' }}</small>
      </RouterLink>
      <RouterLink to="/alarms" class="card stat" :class="{ bad: alarms.length }">
        <span>Open alarms</span><b>{{ alarms.length }}</b>
        <small v-if="alarms.length"><span v-for="x in bySeverity" :key="x.s" class="pill" :class="'sev-' + x.s">{{ x.n }} {{ x.s }}</span></small>
        <small v-else>Nothing needs attention</small>
      </RouterLink>
    </div>

    <div class="cols">
      <section>
        <div class="section-head"><h2>Open alarms</h2><RouterLink to="/alarms">All alarms</RouterLink></div>
        <div class="card list">
          <div v-for="a in worstFirst.slice(0, 8)" :key="a.id" class="list-row">
            <span class="pill" :class="'sev-' + a.severity">{{ a.severity }}</span>
            <RouterLink class="grow-name" :to="{ path: '/devices', query: { device: a.resourceId } }">
              <strong>{{ a.resourceName }}</strong>
              <small>{{ a.ruleName }}<template v-if="hasChildren">, {{ a.workspaceName }}</template></small>
            </RouterLink>
            <small :title="when(a.raisedAt)">{{ ago(a.raisedAt) }}</small>
            <small v-if="a.ackedAt" class="muted">acknowledged</small>
            <button v-else-if="hasRole(a.workspaceId, 'editor')" class="secondary small" @click="ack(a)">Acknowledge</button>
          </div>
          <p v-if="!alarms.length" class="empty pad">No open alarms.</p>
        </div>
      </section>

      <section>
        <div class="section-head"><h2>Dashboards</h2><RouterLink to="/dashboards">All dashboards</RouterLink></div>
        <div class="card list">
          <RouterLink v-for="d in boards.slice(0, 8)" :key="d.id" class="list-row" :to="`/dashboards/${d.id}`">
            <span class="grow-name"><strong>{{ d.name }}</strong><small>{{ workspaces.find((w) => w.id === d.ownerWorkspace)?.name ?? 'shared with you' }}</small></span>
            <span v-if="starred.includes(d.id)" class="starred" title="Starred">★</span>
          </RouterLink>
          <p v-if="!boards.length" class="empty pad">No dashboards yet.</p>
        </div>
      </section>

      <section v-if="quiet.length">
        <div class="section-head"><h2>Recently gone quiet</h2><RouterLink :to="{ path: '/devices', query: { status: 'quiet' } }">All quiet devices</RouterLink></div>
        <div class="card list">
          <RouterLink v-for="d in quiet.slice(0, 6)" :key="d.id" class="list-row" :to="{ path: '/devices', query: { device: d.id } }">
            <i class="dot quiet"></i><span class="grow-name"><strong>{{ d.name }}</strong></span>
            <small :title="when(d.lastSeen)">last data {{ ago(d.lastSeen) }}</small>
          </RouterLink>
        </div>
      </section>

      <section v-if="inside.length">
        <h2>Workspaces inside</h2>
        <table class="card">
          <thead><tr><th>Workspace</th><th class="n">Devices</th><th class="n">Quiet</th><th class="n">Open alarms</th></tr></thead>
          <tbody>
            <tr v-for="w in inside" :key="w.ws.id">
              <td><button class="link" @click="pick(w.ws.id)">{{ w.ws.name }}</button></td>
              <td class="n">{{ w.total }}</td><td class="n">{{ w.quiet + w.never }}</td>
              <td class="n"><span :class="{ 'pill sev-major': w.alarms }">{{ w.alarms }}</span></td>
            </tr>
          </tbody>
        </table>
      </section>
    </div>
  </template>
</template>
