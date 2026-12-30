<script setup lang="ts">
import { ref } from 'vue'
import { api, type WinterAct } from '../api'
import { say } from '../dialogs'
import Modal from './Modal.vue'

// A round that no vehicle reported. The next plan counts on it.
const props = defineProps<{ route: string; first?: WinterAct }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const local = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
const a = props.first
const form = ref({ at: local(new Date()), plow: a?.plow ?? true, material: a?.material ?? '', rate: (a?.material === 'brine' ? a.litres : a?.rate) || 50, note: '' })
const busy = ref(false)
const error = ref('')
async function save() {
  busy.value = true
  error.value = ''
  try {
    await api.addWinterRound(props.route, { ...form.value, at: new Date(form.value.at).toISOString(), rate: form.value.material ? form.value.rate : 0 })
    say('Recorded. The next plan counts on it.')
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="winter-maintenance#keep-the-record" v-model:error="error" title="Record a round" @close="emit('close')">
    <p class="hint">For a round over the whole route that no vehicle on the page Vehicles reported.</p>
    <form class="form" @submit.prevent="save">
      <label>It began at <input v-model="form.at" type="datetime-local" required /></label>
      <label>Spread <select v-model="form.material"><option value="">nothing</option><option value="salt">salt</option><option value="brine">brine</option><option value="sand">sand</option></select></label>
      <label v-if="form.material">{{ form.material === 'brine' ? 'Litres' : 'Kg' }} on a km of lane <input v-model.number="form.rate" type="number" min="1" max="1000" step="any" required /></label>
      <label class="check wide"><input v-model="form.plow" type="checkbox" /> Plowed</label>
      <label class="full">Note <input v-model="form.note" maxlength="500" /></label>
      <div class="full"><button type="submit" :disabled="busy || (!form.plow && !form.material)">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
