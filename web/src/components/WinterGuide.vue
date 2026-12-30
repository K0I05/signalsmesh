<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type WinterGuide, type WinterGuideReport } from '../api'
import { confirm, say } from '../dialogs'
import { KIND } from '../winter'
import { nameOf } from '../workspace'
import Modal from './Modal.vue'

// How much a workspace spreads in which weather.
const props = defineProps<{ workspace: string }>()
const emit = defineEmits<{ close: [] }>()
const report = ref<WinterGuideReport>()
const form = ref<WinterGuide>()
const error = ref('')
const busy = ref(false)
function take(r: WinterGuideReport) {
  report.value = r
  const { rates, sand, plough, between } = r.guide
  form.value = JSON.parse(JSON.stringify({ rates: rates ?? [], sand, plough, between }))
}
async function run(fn: () => Promise<WinterGuideReport>, done = '') {
  busy.value = true
  error.value = ''
  try {
    take(await fn())
    if (done) say(done)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
onMounted(() => run(() => api.winterGuide(props.workspace)))
const own = computed(() => report.value?.guide.workspace === props.workspace)
const from = computed(() => {
  const g = report.value?.guide
  if (!g?.workspace) return 'These are the values that everybody starts with.'
  return own.value ? 'This workspace has its own values.' : `These are the values of ${nameOf(g.workspace) || 'a workspace above'}. Saving makes a guide for this workspace.`
})
const reset = async () =>
  (await confirm('Remove the own values?', { text: 'The guide of the workspace above holds again, or the one that everybody starts with.', action: 'Remove' })) && run(() => api.resetWinterGuide(props.workspace), 'Removed')
</script>

<template>
  <Modal help="winter-maintenance#set-your-own-amounts" v-model:error="error" title="Salt guide" wide @close="emit('close')">
    <p>How much salt to spread on a km of lane, by the weather and the temperature of the road. The advice stays between the least and the most. Where no line fits, it is too cold for salt.</p>
    <p class="hint">{{ from }} Rates for snow, rain and frost follow the anti-icing manual of the US Federal Highway Administration (FHWA-RD-95-202). Those for ice, and the values for sand and plowing, are our own starting values. Set what your agency has approved.</p>
    <form v-if="form && report" class="form winter-guide" @submit.prevent="run(() => api.setWinterGuide(workspace, form!), 'Saved. New plans come within a few minutes.')">
      <fieldset :disabled="!report.canEdit || busy" class="full">
        <table>
          <thead><tr><th>Weather</th><th>Road above (°C)</th><th>up to (°C)</th><th>Least (kg)</th><th>Most (kg)</th><th></th></tr></thead>
          <tbody>
            <tr v-for="(r, i) in form.rates" :key="i">
              <td><select v-model="r.kind" aria-label="Weather"><option v-for="(k, v) in KIND" :key="v" :value="v">{{ k }}</option></select></td>
              <td><input v-model.number="r.from" type="number" step="any" min="-40" max="10" required aria-label="Road above" /></td>
              <td><input v-model.number="r.to" type="number" step="any" min="-40" max="10" required aria-label="Road up to" /></td>
              <td><input v-model.number="r.least" type="number" step="any" min="0" max="500" required aria-label="Least" /></td>
              <td><input v-model.number="r.most" type="number" step="any" min="0" max="500" required aria-label="Most" /></td>
              <td><button v-if="report.canEdit" type="button" class="link" :aria-label="`Remove line ${i + 1}`" @click="form.rates.splice(i, 1)">Remove</button></td>
            </tr>
          </tbody>
        </table>
        <button v-if="report.canEdit" type="button" class="secondary small" @click="form.rates.push({ kind: 'frost', from: -20, to: -12, least: 0, most: 0 })">Add a line</button>
        <div class="winter-more">
          <label>Sand on a km of lane (kg) <input v-model.number="form.sand" type="number" min="0" max="1000" required /></label>
          <label>Plow from this much snow (cm) <input v-model.number="form.plough" type="number" min="0.1" max="30" step="any" required /></label>
          <label>Hours between two rounds, at least <input v-model.number="form.between" type="number" min="1" max="12" required /></label>
        </div>
      </fieldset>
      <div v-if="report.canEdit" class="full">
        <button type="submit" :disabled="busy">Save</button>
        <button v-if="own" type="button" class="secondary" :disabled="busy" @click="reset">Remove own values</button>
      </div>
      <p v-else class="hint full">An admin of this workspace can change the guide.</p>
    </form>
  </Modal>
</template>
