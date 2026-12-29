<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, formatLabels, parseLabels, type Command, type Device, type DeviceControl, type DeviceFeed, type DeviceType, type Point, type Widget } from '../api'
import { confirm, copyText, say } from '../dialogs'
import { debounce, useLive, type Change } from '../live'
import { pulseOf, PULSE } from '../attention'
import { hasRole, nameOf, workspaces } from '../workspace'
import { when } from '../composables'
import { protocolName } from '../edge'
import { doubt, doubtful, MARK } from '../quality'
import { ago, fmt, toNumber } from '../widgets/format'
import { browserZone, resolveRange } from '../widgets/timerange'
import ChartWidget from '../widgets/ChartWidget.vue'
import AttributesPanel from './AttributesPanel.vue'
import BeaconPanel from './BeaconPanel.vue'
import EdgeSettings from './EdgeSettings.vue'
import DeviceTags from './DeviceTags.vue'
import CalibrationPanel from './CalibrationPanel.vue'
import CameraPanel from './CameraPanel.vue'
import ForecastPanel from './ForecastPanel.vue'
import RadarPanel from './RadarPanel.vue'
import LightingPanel from './LightingPanel.vue'
import LoRaWANPanel from './LoRaWANPanel.vue'
import PicturesPanel from './PicturesPanel.vue'
import QualityPanel from './QualityPanel.vue'
import RampPanel from './RampPanel.vue'
import RoadsidePanel from './RoadsidePanel.vue'
import MasterPanel from './MasterPanel.vue'
import SignalPanel from './SignalPanel.vue'
import SignPanel from './SignPanel.vue'
import StationPanel from './StationPanel.vue'
import WindPanel from './WindPanel.vue'
import Modal from './Modal.vue'

// Everything about one device, beside the list it was opened from.
const props = defineProps<{ device: Device; start?: Tab }>()
const emit = defineEmits<{ close: []; changed: [] }>()
const owned = computed(() => props.device.access === 'owner')
const canEdit = computed(() => owned.value && hasRole(props.device.ownerWorkspace, 'editor'))
const error = ref('')
const loading = ref(true)
// Kinds of devices that stand outside, where rain matters.
const OUTSIDE = ['road-weather', 'weather-station', 'message-sign', 'camera', 'beacon', 'vehicle-detector']
const TABS = { readings: 'Readings', quality: 'Quality', calibration: 'Calibration', pictures: 'Pictures', attributes: 'Attributes', commands: 'Commands', sign: 'Sign', beacon: 'Beacon', wind: 'Wind warning', ramp: 'Ramp meter', station: 'Station', forecast: 'Road forecast', radar: 'Radar', lighting: 'Lighting', roadside: 'Roadside unit', signal: 'Signal', master: 'Signals', lorawan: 'LoRaWAN', edge: 'Connection', settings: 'Settings' }
type Tab = keyof typeof TABS
const tab = ref<Tab>(props.start ?? 'readings')
// Tabs that only some devices have.
const has: Partial<Record<Tab, () => boolean>> = {
  settings: () => canEdit.value,
  edge: () => !!edge.value?.device || !!edge.value?.file || !!edge.value?.isNode,
  quality: () => Object.values(latest.value).some((p) => p.mark) || props.device.labels?.kind === 'road-weather',
  calibration: () => owned.value && !feed.value?.feed,
  commands: () => !feed.value?.feed && (owned.value || !!canCommand.value),
  sign: () => !!latest.value.message_multi,
  beacon: () => (!!latest.value.wanted && !!latest.value.reasons) || (!!latest.value.flashing && !!latest.value.answering),
  wind: () => !!latest.value.wind_state && !!latest.value.beacons_on,
  ramp: () => !!latest.value['mainline.flow'],
  station: () => isStation.value,
  forecast: () => !!latest.value['pavement1.surface_temperature'] || !!latest.value['forecast.ice_soon'] || props.device.labels?.kind === 'road-weather',
  radar: () => latest.value['radar.soon'] !== undefined || latest.value.latitude !== undefined || OUTSIDE.includes(props.device.labels?.kind ?? ''),
  lighting: () => !!latest.value.luminaires,
  roadside: () => !!latest.value.stored_messages,
  signal: () => !!latest.value.phases_green,
  master: () => Object.keys(latest.value).some((k) => /^section\d+\.mode$/.test(k)),
}
const tabs = computed(() => (Object.keys(TABS) as Tab[]).filter((t) => has[t]?.() ?? true))
// A public station is only read: it has no token and takes no commands.
const feed = ref<DeviceFeed>()
// The edge node that reads it, if its setup is in the app.
const edge = ref<Awaited<ReturnType<typeof api.deviceEdge>>>()
// Whether this person may send commands. A share that does not include them
// leaves out what was sent, too.
const canCommand = ref<boolean>()
const CONTROLS: Tab[] = ['sign', 'beacon', 'wind', 'ramp', 'station', 'lighting', 'roadside', 'signal', 'master']
// A road weather station (NTCIP 1204).
const isStation = computed(() => !!latest.value.fault_count && !!(latest.value.temperature || latest.value.wind_avg_speed || latest.value.road_surface_min))

