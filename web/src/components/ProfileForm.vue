<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type ConnectionProfile, type DeviceType, type LoRaCodec } from '../api'
import { applied } from '../profiles'
import { PROTOCOLS, canShare, tidy, type Spec } from '../edge'
import { fieldsText, parseFields } from '../lorawan'
import { hasRole } from '../workspace'
import EdgeSpecForm from './EdgeSpecForm.vue'
import Modal from './Modal.vue'

// How all devices of a type connect: everything but what each has for itself.
const props = defineProps<{ type: DeviceType }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const error = ref('')
const saving = ref(false)
const was = JSON.parse(JSON.stringify(props.type.spec.connection ?? {})) as ConnectionProfile
const admin = hasRole(props.type.workspaceId, 'admin')
const quiet = ref(was.quietAfter ?? '')
const every = ref(was.reportEvery ?? '')

const section = ref(was.edge?.section ?? '')
const spec = ref<Spec>(was.edge?.spec ?? {})
const all = ref(false)
const choices = Object.entries(PROTOCOLS).filter(([k]) => canShare(k))
function choose(s: string) {
  section.value = s
  spec.value = s === was.edge?.section ? JSON.parse(JSON.stringify(props.type.spec.connection!.edge!.spec)) : s ? JSON.parse(JSON.stringify(PROTOCOLS[s]!.start)) : {}
}

const lora = ref(!!was.lorawan)
const cls = ref(was.lorawan?.class ?? 'A')
const format = ref<LoRaCodec['format']>(was.lorawan ? was.lorawan.codec.format || 'hex' : 'cayenne')
const fields = ref(fieldsText(was.lorawan?.codec.fields))

const result = computed<ConnectionProfile | undefined>(() => {
  const p: ConnectionProfile = {}
  if (section.value) p.edge = { section: section.value, spec: tidy(section.value, spec.value) }
  if (lora.value) p.lorawan = { class: cls.value, codec: { ...(format.value === was.lorawan?.codec.format ? was.lorawan.codec : {}), format: format.value, fields: format.value === 'fields' ? parseFields(fields.value) : undefined } }
  if (quiet.value.trim()) p.quietAfter = quiet.value.trim()
  if (every.value.trim()) p.reportEvery = every.value.trim()
  return Object.keys(p).length ? p : undefined
})
async function save() {
  error.value = ''
  saving.value = true
  try {
    const t = props.type
    const r = await api.updateDeviceType({ ...t, spec: { ...t.spec, connection: result.value } })
    applied(r.applied)
    emit('saved')
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
  }
  saving.value = false
}
</script>

<template>
  <Modal help="devices#connection-profiles" :title="`How devices of the type ${type.name} connect`" wide v-model:error="error" @close="emit('close')">
    <form class="form edge-form" @submit.prevent="save">
      <p class="hint full">
        What you set here is the same for all of them. Each device keeps its own address, user name, password and keys. When you save, the devices
        that have these settings now get the new ones. A device that was given settings of its own is left alone.
      </p>

      <h3 class="full edge-head">
        Read by an edge node
        <button v-if="section && admin" type="button" class="link" @click="all = !all">{{ all ? 'Back to the form' : 'All settings as text' }}</button>
      </h3>
      <label class="full">
        What they speak
        <select :value="section" :disabled="!admin" @change="choose(($event.target as HTMLSelectElement).value)">
          <option value="">Nothing set</option>
          <option v-for="[k, p] in choices" :key="k" :value="k">{{ p.name }}</option>
        </select>
        <span v-if="!admin" class="hint">Only admins of its workspace change this part.</span>
      </label>
      <EdgeSpecForm v-if="section && admin" :key="section" :section="section" :spec="spec" :all="all" secrets shared @all="spec = $event" />

      <h3 class="full">LoRaWAN</h3>
      <label class="check full"><input v-model="lora" type="checkbox" /> They send over LoRaWAN</label>
      <template v-if="lora">
        <label>Device class <select v-model="cls"><option value="A">A (listens after each uplink)</option><option value="C">C (always listening, mains powered)</option></select></label>
        <label>Payload format <select v-model="format"><option value="cayenne">Cayenne LPP</option><option value="fields">Fixed byte fields</option><option value="hex">Keep as hex (stream "payload")</option></select></label>
        <label v-if="format === 'fields'" class="full">Fields, one per line: stream offset type [scale]
          <textarea v-model="fields" rows="4" placeholder="temperature 0 int16 0.01&#10;battery 2 uint16le 0.001"></textarea>
        </label>
      </template>

      <h3 class="full">How often they should send</h3>
      <label>Quiet after <input v-model="quiet" placeholder="1h" size="8" pattern="\s*\d+(\.\d+)?[smhd]\s*" title="A number and s, m, h or d, such as 10m" /></label>
      <label>Expected every <input v-model="every" placeholder="not set" size="8" pattern="\s*\d+(\.\d+)?[smhd]\s*" title="A number and s, m, h or d, such as 1m" /></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="emit('close')">Cancel</button><button type="submit" :disabled="saving">Save</button></div>
    </form>
  </Modal>
</template>
