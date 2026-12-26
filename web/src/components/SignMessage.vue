<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Command, type Hold, type Point } from '../api'
import { HOLDS, clock } from '../approval'
import { say } from '../dialogs'
import { compose, summary, type Draft, type Glyphs, type Picture, type SignInfo } from '../sign'
import Modal from './Modal.vue'
import SentList from './SentList.vue'
import SignPreview from './SignPreview.vue'

// What is on a sign now, and a form to put something else there.
const props = defineProps<{ device: string; info: SignInfo; glyphs: Record<number, Glyphs>; pictures: Record<number, Picture>; latest: Record<string, Point>; commands: Command[] }>()
const emit = defineEmits<{ sent: [] }>()

const now = computed(() => String(props.latest.message?.value || '') || summary(String(props.latest.message_multi?.value ?? '')))
const left = computed(() => Number(props.latest.minutes_left?.value ?? 0))

const draft = ref<Draft>({ text: '', font: 0, align: 'center', graphic: 0, side: 'left' })
const time = ref({ minutes: 60, forever: false })
const beacon = ref(false)
// What the sign has may change while the form is open.
watch(() => props.info, (s) => {
  if (!s.fonts.some((f) => f.number === draft.value.font)) draft.value.font = (s.fonts.find((f) => f.number === s.font) ?? s.fonts[0])?.number ?? 0
  if (!s.graphics?.some((g) => g.number === draft.value.graphic)) draft.value.graphic = 0
}, { immediate: true })

const composed = computed(() => compose(props.info, draft.value, props.glyphs[draft.value.font]))
const empty = computed(() => !draft.value.text.trim() && !draft.value.graphic)
const label = (f: { number: number; name: string }) => `${f.number}${f.name ? ` ${f.name}` : ''}`

