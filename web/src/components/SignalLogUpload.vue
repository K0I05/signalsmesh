<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, type Device } from '../api'
import { browserZone } from '../widgets/timerange'
import { hasRole } from '../workspace'
import Modal from './Modal.vue'

// Adds a log file to a signal. Without device, the person picks one.
const props = defineProps<{ device?: string }>()
const emit = defineEmits<{ close: []; added: [device: string, from: string, to: string] }>()
const devices = ref<Device[]>([])
const id = ref(props.device ?? '')
const zones = Intl.supportedValuesOf?.('timeZone') ?? []
const zone = ref(browserZone())
const file = ref<File | null>(null)
const busy = ref(false)
const error = ref('')
onMounted(async () => {
  if (props.device) return
  try {
    devices.value = (await api.listDevices()).filter((d) => hasRole(d.ownerWorkspace, 'editor'))
  } catch (e) {
    error.value = (e as Error).message
  }
})
async function send() {
  busy.value = true
  error.value = ''
  try {
    const r = await api.uploadSignalLog(id.value, file.value!, zone.value)
    emit('added', id.value, r.from, r.to)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal v-model:error="error" title="Add a log file" @close="emit('close')">
    <form class="form" @submit.prevent="send">
      <p class="hint wide">
        A CSV with a time, an event code and a parameter on each line, such as <code>2026-06-01 07:00:00.1,1,2</code>. Many controllers and central systems can
        export their high-resolution log like this. Events that are here already are skipped.
      </p>
      <label v-if="!props.device" class="wide">Signal
        <select v-model="id" required>
          <option value="" disabled>Pick a device</option>
          <option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option>
        </select>
      </label>
      <label class="wide">File <input type="file" accept=".csv,.txt,text/csv,text/plain" required @change="file = ($event.target as HTMLInputElement).files?.[0] ?? null" /></label>
      <label class="wide">Its times are in
        <select v-model="zone">
          <option v-if="!zones.includes(zone)" :value="zone">{{ zone }}</option>
          <option v-if="!zones.includes('UTC') && zone !== 'UTC'" value="UTC">UTC</option>
          <option v-for="z in zones" :key="z" :value="z">{{ z }}</option>
        </select>
      </label>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy || !file || !id">{{ busy ? 'Adding…' : 'Add' }}</button>
      </div>
    </form>
  </Modal>
</template>
