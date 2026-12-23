<script setup lang="ts">
import type { Device, LatestRow } from '../api'
import type { Pick } from './streams'

// The Devices block of a builder.
defineProps<{ devices: Device[]; names: Map<string, string>; rows: LatestRow[]; looked: boolean }>()
const form = defineModel<Pick>({ required: true })
</script>

<template>
  <label>
    Read
    <select v-model="form.pick">
      <option value="labels">Devices with labels</option>
      <option value="one">One device or asset</option>
    </select>
  </label>
  <label v-if="form.pick === 'labels'" class="wide">Labels <input v-model="form.labels" placeholder="site=hangar-7, kind=meter" /></label>
  <label v-else class="wide">
    Device
    <select v-model="form.deviceId">
      <option value="" disabled>Choose…</option>
      <option v-if="form.deviceId && !devices.some((d) => d.id === form.deviceId)" :value="form.deviceId">{{ names.get(form.deviceId) ?? form.deviceId }}</option>
      <option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option>
    </select>
  </label>
  <p v-if="looked && form.pick === 'labels'" class="hint full">
    <template v-if="rows.length">{{ rows.slice(0, 8).map((r) => r.device.name).join(', ') }}{{ rows.length > 8 ? ` and ${rows.length - 8} more` : '' }}</template>
    <template v-else>No device you can see has these labels yet.</template>
  </p>
</template>
