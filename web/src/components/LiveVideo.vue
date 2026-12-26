<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { claimSlot, MOST_LIVE, playLive, VideoError } from '../video'

// A camera as it is now. It connects again when the video breaks off, and
// rests while the page is hidden. The slot shows until there is a picture.
const props = defineProps<{ device: string; name: string }>()
const video = ref<HTMLVideoElement>()
const live = ref(false)
const error = ref('')
let ctrl: AbortController | null = null
let release: (() => void) | null = null
let timer = 0
let tries = 0

async function run() {
  clearTimeout(timer)
  if (document.hidden || ctrl) return
  release ??= claimSlot()
  if (!release) {
    error.value = `At most ${MOST_LIVE} cameras are live at once.`
    timer = window.setTimeout(run, 5000)
    return
  }
  const mine = (ctrl = new AbortController())
  let final = false
  try {
    await playLive(video.value!, props.device, mine.signal, () => {
      live.value = true
      error.value = ''
      tries = 0
    })
  } catch (e) {
    error.value = (e as Error).message
    final = e instanceof VideoError && e.final
  }
  if (ctrl !== mine) return
  ctrl = null
  live.value = false
  if (final) return end()
  timer = window.setTimeout(run, Math.min(30_000, 1000 * 2 ** tries++))
}
function end() {
  clearTimeout(timer)
  ctrl?.abort()
  ctrl = null
  live.value = false
  release?.()
  release = null
}
const onVisibility = () => (document.hidden ? end() : run())
onMounted(() => {
  document.addEventListener('visibilitychange', onVisibility)
  run()
})
onUnmounted(() => {
  document.removeEventListener('visibilitychange', onVisibility)
  end()
})
</script>

<template>
  <span class="live-video">
    <slot v-if="!live" />
    <video ref="video" muted playsinline :class="{ on: live }" :aria-label="`Live video of ${name}`" />
    <span v-if="live" class="live-badge">Live</span>
    <span v-else class="live-note" role="status">{{ error || 'Connecting to the camera…' }}</span>
  </span>
</template>
