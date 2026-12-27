<script setup lang="ts">
import { ref } from 'vue'
import { api, type RoadSetup } from '../api'
import { say } from '../dialogs'
import Modal from './Modal.vue'

// What a road forecast has to know about the place.
const props = defineProps<{ device: string; setup?: RoadSetup }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const form = ref({
  enabled: props.setup?.enabled ?? true, weather: props.setup?.weather ?? 'public', sensor: props.setup?.sensor || 1, surface: props.setup?.surface ?? '',
  bridge: props.setup?.bridge ?? false, sky: Math.round((props.setup?.skyView || 1) * 100), traffic: String(props.setup?.traffic || 1), salt: props.setup?.salt ?? '',
})
const TRAFFIC: Record<string, string> = { '0.3': 'Little', '1': 'Usual', '2': 'Heavy' }
if (!TRAFFIC[form.value.traffic]) TRAFFIC[form.value.traffic] = `${form.value.traffic} times the usual`
const error = ref('')
const busy = ref(false)
async function save() {
  busy.value = true
  error.value = ''
  const f = form.value
  const { surface: _surface, bridge: _bridge, skyView: _sky, traffic: _traffic, salt: _salt, ...rest } = props.setup ?? {}
  try {
    await api.putAttributes(props.device, 'server', {
      road_forecast: {
        ...rest, enabled: f.enabled, weather: f.weather, sensor: f.sensor,
        ...(f.surface ? { surface: f.surface } : {}), ...(f.bridge ? { bridge: true } : {}),
        ...(f.sky < 100 ? { skyView: f.sky / 100 } : {}), ...(f.traffic !== '1' ? { traffic: Number(f.traffic) } : {}), ...(f.salt ? { salt: f.salt } : {}),
      },
    })
    say(f.enabled ? 'Saved. The forecast comes in a few minutes.' : 'Road forecast switched off')
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal v-model:error="error" title="Road forecast" @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label class="check full"><input v-model="form.enabled" type="checkbox" /> Forecast the road at this station every hour</label>
      <label class="full">Weather
        <select v-model="form.weather">
          <option value="public">From Environment Canada, corrected by this station</option>
          <option value="station">From this station alone</option>
        </select>
      </label>
      <p class="hint full">{{ form.weather === 'public'
        ? 'The server asks Environment Canada for the weather in a small area around the station. It sends no names.'
        : 'Nothing is asked from outside. That works for some hours; after about 6 hours it is much less sure.' }}</p>
      <label>Road sensor <input v-model.number="form.sensor" type="number" min="1" max="99" required /></label>
      <label>Surface
        <select v-model="form.surface">
          <option value="">As the station says</option>
          <option value="asphalt">Asphalt</option>
          <option value="concrete">Concrete</option>
        </select>
      </label>
      <label>Open sky (%) <input v-model.number="form.sky" type="number" min="10" max="100" required /></label>
      <label>Traffic <select v-model="form.traffic"><option v-for="(name, v) in TRAFFIC" :key="v" :value="v">{{ name }}</option></select></label>
      <label class="full">Salting and ploughing in winter
        <select v-model="form.salt">
          <option value="">Learn it from the road sensor</option>
          <option value="yes">Yes, as on a main road</option>
          <option value="no">No</option>
        </select>
      </label>
      <label class="check full"><input v-model="form.bridge" type="checkbox" /> On a bridge, with air below</label>
      <p class="hint full">Open sky is how much of the sky the road sees. Trees, buildings and rock walls take some away, which keeps a road warmer at night and cooler by day.</p>
      <div class="modal-foot full">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy">Save</button>
      </div>
    </form>
  </Modal>
</template>
