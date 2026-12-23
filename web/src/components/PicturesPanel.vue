<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type CameraImage, type CameraUse } from '../api'
import { confirm, say } from '../dialogs'
import CameraPicture from './CameraPicture.vue'
import PictureViewer from './PictureViewer.vue'

// The pictures of one device: look, find by day, keep, delete, and how long
// they stay.
const props = defineProps<{ device: string; name: string; canEdit: boolean; bump: number }>()
const emit = defineEmits<{ commanded: [] }>()
const list = ref<CameraImage[]>([])
const next = ref('')
const loading = ref(true)
const error = ref('')
const day = ref('')
const kept = ref(false)
const viewing = ref<CameraImage | null>(null)
const picked = ref<string[]>([])
const use = ref<CameraUse | null>(null)

const query = () => {
  if (!day.value) return { kept: kept.value }
  const from = new Date(`${day.value}T00:00`)
  const to = new Date(from)
  to.setDate(to.getDate() + 1)
  return { kept: kept.value, from: from.toISOString(), to: to.toISOString() }
}
let run = 0
async function load(more = false) {
  const mine = ++run
  try {
    const page = await api.images(props.device, { ...query(), limit: 60, after: more ? next.value : undefined })
    if (mine !== run) return
    list.value = more ? [...list.value, ...page.items] : page.items
    next.value = page.next
    error.value = ''
    const shown = new Set(list.value.map((x) => x.id))
    picked.value = picked.value.filter((id) => shown.has(id))
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
  loading.value = false
}
const loadUse = async () => {
  if (props.canEdit) use.value = await api.imageSettings(props.device).catch(() => null)
}
onMounted(() => {
  load()
  loadUse()
})
watch([day, kept], () => load())
// New pictures appear at the top, unless that would undo "Show more".
watch(() => props.bump, () => {
  if (list.value.length <= 60) load()
  loadUse()
})

async function run1(fn: () => Promise<unknown>, done: string) {
  error.value = ''
  try {
    await fn()
    say(done)
    return true
  } catch (e) {
    error.value = (e as Error).message
    return false
  }
}
const snapshot = async () =>
  (await run1(() => api.sendCommand(props.device, { name: 'snapshot', params: {}, ttl: '5m' }), 'Asked the camera for a picture')) && emit('commanded')
async function upload(e: Event) {
  const input = e.target as HTMLInputElement
  const f = input.files?.[0]
  if (f && (await run1(() => api.uploadImage(props.device, f), 'Picture added'))) {
    load()
    loadUse()
  }
  input.value = ''
}
async function removePicked() {
  const ids = picked.value
  if (!(await confirm(ids.length === 1 ? 'Delete 1 picture?' : `Delete ${ids.length} pictures?`, { text: 'This cannot be undone.' }))) return
  if (await run1(() => api.deleteImages(props.device, ids), 'Deleted')) {
    picked.value = []
    load()
    loadUse()
  }
}

// ---- how long they stay ----
const CHOICES = [7, 30, 90, 365]
const keepFor = computed({
  get: () => (use.value?.keepDays == null ? '' : String(use.value.keepDays)),
  set: async (v: string) => {
    const days = v === '' ? null : Number(v)
    const real = days ?? use.value!.defaultKeepDays
    const before = use.value!
    const was = before.keepDays ?? before.defaultKeepDays
    use.value = { ...before, keepDays: days }
    const shorter = real > 0 && (was === 0 || real < was)
    if (shorter && !(await confirm(`Keep pictures for ${real} days?`, { text: 'Older ones are deleted within the hour, except those kept for good.', action: 'Change' })))
      return void (use.value = before)
    if (!(await run1(async () => (use.value = await api.saveImageSettings(props.device, days)), 'Changes saved'))) use.value = before
  },
})
const daysText = (n: number) => (n === 0 ? 'for good' : n === 1 ? '1 day' : `${n} days`)
const choices = computed(() => [...new Set([...CHOICES, ...(use.value?.keepDays ? [use.value.keepDays] : [])])].sort((a, b) => a - b))
const volume = (n: number) => (n < 1e9 ? `${(n / 1e6).toFixed(n < 1e7 ? 1 : 0)} MB` : `${(n / 1e9).toFixed(1)} GB`)
const time = (ts: string) => new Date(ts).toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' })
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <div class="pictures-bar">
    <label class="inline">Day <input v-model="day" type="date" /></label>
    <button v-if="day" type="button" class="link" @click="day = ''">Any day</button>
    <label class="inline"><input v-model="kept" type="checkbox" /> Kept for good</label>
    <span v-if="canEdit" class="actions">
      <button v-if="picked.length" type="button" class="danger small" @click="removePicked">Delete {{ picked.length }}</button>
      <button type="button" class="secondary small" title="For cameras read by smedge, and others that know the snapshot command" @click="snapshot">Take a picture</button>
      <label class="button small secondary">Add a file <input type="file" accept="image/jpeg,image/png" class="unseen" @change="upload" /></label>
    </span>
  </div>
  <div v-if="list.length" class="pictures">
    <figure v-for="p in list" :key="p.id" :class="{ on: picked.includes(p.id) }">
      <button type="button" :aria-label="`Open the picture of ${time(p.ts)}`" @click="viewing = p"><CameraPicture :device="device" :image="p.id" alt="" /></button>
      <figcaption>
        <input v-if="canEdit" v-model="picked" type="checkbox" :value="p.id" :aria-label="`Select the picture of ${time(p.ts)}`" />
        <span :title="p.note">{{ time(p.ts) }}</span>
        <span v-if="p.kept" title="Kept for good">★</span>
      </figcaption>
    </figure>
  </div>
  <p v-else class="empty">{{ loading ? 'Loading…' : day || kept ? 'No pictures like that.' : 'No pictures yet. The Cameras page shows how to send them.' }}</p>
  <button v-if="next" type="button" class="secondary small" @click="load(true)">Show more</button>

  <div v-if="use && (use.count || use.keepDays !== null)" class="pictures-keep">
    <label class="inline">
      Keep pictures
      <select v-model="keepFor">
        <option value="">{{ daysText(use.defaultKeepDays) }} (default)</option>
        <option v-for="n in choices" :key="n" :value="String(n)">{{ daysText(n) }}</option>
        <option value="0">for good</option>
      </select>
    </label>
    <span class="hint">{{ use.count.toLocaleString() }} {{ use.count === 1 ? 'picture' : 'pictures' }}, {{ volume(use.bytes) }}</span>
  </div>
  <PictureViewer v-if="viewing" :device="device" :name="name" :start="viewing" :can-edit="canEdit" :kept-only="kept" @close="viewing = null" @changed="load(), loadUse()" />
</template>
