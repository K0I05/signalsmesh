<script setup lang="ts" generic="T extends { ownerWorkspace: string; access?: string }">
import { computed, watch } from 'vue'
import { currentWorkspace, scope } from '../workspace'

// Narrows a list to the picked workspace and what is inside it, to what
// others share, or to everything the user can see.
export type Scope = 'here' | 'shared' | 'all'
const props = defineProps<{ items: T[] }>()
const emit = defineEmits<{ shown: [items: T[]] }>()
const model = defineModel<Scope>({ required: true })

const sets = computed(() => ({
  here: props.items.filter((x) => scope.value.has(x.ownerWorkspace)),
  shared: props.items.filter((x) => x.access === 'shared'),
  all: props.items,
}))
const tabs = computed(() =>
  [
    { id: 'here' as const, label: currentWorkspace.value?.name ?? 'This workspace' },
    { id: 'shared' as const, label: 'Shared with me' },
    { id: 'all' as const, label: 'Everything' },
  ].filter((t) => t.id !== 'shared' || sets.value.shared.length),
)
watch([sets, model], () => emit('shown', sets.value[model.value]), { immediate: true })
</script>

<template>
  <span class="segmented" role="group" aria-label="Which ones to list">
    <button v-for="t in tabs" :key="t.id" type="button" :aria-pressed="model === t.id" @click="model = t.id">
      {{ t.label }} <small>{{ sets[t.id].length }}</small>
    </button>
  </span>
</template>
