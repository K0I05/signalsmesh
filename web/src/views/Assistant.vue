<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { api, ApiError } from '../api'
import { useWorkspace } from '../composables'

type Turn = { role: 'user' | 'assistant'; text: string; tools?: string[]; failed?: boolean }
const status = ref<{ ready: boolean; model: string } | null>(null)
const turns = ref<Turn[]>([])
const draft = ref('')
const busy = ref(false)
const log = ref<HTMLElement | null>(null)
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const key = (ws: string) => `signalsmesh.chat.${ws}`

const { workspaces, current, error } = useWorkspace(async (ws) => {
  status.value = await api.assistantStatus(ws)
  turns.value = JSON.parse(sessionStorage.getItem(key(ws)) ?? '[]')
})
watch(turns, (t) => current.value && sessionStorage.setItem(key(current.value), JSON.stringify(t)), { deep: true })

const TOOL_NAMES: Record<string, string> = {
  find_devices: 'found devices',
  latest_values: 'read latest values',
  stream_history: 'read history',
  list_alarms: 'checked alarms',
  list_flows_and_rules: 'checked flows and rules',
}
const EXAMPLES = ['Which devices have not reported in the last hour?', 'Any open alarms? What triggered them?', 'Compare yesterday\'s average temperature across sites.']

async function send(text = draft.value) {
  text = text.trim()
  if (!text || busy.value) return
  draft.value = ''
  error.value = ''
  turns.value.push({ role: 'user', text })
  busy.value = true
  scroll()
  try {
    const history = turns.value.filter((t) => !t.failed).slice(-40).map(({ role, text }) => ({ role, text }))
    const out = await api.ask(current.value, history, zone)
    turns.value.push({ role: 'assistant', text: out.reply || '(no answer)', tools: [...new Set(out.toolCalls.map((c) => TOOL_NAMES[c.name] ?? c.name))] })
  } catch (e) {
    turns.value[turns.value.length - 1]!.failed = true
    error.value = (e as Error).message
    if (e instanceof ApiError && e.status === 409) status.value = { ready: false, model: status.value?.model ?? '' }
  } finally {
    busy.value = false
    scroll()
  }
}
function clear() {
  turns.value = []
}
async function scroll() {
  await nextTick()
  log.value?.scrollTo({ top: log.value.scrollHeight })
}
</script>

<template>
  <h1>Ask about your data</h1>
  <p>
    Questions in plain language, answered from the devices, readings, alarms and flows you can see. It only reads; it never
    changes anything.
  </p>
  <label class="inline">
    Workspace
    <select v-model="current"><option v-for="w in workspaces" :key="w.id" :value="w.id">{{ w.name }}</option></select>
  </label>

  <div v-if="status && !status.ready" class="card notice">
    <strong>Not set up for this workspace yet.</strong>
    The assistant uses your own Anthropic API key. A workspace admin can add it under
    <RouterLink to="/integrations">Integrations → Secrets</RouterLink> as a secret named <code>ANTHROPIC_API_KEY</code>
    (child workspaces use their parent's). Questions, and the data the assistant looks up to answer them, are sent to
    Anthropic.
  </div>

  <div v-else-if="status" class="card chat">
    <div ref="log" class="chat-log">
      <div v-if="!turns.length" class="chat-empty">
        <p class="hint">Try:</p>
        <button v-for="q in EXAMPLES" :key="q" class="small chip" @click="send(q)">{{ q }}</button>
      </div>
      <div v-for="(t, i) in turns" :key="i" :class="['bubble', t.role, { failed: t.failed }]">
        <div class="bubble-text">{{ t.text }}</div>
        <div v-if="t.tools?.length" class="hint">{{ t.tools.join(' · ') }}</div>
      </div>
      <div v-if="busy" class="bubble assistant"><span class="hint">Looking it up…</span></div>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <form class="chat-input" @submit.prevent="send()">
      <textarea
        v-model="draft"
        rows="2"
        placeholder="Ask a question about your devices"
        @keydown.enter.exact.prevent="send()"
      ></textarea>
      <button type="submit" :disabled="busy || !draft.trim()">Ask</button>
    </form>
    <div class="chat-foot hint">
      {{ status.model }} · answers can be wrong; check important numbers on the device page.
      <button v-if="turns.length" class="link" @click="clear">New conversation</button>
    </div>
  </div>
  <p v-else-if="error" class="error">{{ error }}</p>
</template>

<style>
.chat { display: flex; flex-direction: column; height: calc(100vh - 260px); min-height: 360px; }
.chat-log { flex: 1; overflow-y: auto; padding: 16px; display: flex; flex-direction: column; gap: 10px; }
.chat-empty { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; }
.chip { background: #e6f0fa; color: #0b4f8a; }
.bubble { max-width: 80%; padding: 10px 14px; border-radius: 12px; white-space: pre-wrap; line-height: 1.45; }
.bubble.user { align-self: flex-end; background: var(--accent); color: #fff; }
.bubble.assistant { align-self: flex-start; background: #f0f4f8; }
.bubble.failed { opacity: 0.6; }
.bubble .hint { margin-top: 4px; font-size: 12px; }
.chat-input { display: flex; gap: 8px; padding: 12px; border-top: 1px solid #e4e7eb; }
.chat-input textarea { flex: 1; resize: none; padding: 8px; border: 1px solid #bcccdc; border-radius: 6px; font: inherit; }
.chat-foot { padding: 0 12px 10px; display: flex; gap: 12px; }
@media (max-width: 760px) { .chat { height: calc(100vh - 220px); } .bubble { max-width: 92%; } }
</style>
