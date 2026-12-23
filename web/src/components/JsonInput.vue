<script setup lang="ts">
import { ref, watch } from 'vue'

// Edits any JSON value as text. The form cannot be sent while it is not
// valid JSON.
withDefaults(defineProps<{ rows?: number; placeholder?: string }>(), { rows: 3 })
const model = defineModel<any>()
const show = (v: unknown) => (v === undefined || (typeof v === 'object' && v && !Object.keys(v).length) ? '' : JSON.stringify(v, null, 2))
const text = ref(show(model.value))
let last = JSON.stringify(model.value)
watch(model, (v) => {
  if (JSON.stringify(v) !== last) {
    last = JSON.stringify(v)
    text.value = show(v)
  }
}, { deep: true })
function update(e: Event) {
  const el = e.target as HTMLTextAreaElement
  try {
    const v = text.value.trim() ? JSON.parse(text.value) : undefined
    last = JSON.stringify(v)
    model.value = v
    el.setCustomValidity('')
  } catch (err) {
    el.setCustomValidity(`Not valid JSON: ${(err as Error).message}`)
  }
}
</script>

<template><textarea v-model="text" :rows="rows" :placeholder="placeholder" spellcheck="false" @input="update" /></template>