async function run(fn: () => Promise<unknown>, done = '') {
  error.value = ''
  try {
    await fn()
    if (done) say(done)
    return true
  } catch (e) {
    error.value = (e as Error).message
    return false
  }
}

const types = ref<DeviceType[]>([])
const type = computed(() => types.value.find((t) => t.id === props.device.deviceTypeId))
const cmdNames = computed(() => (type.value?.spec.commands ?? []).map((c) => c.name))
onMounted(async () => {
  await Promise.all([
    run(async () => (latest.value = await api.latest(props.device.id))),
    refreshCommands(),
    api.getResource(props.device.id).then((d) => (canCommand.value = d.canCommand)).catch(() => {}),
    loadControl(),
    api.deviceFeed(props.device.id).then((f) => (feed.value = f)).catch(() => {}),
    owned.value && api.deviceEdge(props.device.id).then((e) => (edge.value = e)).catch(() => {}),
    owned.value && api.deviceTypes(props.device.ownerWorkspace).then((t) => (types.value = t)).catch(() => {}),
  ])
  loading.value = false
})

// What stands in the way of commands: tags, and interlocks of its type.
const control = ref<DeviceControl>()
async function loadControl() {
  control.value = await api.control(props.device.id).catch(() => control.value)
}
const locks = computed(() => control.value?.interlocks ?? [])
const stopped = computed(() => !!control.value?.tags.some((t) => t.kind === 'stop'))

// ---- readings ----
const latest = ref<Record<string, Point>>({})
const streams = computed(() => Object.keys(latest.value).sort())
const unitOf = (s: string) => type.value?.spec.streams.find((x) => x.name === s)?.unit ?? (s === 'image' ? 'kB' : feed.value?.units?.[s])
const drawable = (s: string) => typeof latest.value[s]?.value !== 'object' && toNumber(latest.value[s]?.value) !== null
const picked = ref('')
const stream = computed(() => (picked.value && latest.value[picked.value] ? picked.value : (streams.value.find(drawable) ?? '')))
const range = ref('24h')
const zone = browserZone()
const tick = ref(0)
const span = computed(() => (void tick.value, resolveRange(range.value, zone)))
const chart = computed<Widget>(() => ({ id: 'device', type: 'chart', x: 0, y: 0, w: 12, h: 4, source: {}, streams: [stream.value], options: { unit: unitOf(stream.value) } }))
const names = computed(() => ({ [props.device.id]: props.device.name }))
const show = (s: string) => fmt(latest.value[s]!.value, { options: { unit: unitOf(s) } } as Widget)

// Live: values, attributes and commands update as they change.
const attrBump = ref(0)
const pictures = computed(() => (void tick.value, Date.parse(latest.value.image?.ts ?? '') || 0)) // changes with each new one
const reloadLatest = debounce(async () => {
  latest.value = await api.latest(props.device.id).catch(() => latest.value)
  tick.value++
  if (locks.value.length) loadControl()
}, 1000)
function onLive(c: Change) {
  if (c.k === 'data') reloadLatest()
  else if (c.k === 'command') refreshCommands()
  else if (c.k === 'tag') loadControl()
  else if (c.k === 'attributes') attrBump.value++
}
useLive(computed(() => [props.device.id]), onLive, () => {
  reloadLatest()
  refreshCommands()
  loadControl()
  attrBump.value++
})

