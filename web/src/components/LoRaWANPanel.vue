<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ApiError, api, type LoRaCodec, type LoRaDevice, type LoRaField } from '../api'
import { when } from '../composables'
import { confirm } from '../dialogs'

const props = defineProps<{ deviceId: string; canManage: boolean; start?: boolean }>()
const emit = defineEmits<{ sent: []; changed: [] }>()

const dev = ref<LoRaDevice | null>(null)
const editing = ref(false)
const error = ref('')
const blank = () => ({
  mode: 'otaa' as 'otaa' | 'abp',
  devEui: '',
  joinEui: '',
  appKey: '',
  devAddr: '',
  nwkSKey: '',
  appSKey: '',
  relaxFCnt: false,
  cls: 'A' as 'A' | 'C',
  format: 'cayenne' as LoRaCodec['format'],
  fields: '',
})
const form = ref(blank())

async function load() {
  error.value = ''
  dev.value = null
  editing.value = false
  try {
    dev.value = await api.lorawanDevice(props.deviceId)
  } catch (e) {
    if (!(e instanceof ApiError && e.status === 404)) error.value = (e as Error).message
    else if (props.start) edit()
  }
}
watch(() => props.deviceId, load, { immediate: true })

// Fields are written one per line: stream offset type [scale]
const fieldsText = (fs?: LoRaField[]) => (fs ?? []).map((f) => `${f.stream} ${f.offset} ${f.type}${f.scale && f.scale !== 1 ? ' ' + f.scale : ''}`).join('\n')
function parseFields(text: string): LoRaField[] {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => {
      const [stream, offset, type, scale] = l.split(/\s+/)
      return { stream, offset: Number(offset), type: type ?? 'uint8', scale: scale ? Number(scale) : undefined }
    })
}

function edit() {
  const d = dev.value
  form.value = blank()
  if (d) {
    Object.assign(form.value, {
      mode: d.mode,
      devEui: d.devEui,
      joinEui: d.joinEui === '0000000000000000' ? '' : d.joinEui,
      devAddr: d.mode === 'abp' ? d.devAddr : '',
      relaxFCnt: d.relaxFCnt,
      cls: d.class || 'A',
      format: d.codec?.format || 'hex',
      fields: fieldsText(d.codec?.fields),
    })
  }
  editing.value = true
}

