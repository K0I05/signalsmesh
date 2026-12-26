<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Attribute, type Command, type Hold, type Point } from '../api'
import { HOLDS, beaconWords, clock } from '../approval'
import { say } from '../dialogs'
import { ago, toNumber } from '../widgets/format'
import Modal from './Modal.vue'
import SentList from './SentList.vue'

// A flashing beacon that smedge switches over HTTP: what it does, why, and
// switching it.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[]; bump?: number }>()
const emit = defineEmits<{ sent: [] }>()

// What smedge can do with it, which it keeps in an attribute.
const info = ref<{ writable: boolean; confirms: boolean }>()
watch(() => [props.device, props.bump], async () => {
  const list = await api.attributes(props.device).catch((): Attribute[] => [])
  info.value = list.find((a) => a.scope === 'client' && a.key === 'beacon')?.value as typeof info.value
}, { immediate: true })

const on = (stream: string) => (props.latest[stream] ? toNumber(props.latest[stream].value) === 1 : undefined)
const answering = computed(() => on('answering') !== false)
const wanted = computed(() => !!on('wanted'))
const flashing = computed(() => on('flashing'))
const reasons = computed(() => String(props.latest.reasons?.value ?? '').split(', ').filter(Boolean))
const left = computed(() => Number(props.latest.minutes_left?.value ?? 0))
const state = computed(() => {
  if (!answering.value) return props.latest.flashing ? `Not answering. It was ${flashing.value ? 'flashing' : 'dark'} ${ago(props.latest.flashing.ts)}` : 'Not answering'
  if (flashing.value === undefined) return wanted.value ? 'Switched on' : 'Switched off'
  return flashing.value ? 'Flashing' : 'Dark'
})

const form = ref({ minutes: 60, reason: '' })
const error = ref('')
const busy = ref(false)
async function write(value: unknown, done: string) {
  error.value = ''
  busy.value = true
  try {
    // One that can't be delivered soon should not switch it later.
    await api.sendCommand(props.device, { name: 'write', params: { stream: 'beacon', value }, ttl: '2m' })
    say(done)
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const send = () => write({ on: true, minutes: form.value.minutes, reason: form.value.reason.trim() || 'by hand' }, 'Asked the beacon to flash')

// ---- Keeping automations off ----
const hold = ref<Hold | null>(null)
const loadHold = async () => (hold.value = await api.hold(props.device).catch(() => null))
watch(() => [props.device, props.commands], loadHold, { immediate: true })
const asking = ref<'' | 'off' | 'hold'>('')
const holdFor = ref('1h')
function start(what: 'off' | 'hold') {
  holdFor.value = '1h'
  asking.value = what
}
async function go() {
  const what = asking.value
  asking.value = ''
  error.value = ''
  try {
    // The hold first, or the next reading could switch it on again.
    if (holdFor.value) hold.value = (await api.setHold(props.device, { for: holdFor.value })).hold
  } catch (e) {
    error.value = (e as Error).message
    return
  }
  if (what === 'off') await write(false, 'Asked the beacon to stop')
}
async function release() {
  error.value = ''
  try {
    await api.release(props.device)
    say('Automations may switch the beacon again')
  } catch (e) {
    error.value = (e as Error).message
  }
  await loadHold()
}
const what = (stream: string, value: unknown) => (stream === 'beacon' ? beaconWords(value) : undefined)
</script>

<template>
  <h3>Beacon</h3>
  <p class="beacon-now">
    <i class="beacon-lamp" :class="{ on: answering && (flashing ?? wanted) }" aria-hidden="true"></i>
    <strong>{{ state }}</strong>
    <span v-if="wanted" class="hint">{{ reasons.join(' + ') }} · {{ left }} min left</span>
    <span v-else-if="flashing && answering" class="hint">not switched on from here</span>
  </p>
  <p v-if="on('fault') && answering" class="error">{{ wanted ? 'It was switched on, but reports that it is dark.' : 'It was switched off, but still flashes. The edge node keeps trying.' }}</p>
  <p v-if="info && !info.confirms" class="hint">The edge node has no way to read this beacon's state, so this is only what it was told to do.</p>
  <p v-if="hold" class="hint">
    Automations keep off until {{ clock(hold.until) }}, set by {{ hold.setBy }}{{ hold.reason ? `: ${hold.reason}` : '' }}.
    <button v-if="info?.writable" type="button" class="link" @click="release">End now</button>
  </p>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="info && !info.writable" class="hint">This beacon can only be watched. To switch it, set <code>writable: true</code> for it in smedge's configuration.</p>
  <form v-else-if="info" class="form" @submit.prevent="send">
    <label>Minutes <input v-model.number="form.minutes" type="number" min="1" max="1440" required /></label>
    <label class="wide">Reason <input v-model="form.reason" maxlength="100" pattern="[^,]*" title="Without commas" placeholder="by hand" /></label>
    <div class="full approval-answer">
      <button type="submit" :disabled="busy">Flash</button>
      <button type="button" class="secondary" :disabled="busy" @click="start('off')">Switch off</button>
      <button v-if="!hold" type="button" class="secondary" :disabled="busy" @click="start('hold')">Keep automations off</button>
    </div>
  </form>
  <SentList :commands="commands" :what="what" />
  <Modal v-if="asking" :title="asking === 'off' ? 'Switch the beacon off?' : 'Keep automations off?'" @close="asking = ''">
    <form class="ask" @submit.prevent="go">
      <p v-if="asking === 'off'">{{ reasons.length ? `It goes dark, whatever it was to flash for: ${reasons.join(', ')}.` : 'It goes dark.' }}</p>
      <p v-else>The beacon stays as it is until its time is up. If automations want to switch it on, you are asked first.</p>
      <label>
        {{ asking === 'off' ? 'Automations may switch it on again' : 'For' }}
        <select v-model="holdFor">
          <option v-if="asking === 'off'" value="">right away</option>
          <option v-for="[v, t] in HOLDS" :key="v" :value="v">{{ asking === 'off' ? `after ${t}` : t }}</option>
        </select>
      </label>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="asking = ''">Cancel</button>
        <button type="submit" :class="{ danger: asking === 'off' }">{{ asking === 'off' ? 'Switch off' : 'Keep off' }}</button>
      </div>
    </form>
  </Modal>
</template>
