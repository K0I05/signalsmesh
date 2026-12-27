<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type SignalDetector } from '../api'
import { say } from '../dialogs'
import Modal from './Modal.vue'

// Where a signal's detectors are. The log only has their numbers.
const props = defineProps<{ device: string; setup: SignalDetector[]; known: { detector: number; phase: number; calls: boolean }[] }>()
const emit = defineEmits<{ close: []; saved: [] }>()
interface Row { detector: number; phase: number; use: '' | SignalDetector['use']; seconds: number }
const guess = ref(false)
const rows = ref<Row[]>([])
const row = (d: SignalDetector): Row => ({ ...d, seconds: d.seconds ?? 0 })
{
  const used = new Set(props.setup.map((d) => d.detector))
  rows.value = [
    ...props.setup.map(row),
    // One that doesn't call its phase is usually some way before the stop line.
    ...props.known.filter((d) => !used.has(d.detector)).map((d): Row => ({ ...d, seconds: 0, use: props.setup.length || !d.phase ? '' : d.calls ? 'stop_line' : 'arrivals' })),
  ].sort((a, b) => a.detector - b.detector)
  guess.value = !props.setup.length && rows.value.some((r) => r.use)
}
const add = () => rows.value.push({ detector: Math.max(0, ...rows.value.map((r) => r.detector)) + 1, phase: 2, use: 'arrivals', seconds: 0 })
const hasArrivals = computed(() => rows.value.some((r) => r.use === 'arrivals'))

const error = ref('')
const busy = ref(false)
async function save() {
  busy.value = true
  error.value = ''
  try {
    const detectors = rows.value.filter((r) => r.use).map((r) => ({ detector: r.detector, phase: r.phase, use: r.use, ...(r.use === 'arrivals' ? { seconds: r.seconds } : {}) }))
    await api.putAttributes(props.device, 'server', { signal_detectors: { detectors } })
    say('Detectors saved')
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal v-model:error="error" title="Where the detectors are" wide @close="emit('close')">
    <form @submit.prevent="save">
      <p v-if="guess"><strong>Filled in as a guess, so check it against the intersection's drawing.</strong> Detectors that call their phase are taken to be at the stop line, the others before it.</p>
      <table v-if="rows.length">
        <thead><tr><th>Detector</th><th>Used for</th><th>Phase</th><th>Seconds to the stop line</th></tr></thead>
        <tbody>
          <tr v-for="(r, i) in rows" :key="i">
            <td><input v-model.number="r.detector" type="number" min="1" max="255" required aria-label="Detector" /></td>
            <td>
              <select v-model="r.use" aria-label="Used for">
                <option value="">Not used</option>
                <option value="arrivals">Counting arrivals</option>
                <option value="stop_line">Seeing who waits at the stop line</option>
              </select>
            </td>
            <td><input v-if="r.use" v-model.number="r.phase" type="number" min="1" max="255" required aria-label="Phase" /></td>
            <td><input v-if="r.use === 'arrivals'" v-model.number="r.seconds" type="number" min="0" max="60" step="0.1" required aria-label="Seconds to the stop line" /></td>
          </tr>
        </tbody>
      </table>
      <p><button type="button" class="link" @click="add">Add a detector</button></p>
      <p v-if="hasArrivals" class="hint">Seconds are how long a vehicle takes from the detector to the stop line without slowing down: 100 m at 50 km/h is 7.2 s. Leave 0 for a detector right at the line.</p>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy">Save</button>
      </div>
    </form>
  </Modal>
</template>
