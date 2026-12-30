<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, parseLabels, type ConverterSpec, type Integration, type Secret } from '../api'
import { useWorkspace, when } from '../composables'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'
import { confirm, copyText, say } from '../dialogs'
import Modal from '../components/Modal.vue'

const list = ref<Integration[]>([])
const secrets = ref<Secret[]>([])
const secretsOn = ref(true)
const { current, error, ready, isAdmin, attempt } = useWorkspace(async (ws) => {
  list.value = await api.integrations(ws)
  try {
    const s = await api.secrets(ws)
    secrets.value = s.items
    secretsOn.value = s.enabled
  } catch {
    secrets.value = [] // only admins see secrets
  }
})

const PRESETS = [
  { id: 'ttn', label: 'The Things Stack (TTN) uplinks' },
  { id: 'chirpstack', label: 'ChirpStack HTTP integration (JSON)' },
  { id: 'traccar', label: 'Traccar: GPS trackers of vehicles' },
  { id: '', label: 'Any webhook (describe the JSON)' },
  { id: 'fetch', label: 'Any web address, fetched on a schedule (describe the JSON)' },
] as const

const blank = () => ({
  name: '',
  preset: 'ttn' as '' | 'ttn' | 'chirpstack' | 'traccar' | 'fetch',
  url: '',
  minutes: 10,
  header: '',
  headerSecret: '',
  device: '',
  match: 'name',
  matchLabel: 'devEui',
  time: '',
  values: '',
  fields: '',
  items: '',
  createDevices: true,
  labels: '',
  verifyHeader: '',
  verifySecret: '',
  downlinks: false,
  dlUrl: '',
  dlSecret: '',
  dlWebhook: '',
  remote: '',
})
const form = ref(blank())
const described = computed(() => form.value.preset === '' || form.value.preset === 'fetch') // the paths are the person's own
const adding = ref(false)
const created = ref<{ name: string; url: string } | null>(null)

function toSpec(): ConverterSpec {
  const f = form.value
  const fetching = f.preset === 'fetch'
  const spec: ConverterSpec = { preset: f.preset === 'fetch' ? '' : f.preset, createDevices: f.createDevices }
  if (fetching) spec.fetch = { url: f.url.trim(), every: Math.round(f.minutes * 60), ...(f.header && f.headerSecret ? { headers: { [f.header.trim()]: `\${secret:${f.headerSecret}}` } } : {}) }
  if (f.device) spec.device = f.device
  if (f.match === 'label') spec.match = `label:${f.matchLabel}`
  if (f.time) spec.time = f.time
  if (f.values) spec.values = f.values
  if (f.items) spec.items = f.items
  if (f.fields.trim()) spec.fields = parseLabels(f.fields)
  if (f.labels.trim()) spec.labels = parseLabels(f.labels)
  if (!fetching && f.verifyHeader && f.verifySecret) spec.verify = { header: f.verifyHeader, secret: f.verifySecret }
  if (f.preset !== 'fetch' && f.preset !== 'traccar' && f.downlinks) {
    const kind = f.preset === '' ? 'webhook' : f.preset
    spec.downlink = { kind, url: f.dlUrl.trim(), ...(f.dlSecret ? { secret: f.dlSecret } : {}), ...(kind === 'ttn' ? { webhook: f.dlWebhook.trim() } : {}) }
    if (!f.preset && f.remote) spec.remote = f.remote
  }
  return spec
}

async function create() {
  await attempt(async () => {
    const res = await api.createIntegration(current.value, { name: form.value.name, spec: toSpec() })
    created.value = res.url ? { name: res.integration.name, url: res.url } : null
    if (!res.url) say(`${res.integration.name} was added. The first data comes within a minute.`)
    form.value = blank()
    adding.value = false
  })
}

const toggle = (i: Integration) => attempt(() => api.updateIntegration({ ...i, enabled: !i.enabled }))
async function rotate(i: Integration) {
  if (!(await confirm(`Make a new URL for ${i.name}?`, { text: 'The old URL stops working right away.', action: 'Make a new URL' }))) return
  await attempt(async () => {
    created.value = { name: i.name, url: (await api.rotateIntegration(i.id)).url }
  })
}
async function remove(i: Integration) {
  if (await confirm(`Delete the integration ${i.name}?`, { text: 'Devices and data stay.' })) await attempt(() => api.deleteIntegration(i.id))
}

const testing = ref<Integration | null>(null)
const sample = ref('')
const testOut = ref('')
async function runTest() {
  if (!testing.value) return
  testOut.value = ''
  await attempt(async () => {
    const r = await api.testIntegration(testing.value!.id, sample.value)
    testOut.value = r.messages.length
      ? r.messages.map((m) => `${m.device} @ ${m.ts}\n  ${JSON.stringify(m.values)}`).join('\n') + (r.skipped ? `\n(${r.skipped} skipped)` : '')
      : `Nothing to store (${r.skipped} skipped).`
  })
}
const describe = (s: ConverterSpec) =>
  (s.fetch ? `Fetches ${s.fetch.url} every ${Math.round(s.fetch.every / 60)} min` : s.preset === 'traccar' ? 'Traccar' : s.preset === 'ttn' ? 'TTN' : s.preset === 'chirpstack' ? 'ChirpStack' : 'Webhook') +
  (s.match?.startsWith('label:') ? `, matches ${s.match.slice(6)} label` : ', matches device name') +
  (s.createDevices ? ', adds new devices' : '') +
  (s.verify ? `, checks ${s.verify.header}` : '') +
  (s.downlink ? ', sends downlinks' : '')

