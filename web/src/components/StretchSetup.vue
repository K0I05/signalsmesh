<script setup lang="ts">
import { ref } from 'vue'
import { api, type StretchPart, type StretchSetup } from '../api'
import { say } from '../dialogs'

// How a road is cut into stretches, and what it is like.
const props = defineProps<{ resource: string; setup?: StretchSetup }>()
const emit = defineEmits<{ saved: []; cancel: [] }>()
const s = props.setup
const form = ref({ enabled: s ? s.enabled : true, length: s?.length || 1000, surface: s?.surface || 'asphalt', salt: s?.salt ?? '' })
interface Row { from: number | ''; to: number | ''; kind: string; surface: string; hidden: number | '' }
const rows = ref<Row[]>((s?.parts ?? []).map((p) => ({ from: p.from / 1000, to: p.to / 1000, kind: p.bridge ? 'bridge' : '', surface: p.surface ?? '', hidden: p.skyView ? Math.round((1 - p.skyView) * 100) : '' })))
const add = () => rows.value.push({ from: '', to: '', kind: 'bridge', surface: '', hidden: '' })
const busy = ref(false)
const error = ref('')
async function save() {
  busy.value = true
  error.value = ''
  const parts: StretchPart[] = rows.value.map((r) => ({ from: Math.round(Number(r.from) * 1000), to: Math.round(Number(r.to) * 1000), ...(r.kind && { bridge: true }), ...(r.surface && { surface: r.surface }), ...(r.hidden !== '' && r.hidden > 0 && { skyView: 1 - r.hidden / 100 }) }))
  try {
    if (parts.some((p) => !(p.to > p.from))) throw new Error('Each part must end after it begins.')
    // What this form does not know stays as it is.
    await api.putAttributes(props.resource, 'server', { road_stretches: { ...s, ...form.value, salt: form.value.salt || undefined, parts } })
    say(form.value.enabled ? 'Saved. The forecast comes within a few minutes.' : 'No longer forecast')
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <form class="form stretch-form" @submit.prevent="save">
    <label class="check full"><input v-model="form.enabled" type="checkbox" /> Forecast this road stretch by stretch</label>
    <label>Length of a stretch (m) <input v-model.number="form.length" type="number" min="200" max="5000" step="100" required /></label>
    <label>Pavement <select v-model="form.surface"><option value="asphalt">Asphalt</option><option value="concrete">Concrete</option></select></label>
    <label class="full">Salted and ploughed in winter?
      <select v-model="form.salt"><option value="">As at the nearest station</option><option value="yes">Yes, always kept open</option><option value="no">No</option></select></label>
    <div class="full">
      <strong>Parts that differ</strong>
      <p class="hint">Bridges matter most: they freeze first. The shade of hills is found by itself, that of trees and buildings is not.</p>
      <div v-for="(r, i) in rows" :key="i" class="stretch-part">
        <label>From km <input v-model.number="r.from" type="number" min="0" step="any" required /></label>
        <label>to <input v-model.number="r.to" type="number" min="0" step="any" required /></label>
        <label>It is <select v-model="r.kind"><option value="bridge">a bridge</option><option value="">on the ground</option></select></label>
        <label>Pavement <select v-model="r.surface"><option value="">as above</option><option value="asphalt">asphalt</option><option value="concrete">concrete</option></select></label>
        <label>Sky hidden (%) <input v-model.number="r.hidden" type="number" min="0" max="90" placeholder="0" /></label>
        <button type="button" class="link" :aria-label="`Remove part ${i + 1}`" @click="rows.splice(i, 1)">Remove</button>
      </div>
      <button type="button" class="secondary small" @click="add">Add a part</button>
    </div>
    <p v-if="error" class="error full" role="alert">{{ error }}</p>
    <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('cancel')">Cancel</button></div>
  </form>
</template>
