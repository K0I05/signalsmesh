<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { api, type Command } from '../api'
import { confirm, say } from '../dialogs'

// Pan, tilt, zoom and presets of a camera. It moves while a button is held:
// each command only lasts a few seconds, so that a camera stops by itself
// when the page or the network goes away.
const props = defineProps<{ device: string; presets: { token: string; name: string }[]; canSave: boolean; commands: Command[] }>()
const emit = defineEmits<{ sent: [] }>()
const LASTS = 5 // seconds one command moves for
const AGAIN = 3000 // ms after which a held button sends the next
const TAP = 250 // ms that a short press moves for

const SPEEDS = { Slow: 0.15, Medium: 0.4, Fast: 1 }
const speed = ref<keyof typeof SPEEDS>('Medium')
const PAD = [
  { label: 'Up left', sign: '↖', pan: -1, tilt: 1 },
  { label: 'Up', sign: '↑', pan: 0, tilt: 1 },
  { label: 'Up right', sign: '↗', pan: 1, tilt: 1 },
  { label: 'Left', sign: '←', pan: -1, tilt: 0 },
  { label: 'Home position', sign: '⌂' },
  { label: 'Right', sign: '→', pan: 1, tilt: 0 },
  { label: 'Down left', sign: '↙', pan: -1, tilt: -1 },
  { label: 'Down', sign: '↓', pan: 0, tilt: -1 },
  { label: 'Down right', sign: '↘', pan: 1, tilt: -1 },
]
type Way = { pan?: number; tilt?: number; zoom?: number }

const error = ref('')
let last: Promise<unknown> = Promise.resolve() // one after the other, to keep their order
const send = (params: Record<string, unknown>, ttl = '10s') =>
  (last = last.then(async () => {
    try {
      await api.sendCommand(props.device, { name: 'ptz', params, ttl })
      error.value = ''
      emit('sent')
      return true
    } catch (e) {
      error.value = (e as Error).message
      return false
    }
  })) as Promise<boolean>

const held = ref('')
let since = 0
let repeat = 0
function press(label: string, way: Way) {
  if (held.value) return
  held.value = label
  since = Date.now()
  const v = SPEEDS[speed.value]
  const move = { pan: (way.pan ?? 0) * v, tilt: (way.tilt ?? 0) * v, zoom: (way.zoom ?? 0) * v, seconds: LASTS }
  send(move)
  repeat = window.setInterval(() => send(move), AGAIN)
}
function letGo() {
  if (!held.value) return
  clearInterval(repeat)
  held.value = ''
  setTimeout(async () => (await send({ stop: true })) || send({ stop: true }), Math.max(0, TAP - (Date.now() - since)))
}
onUnmounted(letGo)
// What a held button listens to. Keys repeat by themselves; press ignores that.
const holds = (label: string, way: Way) => ({
  pointerdown: (e: PointerEvent) => {
    if (e.button) return
    ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
    press(label, way)
  },
  pointerup: letGo,
  pointercancel: letGo,
  lostpointercapture: letGo,
  contextmenu: (e: Event) => e.preventDefault(),
  keydown: (e: KeyboardEvent) => {
    if (e.key !== ' ' && e.key !== 'Enter') return
    e.preventDefault()
    press(label, way)
  },
  keyup: letGo,
  blur: letGo,
})

// ---- presets ----
const name = ref('')
async function save() {
  const n = name.value.trim()
  if (n && (await send({ savePreset: n }))) {
    say(`Asked the camera to store ${n}`)
    name.value = ''
  }
}
async function remove(p: { token: string; name: string }) {
  if (await confirm(`Delete the preset ${p.name}?`, { text: 'It is deleted from the camera itself.' })) send({ deletePreset: p.token })
}

// What came of the newest command.
const outcome = computed(() => {
  const c = props.commands.find((x) => x.name === 'ptz')
  if (!c || Date.now() - Date.parse(c.createdAt) > 60_000) return ''
  if (c.status === 'expired') return 'The camera did not answer. Is its edge node running?'
  return c.error ?? ''
})
</script>

<template>
  <div class="ptz">
    <div class="ptz-pad" role="group" aria-label="Move the camera">
      <template v-for="b in PAD" :key="b.label">
        <button v-if="b.pan === undefined" type="button" class="secondary" :title="b.label" :aria-label="b.label" @click="send({ home: true })">{{ b.sign }}</button>
        <button v-else type="button" class="secondary" :class="{ on: held === b.label }" :title="`${b.label} (hold)`" :aria-label="b.label" v-on="holds(b.label, b)">{{ b.sign }}</button>
      </template>
    </div>
    <div class="ptz-more">
      <div class="ptz-row">
        <button type="button" class="secondary small" :class="{ on: held === 'Zoom in' }" v-on="holds('Zoom in', { zoom: 1 })">Zoom in</button>
        <button type="button" class="secondary small" :class="{ on: held === 'Zoom out' }" v-on="holds('Zoom out', { zoom: -1 })">Zoom out</button>
        <label class="inline">Speed <select v-model="speed"><option v-for="(_, s) in SPEEDS" :key="s">{{ s }}</option></select></label>
      </div>
      <div v-if="presets.length" class="ptz-row" role="group" aria-label="Presets">
        <span v-for="p in presets" :key="p.token" class="ptz-preset">
          <button type="button" class="secondary small" :title="`Turn to ${p.name}`" @click="send({ preset: p.token })">{{ p.name }}</button>
          <button v-if="canSave" type="button" class="link" :aria-label="`Delete the preset ${p.name}`" title="Delete" @click="remove(p)">×</button>
        </span>
      </div>
      <form v-if="canSave" class="ptz-row" @submit.prevent="save">
        <input v-model="name" maxlength="60" placeholder="Name for this view" aria-label="Name of a new preset" />
        <button type="submit" class="secondary small" :disabled="!name.trim()">Store preset</button>
      </form>
      <p v-if="error || outcome" class="error" role="alert">{{ error || outcome }}</p>
    </div>
  </div>
</template>
