<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { api, type Command, type Control, type DeviceControl, type Point, type Widget } from '../api'
import { ago, fmt, readingName, toNumber } from './format'
import { answer, cautionTag, inTheWay, isOn, settle, stopTag, type Say } from '../command'
import { ask, confirm } from '../dialogs'
import { useStale } from '../stale'

const props = defineProps<{ widget: Widget; deviceId: string; name: string; tick: number; editing: boolean }>()
const values = ref<Record<string, Point>>({})
const error = ref('')
interface State {
  draft?: number | string // what is typed in a number field
  busy?: boolean
  run?: number // which use of it the note is about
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

// What stands in the way: tags on the device, and interlocks of its type.
const control = ref<DeviceControl>()
watch(
  () => [props.deviceId, props.tick] as const,
  async ([id], before) => {
    if (id !== before?.[0]) control.value = undefined
    const c = id ? await api.control(id).catch(() => undefined) : undefined
    if (id === props.deviceId) control.value = c
  },
  { immediate: true },
)
const stop = computed(() => stopTag(control.value))
const caution = computed(() => cautionTag(control.value))
const blocked = (c: Control) => inTheWay(control.value, c.target === 'attribute' ? undefined : c.name)

const old = useStale(() => props.widget.options?.staleAfter)
const current = (c: Control) => (readingOf(c) ? values.value[readingOf(c)]?.value : undefined)
const aged = (c: Control) => old(readingOf(c), values.value[readingOf(c)]?.ts)
// A switch says on or off only when that is known now.
const known = (c: Control) => current(c) !== undefined && !aged(c)
const draftOf = (c: Control, i: number) => st(i).draft ?? toNumber(current(c)) ?? ''
const show = (c: Control, v: unknown) => (c.kind === 'switch' ? (isOn(v) ? 'on' : 'off') : fmt(v, { ...props.widget, options: { unit: c.unit } }))

// permit asks before sending, and why, if the control or a caution tag wants
// that. It gives the reason, or null when the person changed their mind.
async function permit(c: Control, value?: boolean | number): Promise<string | null> {
  if (!c.confirm && !c.reason && !caution.value) return ''
  const name = c.label || c.name
  const from = value !== undefined && known(c) ? `from ${show(c, current(c))} ` : ''
  const title = `${props.name || 'This device'}: ${name}${value === undefined ? '' : ` ${from}to ${show(c, value)}`}?`
  const text = caution.value ? `Caution: ${caution.value.note} (${caution.value.setBy})` : undefined
  if (c.reason) return ask(title, { label: 'Why? This goes in the operator log.', text, action: 'Send' })
  return (await confirm(title, { text, action: 'Send', danger: false })) ? '' : null
}

async function send(c: Control, i: number, value?: boolean | number) {
  const s = st(i)
  if (props.editing || !props.deviceId || s.busy) return
  const device = props.deviceId
  const reason = await permit(c, value)
  if (reason === null || gone || props.deviceId !== device) return // another device may be picked while asking
  // Another device may be picked while we wait; its notes are its own. So may
  // the same control be used again.
  const mine = (s.run = (s.run ?? 0) + 1)
  const alive = () => !gone && props.deviceId === device && st(i).run === mine
  const say: Say = (note, bad = false) => {
    if (alive()) Object.assign(st(i), { note, bad })
  }
  s.busy = true
  say('Sending…')
  try {
    if (c.target === 'attribute') {
      await api.putAttributes(device, 'shared', { [c.name]: value ?? c.params })
      say('Set')
    } else {
      const params = { ...((c.params as Record<string, unknown>) ?? {}), ...(value === undefined ? {} : { [c.param || 'value']: value }) }
      follow(c, value, device, await api.sendCommand(device, { name: c.name, params, ttl: c.ttl, reason: reason || undefined }), alive, say)
    }
    delete s.draft
    await load()
  } catch (e) {
    say((e as Error).message, true)
  } finally {
    s.busy = false
  }
}
async function follow(c: Control, want: unknown, device: string, sent: Command, alive: () => boolean, say: Say) {
  if (!(await answer(device, sent, alive, say))) return
  if (want === undefined || !c.stream) return void (await load(), say('Done'))
  await settle({ device, stream: c.stream, want, show: (v) => show(c, v), alive, say, seen: load })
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
    <p v-if="stop" class="w-stop"><b>Do not operate</b> {{ stop.note }} <small>{{ stop.setBy }}, {{ ago(stop.setAt) }}</small></p>
    <p v-else-if="caution" class="w-caution"><b>Caution</b> {{ caution.note }} <small>{{ caution.setBy }}</small></p>
    <div v-for="(c, i) in controls()" :key="i" class="w-control">
      <button v-if="c.kind === 'button'" type="button" :disabled="!deviceId || st(i).busy || !!blocked(c)" @click="send(c, i)">{{ c.label || c.name || 'Button' }}</button>
      <template v-else>
        <span class="w-control-name">
          {{ c.label || c.name }}
          <small v-if="readingOf(c) && current(c) === undefined" class="hint">state unknown</small>
          <small v-else-if="aged(c)" class="hint"><b>Old · </b>{{ show(c, current(c)) }} {{ ago(values[readingOf(c)]?.ts) }}</small>
          <small v-else-if="c.kind === 'number' && c.stream" class="hint">{{ readingName(c.stream) }} {{ show(c, current(c)) }}</small>
          <small v-else-if="c.kind === 'switch' && known(c)" class="hint">{{ show(c, current(c)) }}</small>
        </span>
        <template v-if="c.kind === 'switch'">
          <button v-if="known(c)" type="button" role="switch" class="w-switch" :aria-checked="isOn(current(c))" :aria-label="c.label || c.name" :disabled="!deviceId || st(i).busy || !!blocked(c)" @click="send(c, i, !isOn(current(c)))"><i></i></button>
          <!-- Which way a switch would go is a guess while its state is not known. -->
          <span v-else class="w-onoff" role="group" :aria-label="c.label || c.name">
            <button v-for="v in [true, false]" :key="String(v)" type="button" class="small secondary" :disabled="!deviceId || st(i).busy || !!blocked(c)" @click="send(c, i, v)">{{ v ? 'On' : 'Off' }}</button>
          </span>
        </template>
        <form v-else class="w-set" @submit.prevent="submit(c, i)">
          <input type="number" :value="draftOf(c, i)" :min="c.min" :max="c.max" :step="c.step ?? 'any'" :aria-label="c.label || c.name" @input="st(i).draft = ($event.target as HTMLInputElement).value" />
          <span v-if="c.unit">{{ c.unit }}</span>
          <button class="small" :disabled="!deviceId || st(i).busy || !!blocked(c)">Set</button>
        </form>
      </template>
      <small v-if="st(i).note" :class="st(i).bad ? 'error' : 'hint'" role="status">{{ st(i).note }}</small>
      <small v-else-if="!stop && blocked(c)" class="hint">Not now: {{ blocked(c) }}</small>
    </div>
  </div>
</template>
