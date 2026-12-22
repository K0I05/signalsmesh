<script setup lang="ts">
import { computed } from 'vue'
import type { Device, ResourceSelector } from '../api'
import LabelsInput from './LabelsInput.vue'

// Chooses what a calculation or automation runs on.
defineProps<{ devices: Device[] }>()
const model = defineModel<ResourceSelector>({ required: true })
const mode = computed({
  get: () => (model.value.resourceId !== undefined ? 'one' : (model.value.kind ?? 'device')),
  set: (m) => {
    model.value = m === 'one' ? { resourceId: '' } : { kind: m as 'device' | 'asset', labels: model.value.labels }
  },
})
</script>

<template>
  <label class="wide">
    Runs on
    <span class="picker">
      <select v-model="mode">
        <option value="device">Devices with labels</option>
        <option value="asset">Assets with labels</option>
        <option value="one">One device</option>
      </select>
      <select v-if="mode === 'one'" v-model="model.resourceId" required aria-label="Device">
        <option value="" disabled>Choose…</option>
        <option v-if="model.resourceId && !devices.some((d) => d.id === model.resourceId)" :value="model.resourceId">
          {{ model.resourceId }}
        </option>
        <option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option>
      </select>
      <LabelsInput v-else v-model="model.labels" class="grow" required placeholder="kind=freezer, site=north" aria-label="Labels" />
    </span>
  </label>
</template>
