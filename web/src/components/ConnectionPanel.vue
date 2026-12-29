<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type ConnectionProfile, type Device, type DeviceConnection, type DeviceFeed, type EdgeDevice, type EdgeFileDevice, type EdgeNode, type Point } from '../api'
import { when } from '../composables'
import { confirm, copyText, say } from '../dialogs'
import { canShare, deviceState, nodeState, protocolName, usedBy } from '../edge'
import { applied } from '../profiles'
import { ago } from '../widgets/format'
import { hasRole, nameOf } from '../workspace'
import EdgeForm from './EdgeForm.vue'
import EdgeSettings from './EdgeSettings.vue'
import LoRaWANPanel from './LoRaWANPanel.vue'

// How a device reaches the server, whatever way that is, and changing it.
const props = defineProps<{ device: Device; canEdit: boolean; feed?: DeviceFeed; latest: Record<string, Point> }>()
const emit = defineEmits<{ changed: []; sent: [] }>()
const error = ref('')
const info = ref<DeviceConnection>()
const edge = ref<Awaited<ReturnType<typeof api.deviceEdge>>>()
const node = ref<{ node: EdgeNode; secrets: boolean }>()

async function load() {
  try {
    const [i, e] = await Promise.all([api.deviceConnection(props.device.id), api.deviceEdge(props.device.id)])
    const id = e.device?.nodeId ?? e.nodeId
    node.value = id && e.canEdit ? await api.edgeNode(id) : undefined
    info.value = i
    edge.value = e
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
const timer = setInterval(() => !document.hidden && load(), 10000)
onUnmounted(() => clearInterval(timer))
async function run(fn: () => Promise<unknown>, done = '') {
  error.value = ''
  try {
    await fn()
    if (done) say(done)
    await load()
    return true
  } catch (e) {
    error.value = (e as Error).message
    return false
  }
}
function changed() {
  setting.value = ''
  load()
  emit('changed')
}

// ---- Read by an edge node ----
const mine = computed(() => edge.value?.device ?? undefined)
const inFile = computed(() => edge.value?.file)
const editing = ref<{ device?: EdgeDevice; file?: EdgeFileDevice } | null>(null)
const state = computed(() => (mine.value && node.value ? deviceState(node.value.node, mine.value) : undefined))
const pause = (d: EdgeDevice) => run(() => api.updateEdgeDevice({ id: d.id, nodeId: d.nodeId, enabled: !d.enabled }), d.enabled ? 'It is not read any more until you resume it.' : 'It is read again.')
async function stop(d: EdgeDevice) {
  const how = d.fromFile
    ? { text: 'The edge node reads it as its configuration file says again. Changes that were made here go. The device and its history stay.', action: 'Give it back' }
    : { text: 'Its connection settings go. The device and its history stay, and you can connect it another way.', action: 'Stop and remove' }
  if (await confirm(d.fromFile ? `Give ${props.device.name} back to the file?` : `Stop reading ${props.device.name}?`, how)) await run(() => api.removeEdgeDevice(d), 'Done')
}

// ---- By itself, with a token ----
const local = computed(() => /\/\/(localhost|127\.|\[::1\])/.test(info.value?.server ?? ''))
// What a device has to use: localhost would be the device itself.
const server = computed(() => {
  const u = new URL(info.value!.server)
  if (local.value && info.value!.network) u.hostname = info.value!.network
  return u
})
const host = computed(() => server.value.hostname)
const port = (addr?: string) => addr?.split(':').pop()
const VIA: Record<string, string> = { mqtt: 'MQTT', http: 'HTTP', integration: 'an integration', tracker: 'a GPS tracker' }
const example = computed(() => {
  const own = Object.entries(props.latest).filter(([, p]) => typeof p.value === 'number' || typeof p.value === 'boolean').slice(0, 3).map(([k, p]) => [k, p.value])
  return JSON.stringify({ values: Object.fromEntries(own.length ? own : [['temperature', 21.5]]) })
})
const token = ref('')
async function newToken() {
  if (await confirm(`Make a new token for ${props.device.name}?`, { text: 'The old one stops working right away, so the device goes quiet until it has the new one.', action: 'Make a new token' }))
    await run(async () => (token.value = (await api.newDeviceToken(props.device.id)).token))
}

// ---- The profile of its type ----
const profile = computed(() => info.value?.profile)
const DIFFERS = { edge: 'how it is read', lorawan: 'its class or payload format', times: 'how often it should send' }
const differs = computed(() => profile.value?.differs.map((d) => DIFFERS[d]).join(' and ') ?? '')
const follows = computed(() => profile.value?.has && !profile.value.differs.length)
const typeProfile = ref<ConnectionProfile>()
watch(() => profile.value?.has && profile.value.typeId, async (id) => (typeProfile.value = id ? (await api.deviceType(id).catch(() => undefined))?.spec.connection : undefined))
async function useProfile() {
  const p = profile.value!
  if (!(await confirm(`Give ${props.device.name} the connection of ${p.typeName}?`, { text: `It gets the settings that all devices of this type share. Its address, user name, password and keys stay. This replaces ${differs.value}.`, action: 'Use the profile' }))) return
  if (await run(async () => applied(await api.applyDeviceType(p.typeId, [props.device.id])))) emit('changed')
}
// What this device has becomes the profile, for the others to follow.
const typeWorkspace = ref('')
watch(() => profile.value?.typeId, async (id) => (typeWorkspace.value = id ? ((await api.deviceType(id).catch(() => undefined))?.workspaceId ?? '') : ''))
const canMake = computed(() => {
  if (!profile.value || !hasRole(typeWorkspace.value, 'admin')) return false
  const part = info.value!.how === 'edge' ? 'edge' : info.value!.how === 'lorawan' ? 'lorawan' : undefined
  const read = mine.value ?? inFile.value
  if (part === 'edge' && !(read?.spec && canShare(read.section))) return false
  return !!part && (!typeProfile.value?.[part] || (!!mine.value && profile.value.differs.includes(part)) || (part === 'lorawan' && profile.value.differs.includes(part)))
})
async function makeProfile() {
  const p = profile.value!
  if (!(await confirm(`Have all devices of the type ${p.typeName} connect like this one?`, { text: 'Its settings become the connection profile of the type, without its address, user name, password and keys. Devices that have the profile as it is now get the new settings. Those with settings of their own are left alone.', action: 'Make it the profile' }))) return
  await run(async () => {
    const t = await api.deviceType(p.typeId)
    const c: ConnectionProfile = { ...t.spec.connection }
    const read = mine.value ?? inFile.value
    if (read) c.edge = { section: read.section, spec: read.spec ?? {} }
    else {
      const l = await api.lorawanDevice(props.device.id)
      c.lorawan = { class: l.class || 'A', codec: l.codec ?? { format: 'hex' } }
    }
    const { quiet_after: quiet, report_every: every } = props.device.labels ?? {}
    if (quiet) c.quietAfter ??= quiet
    if (every) c.reportEvery ??= every
    const r = await api.updateDeviceType({ ...t, spec: { ...t.spec, connection: c } })
    applied(r.applied)
    typeProfile.value = r.spec.connection
  })
}

// ---- Another way ----
const setting = ref<'' | 'lorawan' | 'edge'>('')
const nodes = ref<EdgeNode[]>()
const target = ref('')
const chosen = ref<{ node: EdgeNode; secrets: boolean }>()
async function viaEdge() {
  setting.value = 'edge'
  target.value = ''
  await run(async () => (nodes.value = await api.edgeNodesFor(props.device.id)))
}
const pickNode = () => run(async () => (chosen.value = await api.edgeNode(target.value)))

watch(
  () => props.device.id,
  () => {
    info.value = edge.value = node.value = chosen.value = undefined
    token.value = setting.value = ''
    editing.value = null
    load()
  },
  { immediate: true },
)

// ---- How often it should send ----
const often = ref({ quiet: '', every: '' })
watch(() => [props.device.id, props.device.labels?.quiet_after ?? '', props.device.labels?.report_every ?? ''], ([, quiet, every]) => (often.value = { quiet, every }), { immediate: true })
async function saveOften() {
  const labels = { ...props.device.labels }
  for (const [k, v] of [['quiet_after', often.value.quiet], ['report_every', often.value.every]] as const) {
    if (v.trim()) labels[k] = v.trim()
    else delete labels[k]
  }
  if (await run(() => api.updateDevice(props.device.id, { labels }), 'Changes saved')) emit('changed')
}
</script>

<template>
  <p v-if="error" class="error">{{ error }}</p>
  <template v-if="info && edge">
    <div v-if="profile && (profile.has || canMake)" class="card connection-profile">
      <span v-if="profile.has && inFile">Its type <strong>{{ profile.typeName }}</strong> has a connection profile. This device is read as the file on the edge computer says, so the profile does not reach it{{ inFile.canTake && node ? ' until the app takes it over: press Change below and save' : '' }}.</span>
      <span v-else-if="follows">Has the connection profile of the type <strong>{{ profile.typeName }}</strong>. Changes of the profile reach this device too.</span>
      <span v-else-if="profile.has">Its type <strong>{{ profile.typeName }}</strong> has a connection profile, but this device has its own setting for {{ differs }}.</span>
      <span v-else>Other devices of the type <strong>{{ profile.typeName }}</strong> can share these settings.</span>
      <span class="actions connection-acts">
        <button v-if="canEdit && profile.differs.length && !inFile" type="button" class="small" @click="useProfile">Use the profile</button>
        <button v-if="canMake" type="button" class="small secondary" @click="makeProfile">Make this the profile</button>
        <RouterLink :to="`/device-types?type=${profile.typeId}`">Show the type</RouterLink>
      </span>
    </div>
    <template v-if="info.how === 'station'">
      <p>A public station. This server reads it from <strong>{{ feed?.from?.name ?? 'its owner' }}</strong><template v-if="feed?.from"> every {{ Math.round(feed.from.every / 60) }} minutes</template>.</p>
      <dl v-if="feed?.feed" class="connection-facts"><dt>Station</dt><dd><code>{{ feed.feed.station }}</code></dd><template v-if="feed.feed.checkedAt"><dt>Last looked</dt><dd>{{ ago(feed.feed.checkedAt) }}</dd></template></dl>
      <p class="hint">It belongs to others, so there is nothing to set up. It has no token and takes no commands.</p>
    </template>

    <template v-else-if="info.how === 'node'">
      <p>This device is an edge node itself. It reads other equipment and sends it here.</p>
      <RouterLink class="button" :to="`/edge-nodes/${device.id}`">What it reads</RouterLink>
    </template>

    <template v-else-if="info.how === 'edge'">
      <p>
        <template v-if="edge.nodeName">The edge node <strong>{{ edge.nodeName }}</strong></template><template v-else>An edge node of another workspace</template>
        reads it{{ inFile ? ' as its configuration file says' : '' }}: {{ protocolName((mine ?? inFile)!.section) }}.
        <span v-if="state" class="pill edge-state" :class="state.mark">{{ state.text }}</span>
      </p>
      <p v-if="state?.why" class="card notice">{{ state.why }}</p>
      <EdgeSettings v-if="(mine ?? inFile)!.spec" :section="(mine ?? inFile)!.section" :spec="(mine ?? inFile)!.spec!" />
      <div v-if="mine && node" class="actions connection-acts">
        <button type="button" @click="editing = { device: mine }">Change</button>
        <button type="button" class="secondary" @click="pause(mine)">{{ mine.enabled ? 'Pause' : 'Resume' }}</button>
        <button type="button" class="secondary" @click="stop(mine)">{{ mine.fromFile ? 'Give back to the file' : 'Remove' }}</button>
      </div>
      <button v-else-if="inFile?.canTake && node" type="button" @click="editing = { file: inFile }">Change</button>
      <p v-else-if="inFile && edge.canEdit" class="card notice">
        This can only be changed in the configuration file on the edge computer: {{ inFile.rules?.length ? usedBy(inFile.rules) : inFile.reason }}.
      </p>
      <p v-else class="hint">Admins of the workspace of the edge node can see and change its settings.</p>
      <p v-if="mine" class="hint">Last changed on {{ when(mine.updatedAt) }} by {{ mine.updatedBy }}. It signs in through the edge node and needs no token of its own.</p>
      <p v-if="node" class="hint"><RouterLink :to="`/edge-nodes/${node.node.id}`">All that this edge node reads</RouterLink></p>
    </template>

    <template v-else-if="info.how === 'lorawan'">
      <p>
        Over LoRaWAN. <template v-if="info.lorawan">The network server of SignalsMesh runs in region <strong>{{ info.lorawan.region }}</strong>, which is the same for all devices and set where the server starts.</template>
        <template v-else>The network server of SignalsMesh is off, so nothing comes in.</template>{{ ' ' }}
        <RouterLink to="/lorawan">Gateways</RouterLink>
      </p>
      <LoRaWANPanel :device-id="device.id" :can-manage="canEdit" @sent="emit('sent')" @changed="changed" />
    </template>

    <template v-else-if="info.how === 'tracker'">
      <p>A GPS tracker sends its position and inputs. Its IMEI and what its inputs mean are set up with the vehicle.</p>
      <RouterLink class="button" to="/vehicles">Vehicles</RouterLink>
    </template>

    <template v-else-if="info.how === 'integration'">
      <p>Its data comes from another service, through an integration. How its messages are read is set up there, for all devices that come that way.</p>
      <RouterLink class="button" to="/integrations">Integrations</RouterLink>
    </template>

    <template v-else>
      <p>
        <template v-if="info.via">It sends by itself, last over <strong>{{ VIA[info.via] }}</strong>.</template>
        <template v-else-if="device.lastSeen">It sends by itself, over MQTT or HTTP.</template>
        <template v-else>It has not sent anything yet. Enter this in the device, or choose another way below.</template>
      </p>
      <p v-if="local && info.network" class="hint">
        You opened SignalsMesh as <code>localhost</code>, so this shows the address of its computer in your network, <code>{{ info.network }}</code>. If the router gives that computer a new address, the device needs the new one.
      </p>
      <p v-else-if="local" class="hint">
        You opened SignalsMesh on the computer it runs on. In the device, use the address of that computer in your network in place of <code>{{ host }}</code>.
      </p>
      <h3>Over MQTT</h3>
      <dl v-if="info.mqtt" class="connection-facts">
        <dt>Server</dt><dd><code>{{ host }}</code></dd>
        <dt>Port</dt><dd><template v-if="info.mqtt.addr"><code>{{ port(info.mqtt.addr) }}</code></template><template v-if="info.mqtt.tlsAddr">{{ info.mqtt.addr ? ', or ' : '' }}<code>{{ port(info.mqtt.tlsAddr) }}</code> encrypted</template></dd>
        <dt>User name</dt><dd>its token; any password</dd>
        <dt>Sends readings to</dt><dd><code>{{ info.topics.streams }}</code></dd>
        <dt>Sends attributes to</dt><dd><code>{{ info.topics.attributes }}</code></dd>
        <dt>Gets commands from</dt><dd><code>{{ info.topics.commands }}</code></dd>
        <dt>Answers them to</dt><dd><code>{{ info.topics.results }}</code></dd>
        <dt>Gets settings from</dt><dd><code>{{ info.topics.shared }}</code></dd>
      </dl>
      <p v-else class="hint">MQTT is off on this server.</p>
      <h3>Or over HTTP</h3>
      <dl class="connection-facts">
        <dt>POST to</dt><dd><code>{{ server.origin }}/api/v1/ingest</code></dd>
        <dt>Header</dt><dd><code>Authorization: Device &lt;token&gt;</code></dd>
      </dl>
      <h3>What a message looks like</h3>
      <p><code class="token">{{ example }}</code></p>
      <p class="hint">Names are up to you. Add <code>"ts"</code>, in milliseconds or as text, when the reading is older; several readings go in a list. These topics and this format are the same for all devices.</p>
      <h3>Token</h3>
      <div v-if="token" class="card notice">
        Copy it now, it is not shown again. <code class="token">{{ token }}</code>
        <button type="button" class="small" @click="copyText(token)">Copy</button>
      </div>
      <p v-else class="hint">What the device signs in with. It is only shown when it is made<template v-if="info.tokenAt">, which was on {{ when(info.tokenAt) }}</template>.</p>
      <button v-if="canEdit && !token" type="button" class="secondary small" @click="newToken">Make a new token</button>
    </template>

    <template v-if="info.refused.length">
      <h3>Messages that were not taken</h3>
      <table><tbody><tr v-for="f in info.refused" :key="f.ts"><td class="nowrap" :title="when(f.ts)">{{ ago(f.ts) }}</td><td>{{ f.reason }}</td></tr></tbody></table>
    </template>

    <template v-if="info.how !== 'node'">
      <h3>How often it should send</h3>
      <form v-if="canEdit" class="form" @submit.prevent="saveOften">
        <label>Quiet after <input v-model="often.quiet" placeholder="1h" size="8" pattern="\s*\d+(\.\d+)?\s*[smhd]\s*" title="A number and s, m, h or d, such as 10m" /></label>
        <label>Expected every <input v-model="often.every" placeholder="not set" size="8" pattern="\s*\d+(\.\d+)?\s*[smhd]\s*" title="A number and s, m, h or d, such as 1m" /></label>
        <button type="submit" class="secondary">Save</button>
      </form>
      <p class="hint">
        <template v-if="!canEdit">Quiet after {{ often.quiet || '1h' }}{{ often.every ? `, expected every ${often.every}` : '' }}. </template>
        After the first time without data it shows as quiet. The second is for reports on data delivery. Such as 10m or 26h.
      </p>
    </template>

    <template v-if="canEdit && info.how === 'itself'">
      <h3>Connect it another way</h3>
      <div class="actions connection-acts">
        <button v-if="hasRole(device.ownerWorkspace, 'admin')" type="button" class="secondary" :aria-pressed="setting === 'edge'" @click="viaEdge">Through an edge node</button>
        <button type="button" class="secondary" :aria-pressed="setting === 'lorawan'" @click="setting = 'lorawan'">Over LoRaWAN</button>
      </div>
      <p v-if="!setting" class="hint">An edge node reads equipment that speaks Modbus, NTCIP, OPC UA, BACnet, DNP3 or PLC protocols, and cameras.<template v-if="!hasRole(device.ownerWorkspace, 'admin')"> An admin of the workspace can choose that.</template></p>
      <LoRaWANPanel v-if="setting === 'lorawan'" :key="device.id" :device-id="device.id" can-manage start :profile="typeProfile?.lorawan" @changed="changed" />
      <template v-if="setting === 'edge' && nodes">
        <form v-if="nodes.length" class="actions connection-acts" @submit.prevent="pickNode">
          <select v-model="target" required aria-label="Edge node"><option value="" disabled>Which edge node?</option><option v-for="n in nodes" :key="n.id" :value="n.id">{{ n.name }}{{ nodeState(n) === 'live' ? '' : ' (not connected)' }}</option></select>
          <button type="submit" :disabled="!target">Next</button>
        </form>
        <p v-else class="hint">
          There is no edge node that you are an admin of in {{ nameOf(device.ownerWorkspace) || 'its workspace' }} or above it.
          <RouterLink to="/edge-nodes">Add one</RouterLink>
        </p>
      </template>
    </template>
  </template>
  <p v-else-if="!error" class="empty">Loading…</p>

  <EdgeForm v-if="editing && node" :node="node.node" :device="editing.device" :file="editing.file" :taken="[]" :secrets="node.secrets" @close="editing = null" @saved="changed" />
  <EdgeForm v-else-if="chosen" :node="chosen.node" :pick="device" :taken="[]" :secrets="chosen.secrets" @close="chosen = undefined" @saved="changed" />
</template>
