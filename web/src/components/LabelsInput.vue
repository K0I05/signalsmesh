<script setup lang="ts">
import { ref, watch } from 'vue'
import { formatLabels, parseLabels } from '../api'

// Edits labels as "site=north, kind=meter" text.
const model = defineModel<Record<string, string> | undefined>()
const text = ref(formatLabels(model.value))
watch(model, (l) => {
  if (JSON.stringify(parseLabels(text.value)) !== JSON.stringify(l ?? {})) text.value = formatLabels(l)
})
function update() {
  const l = parseLabels(text.value)
  model.value = Object.keys(l).length ? l : undefined
}
</script>

<template><input v-model="text" @input="update" /></template>
