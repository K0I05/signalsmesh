<script setup lang="ts">
import { onUnmounted, reactive, ref, watch } from 'vue'
import { api, type Control, type Point, type Widget } from '../api'
import { fmt, readingName, toNumber } from './format'
import { confirm } from '../dialogs'

const props = defineProps<{ widget: Widget; deviceId: string; tick: number; editing: boolean }>()
const values = ref<Record<string, Point>>({})
const error = ref('')
interface State {
  draft?: number | string // what is typed in a number field
  busy?: boolean
  note?: string
  bad?: boolean
}
const states = reactive<Record<number, State>>({})
const st = (i: number) => (states[i] ??= {})
const controls = () => props.widget.options?.controls ?? []

// Where a control's present value is read: its own stream, or the
// attribute it sets.
const readingOf = (c: Control) => c.stream || (c.target === 'attribute' && c.name ? `attr:${c.name}` : '')

let run = 0
async function load() {
  const mine = ++run
  const streams = [...new Set(controls().map(readingOf).filter(Boolean))]
  if (!props.deviceId || !streams.length) return void (values.value = {})
  try {
    const rows = await api.latestMany({ devices: [props.deviceId], streams })
    if (mine !== run) return
    values.value = rows[0]?.streams ?? {}
    error.value = ''
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => [props.tick, JSON.stringify(controls().map(readingOf))], load)
watch(
  () => props.deviceId,
  () => {
    for (const k of Object.keys(states)) delete states[Number(k)]
    values.value = {}
    load()
  },
  { immediate: true },
)
let gone = false
onUnmounted(() => (gone = true))

const current = (c: Control) => (readingOf(c) ? values.value[readingOf(c)]?.value : undefined)
const isOn = (c: Control) => {
  const v = current(c)
  return v === 'on' || v === 'true' || toNumber(v) === 1
}
const draftOf = (c: Control, i: number) => st(i).draft ?? toNumber(current(c)) ?? ''

async function send(c: Control, i: number, value?: boolean | number) {
  const s = st(i)
  if (props.editing || !props.deviceId || s.busy) return
  const device = props.deviceId
  if (c.confirm && !(await confirm(`${c.label || c.name}${value === undefined ? '' : `: ${typeof value === 'boolean' ? (value ? 'on' : 'off') : fmt(value, { ...props.widget, options: { unit: c.unit } })}`}?`, { action: 'Send', danger: false }))) return
  if (gone || props.deviceId !== device) return // another device was picked while asking
  // Another device may be picked while we wait; its notes are its own.
  const say = (note: string, bad = false) => {
    if (!gone && props.deviceId === device) Object.assign(st(i), { note, bad })
  }
  s.busy = true
  say('Sending…')
  try {
    if (c.target === 'attribute') {
      await api.putAttributes(device, 'shared', { [c.name]: value ?? c.params })
      say('Set')
      await load()
    } else {
      const params = { ...((c.params as Record<string, unknown>) ?? {}), ...(value === undefined ? {} : { [c.param || 'value']: value }) }
      const cmd = await api.sendCommand(device, { name: c.name, params })
      say('Sent, waiting for the device')
      follow(device, cmd.id, say)
    }
    delete s.draft
  } catch (e) {
    say((e as Error).message, true)
  } finally {
    s.busy = false
  }
}
// Follows a command for a minute, then leaves it to the device page.
async function follow(device: string, id: string, say: (note: string, bad?: boolean) => void) {
  for (const wait of [1, 1, 2, 2, 4, 5, 10, 15, 20]) {
    await new Promise((r) => setTimeout(r, wait * 1000))
    if (gone || props.deviceId !== device) return
    const cmd = await api.commands(device).then((l) => l.find((x) => x.id === id)).catch(() => undefined)
    if (cmd?.status === 'succeeded') return load(), say('Done')
    if (cmd && ['failed', 'expired', 'cancelled'].includes(cmd.status)) return say(cmd.error || `The command ${cmd.status}`, true)
  }
  say('No answer yet; it stays queued for the device')
}
function submit(c: Control, i: number) {
  const n = toNumber(draftOf(c, i))
  if (n === null) return void Object.assign(st(i), { note: 'Enter a number', bad: true })
  if ((c.min !== undefined && n < c.min) || (c.max !== undefined && n > c.max)) {
    return void Object.assign(st(i), { note: `Between ${c.min ?? '−∞'} and ${c.max ?? '∞'}`, bad: true })
  }
  send(c, i, n)
}
</script>

<template>
  <div class="w-controls">
    <p v-if="!deviceId" class="muted">Pick a device above.</p>
    <p v-if="error" class="muted">{{ error }}</p>
    <div v-for="(c, i) in controls()" :key="i" class="w-control">
      <button v-if="c.kind === 'button'" type="button" :disabled="!deviceId || st(i).busy" @click="send(c, i)">{{ c.label || c.name || 'Button' }}</button>
      <template v-else>
        <span class="w-control-name">
          {{ c.label || c.name }}
          <small v-if="c.kind === 'number' && c.stream" class="hint">{{ readingName(c.stream) }} {{ fmt(current(c), { ...widget, options: { unit: c.unit } }) }}</small>
          <small v-else-if="c.kind === 'switch' && current(c) === undefined" class="hint">state unknown</small>
        </span>
        <template v-if="c.kind === 'switch'">
          <button type="button" role="switch" class="w-switch" :aria-checked="isOn(c)" :aria-label="c.label || c.name" :disabled="!deviceId || st(i).busy" @click="send(c, i, !isOn(c))"><i></i></button>
        </template>
        <form v-else class="w-set" @submit.prevent="submit(c, i)">
          <input type="number" :value="draftOf(c, i)" :min="c.min" :max="c.max" :step="c.step ?? 'any'" :aria-label="c.label || c.name" @input="st(i).draft = ($event.target as HTMLInputElement).value" />
          <span v-if="c.unit">{{ c.unit }}</span>
          <button class="small" :disabled="!deviceId || st(i).busy">Set</button>
        </form>
      </template>
      <small v-if="st(i).note" :class="st(i).bad ? 'error' : 'hint'" role="status">{{ st(i).note }}</small>
    </div>
  </div>
</template>
