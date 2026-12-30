<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import type { Thing } from '../api'
import { nameOf } from '../workspace'

// Picks a device or asset by typing a part of its name.
const props = defineProps<{ things: Thing[]; placeholder?: string; required?: boolean; label?: string }>()
const model = defineModel<string>({ required: true })
const list = useId()
const text = ref('')
const names = computed(() => {
  const count = new Map<string, number>()
  for (const t of props.things) count.set(t.name, (count.get(t.name) ?? 0) + 1)
  // Those of the same name are told apart by their workspace, then their ID.
  const seen = new Map<string, Thing>()
  for (const t of props.things) {
    let n = count.get(t.name)! > 1 ? `${t.name} (${nameOf(t.workspaceId)})` : t.name
    if (seen.has(n)) n = `${n} ${t.id.slice(0, 8)}`
    seen.set(n, t)
  }
  return seen
})
const field = ref<HTMLInputElement>()
watch(
  [model, names],
  () => {
    const now = names.value.get(text.value)?.id ?? ''
    if (model.value !== now) text.value = [...names.value].find(([, t]) => t.id === model.value)?.[0] ?? (model.value ? '' : text.value)
  },
  { immediate: true },
)
function typed() {
  const hit = names.value.get(text.value) ?? [...names.value].find(([n]) => n.toLowerCase() === text.value.trim().toLowerCase())?.[1]
  model.value = hit?.id ?? ''
  field.value?.setCustomValidity(text.value && !hit ? 'Pick one of the list' : '')
}
</script>

<template>
  <input ref="field" v-model="text" :list="list" :placeholder="placeholder ?? 'Type a name'" :required="required" :aria-label="label" autocomplete="off" @input="typed" />
  <datalist :id="list"><option v-for="[n, t] in names" :key="t.id" :value="n">{{ t.type ?? t.kind }}</option></datalist>
</template>