// The Station tab shows values without their marks, so it says once that some are in doubt.
const doubted = computed(() => {
  const n = (m: string) => Object.entries(latest.value).filter(([s, p]) => p.mark === m && !s.startsWith('quality.')).length
  const [bad, suspect] = [n('bad'), n('suspect')]
  return bad || suspect ? `${[bad && `${bad} bad`, suspect && `${suspect} suspect`].filter(Boolean).join(' and ')} reading${bad + suspect === 1 ? '' : 's'} here.` : ''
})

// ---- commands ----
const commands = ref<Command[]>([])
const cmd = ref({ name: '', params: '{}', ttl: '', reason: '' })
// What holds without a time limit. An interlock shortens any limit to the age it accepts of a reading.
const giveUp = computed(() =>
  locks.value.some((l) => l.command === cmd.value.name) ? 'by interlock' : /^(write|modbus_write|ptz|snapshot)$/.test(cmd.value.name) ? '5m' : '1h')
async function refreshCommands() {
  commands.value = await api.commands(props.device.id).catch(() => commands.value)
}
async function sendCommand() {
  let params: unknown
  try {
    params = cmd.value.params.trim() ? JSON.parse(cmd.value.params) : {}
  } catch {
    error.value = 'Parameters must be a JSON object.'
    return
  }
  if (await run(() => api.sendCommand(props.device.id, { name: cmd.value.name, params, ttl: cmd.value.ttl.trim() || undefined, reason: cmd.value.reason }), 'Command queued')) refreshCommands()
}
const cancelCommand = async (c: Command) =>
  (await run(() => api.cancelCommand(c.id), c.status === 'sent' ? 'Cancelled, but the device already has it and may still do it' : 'Cancelled')) && refreshCommands()
const short = (v: unknown) => {
  const t = JSON.stringify(v)
  return t.length > 60 ? t.slice(0, 57) + '…' : t
}
const showResult = (c: Command) => (c.error ? c.error : c.result === undefined ? '' : JSON.stringify(c.result))

// ---- settings ----
const form = ref({ name: '', labels: '', typeId: '' })
watch(() => props.device, (d) => (form.value = { name: d.name, labels: formatLabels(d.labels), typeId: d.deviceTypeId ?? '' }), { immediate: true })
const save = async () =>
  (await run(
    () => api.updateDevice(props.device.id, { name: form.value.name, labels: parseLabels(form.value.labels), deviceTypeId: form.value.typeId }),
    'Changes saved',
  )) && emit('changed')
const token = ref('')
async function newToken() {
  if (await confirm(`Make a new token for ${props.device.name}?`, { text: 'The old one stops working right away, so the device goes quiet until it has the new one.', action: 'Make a new token' }))
    await run(async () => (token.value = (await api.newDeviceToken(props.device.id)).token))
}
const moveTo = ref('')
const moveToken = ref(false)
const moveTargets = computed(() =>
  hasRole(props.device.ownerWorkspace, 'admin') ? workspaces.value.filter((w) => w.id !== props.device.ownerWorkspace && hasRole(w.id, 'admin')) : [],
)
async function move() {
  const d = props.device
  const to = nameOf(moveTo.value)
  if (!(await confirm(`Move ${d.name} to ${to}?`, {
    text: 'Its history moves too. Shares made for this device end.' + (moveToken.value ? ' Its access token stops working right away, so it goes quiet until it has the new one.' : ''), action: 'Move', danger: false,
  }))) return
  await run(async () => {
    const res = await api.moveDevice(d.id, moveTo.value, moveToken.value)
    moveTo.value = ''
    moveToken.value = false
    if (res.token) token.value = res.token
    say(`${d.name} now belongs to ${to}.` + (res.typeCleared ? ' Its device type is not available there, so it was removed.' : ''))
    emit('changed')
  })
}
async function remove() {
  if (!(await confirm(`Delete ${props.device.name}?`, { text: 'All its data goes too. This cannot be undone.' }))) return
  if (await run(() => api.deleteDevice(props.device.id), `Deleted ${props.device.name}`)) {
    emit('close')
    emit('changed')
  }
}
</script>

