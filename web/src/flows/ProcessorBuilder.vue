<script setup lang="ts" generic="S extends CalcSpec | AutomationSpec">
import { onUnmounted, ref, watch, type Ref } from 'vue'
import { api, type AutomationSpec, type CalcSpec, type Device, type Processor } from '../api'
import AutomationFields from '../components/AutomationFields.vue'
import CalculationFields from '../components/CalculationFields.vue'
import TrialPanel from '../components/TrialPanel.vue'
import { clean } from '../processing'

// Builds a calculation or automation beside the map, with the same fields
// as their own pages.
const props = defineProps<{ kind: 'calculation' | 'automation'; workspace: string; initial: S; name: string; saved: Processor<S> | null; devices: Device[] }>()
const emit = defineEmits<{ draft: [p: Processor<S> | null]; saved: []; cancel: [] }>()
const name = ref(props.name)
const spec = ref(JSON.parse(JSON.stringify(props.initial))) as Ref<S>
const error = ref('')
const saving = ref(false)
const calls = (props.kind === 'calculation' ? api.calculations : api.automations) as unknown as {
  create: (ws: string, p: { name: string; spec: S }) => Promise<unknown>
  update: (p: { id: string; name: string; spec: S; enabled: boolean }) => Promise<unknown>
  test: typeof api.calculations.test
}

watch([name, spec], () => {
  emit('draft', { id: props.saved?.id ?? 'draft', workspaceId: props.workspace, name: name.value, spec: spec.value, enabled: props.saved?.enabled ?? true, runs: 0, lastError: '' })
}, { immediate: true, deep: true })
onUnmounted(() => emit('draft', null))

async function save() {
  if (saving.value) return
  error.value = ''
  saving.value = true
  try {
    const body = { name: name.value, spec: clean<S>(spec.value) }
    if (props.saved) await calls.update({ ...body, id: props.saved.id, enabled: props.saved.enabled })
    else await calls.create(props.workspace, body)
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  }
  saving.value = false
}
const test = (resourceId: string) => calls.test(props.workspace, clean<CalcSpec>(spec.value), resourceId)
</script>

<template>
  <form class="card builder" :class="kind" @submit.prevent="save">
    <div class="builder-head">
      <input v-model="name" class="grow" required aria-label="Name" :placeholder="kind === 'calculation' ? 'Name of the calculation, such as Dew point' : 'Name of the automation, such as Cool the server room'" />
      <button type="submit" :disabled="saving">{{ saved ? 'Save changes' : `Create ${kind}` }}</button>
      <button type="button" class="secondary" @click="emit('cancel')">Cancel</button>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <div class="block-fields form">
      <CalculationFields v-if="kind === 'calculation'" v-model="(spec as CalcSpec)" :devices="devices" />
      <AutomationFields v-else v-model="(spec as AutomationSpec)" :devices="devices" :saved="!!saved" />
    </div>
    <div class="builder-preview">
      <TrialPanel :devices="devices" :run="test" :condition="!!spec.when && (spec as CalcSpec).kind !== 'rollup'" />
    </div>
  </form>
</template>
