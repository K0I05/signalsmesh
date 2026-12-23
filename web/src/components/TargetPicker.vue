<script setup lang="ts">
import { computed } from 'vue'
import type { Target } from '../api'
import LabelsInput from './LabelsInput.vue'

// Chooses the device or asset itself, others with the same value of a
// label, or one by ID.
const props = defineProps<{ self: string; kind?: 'device' | 'asset'; required?: boolean }>()
const model = defineModel<Target | undefined>()

const mode = computed({
  get: () => (!model.value ? 'self' : model.value.resourceId !== undefined ? 'id' : 'label'),
  set: (m) => {
    model.value = m === 'self' ? undefined : m === 'id' ? { resourceId: '' } : { label: '', kind: props.kind ?? 'asset' }
  },
})
</script>

<template>
  <span class="picker">
    <select v-model="mode" :aria-label="self">
      <option v-if="!required" value="self">{{ self }}</option>
      <option v-if="required" value="self" disabled>Choose…</option>
      <option value="label">With the same label</option>
      <option value="id">One, by ID</option>
    </select>
    <template v-if="model && mode === 'label'">
      <select v-if="!kind" v-model="model.kind" aria-label="Devices or assets">
        <option value="asset">assets</option>
        <option value="device">devices</option>
      </select>
      <input v-model="model.label" required size="8" placeholder="site" aria-label="Label that must be equal" />
      <LabelsInput v-model="model.labels" placeholder="only with role=fan" aria-label="Other labels it must have" />
    </template>
    <input v-else-if="model" v-model="model.resourceId" required placeholder="ID or asset ID" aria-label="Resource ID" />
  </span>
</template>
