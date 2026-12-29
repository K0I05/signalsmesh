<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type LogKind, type LogLine } from '../api'
import { useWorkspace } from '../composables'
import { say } from '../dialogs'
import { debounce, useLive } from '../live'
import { hasChildren, scope } from '../workspace'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'

const KINDS: Record<LogKind, string> = { alarm: 'Alarm', command: 'Command', tag: 'Tag', shelf: 'Shelving', note: 'Note', handover: 'Handover', quality: 'Data quality', calibration: 'Calibration' }
const SPANS: [string, string][] = [['8', 'Last 8 hours'], ['12', 'Last 12 hours'], ['24', 'Last 24 hours'], ['72', 'Last 3 days'], ['168', 'Last 7 days'], ['744', 'Last 31 days']]
const lines = ref<LogLine[]>([])
const next = ref('')
const handover = ref<LogLine | null>(null)
const hours = ref('24')
const kind = ref<LogKind | ''>('')
const search = ref('')
const devices = ref<string[]>([])
const more = ref(false) // older pages were added, so do not start over by itself

const query = (after = ''): Record<string, string> => ({
  from: new Date(Date.now() - Number(hours.value) * 3600_000).toISOString().replace(/\.\d+Z/, 'Z'),
  limit: '100',
  ...(kind.value ? { kind: kind.value } : {}),
  ...(search.value.trim() ? { q: search.value.trim() } : {}),
  ...(after ? { after } : {}),
})
let run = 0
async function read(ws: string) {
  const mine = ++run
  const page = await api.log(ws, query())
  if (mine !== run) return
  lines.value = page.items
  next.value = page.next
  handover.value = page.handover
  more.value = false
}
const { current, error, ready, canEdit, attempt, reload } = useWorkspace(async (ws) => {
  await read(ws)
  devices.value = (await api.listDevices().catch(() => [])).filter((d) => scope.value.has(d.ownerWorkspace)).map((d) => d.id)
})
const again = () => current.value && read(current.value).catch((e) => (error.value = (e as Error).message))
watch([hours, kind], again)
watch(search, debounce(again, 400))
const news = debounce(() => !more.value && again(), 800)
useLive(computed(() => devices.value), (c) => ['alarm', 'command', 'tag'].includes(c.k) && news(), news)

async function older() {
  const mine = run
  more.value = true
  try {
    const page = await api.log(current.value, query(next.value))
    if (mine !== run) return
    lines.value.push(...page.items)
    next.value = page.next
  } catch (e) {
    error.value = (e as Error).message
  }
}

// Lines under the day they belong to.
const days = computed(() => {
  const out: { day: string; lines: LogLine[] }[] = []
  for (const l of lines.value) {
    const day = new Date(l.at).toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' })
    if (out.at(-1)?.day !== day) out.push({ day, lines: [] })
    out.at(-1)!.lines.push(l)
  }
  return out
})
const clock = (t: string) => new Date(t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })

async function save() {
  try {
    const text = await api.logCsv(current.value, query())
    const url = URL.createObjectURL(new Blob(['\ufeff', text], { type: 'text/csv;charset=utf-8' }))
    Object.assign(document.createElement('a'), { href: url, download: 'operator-log.csv' }).click()
    setTimeout(() => URL.revokeObjectURL(url), 10000)
  } catch (e) {
    say((e as Error).message)
  }
}

// ---- writing ----
const writing = ref<'note' | 'handover' | null>(null)
const text = ref('')
async function write() {
  const what = writing.value === 'handover'
  if (await attempt(() => api.writeLog(current.value, { text: text.value, handover: what }), what ? 'Handover note added' : 'Note added')) {
    text.value = ''
    writing.value = null
  }
}
</script>

<template>
  <PageHead title="Operator log" scoped>
    Alarms, commands, tags and notes in the order they happened.
    <template #actions>
      <button class="secondary" @click="save">Download</button>
      <template v-if="canEdit">
        <button class="secondary" @click="writing = 'handover'">Hand over</button>
        <button @click="writing = 'note'">Write a note</button>
      </template>
    </template>
  </PageHead>
  <p v-if="error && !writing" class="error">{{ error }}</p>
  <section v-if="handover" class="card log-handover">
    <h2>For this shift</h2>
    <p class="note">{{ handover.text }}</p>
    <p class="hint">{{ handover.by }}, {{ new Date(handover.at).toLocaleString() }}<template v-if="handover.workspaceId !== current">, {{ handover.workspaceName }}</template></p>
  </section>
  <div class="toolbar">
    <input v-model="search" type="search" placeholder="Search by device, person or words" aria-label="Search the log" />
    <select v-model="kind" aria-label="Kind"><option value="">Everything</option><option v-for="(n, k) in KINDS" :key="k" :value="k">{{ n }}</option></select>
    <select v-model="hours" aria-label="Period"><option v-for="[h, n] in SPANS" :key="h" :value="h">{{ n }}</option></select>
  </div>
  <table class="card log">
    <tbody v-for="d in days" :key="d.day">
      <tr class="log-day"><th :colspan="hasChildren ? 6 : 5">{{ d.day }}</th></tr>
      <tr v-for="l in d.lines" :key="l.id">
        <td class="nowrap">{{ clock(l.at) }}</td>
        <td><span class="pill" :class="[l.severity ? `sev-${l.severity}` : '', l.kind === 'handover' ? 'shared' : '']">{{ l.severity || KINDS[l.kind] }}</span></td>
        <td><RouterLink v-if="l.deviceId" class="name" :to="{ path: '/devices', query: { device: l.deviceId } }">{{ l.deviceName }}</RouterLink><template v-else>{{ l.deviceName }}</template></td>
        <td class="log-text"><span v-if="l.status" :class="l.kind === 'command' ? ['pill', l.status] : 'log-what'">{{ l.status + ' ' }}</span>{{ l.text }}</td>
        <td v-if="hasChildren" class="opt">{{ l.workspaceName }}</td>
        <td class="hint opt">{{ l.by || (l.kind === 'command' ? 'automatic' : '') }}</td>
      </tr>
    </tbody>
    <tbody v-if="!lines.length"><tr><td class="empty">{{ ready ? 'Nothing in this period.' : 'Loading…' }}</td></tr></tbody>
  </table>
  <button v-if="next" class="secondary" @click="older">Show older</button>

  <Modal v-if="writing" v-model:error="error" :title="writing === 'handover' ? 'Note for the next shift' : 'Write in the log'" @close="writing = null">
    <form class="form" @submit.prevent="write">
      <label class="full">
        {{ writing === 'handover' ? 'What should the next shift know?' : 'Note' }}
        <textarea v-model="text" rows="6" required maxlength="4000" autofocus></textarea>
      </label>
      <p v-if="writing === 'handover'" class="hint full">It stays on top of this page until the next one, for a week at most.</p>
      <div class="modal-foot"><button type="button" class="secondary" @click="writing = null">Cancel</button><button type="submit">Add to the log</button></div>
    </form>
  </Modal>
</template>
