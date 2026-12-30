<script setup lang="ts">
import { onBeforeUnmount, onMounted, onUnmounted, ref, useId } from 'vue'
import HelpButton from './HelpButton.vue'

// A dialog over the page. The ×, Escape and a click outside all close it.
// Pages hold the fields of a form for something new, so closing it by
// accident does not lose what was typed. side puts it
// against the right edge, for looking at one item of a list.
// help is the guide that its ? opens.
defineProps<{ title: string; side?: boolean; wide?: boolean; help?: string }>()
// What went wrong in here. It starts and ends empty, so one dialog's error
// does not show in the next one or on the page.
const error = defineModel<string>('error')
const emit = defineEmits<{ close: [] }>()
const el = ref<HTMLDialogElement | null>(null)
const id = useId()
const before = document.activeElement as HTMLElement | null

onMounted(() => {
  if (error.value) error.value = ''
  el.value!.showModal()
})
onBeforeUnmount(() => {
  if (error.value) error.value = ''
})
onUnmounted(() => before?.isConnected && before.focus({ preventScroll: true }))

// Only a click that starts and ends outside closes it, not a text
// selection that was dragged out of a field.
const outside = (e: MouseEvent) => {
  const r = el.value!.getBoundingClientRect()
  return e.target === el.value && (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom)
}
const pressed = ref(false)
// File pickers send their own cancel event through the dialog.
const own = (e: Event) => {
  if (e.target === el.value) emit('close')
}
</script>

<template>
  <dialog
    ref="el" class="modal" :class="{ side, wide }" :aria-labelledby="id"
    @cancel.prevent="own" @close="own" @pointerdown="pressed = outside($event)" @click="pressed && outside($event) && emit('close')"
  >
    <header class="modal-head">
      <h2 :id="id">{{ title }}</h2>
      <HelpButton v-if="help" :topic="help" />
      <slot name="head" />
      <button type="button" class="modal-x" aria-label="Close" title="Close (Esc)" @click="emit('close')">×</button>
    </header>
    <div class="modal-body">
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <slot />
    </div>
  </dialog>
</template>
