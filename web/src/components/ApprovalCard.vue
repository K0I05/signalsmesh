<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Approval } from '../api'
import { asks, readings, says, signValue, timeLeft } from '../approval'
import { when } from '../composables'
import { ask, say } from '../dialogs'
import { summary } from '../sign'
import { preview, readSign, type Sign } from '../signs'
import { ago } from '../widgets/format'
import JsonInput from './JsonInput.vue'
import SignPreview from './SignPreview.vue'

// One proposed command: what it would do, why, and the answer.
const props = defineProps<{ approval: Approval; where?: string }>()
const emit = defineEmits<{ done: [] }>()

const now = ref(Date.now())
const timer = setInterval(() => (now.value = Date.now()), 1000)
onUnmounted(() => clearInterval(timer))

// ---- The signs it goes to, and what they show now ----
const MOST = 3 // previews; the rest are named
const signs = ref<Sign[]>([])
const sign = computed(() => signValue(props.approval.command, props.approval.params))
watch(() => props.approval.id, async () => {
  if (!sign.value) return
  signs.value = await Promise.all(props.approval.targets.slice(0, MOST).map(readSign))
}, { immediate: true })

// ---- Changing it first ----
const changing = ref(false)
const text = ref('')
const minutes = ref(60)
const params = ref<Record<string, unknown>>()
const wording = computed(() => sign.value?.text !== undefined) // plain text, not markup
function change() {
  text.value = sign.value?.text ?? ''
  minutes.value = sign.value?.minutes ?? 60
  params.value = JSON.parse(JSON.stringify(props.approval.params ?? {}))
  changing.value = true
}
const answer = computed(() =>
  !changing.value ? undefined : wording.value ? { ...props.approval.params, value: { ...sign.value, text: text.value, minutes: minutes.value } } : (params.value ?? {}),
)
const shown = computed(() => signValue(props.approval.command, answer.value ?? props.approval.params))
const previews = computed(() => signs.value.map((s) => ({ ...s, draft: preview(s, shown.value?.text) })))
const problems = computed(() => [...new Set(previews.value.flatMap((p) => (p.draft?.problems ?? []).map((x) => (signs.value.length > 1 ? `${p.name}: ${x}` : x))))])

// ---- The answer ----
const error = ref('')
const busy = ref(false)
const over = computed(() => new Date(props.approval.expiresAt).getTime() <= now.value)
async function send(fn: () => Promise<unknown>, done: string) {
  error.value = ''
  busy.value = true
  try {
    await fn()
    say(done)
    emit('done')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const approve = () => send(() => api.approve(props.approval.id, answer.value), 'Approved and sent')
async function reject() {
  if (props.approval.mine) return send(() => api.reject(props.approval.id, 'taken back'), 'Taken back')
  const reason = await ask('Turn this down?', { label: 'Reason', text: 'Nothing is sent. The reason is kept with the record.', action: 'Turn down', optional: true })
  if (reason !== null) await send(() => api.reject(props.approval.id, reason), 'Turned down')
}
</script>

<template>
  <article class="card approval">
    <header>
      <h2>{{ approval.automationName }}</h2>
      <span class="pill" :class="{ 'sev-major': over }">{{ timeLeft(approval, now) }}</span>
    </header>
    <p v-if="approval.note">{{ approval.note }}</p>
    <p class="hint">
      From
      <RouterLink v-if="approval.resourceId" :to="approval.resourceKind === 'system' ? `/systems/${approval.resourceId}` : approval.askedBy ? { path: '/buildings', query: { building: approval.resourceId } } : { path: '/devices', query: { device: approval.resourceId } }">{{ approval.resourceName }}</RouterLink>
      <template v-else>{{ approval.resourceName }}</template>
      <template v-if="where">, {{ where }}</template>, {{ approval.askedBy ? 'asked' : 'proposed' }} <span :title="when(approval.createdAt)">{{ ago(approval.createdAt) }}</span>{{ approval.askedBy ? ` by ${approval.mine ? 'you' : approval.askedBy}` : '' }}
    </p>
    <ul v-if="readings(approval.values).length" class="readings"><li v-for="r in readings(approval.values)" :key="r">{{ r }}</li></ul>

    <p v-if="!sign" class="approval-what">{{ approval.askedBy ? asks(approval) : says(approval.command, answer ?? approval.params) }}</p>
    <form :id="`change-${approval.id}`" v-if="changing" class="form" @submit.prevent="approve">
      <template v-if="wording">
        <label class="full">Message <textarea v-model="text" rows="3" maxlength="1000" required></textarea><span class="hint">Leave an empty line to start another page.</span></label>
        <label>Minutes <input v-model.number="minutes" type="number" min="1" max="65534" required /></label>
      </template>
      <label v-else class="full">Parameters (JSON) <JsonInput v-model="params" :rows="4" /></label>
    </form>

    <div v-if="sign" class="approval-signs">
      <figure v-for="p in previews" :key="p.id">
        <SignPreview v-for="(page, i) in p.draft?.pages ?? []" :key="i" :info="p.info!" :page="page" :label="`${p.name} would show: ${shown?.text ?? ''}`" />
        <div v-if="!p.draft?.pages.length" class="sign-text">{{ shown?.text ?? (summary(shown?.multi ?? '') || 'The sign goes blank') }}</div>
        <figcaption><strong>{{ p.name }}</strong> <span v-if="p.shows" class="hint">shows {{ p.shows.replace(/\s*\n\s*/g, ' ') }} now</span></figcaption>
      </figure>
    </div>
    <p v-if="!sign || approval.targets.length > MOST" class="hint">
      Goes to {{ (sign ? approval.targets.slice(MOST) : approval.targets).map((t) => t.name).join(', ') }}{{ sign ? ' too' : '' }}
    </p>
    <template v-if="problems.length">
      <p class="hint">A sign will probably refuse this:</p>
      <p v-for="p in problems" :key="p" class="error">{{ p }}</p>
    </template>

    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <div v-if="approval.canDecide" class="approval-answer">
      <button v-if="changing" type="submit" :form="`change-${approval.id}`" :disabled="busy || over">Approve with changes</button>
      <button v-else type="button" :disabled="busy || over" @click="approve">Approve</button>
      <button v-if="changing" type="button" class="secondary" :disabled="busy" @click="changing = false">Undo changes</button>
      <button v-else-if="!approval.askedBy" type="button" class="secondary" :disabled="busy || over" @click="change">{{ wording ? 'Change wording' : 'Change it first' }}</button>
      <button type="button" class="danger" :disabled="busy || over" @click="reject">{{ approval.mine ? 'Take it back' : 'Turn down' }}</button>
    </div>
    <div v-else-if="approval.mine" class="approval-answer">
      <button type="button" class="secondary" :disabled="busy || over" @click="reject">Take it back</button>
      <span class="hint">{{ approval.second ? 'Somebody else has to approve it.' : 'Somebody who may send commands to this device has to approve it.' }}</span>
    </div>
    <p v-else class="hint">Only people who may send commands to {{ approval.targets.length === 1 ? 'this device' : 'these devices' }} can answer.</p>
  </article>
</template>
