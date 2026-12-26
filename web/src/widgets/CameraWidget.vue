<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Camera } from '../api'
import { useReader } from '../reader'
import CameraPicture from '../components/CameraPicture.vue'
import LiveVideo from '../components/LiveVideo.vue'
import PictureViewer from '../components/PictureViewer.vue'
import { ago } from './format'

// The newest picture of one camera, or of several side by side. Clicking one
// opens it, with the older ones behind it.
const props = defineProps<{ deviceIds: string[]; names: Record<string, string>; timezone: string; tick: number; editing: boolean; many: boolean; live?: boolean }>()
const MOST = 24
const reader = useReader()
const cams = ref<Record<string, Camera>>({})
const error = ref('')
const loaded = ref(false)
let run = 0
async function load() {
  const mine = ++run
  if (!props.deviceIds.length) return void (cams.value = {})
  try {
    const list = await reader.cameras(props.deviceIds.length > 50 ? [] : props.deviceIds)
    if (mine !== run) return
    cams.value = Object.fromEntries(list.map((c) => [c.device.id, c]))
    error.value = ''
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
  loaded.value = true
}
watch(() => [props.deviceIds.join(), props.tick], load, { immediate: true })
// Of several devices, only those that have sent a picture.
const all = computed(() => (props.many ? props.deviceIds.filter((id) => cams.value[id]?.latest) : props.deviceIds.slice(0, 1)))
const nameOf = (id: string) => props.names[id] ?? cams.value[id]?.device.name ?? ''
const open = ref('')
// Public links show pictures only.
const showLive = computed(() => props.live && !props.many && !props.editing && !reader.visitor && props.deviceIds.length > 0)
</script>

<template>
  <div class="w-cameras" :class="{ many }">
    <p v-if="error" class="muted">{{ error }}</p>
    <p v-else-if="!deviceIds.length" class="muted">{{ many ? 'No devices match.' : 'Pick a device above.' }}</p>
    <button v-else-if="showLive" type="button" class="w-camera" :disabled="!cams[deviceIds[0]!]?.latest" :title="`Open the pictures of ${nameOf(deviceIds[0]!)}`" @click="open = deviceIds[0]!">
      <LiveVideo :key="deviceIds[0]" :device="deviceIds[0]!" :name="nameOf(deviceIds[0]!)">
        <CameraPicture :device="deviceIds[0]!" :image="cams[deviceIds[0]!]?.latest?.id" full :alt="nameOf(deviceIds[0]!)" />
      </LiveVideo>
    </button>
    <p v-else-if="loaded && !all.length" class="muted">None of these devices has sent a picture.</p>
    <template v-else-if="loaded">
      <button v-for="id in all.slice(0, MOST)" :key="id" type="button" class="w-camera" :disabled="editing || !cams[id]?.latest" :title="`Open ${nameOf(id)}`" @click="open = id">
        <CameraPicture :device="id" :image="cams[id]?.latest?.id" :full="!many" :alt="nameOf(id)" />
        <span class="w-camera-text"><b v-if="many">{{ nameOf(id) }}</b> {{ ago(cams[id]?.latest?.ts) }}</span>
      </button>
      <p v-if="all.length > MOST" class="hint">{{ all.length - MOST }} more are not shown.</p>
    </template>
    <PictureViewer v-if="open && cams[open]?.latest" :key="open" :device="open" :name="nameOf(open)" :start="cams[open]!.latest!" :timezone="timezone" @close="open = ''" />
  </div>
</template>
