<script setup lang="ts">
// A guide. Its HTML is made from this project's own files when the app is
// built, never from anything that people or devices send.
defineProps<{ html: string }>()
const emit = defineEmits<{ go: [topic: string] }>()
function click(e: MouseEvent) {
  if (e.ctrlKey || e.metaKey || e.shiftKey || e.button) return
  const t = e.target as HTMLElement
  const a = t.closest('a')
  const to = a?.getAttribute('href')
  if (to?.startsWith('/help')) {
    e.preventDefault()
    emit('go', to.replace(/^\/help\/?/, ''))
  } else if (!a && t instanceof HTMLImageElement) window.open(t.src, '_blank', 'noopener')
}
</script>

<template>
  <!-- eslint-disable-next-line vue/no-v-html -->
  <div class="help-text" @click="click" v-html="html"></div>
</template>
