<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type Approval, type ApprovalCommand } from '../api'
import { HOLDS, asks, clock, isBeacon, readings, says, signValue } from '../approval'
import { when } from '../composables'
import { say } from '../dialogs'
import { stop } from '../road'
import { summary } from '../sign'
import { ago } from '../widgets/format'

// Something an automation did that is still in effect, and how to override it.
const props = defineProps<{ approval: Approval; where?: string }>()
const emit = defineEmits<{ done: [] }>()

const params = computed(() => props.approval.sentParams ?? props.approval.params)
const sign = computed(() => signValue(props.approval.command, params.value))
const text = computed(() => sign.value?.text ?? summary(sign.value?.multi ?? ''))

const problem = (c?: ApprovalCommand) => c?.error || (c?.result as { error?: string } | null)?.error
const devices = computed(() =>
  props.approval.targets.map((t) => {
    const c = props.approval.commands.find((x) => x.deviceId === t.id)
    const showing = props.approval.showing?.[t.id]
    const beacon = isBeacon(props.approval.command, params.value)
    const bad = c && ['failed', 'expired', 'cancelled'].includes(c.status)
    const state = bad ? (beacon ? 'failed' : 'not shown') : c && ['queued', 'sent'].includes(c.status) ? 'on its way' : showing === false ? (beacon ? 'dark' : 'shows something else') : showing ? (beacon ? 'flashing' : 'showing') : 'done'
    return { ...t, state, pill: bad || (beacon && showing === false) ? 'failed' : showing || state === 'done' ? 'done' : '', problem: problem(c) ?? (c?.status === 'expired' ? 'The device did not answer in time.' : '') }
  }),
)

const doing = ref<'' | 'down' | 'replace'>('')
const hold = ref('1h')
const reason = ref('')
const own = ref({ text: '', minutes: 60 })
function start(what: 'down' | 'replace') {
  own.value = { text: text.value, minutes: 60 }
  doing.value = what
}
const error = ref('')
const busy = ref(false)
async function send() {
  error.value = ''
  busy.value = true
  const replace = doing.value === 'replace'
  try {
    await api.override(props.approval.id, {
      reason: reason.value,
      for: replace ? `${Math.min(own.value.minutes, 24 * 60)}m` : hold.value,
      params: replace ? { stream: 'message', value: { ...own.value } } : undefined,
    })
    say(replace ? 'Your message was sent instead' : 'Taken down')
    doing.value = ''
    emit('done')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <article class="card approval">
    <header>
      <h2>{{ approval.automationName }}</h2>
      <span class="pill">{{ approval.decidedBy ? 'approved' : 'automatic' }}</span>
    </header>
    <p v-if="approval.note">{{ approval.note }}</p>
    <p class="hint">
      From {{ approval.resourceName }}<template v-if="where">, {{ where }}</template>, sent <span :title="when(approval.decidedAt)">{{ ago(approval.decidedAt!) }}</span>
      <template v-if="approval.askedBy">, asked by {{ approval.askedBy }} and approved by {{ approval.decidedBy }}</template>
      <template v-else-if="approval.decidedBy"> by {{ approval.decidedBy }}</template>
    </p>
    <ul v-if="readings(approval.values).length" class="readings"><li v-for="r in readings(approval.values)" :key="r">{{ r }}</li></ul>
    <div v-if="sign" class="sign-text">{{ text }}</div>
    <p v-else class="approval-what">{{ approval.askedBy ? asks(approval) : says(approval.command, params) }}</p>
    <ul class="live-devices">
      <li v-for="d in devices" :key="d.id">
        <RouterLink :to="{ path: '/devices', query: { device: d.id } }">{{ d.name }}</RouterLink> <span class="pill" :class="d.pill">{{ d.state }}</span>
        <div v-if="d.problem" class="error">{{ d.problem }}</div>
      </li>
    </ul>
    <p class="hint">
      {{ approval.backAt ? stop(`Goes back at ${clock(approval.backAt)}`) : approval.lastsUntil ? `Ends at ${clock(approval.lastsUntil)}` : 'Has no end of its own' }}{{ approval.endWhen ? ', or as soon as it is no longer needed' : '' }}{{ approval.backAt ? '' : '.' }}
    </p>

    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <form v-if="doing" class="form" @submit.prevent="send">
      <template v-if="doing === 'replace'">
        <label class="full">Your message <textarea v-model="own.text" rows="3" maxlength="1000" required></textarea><span class="hint">Leave an empty line to start another page.</span></label>
        <label>Minutes <input v-model.number="own.minutes" type="number" min="1" max="1440" required /></label>
      </template>
      <label v-else-if="!approval.askedBy">Keep it off for <select v-model="hold"><option v-for="[v, t] in HOLDS" :key="v" :value="v">{{ t }}</option></select></label>
      <label class="wide">Reason <input v-model="reason" maxlength="500" placeholder="Optional" /></label>
      <span v-if="!approval.askedBy" class="hint full">Until then nothing goes to {{ approval.targets.length === 1 ? 'this device' : 'these devices' }} automatically. If something else comes up, you are asked first.</span>
      <div class="full approval-answer">
        <button type="submit" :class="{ danger: doing === 'down' }" :disabled="busy">{{ doing === 'down' ? (sign ? 'Take down' : 'Take back') : 'Send instead' }}</button>
        <button type="button" class="secondary" :disabled="busy" @click="doing = ''">Cancel</button>
      </div>
    </form>
    <div v-else-if="approval.canDecide" class="approval-answer">
      <button type="button" class="danger" @click="start('down')">{{ sign ? 'Take down' : 'Take back' }}</button>
      <button v-if="sign" type="button" class="secondary" @click="start('replace')">Replace</button>
    </div>
    <p v-else class="hint">Only people who may send commands to {{ approval.targets.length === 1 ? 'this device' : 'these devices' }} can override this.</p>
  </article>
</template>
