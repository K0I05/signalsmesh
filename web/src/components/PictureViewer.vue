<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, type CameraImage } from '../api'
import { confirm, say } from '../dialogs'
import { useReader } from '../reader'
import CameraPicture from './CameraPicture.vue'
import Modal from './Modal.vue'

// Looks at a camera's pictures one by one, newest first, from the one given.
// The others are read as they are needed, in both directions.
const props = defineProps<{ device: string; name: string; start: CameraImage; canEdit?: boolean; timezone?: string; keptOnly?: boolean }>()
const emit = defineEmits<{ close: []; changed: [] }>()
const reader = useReader()
const list = ref<CameraImage[]>([props.start])
const at = ref(0)
const error = ref('')
const now = computed(() => list.value[at.value]!)
// Where the next page starts in each direction; '' when there is none.
const next = { older: '', newer: '' }
const busy = { older: false, newer: false }
const start = Date.parse(props.start.ts)

async function more(way: 'older' | 'newer', first = false) {
  if (busy[way] || (!first && !next[way])) return
  busy[way] = true
  try {
    const span = way === 'older' ? { to: new Date(start + 1).toISOString() } : { from: new Date(start).toISOString(), order: 'oldest' as const }
    const page = await reader.images(props.device, { ...span, after: next[way], limit: 50, kept: props.keptOnly })
    next[way] = page.next
    // The picture's own moment is in both directions, so leave out what is there.
    const have = new Set(list.value.map((x) => x.id))
    const fresh = page.items.filter((x) => !have.has(x.id))
    if (way === 'older') list.value = [...list.value, ...fresh]
    else {
      list.value = [...fresh.reverse(), ...list.value]
      at.value += fresh.length
    }
  } catch (e) {
    error.value = (e as Error).message
  }
  busy[way] = false
}
watch(at, () => {
  if (at.value > list.value.length - 10) more('older')
  if (at.value < 10) more('newer')
})
const older = () => at.value < list.value.length - 1 && at.value++
const newer = () => at.value > 0 && at.value--

const typing = (e: KeyboardEvent) => ['INPUT', 'TEXTAREA', 'SELECT'].includes((e.target as HTMLElement).tagName)
function onKey(e: KeyboardEvent) {
  if (typing(e)) return
  if (e.key === 'ArrowLeft') older()
  else if (e.key === 'ArrowRight') newer()
}
onMounted(() => {
  window.addEventListener('keydown', onKey)
  more('older', true).then(() => more('newer', true))
})
onUnmounted(() => window.removeEventListener('keydown', onKey))

const time = (ts: string) => new Date(ts).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium', timeZone: props.timezone })
const size = (n: number) => (n < 1e6 ? `${Math.round(n / 1000)} kB` : `${(n / 1e6).toFixed(1)} MB`)

async function change(patch: { kept?: boolean; note?: string }) {
  const id = now.value.id
  error.value = ''
  try {
    const changed = await api.updateImage(props.device, id, patch)
    list.value = list.value.map((x) => (x.id === id ? changed : x))
    if (patch.note !== undefined) say('Note saved')
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function remove() {
  const gone = now.value
  if (!(await confirm('Delete this picture?', { text: 'This cannot be undone.' }))) return
  error.value = ''
  try {
    await api.deleteImages(props.device, [gone.id])
    emit('changed')
    if (list.value.length === 1) return emit('close')
    if (gone === list.value[list.value.length - 1]) at.value--
    list.value = list.value.filter((x) => x.id !== gone.id)
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function save() {
  try {
    const p = now.value
    const a = document.createElement('a')
    a.href = URL.createObjectURL(await reader.picture(props.device, p.id, true))
    a.download = `${props.name} ${p.ts.slice(0, 19).replace(/:/g, '-')}.${p.contentType === 'image/png' ? 'png' : 'jpg'}`
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 1000)
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <Modal :title="name" wide v-model:error="error" @close="emit('close')">
    <div class="viewer">
      <CameraPicture :device="device" :image="now.id" full :alt="`${name}, ${time(now.ts)}`" />
    </div>
    <div class="viewer-bar">
      <button type="button" class="secondary" :disabled="at >= list.length - 1" title="Older (left arrow)" @click="older">‹ Older</button>
      <span><strong>{{ time(now.ts) }}</strong> <small class="hint">{{ now.width }} × {{ now.height }}, {{ size(now.size) }}</small></span>
      <button type="button" class="secondary" :disabled="at === 0" title="Newer (right arrow)" @click="newer">Newer ›</button>
    </div>
    <form v-if="canEdit" class="viewer-note" @submit.prevent="change({ note: ($event.target as HTMLFormElement).note.value })">
      <input :key="now.id" name="note" :value="now.note" maxlength="1000" placeholder="Add a note" aria-label="Note" />
      <button type="submit" class="secondary">Save note</button>
    </form>
    <p v-else-if="now.note">{{ now.note }}</p>
    <div class="actions">
      <button type="button" class="secondary small" @click="save">Download</button>
      <template v-if="canEdit">
        <button type="button" class="secondary small" :aria-pressed="now.kept" @click="change({ kept: !now.kept })">{{ now.kept ? '★ Kept for good' : '☆ Keep for good' }}</button>
        <button type="button" class="danger small" @click="remove">Delete</button>
      </template>
    </div>
  </Modal>
</template>
