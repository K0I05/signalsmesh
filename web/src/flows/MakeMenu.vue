<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref } from 'vue'
import type { Made } from './graph'

// Asks what to make, from scratch or from a stream.
const props = defineProps<{ only?: Made[] }>()
const emit = defineEmits<{ make: [kind: Made]; close: [] }>()
const ALL: [Made, string, string][] = [
  ['flow', 'Flow', 'Averages, totals and peaks over time'],
  ['alarm', 'Alarm rule', 'Tell someone when a limit is passed'],
  ['calculation', 'Calculation', 'A formula worked out on every reading'],
  ['automation', 'Automation', 'Send a command, call a webhook, ask Claude'],
]
const root = ref<HTMLElement | null>(null)
const outside = (e: Event) => !root.value?.contains(e.target as Node) && emit('close')
const key = (e: KeyboardEvent) => e.key === 'Escape' && emit('close')
onMounted(async () => {
  await nextTick()
  root.value?.querySelector('button')?.focus({ preventScroll: true })
  window.addEventListener('pointerdown', outside)
  window.addEventListener('keydown', key)
})
onUnmounted(() => {
  window.removeEventListener('pointerdown', outside)
  window.removeEventListener('keydown', key)
})
</script>

<template>
  <div ref="root" class="card makemenu" role="menu">
    <button v-for="[k, title, what] in ALL.filter(([k]) => !props.only || props.only.includes(k))" :key="k" type="button" role="menuitem" :class="k" @click="emit('make', k)">
      <strong>{{ title }}</strong><small>{{ what }}</small>
    </button>
  </div>
</template>