async function save() {
  error.value = ''
  const f = form.value
  const codec: LoRaCodec = { format: f.format }
  if (f.format === 'fields') codec.fields = parseFields(f.fields)
  try {
    dev.value = await api.putLorawanDevice(props.deviceId, {
      devEui: f.devEui,
      codec,
      relaxFCnt: f.relaxFCnt,
      class: f.cls,
      ...(f.mode === 'otaa'
        ? { joinEui: f.joinEui || undefined, appKey: f.appKey || undefined }
        : { devAddr: f.devAddr, nwkSKey: f.nwkSKey, appSKey: f.appSKey }),
    })
    editing.value = false
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function rejoin() {
  if (!(await confirm('Forget the session?', { text: 'The device has to join again before its data is accepted.', action: 'Force rejoin' }))) return
  try {
    dev.value = await api.rejoinLorawanDevice(props.deviceId)
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function remove() {
  if (!(await confirm('Remove the LoRaWAN settings?', { text: 'Uplinks from this device will be ignored.', action: 'Remove' }))) return
  try {
    await api.deleteLorawanDevice(props.deviceId)
    dev.value = null
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  }
}

const down = ref({ port: 1, data: '', confirmed: false })
async function sendDownlink() {
  error.value = ''
  try {
    await api.sendCommand(props.deviceId, {
      name: 'downlink',
      params: { fPort: Number(down.value.port), data: down.value.data, confirmed: down.value.confirmed },
    })
    down.value.data = ''
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  }
}

const adr = computed(() => {
  const a = dev.value?.adr
  if (!a || (!a.history && !a.pending && !a.dr && !a.txPower)) return ''
  if (a.pending) return 'ADR: change sent, waiting for the device.'
  return `ADR: data rate ${a.dr}, power step ${a.txPower} (${a.history} recent uplinks).`
})

const signal = computed(() => {
  const d = dev.value
  if (d?.lastRssi === undefined || d.lastRssi === null) return ''
  return `${d.lastRssi} dBm, SNR ${d.lastSnr} dB`
})
</script>

<template>
  <p v-if="error" class="error">{{ error }}</p>
  <template v-if="!editing">
    <div v-if="dev" class="lora">
      <p>
        <span :class="['pill', dev.joined ? 'succeeded' : 'queued']">{{ dev.joined ? (dev.mode === 'abp' ? 'ABP session' : 'joined') : 'waiting to join' }}</span>
        DevEUI <code>{{ dev.devEui }}</code>
        <template v-if="dev.devAddr"> · DevAddr <code>{{ dev.devAddr }}</code></template>
        · Class {{ dev.class || 'A' }}
        · payload {{ dev.codec?.format || 'hex' }}
      </p>
      <p class="hint">
        <template v-if="dev.lastSeen">Last uplink {{ when(dev.lastSeen) }} via <code>{{ dev.lastGateway }}</code>, {{ signal }}. </template>
        <template v-else>No uplinks yet. </template>
        Frame counters: up {{ dev.fcntUp < 0 ? '–' : dev.fcntUp }}, down {{ dev.fcntDown }}.
        <template v-if="adr"> {{ adr }}</template>
      </p>
      <div v-if="canManage" class="row">
        <button class="small" @click="edit">Change</button>
        <button v-if="dev.mode === 'otaa' && dev.joined" class="small" @click="rejoin">Force rejoin</button>
        <button class="danger small" @click="remove">Remove</button>
      </div>
      <form v-if="canManage && dev.joined" class="form" @submit.prevent="sendDownlink">
        <label>Port <input v-model="down.port" type="number" min="1" max="223" size="4" /></label>
        <label class="wide">Downlink bytes (hex) <input v-model="down.data" required placeholder="01ff" pattern="([0-9a-fA-F]{2})+" /></label>
        <label class="check"><input v-model="down.confirmed" type="checkbox" /> Confirmed</label>
        <button type="submit">Queue downlink</button>
      </form>
      <p v-if="dev.joined" class="hint">
        {{ dev.class === 'C' ? 'Downlinks go out within a second or two (Class C)' : "Downlinks go out right after the device's next uplink (Class A)" }} and show under Commands.
      </p>
    </div>
    <p v-else-if="canManage">
      Not a LoRaWAN device. <button class="small" @click="edit">Add LoRaWAN keys</button>
    </p>
    <p v-else class="hint">Not a LoRaWAN device.</p>
  </template>

  <form v-else class="form" @submit.prevent="save">
    <label>
      Activation
      <select v-model="form.mode">
        <option value="otaa">Over the air (OTAA)</option>
        <option value="abp">Personalized (ABP)</option>
      </select>
    </label>
    <label>DevEUI <input v-model="form.devEui" required placeholder="0004A30B001C0530" size="20" /></label>
    <template v-if="form.mode === 'otaa'">
      <label>JoinEUI / AppEUI <input v-model="form.joinEui" placeholder="70B3D57ED0000000" size="20" /></label>
      <label class="wide">
        AppKey
        <input v-model="form.appKey" :required="!dev || dev.mode !== 'otaa'" :placeholder="dev?.mode === 'otaa' ? 'leave empty to keep the current key' : '32 hex digits'" autocomplete="off" />
      </label>
    </template>
    <template v-else>
      <label>DevAddr <input v-model="form.devAddr" required placeholder="26011BDA" size="10" /></label>
      <label class="wide">NwkSKey <input v-model="form.nwkSKey" required placeholder="32 hex digits" autocomplete="off" /></label>
      <label class="wide">AppSKey <input v-model="form.appSKey" required placeholder="32 hex digits" autocomplete="off" /></label>
      <label class="check"><input v-model="form.relaxFCnt" type="checkbox" /> Allow counter resets (device forgets its counter on reboot)</label>
    </template>
    <label>
      Device class
      <select v-model="form.cls">
        <option value="A">A (listens after each uplink)</option>
        <option value="C">C (always listening, mains powered)</option>
      </select>
    </label>
    <label>
      Payload format
      <select v-model="form.format">
        <option value="cayenne">Cayenne LPP</option>
        <option value="fields">Fixed byte fields</option>
        <option value="hex">Keep as hex (stream "payload")</option>
      </select>
    </label>
    <label v-if="form.format === 'fields'" class="wide">
      Fields, one per line: stream offset type [scale]
      <textarea v-model="form.fields" rows="4" placeholder="temperature 0 int16 0.01&#10;battery 2 uint16le 0.001&#10;door 4 bool"></textarea>
    </label>
    <p class="hint wide">Keys are stored encrypted. Types: uint8, int8, uint16, int16, uint24, int24, uint32, int32, float32 (add "le" for little-endian), bool.</p>
    <button type="submit">Save</button>
    <button type="button" class="link" @click="editing = false, start && emit('changed')">Cancel</button>
  </form>
</template>
