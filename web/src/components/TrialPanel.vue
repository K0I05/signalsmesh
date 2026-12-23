<script setup lang="ts">
import { ref, watch } from 'vue'
import type { Device, Trial } from '../api'

// Tries an unsaved calculation or automation on one device.
const props = defineProps<{ devices: Device[]; run: (resourceId: string) => Promise<Trial>; condition: boolean }>()
const device = ref('')
const result = ref<Trial | null>(null)
const error = ref('')
watch(device, () => (result.value = null))
async function go() {
  error.value = ''
  result.value = null
  try {
    result.value = await props.run(device.value)
  } catch (e) {
    error.value = (e as Error).message
  }
}
const show = (v: unknown) => {
  if (Array.isArray(v)) return `${v.length} values`
  return v === null || v === undefined ? 'no value' : typeof v === 'object' ? JSON.stringify(v) : String(v)
}
</script>

<template>
  <div class="full trial">
    <div class="picker">
      Try it with
      <select v-model="device" aria-label="Device to try it with">
        <option value="" disabled>Choose a device…</option>
        <option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option>
      </select>
      <button type="button" class="secondary small" :disabled="!device" @click="go">Try</button>
      <span class="hint">Uses the latest values. Nothing is written or sent.</span>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <div v-if="result" class="trial-result">
      <p v-if="result.error" class="error">{{ result.error }}</p>
      <p v-if="condition">The condition is <strong>{{ result.holds ? 'true' : 'not true' }}</strong> now.</p>
      <p v-if="Object.keys(result.inputs ?? {}).length">
        Read <code v-for="(v, k) in result.inputs" :key="k">{{ k }} = {{ show(v) }}</code>
      </p>
      <p v-if="result.members !== undefined">Combined {{ result.members }} device{{ result.members === 1 ? '' : 's' }}.</p>
      <p v-if="Object.keys({ ...result.streams, ...result.attributes }).length">
        Would write <code v-for="(v, k) in { ...result.streams, ...result.attributes }" :key="k">{{ k }} = {{ show(v) }}</code>
        <template v-if="result.targets?.length"> on {{ result.targets.join(', ') }}</template>
      </p>
      <p v-else-if="!result.steps && !result.error">Nothing to write.</p>
      <ol v-if="result.steps?.length">
        <li v-for="(s, i) in result.steps" :key="i">{{ s.step }}: {{ s.detail }} <span v-if="s.error" class="error">{{ s.error }}</span></li>
      </ol>
    </div>
  </div>
</template>