const secret = ref({ name: '', value: '' })
async function saveSecret() {
  await attempt(async () => {
    await api.putSecret(current.value, secret.value.name.trim(), secret.value.value)
    secret.value = { name: '', value: '' }
  })
}
async function dropSecret(s: Secret) {
  if (await confirm(`Delete the secret ${s.name}?`, { text: 'Anything using it stops working.' })) await attempt(() => api.deleteSecret(current.value, s.name))
}
</script>

<template>
  <PageHead title="Integrations" scoped>
    Receive data from LoRaWAN network servers and other systems. An integration has a secret URL to paste into the
    other system's webhook settings, or fetches a web address on a schedule. A converter turns the data into device
    readings. No code needed.
    <template #actions>
      <button v-if="isAdmin" @click="adding = true">New integration</button>
    </template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>

  <div v-if="created" class="notice card">
    <strong>{{ created.name }}</strong>: copy this URL into the other system now. It is not shown again.
    <code class="token">{{ created.url }}</code>
    <span class="hint">For ChirpStack, set the event endpoint to this URL; only "up" events are stored. For Traccar, put it into its configuration file as forward.url, with forward.type set to json.</span>
    <div class="actions"><button class="small" @click="copyText(created.url)">Copy</button><button class="small" @click="created = null">Done</button></div>
  </div>

  <Modal help="devices#integrations" v-if="adding" title="New integration" wide v-model:error="error" @close="adding = false">
  <form class="form" @submit.prevent="create">
    <label>Name <input v-model="form.name" required placeholder="TTN farm sensors" /></label>
    <label>
      Source
      <select v-model="form.preset"><option v-for="p in PRESETS" :key="p.id" :value="p.id">{{ p.label }}</option></select>
    </label>
    <label>
      Find devices by
      <select v-model="form.match">
        <option value="name">Name</option>
        <option value="label">A label</option>
      </select>
    </label>
    <label v-if="form.match === 'label'">Label key <input v-model="form.matchLabel" required size="10" /></label>
    <template v-if="form.preset === 'fetch'">
      <label class="full">Web address <input v-model="form.url" required placeholder="https://api.example.com/stations/latest?token=${secret:weather-key}" /></label>
      <label>Fetch every (minutes) <input v-model.number="form.minutes" required type="number" min="1" max="1440" /></label>
      <label>Header with a key <input v-model="form.header" placeholder="(none)" /></label>
      <label>
        is the secret
        <select v-model="form.headerSecret" :required="!!form.header">
          <option value="">(none)</option>
          <option v-for="s in secrets" :key="s.name" :value="s.name">{{ s.name }}</option>
        </select>
      </label>
      <p class="hint full">Keep a key out of the address: save it as a secret below, and write <code>${secret:NAME}</code> where it belongs.</p>
    </template>
    <label :class="{ wide: described }">
      Device key path
      <input v-model="form.device" :required="described" :placeholder="form.preset === 'ttn' ? 'end_device_ids.device_id' : form.preset === 'chirpstack' ? 'deviceInfo.deviceName' : form.preset === 'traccar' ? 'device.name' : 'device.id'" />
    </label>
    <template v-if="described">
      <label>Readings object path <input v-model="form.values" placeholder="data" /></label>
      <label>Time path <input v-model="form.time" placeholder="timestamp" /></label>
      <label>Array of messages path <input v-model="form.items" placeholder="(single message)" /></label>
    </template>
    <label class="wide">Extra fields <input v-model="form.fields" placeholder="battery=status.battery, rssi=radio.rssi" /></label>
    <label class="check"><input v-model="form.createDevices" type="checkbox" /> Add unknown devices</label>
    <label v-if="form.createDevices" class="wide">Labels for new devices <input v-model="form.labels" placeholder="kind=environment, site=north" /></label>
    <template v-if="form.preset !== 'fetch'">
    <label>Check header <input v-model="form.verifyHeader" placeholder="X-Webhook-Secret" /></label>
    <label>
      equals secret
      <select v-model="form.verifySecret">
        <option value="">(no check)</option>
        <option v-for="s in secrets" :key="s.name" :value="s.name">{{ s.name }}</option>
      </select>
    </label>
    <label v-if="form.preset !== 'traccar'" class="check wide"><input v-model="form.downlinks" type="checkbox" /> Send <code>downlink</code> commands back through this integration</label>
    <template v-if="form.downlinks && form.preset !== 'traccar'">
      <label class="wide">
        {{ form.preset === 'ttn' ? 'Cluster address' : form.preset === 'chirpstack' ? 'ChirpStack REST API address' : 'POST downlinks to' }}
        <input
          v-model="form.dlUrl"
          required
          type="url"
          :placeholder="form.preset === 'ttn' ? 'https://eu1.cloud.thethings.network' : form.preset === 'chirpstack' ? 'https://chirpstack.example.com:8090' : 'https://example.com/downlink'"
        />
      </label>
      <label v-if="form.preset === 'ttn'">Webhook ID <input v-model="form.dlWebhook" required placeholder="signalsmesh" /></label>
      <label v-if="!form.preset">Remote device ID path <input v-model="form.remote" placeholder="device.id" /></label>
      <label>
        API key secret
        <select v-model="form.dlSecret" :required="form.preset !== ''">
          <option value="">(none)</option>
          <option v-for="s in secrets" :key="s.name" :value="s.name">{{ s.name }}</option>
        </select>
      </label>
      <p class="hint wide">
        Store the API key as a workspace secret first ({{ form.preset === 'ttn' ? 'an application key with traffic write rights' : form.preset === 'chirpstack' ? 'an API token' : 'sent as a bearer token' }}).
        Devices are addressed with the IDs from their last uplink.
      </p>
    </template>
    </template>
    <p class="hint full">Paths use dots and [n], like <code>uplink_message.rx_metadata[0].rssi</code>. Nested readings become streams like <code>battery.volts</code>.</p>
    <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit">Create integration</button></div>
  </form>
  </Modal>

  <table class="card">
    <thead><tr><th>Integration</th><th>Received</th><th>Last data</th><th></th></tr></thead>
    <tbody>
      <tr v-for="i in list" :key="i.id">
        <td>
          {{ i.name }} <span v-if="!i.enabled" class="pill">off</span>
          <div class="hint">{{ describe(i.spec) }}</div>
        </td>
        <td>{{ i.received }}</td>
        <td>
          {{ when(i.lastSeenAt) || 'never' }}
          <div v-if="i.lastError" class="error">{{ i.lastError }}</div>
        </td>
        <td class="actions">
          <button class="small" @click="testing = i; testOut = ''">Test</button>
          <template v-if="isAdmin">
            <button class="small" @click="toggle(i)">{{ i.enabled ? 'Turn off' : 'Turn on' }}</button>
            <button v-if="!i.spec.fetch" class="small" @click="rotate(i)">New URL</button>
            <button class="danger small" @click="remove(i)">Delete</button>
          </template>
        </td>
      </tr>
      <tr v-if="!list.length"><td colspan="4" class="empty">No integrations yet.</td></tr>
    </tbody>
  </table>
  <InsideHint v-if="ready && !list.length" />

  <Modal v-if="testing" :title="`Test ${testing.name}`" wide v-model:error="error" @close="testing = null">
    <p v-if="testing.spec.fetch" class="hint">Fetch the data now, or paste an answer of the other system. Nothing is stored.</p>
    <p v-else class="hint">Paste a message the other system sends. Nothing is stored.</p>
    <textarea v-model="sample" rows="8" style="width: 100%; box-sizing: border-box" placeholder='{"end_device_ids": {...}, "uplink_message": {...}}'></textarea>
    <pre v-if="testOut" class="token">{{ testOut }}</pre>
    <div class="modal-foot"><button class="secondary" @click="testing = null">Close</button><button :disabled="!sample.trim() && !testing.spec.fetch" @click="runTest">{{ sample.trim() ? 'Convert' : testing.spec.fetch ? 'Fetch now' : 'Convert' }}</button></div>
  </Modal>

  <template v-if="isAdmin">
    <h2>Secrets</h2>
    <p>
      Passwords and keys for webhooks and integrations, stored encrypted and never shown again. Use one as
      <code>${secret:NAME}</code> in an alarm webhook URL or header. Child workspaces can use their parents' secrets.
    </p>
    <p v-if="!secretsOn" class="notice card">Secrets are off until the server has SIGNALSMESH_SECRET_KEY set.</p>
    <form v-else class="card form" @submit.prevent="saveSecret">
      <label>Name <input v-model="secret.name" required pattern="[A-Za-z][A-Za-z0-9_.\-]{0,62}" placeholder="ttn-webhook" /></label>
      <label class="wide">Value <input v-model="secret.value" required type="password" autocomplete="off" /></label>
      <button type="submit">Save secret</button>
    </form>
    <table class="card">
      <thead><tr><th>Name</th><th>Updated</th><th></th></tr></thead>
      <tbody>
        <tr v-for="s in secrets" :key="s.name">
          <td><code>{{ s.name }}</code></td>
          <td>{{ when(s.updatedAt) }}</td>
          <td><button class="danger small" @click="dropSecret(s)">Delete</button></td>
        </tr>
        <tr v-if="!secrets.length"><td colspan="3" class="empty">No secrets yet.</td></tr>
      </tbody>
    </table>
  </template>
</template>
