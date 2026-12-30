<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { floorPicture } from '../api'

// The drawing of a floor, or squared paper without one. What goes on top is
// placed by its share of the width and the height.
const props = defineProps<{ building: string; floor?: { id: string; drawnAt?: string; width: number; height: number }; own?: Blob | null }>()
const src = ref('')
const size = ref<[number, number]>([12, 7])
let run = 0
function show(b?: Blob | null) {
  if (src.value) URL.revokeObjectURL(src.value)
  src.value = b ? URL.createObjectURL(b) : ''
}
watch(() => [props.floor?.id, props.floor?.drawnAt, props.own], async () => {
  const mine = ++run
  const f = props.floor
  if (props.own === undefined && f?.drawnAt) size.value = [f.width, f.height]
  const got = props.own !== undefined ? props.own : f?.drawnAt ? await floorPicture(props.building, f).catch(() => null) : null
  if (mine !== run) return
  show(got)
  if (!got) size.value = [12, 7]
}, { immediate: true })
onUnmounted(() => (run++, show()))
const loaded = (e: Event) => {
  const i = e.target as HTMLImageElement
  size.value = [i.naturalWidth, i.naturalHeight]
}
</script>

<template>
  <div class="floor-plan" :class="{ blank: !src }" :style="{ aspectRatio: `${size[0]} / ${size[1]}` }">
    <img v-if="src" :src="src" alt="" draggable="false" @load="loaded" />
    <slot />
  </div>
</template>