<template>
  <Modal :title="device.name" side v-model:error="error" @close="emit('close')">
    <p class="facts">
      <template v-if="owned"><i class="dot" :class="pulseOf(device)"></i>{{ device.lastSeen ? `Last data ${ago(device.lastSeen)}` : PULSE.never }}<span aria-hidden="true">·</span></template>
      <span>{{ nameOf(device.ownerWorkspace) || 'Shared by another workspace' }}</span>
      <template v-if="type"><span aria-hidden="true">·</span><RouterLink :to="{ path: '/device-types', query: { type: type.id } }" title="Its device type: streams, units and commands">{{ type.name }}</RouterLink></template>
      <span v-for="(v, k) in device.labels" :key="k" class="tag">{{ k }}={{ v }}</span>
    </p>
    <DeviceTags :device="device.id" :name="device.name" :control="control" @changed="loadControl(), refreshCommands()" />
    <div class="tabs" role="tablist">
      <button v-for="t in tabs" :key="t" type="button" role="tab" :aria-selected="tab === t" @click="tab = t">{{ TABS[t] }}</button>
    </div>

    <p v-if="canCommand === false && CONTROLS.includes(tab)" class="hint">You can see this device, but not send commands to it.</p>

    <template v-if="tab === 'readings'">
      <p v-if="feed?.from" class="hint">
        A public station, read every {{ Math.round(feed.from.every / 60) }} minutes. <a :href="feed.from.creditUrl" target="_blank" rel="noopener">{{ feed.from.credit }}</a>
      </p>
      <p v-if="feed?.feed?.problem" class="card notice">No new readings: {{ feed.feed.problem }}. Looked {{ ago(feed.feed.checkedAt) }}.</p>
      <template v-if="stream">
        <div class="section-head">
          <strong>{{ stream }}</strong>
          <span class="segmented" role="group" aria-label="Time range">
            <button v-for="r in ['1h', '24h', '7d', '30d']" :key="r" type="button" :aria-pressed="range === r" @click="range = r">{{ r }}</button>
          </span>
        </div>
        <div class="panel-chart">
          <ChartWidget :key="stream" :widget="chart" :device-ids="[device.id]" :names="names" :window="span" :timezone="zone" :tick="tick" :editing="false" />
        </div>
      </template>
      <table>
        <thead><tr><th>Stream</th><th class="n">Latest</th><th>When</th></tr></thead>
        <tbody>
          <tr v-for="s in streams" :key="s" :class="{ clickable: drawable(s), on: s === stream }" @click="drawable(s) && (picked = s)">
            <td><button v-if="drawable(s)" class="link code" :aria-pressed="s === stream" title="Show its chart">{{ s }}</button><code v-else>{{ s }}</code></td>
            <td class="n">{{ show(s) }}<div v-if="doubt(latest[s])"><button type="button" class="pill" :class="`mark-${latest[s]!.mark}`" :title="doubtful(latest[s])" @click.stop="tab = 'quality'">{{ MARK[doubt(latest[s])!] }}</button></div></td>
            <td :title="when(latest[s]!.ts)">{{ ago(latest[s]!.ts) }}</td>
          </tr>
          <tr v-if="!streams.length"><td colspan="3" class="empty">{{ loading ? 'Loading…' : 'No data you can see yet.' }}</td></tr>
        </tbody>
      </table>
    </template>

    <QualityPanel v-else-if="tab === 'quality'" :device="device.id" :bump="attrBump + tick" :unit-of="unitOf" />
    <CalibrationPanel v-else-if="tab === 'calibration'" :device="device.id" :streams="streams" :unit-of="unitOf" />
    <template v-else-if="tab === 'pictures'">
      <CameraPanel :device="device.id" :name="device.name" :can-edit="canEdit" :shared="!owned" :commands="commands" :bump="attrBump" @commanded="refreshCommands" />
      <PicturesPanel :device="device.id" :name="device.name" :can-edit="canEdit" :bump="pictures" @commanded="refreshCommands" />
    </template>
    <AttributesPanel v-else-if="tab === 'attributes'" :bump="attrBump" :resource-id="device.id" :is-device="true" :can-server="owned" :can-shared="true" />
    <LoRaWANPanel v-else-if="tab === 'lorawan'" :device-id="device.id" :can-manage="owned" @sent="refreshCommands" />

    <SignPanel v-else-if="tab === 'sign'" :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" @sent="refreshCommands" />
    <BeaconPanel v-else-if="tab === 'beacon'" :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" @sent="refreshCommands" />
    <WindPanel v-else-if="tab === 'wind'" :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" @sent="refreshCommands" />
    <RampPanel v-else-if="tab === 'ramp'" :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" @sent="refreshCommands" />
    <template v-else-if="tab === 'station'">
      <p v-if="doubted" class="card notice">{{ doubted }} <button type="button" class="link" @click="tab = 'quality'">See its quality</button></p>
      <StationPanel :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" :can-edit="canEdit" @sent="refreshCommands" />
    </template>
    <ForecastPanel v-else-if="tab === 'forecast'" :device="device.id" :can-edit="canEdit" :bump="attrBump + tick" />
    <RadarPanel v-else-if="tab === 'radar'" :resource="device.id" :can-edit="canEdit" :bump="attrBump + tick" />
    <LightingPanel v-else-if="tab === 'lighting'" :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" @sent="refreshCommands" />
    <RoadsidePanel v-else-if="tab === 'roadside'" :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" @sent="refreshCommands" />
    <SignalPanel v-else-if="tab === 'signal'" :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" @sent="refreshCommands" />
    <MasterPanel v-else-if="tab === 'master'" :device="device.id" :latest="latest" :commands="commands" :bump="attrBump" @sent="refreshCommands" />

    <template v-else-if="tab === 'edge'">
      <template v-if="edge?.device">
        <p>
          <template v-if="edge.nodeName">The edge node <strong>{{ edge.nodeName }}</strong></template><template v-else>An edge node of another workspace</template>
          reads it: {{ protocolName(edge.device.section) }}. {{ edge.device.enabled ? '' : 'It is paused now.' }}
        </p>
        <EdgeSettings v-if="edge.device.spec" :section="edge.device.section" :spec="edge.device.spec" />
        <p class="hint">Last changed on {{ when(edge.device.updatedAt) }} by {{ edge.device.updatedBy }}. It signs in through the edge node and needs no token of its own.</p>
        <RouterLink v-if="edge.canEdit" class="button" :to="{ path: `/edge-nodes/${edge.device.nodeId}`, query: { device: device.id } }">Change how it is read</RouterLink>
        <p v-else class="hint">Admins of the workspace of the edge node can see and change its settings.</p>
      </template>
      <template v-else-if="edge?.file">
        <p>
          <template v-if="edge.nodeName">The edge node <strong>{{ edge.nodeName }}</strong></template><template v-else>An edge node of another workspace</template>
          reads it as its configuration file says: {{ protocolName(edge.file.section) }}.
        </p>
        <EdgeSettings v-if="edge.file.spec" :section="edge.file.section" :spec="edge.file.spec" />
        <RouterLink v-if="edge.file.canTake" class="button" :to="{ path: `/edge-nodes/${edge.nodeId}`, query: { device: device.id } }">Change how it is read</RouterLink>
        <p v-else-if="edge.canEdit" class="hint">
          This can only be changed in the file on the edge computer: {{ edge.file.rules?.length ? `the warning rule ${edge.file.rules.join(', ')} there uses it` : edge.file.reason }}.
        </p>
        <p v-else class="hint">Admins of the workspace of the edge node can see and change its settings.</p>
      </template>
      <template v-else>
        <p>This device is an edge node itself. It reads other equipment and sends it here.</p>
        <RouterLink class="button" :to="`/edge-nodes/${device.id}`">What it reads</RouterLink>
      </template>
    </template>

    <template v-else-if="tab === 'commands'">
      <p v-if="canCommand === false" class="hint">You can see what was sent, but not send commands.</p>
      <form v-else class="form" @submit.prevent="sendCommand">
        <label>
          Command
          <input v-model="cmd.name" required list="cmd-names" placeholder="reboot" />
          <datalist id="cmd-names"><option v-for="n in cmdNames" :key="n" :value="n" /></datalist>
        </label>
        <label class="wide">Parameters (JSON) <input v-model="cmd.params" placeholder='{"delay": 5}' /></label>
        <label>Give up after <input v-model="cmd.ttl" size="10" :placeholder="giveUp" /></label>
        <label class="wide">Why (optional) <input v-model="cmd.reason" maxlength="500" placeholder="for the operator log" /></label>
        <button type="submit" :disabled="stopped">Send</button>
      </form>
      <template v-if="locks.length">
        <h3>Interlocks</h3>
        <table>
          <tbody>
            <tr v-for="(l, i) in locks" :key="i">
              <td><code>{{ l.command }}</code></td>
              <td>needs <code>{{ l.allow }}</code><template v-if="l.when"> when <code>{{ l.when }}</code></template><div v-if="l.why" class="hint">{{ l.why }}</div></td>
              <td class="nowrap"><span class="pill" :class="l.depends ? '' : l.ok ? 'succeeded' : 'failed'">{{ l.depends ? 'checked when sent' : l.ok ? 'allows it' : 'blocks it' }}</span></td>
            </tr>
          </tbody>
        </table>
        <h3>Sent</h3>
      </template>
      <table>
        <thead><tr><th>Command</th><th>Status</th><th>Sent</th><th>Result</th><th></th></tr></thead>
        <tbody>
          <tr v-for="c in commands" :key="c.id">
            <td><code>{{ c.name }}</code> <span class="hint" :title="JSON.stringify(c.params)">{{ short(c.params) }}</span><div v-if="c.reason" class="hint">{{ c.reason }}</div></td>
            <td><span :class="['pill', c.status]">{{ c.status }}</span></td>
            <td>{{ new Date(c.createdAt).toLocaleString() }}</td>
            <td :class="{ error: c.error }" :title="showResult(c)">{{ showResult(c).slice(0, 80) }}</td>
            <td class="actions">
              <button v-if="canCommand && (c.status === 'queued' || c.status === 'sent')" class="small" @click="cancelCommand(c)">Cancel</button>
            </td>
          </tr>
          <tr v-if="!commands.length"><td colspan="5" class="empty">No commands sent.</td></tr>
        </tbody>
      </table>
    </template>

    <template v-else>
      <form class="form" @submit.prevent="save">
        <label class="wide">Name <input v-model="form.name" required maxlength="200" /></label>
        <label class="wide">Type
          <select v-model="form.typeId"><option value="">None</option><option v-for="t in types" :key="t.id" :value="t.id">{{ t.name }}</option></select>
        </label>
        <label class="full">Labels <input v-model="form.labels" placeholder="site=hangar-7, model=th-200" /></label>
        <p class="hint wide">It shows as quiet after an hour without data. The label <code>quiet_after</code> changes that, such as <code>quiet_after=10m</code> or <code>quiet_after=26h</code>.</p>
        <button type="submit">Save changes</button>
      </form>
      <template v-if="!feed?.feed">
      <h3>Access token</h3>
      <p class="hint">What the device signs in with. It is only shown when it is made.</p>
      <div v-if="token" class="card notice">
        Copy it now, it is not shown again. <code class="token">{{ token }}</code>
        <button class="small" @click="copyText(token)">Copy</button>
      </div>
      <button v-else class="secondary small" @click="newToken">Make a new token</button>
      </template>
      <template v-if="moveTargets.length">
        <h3>Move to another workspace</h3>
        <p v-if="!feed?.feed" class="hint">Its access token stays the same, so that it keeps sending. Whoever knows it can still send in its name, so make a new one if people of this workspace should not.</p>
        <form class="actions" @submit.prevent="move">
          <select v-model="moveTo" required aria-label="Workspace">
            <option value="" disabled>Choose</option>
            <option v-for="w in moveTargets" :key="w.id" :value="w.id">{{ w.name }}</option>
          </select>
          <label v-if="!feed?.feed" class="check" style="align-self: center"><input v-model="moveToken" type="checkbox" /> Make a new token</label>
          <button type="submit" class="secondary" :disabled="!moveTo">Move</button>
        </form>
      </template>
      <h3>Delete</h3>
      <button class="danger" @click="remove">Delete device</button>
    </template>
  </Modal>
</template>