const error = ref('')
const busy = ref(false)
async function write(value: unknown, done: string) {
  error.value = ''
  busy.value = true
  try {
    // A message that can't be delivered soon should not turn up later.
    await api.sendCommand(props.device, { name: 'write', params: { stream: 'message', value }, ttl: '2m' })
    say(done)
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const send = () =>
  write({ multi: composed.value.multi, minutes: time.value.forever ? 0 : time.value.minutes, ...(props.info.beacons && beacon.value ? { beacon: true } : {}) }, 'Message sent to the sign')

// ---- Keeping automatic messages off ----
const hold = ref<Hold | null>(null)
const loadHold = async () => (hold.value = await api.hold(props.device).catch(() => null))
watch(() => [props.device, props.commands], loadHold, { immediate: true })
const asking = ref<'' | 'clear' | 'hold'>('')
const holdFor = ref('1h')
function start(what: 'clear' | 'hold') {
  holdFor.value = '1h'
  asking.value = what
}
async function go() {
  const what = asking.value
  asking.value = ''
  error.value = ''
  try {
    // The hold first, or the next reading could put a message back.
    if (holdFor.value) hold.value = (await api.setHold(props.device, { for: holdFor.value })).hold
  } catch (e) {
    error.value = (e as Error).message
    return
  }
  if (what === 'clear') await write(null, 'Asked the sign to go blank')
}
async function release() {
  error.value = ''
  try {
    await api.release(props.device)
    say('The sign takes automatic messages again')
  } catch (e) {
    error.value = (e as Error).message
  }
  await loadHold()
}
function what(stream: string, value: unknown) {
  if (stream !== 'message') return
  const v = value as { multi?: string; text?: string } | string | null
  const text = typeof v === 'string' ? v : v?.multi ? summary(v.multi) : v?.text
  return text ? `Show ${text}` : 'Clear'
}
</script>

<template>
  <h3>Message</h3>
  <p class="sign-now">
    <template v-if="now"><strong>{{ now }}</strong> <span class="hint">{{ left ? `${left} min left` : 'until replaced' }}</span></template>
    <span v-else class="hint">The sign is blank.</span>
  </p>
  <p v-if="hold?.incident" class="hint">
    In use for <RouterLink v-if="hold.incident.id" :to="`/incidents/${hold.incident.id}`">incident {{ hold.incident.number }}</RouterLink><template v-else>an incident of another workspace</template>.
    Automatic messages ask first until that is over. What you send here replaces what the incident shows.
  </p>
  <p v-else-if="hold" class="hint">
    No automatic messages until {{ clock(hold.until) }}, set by {{ hold.setBy }}{{ hold.reason ? `: ${hold.reason}` : '' }}.
    <button v-if="info.writable" type="button" class="link" @click="release">End now</button>
  </p>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!info.writable" class="hint">This sign is read-only. To change what it shows, set <code>writable: true</code> for it in smedge's configuration.</p>
  <form v-else class="form" @submit.prevent="send">
    <label class="full">New message
      <textarea v-model="draft.text" rows="4" maxlength="1000" placeholder="ROAD WORK&#10;KEEP RIGHT" aria-describedby="sign-text-hint"></textarea>
      <span id="sign-text-hint" class="hint">Leave an empty line to start another page.</span>
    </label>
    <label v-if="info.fonts.length">Font
      <select v-model="draft.font"><option v-for="f in info.fonts" :key="f.number" :value="f.number">{{ label(f) }}, {{ f.height }} high</option></select>
    </label>
    <label>Align
      <select v-model="draft.align"><option value="left">Left</option><option value="center">Center</option><option value="right">Right</option></select>
    </label>
    <template v-if="info.graphics?.length">
      <label>Graphic
        <select v-model="draft.graphic"><option :value="0">None</option><option v-for="g in info.graphics" :key="g.number" :value="g.number">{{ label(g) }}</option></select>
      </label>
      <label v-if="draft.graphic && draft.text.trim()">Graphic goes
        <select v-model="draft.side"><option value="left">Left of the text</option><option value="right">Right of the text</option></select>
      </label>
    </template>
    <label>Minutes <input v-model.number="time.minutes" type="number" min="1" max="65534" required :disabled="time.forever" /></label>
    <label class="check"><input v-model="time.forever" type="checkbox" /> Until replaced</label>
    <label v-if="info.beacons" class="check"><input v-model="beacon" type="checkbox" /> Flash the beacons</label>

    <div v-if="!empty" class="full sign-preview" aria-live="polite">
      <SignPreview v-for="(p, i) in composed.pages" :key="i" :info="info" :page="p" :picture="pictures[draft.graphic]" :label="`Preview of page ${i + 1}`" />
      <p v-if="!composed.pages.length" class="hint">No preview: the sign doesn't say how this font or its display looks.</p>
      <p v-if="composed.problems.length" class="hint">The sign will probably refuse this:</p>
      <p v-for="p in composed.problems" :key="p" class="error">{{ p }}</p>
    </div>
    <div class="full actions">
      <button type="submit" :disabled="busy || empty">Send</button>
      <button type="button" class="secondary" :disabled="busy" @click="start('clear')">Clear the sign</button>
      <button v-if="!hold" type="button" class="secondary" :disabled="busy" @click="start('hold')">Keep automatic messages off</button>
    </div>
  </form>
  <SentList :commands="commands" :what="what" />
  <Modal v-if="asking" :title="asking === 'clear' ? 'Clear the sign?' : 'Keep automatic messages off?'" @close="asking = ''">
    <form class="ask" @submit.prevent="go">
      <p v-if="asking === 'clear'">{{ now ? `It shows “${now.replace(/\s*\n\s*/g, ' ')}” now.` : 'It goes blank.' }}</p>
      <p v-else>What the sign shows now stays until it ends. If automations want to show something else, you are asked first.</p>
      <label>
        {{ asking === 'clear' ? 'Automatic messages may come back' : 'For' }}
        <select v-model="holdFor">
          <option v-if="asking === 'clear'" value="">right away</option>
          <option v-for="[v, t] in HOLDS" :key="v" :value="v">{{ asking === 'clear' ? `after ${t}` : t }}</option>
        </select>
      </label>
      <p class="hint">Queue, stopped vehicle and wrong-way warnings of the edge node still show. Pause those on their own device.</p>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="asking = ''">Cancel</button>
        <button type="submit" :class="{ danger: asking === 'clear' }">{{ asking === 'clear' ? 'Clear' : 'Keep off' }}</button>
      </div>
    </form>
  </Modal>
</template>
