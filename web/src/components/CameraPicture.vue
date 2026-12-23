<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { useReader } from '../reader'

// One picture. They need the sign-in, so they are read as data and not by
// their address. The last one stays until the next is there.
const props = defineProps<{ device: string; image?: string; full?: boolean; alt: string }>()
const reader = useReader()
const src = ref('')
const failed = ref(false)
let run = 0
function show(url: string) {
  if (src.value) URL.revokeObjectURL(src.value)
  src.value = url
}
watch(
  () => [props.device, props.image, props.full],
  async ([device], old) => {
    const mine = ++run
    failed.value = false
    if (!props.image || (old && old[0] !== device)) show('')
    if (!props.image) return
    try {
      const blob = await reader.picture(props.device, props.image, !!props.full)
      if (mine === run) show(URL.createObjectURL(blob))
    } catch {
      if (mine === run) {
        show('')
        failed.value = true
      }
    }
  },
  { immediate: true },
)
onUnmounted(() => {
  run++
  show('')
})
</script>

<template>
  <span class="picture">
    <img v-if="src" :src="src" :alt="alt" />
    <small v-else>{{ failed ? 'Could not load this picture' : image ? 'Loading…' : 'No picture yet' }}</small>
  </span>
</template>
