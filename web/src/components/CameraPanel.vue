<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Attribute, type Command } from '../api'
import { say } from '../dialogs'
import CameraControls from './CameraControls.vue'
import LiveVideo from './LiveVideo.vue'

// A camera that an edge node reaches: live video, moving it, and how often
// it takes a picture. What it can do is in the attribute that smedge sends.
const props = defineProps<{ device: string; name: string; canEdit: boolean; shared: boolean; commands: Command[]; bump: number }>()
const emit = defineEmits<{ commanded: [] }>()

interface CameraInfo {
  onvif?: boolean
  manufacturer?: string
  model?: string
  live?: string
  ptz?: boolean
  presets?: { token: string; name: string }[]
  every?: string
}
const info = ref<CameraInfo | null>(null)
const refused = ref(false)
const wanted = ref<string>() // the interval set in the app
watch(() => [props.device, props.bump], async () => {
  let list: Attribute[]
  try {
    list = await api.attributes(props.device)
    refused.value = false
  } catch {
    refused.value = true // a share may cover the pictures alone
    return
  }
  const value = (scope: string, key: string) => list.find((a) => a.scope === scope && a.key === key)?.value
  const c = value('client', 'camera')
  info.value = c && typeof c === 'object' ? (c as CameraInfo) : null
  const s = value('shared', 'snapshot_every')
  wanted.value = typeof s === 'string' ? s : undefined
}, { immediate: true })
const canWatch = computed(() => !!info.value?.live || (refused.value && props.shared))
const watching = ref(false)

// ---- how often to take a picture ----
const UNITS = { seconds: 1, minutes: 60, hours: 3600 } as const
type Unit = keyof typeof UNITS
// parse reads a Go duration such as 1h30m0s.
function parse(text: string): { on: boolean; n: number; unit: Unit } {
  if (text === 'off') return { on: false, n: 5, unit: 'minutes' }
  let s = 0
  for (const [, n, u] of text.matchAll(/([\d.]+)(h|ms|m|s)/g)) s += Number(n) * { h: 3600, m: 60, s: 1, ms: 0.001 }[u as 'h' | 'm' | 's' | 'ms']
  const unit = s >= 3600 && s % 3600 === 0 ? 'hours' : s >= 60 && s % 60 === 0 ? 'minutes' : 'seconds'
  return { on: s > 0, n: s / UNITS[unit], unit }
}
const now = computed(() => wanted.value ?? info.value?.every ?? '')
const form = ref(parse('off'))
watch(now, (v) => v && (form.value = parse(v)), { immediate: true })
const seconds = computed(() => form.value.n * UNITS[form.value.unit])
const valid = computed(() => !form.value.on || (Number.isFinite(seconds.value) && seconds.value >= 1 && seconds.value <= 7 * 86400))
const text = computed(() => (form.value.on ? `${seconds.value}s` : 'off'))
const changed = computed(() => {
  const a = parse(now.value)
  return a.on !== form.value.on || (a.on && a.n * UNITS[a.unit] !== seconds.value)
})
const error = ref('')
const busy = ref(false)
async function save() {
  busy.value = true
  error.value = ''
  try {
    await api.putAttributes(props.device, 'shared', { snapshot_every: text.value })
    wanted.value = text.value
    say('Changes saved')
  } catch (e) {
    error.value = (e as Error).message
  }
  busy.value = false
}
</script>

<template>
  <section v-if="info || canWatch" class="camera-live">
    <template v-if="canWatch">
      <div v-if="watching" class="camera-stage"><LiveVideo :device="device" :name="name" /></div>
      <div class="ptz-row">
        <button type="button" :class="{ secondary: watching }" class="small" @click="watching = !watching">{{ watching ? 'Stop watching' : 'Watch live' }}</button>
        <span v-if="info?.model" class="hint">{{ [info.manufacturer, info.model].filter(Boolean).join(' ') }}</span>
      </div>
    </template>
    <CameraControls v-if="info?.ptz && (canEdit || shared) && (watching || !canWatch)" :device="device" :presets="info.presets ?? []" :can-save="canEdit" :commands="commands" @sent="emit('commanded')" />
    <form v-if="info?.every && canEdit" class="ptz-row" @submit.prevent="save">
      <label class="inline"><input v-model="form.on" type="checkbox" /> Take a picture every</label>
      <input v-model.number="form.n" type="number" min="1" step="any" required :disabled="!form.on" aria-label="How many" />
      <select v-model="form.unit" :disabled="!form.on" aria-label="Unit"><option v-for="(_, u) in UNITS" :key="u">{{ u }}</option></select>
      <button v-if="changed" type="submit" class="small" :disabled="busy || !valid">Save</button>
      <span v-if="!valid" class="hint">From 1 second to 7 days.</span>
    </form>
    <p v-else-if="info?.every" class="hint">{{ parse(now).on ? `Takes a picture every ${parse(now).n} ${parse(now).unit}.` : 'Takes pictures only when asked.' }}</p>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
  </section>
</template>
