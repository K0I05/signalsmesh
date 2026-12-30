<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, parseLabels, formatLabels, reportFile, type Report, type ReportSpec } from '../api'
import { useWorkspace, when } from '../composables'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'
import { confirm } from '../dialogs'
import Modal from '../components/Modal.vue'

const list = ref<Report[]>([])
const { workspaces, current, error, ready, canEdit, attempt } = useWorkspace(async (ws) => {
  list.value = await api.reports(ws)
})
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
const blank = () => ({
  kind: '' as '' | 'wind' | 'delivery',
  name: '',
  labels: '',
  streams: '',
  period: 'day' as ReportSpec['period'],
  at: '07:00',
  weekday: 1,
  timezone: zone,
  recipients: '',
  format: 'csv' as NonNullable<ReportSpec['format']>,
  every: '',
  downAfter: '',
  lateAfter: '',
  delivery: '' as number | '',
  uptime: '' as number | '',
  feed: '' as number | '',
})
const form = ref(blank())
// Contracts ask for these monthly, with something to file.
watch(() => form.value.kind, (kind) => {
  if (kind === 'delivery') Object.assign(form.value, { period: 'month', format: 'both' })
})
const adding = ref(false)

async function create() {
  const f = form.value
  const spec: ReportSpec = {
    labels: parseLabels(f.labels),
    period: f.period,
    at: f.at,
    timezone: f.timezone,
    recipients: f.recipients.split(/[,\s]+/).filter(Boolean),
  }
  if (f.kind) spec.kind = f.kind
  if (f.format !== 'csv') spec.format = f.format
  const streams = f.streams.split(/[,\s]+/).filter(Boolean)
  if (streams.length && f.kind !== 'wind') spec.streams = streams
  if (f.kind === 'delivery') {
    if (f.every.trim()) spec.every = f.every.trim()
    if (f.downAfter.trim()) spec.downAfter = f.downAfter.trim()
    if (f.lateAfter.trim()) spec.lateAfter = f.lateAfter.trim()
    const targets = Object.fromEntries((['delivery', 'uptime', 'feed'] as const).filter((k) => f[k] !== '').map((k) => [k, Number(f[k])]))
    if (Object.keys(targets).length) spec.targets = targets
  }
  if (f.period === 'week') spec.weekday = Number(f.weekday)
  if (await attempt(() => api.createReport(current.value, { name: f.name, spec }), `Created ${f.name}`)) {
    form.value = blank()
    adding.value = false
  }
}

async function download(r: Report, what: 'pdf' | 'log', current = false) {
  await attempt(async () => {
    // A download link works after an await, where a pop-up would be blocked.
    const url = URL.createObjectURL(await reportFile(r.id, what, current))
    const a = document.createElement('a')
    a.href = url
    a.download = `${r.name.replace(/[^\w-]+/g, '-')}${what === 'pdf' ? '.pdf' : '-log.csv'}`
    a.click()
    setTimeout(() => URL.revokeObjectURL(url), 60000)
  })
}

// The CSV keeps every digit; on screen three decimals are enough, as in the PDF.
function rounded(cell: string): string {
  if (!/^-?\d+\.\d{4,}$/.test(cell)) return cell
  const v = Number(cell)
  const a = Math.abs(v)
  return String(Number(a >= 100 ? v.toFixed(1) : a < 0.001 ? v.toPrecision(4) : v.toFixed(3)))
}

// parseCSV reads a table, in which names can have commas and quotes.
function parseCSV(text: string): string[][] {
  const rows: string[][] = [[]]
  for (const m of text.trim().matchAll(/(?:"((?:[^"]|"")*)"|([^,\n]*))(,|\n|$)/g)) {
    rows[rows.length - 1].push(m[1] !== undefined ? m[1].replaceAll('""', '"') : m[2])
    if (m[3] === '\n') rows.push([])
    if (m[3] === '') break
  }
  return rows
}

const preview = ref<{ report: Report; current: boolean; text: string; rows: string[][]; failures: string[][] | null } | null>(null)
async function show(report: Report, current = false) {
  await attempt(async () => {
    const p = await api.previewReport(report.id, current)
    preview.value = { report, current, text: p.text, rows: parseCSV(p.csv), failures: p.failures ? parseCSV(p.failures).slice(1) : null }
  })
}
const LAST = { day: 'Yesterday', week: 'Last 7 full days', month: 'Last month' }
const NOW = { day: 'Today so far', week: 'Last 7 days, up to now', month: 'This month so far' }

// Of a delivery report, the screen shows what matters most. The CSV has all.
const SHOWN: [string, string, string?][] = [
  ['device', 'Device'],
  ['stream', 'Stream'],
  ['every', 'Every'],
  ['expected', 'Expected'],
  ['received', 'Received'],
  ['missing', 'Missing'],
  ['delivery_percent', 'Delivery %', 'delivery'],
  ['feed_percent', 'Feed %', 'feed'],
  ['uptime_percent', 'Uptime %', 'uptime'],
]
// The newest failures, as many as a screen can hold.
const MOST = 200
const STATUS: Record<string, string> = { missing: 'Missing', late: 'Late', incomplete: 'Incomplete' }
const short = (at: string) => at.replace(/:00$/, '') // no seconds, if there are none
const failures = computed(() =>
  (preview.value?.failures ?? [])
    .filter((f) => f[1])
    .sort((a, b) => (a[1] < b[1] ? 1 : a[1] > b[1] ? -1 : 0))
    .slice(0, MOST)
    .map(([device, from, to, status, messages, readings, streams, reason]) => ({ device, from, to, status: STATUS[status] ?? status, messages, readings, streams: status === 'incomplete' ? streams : '', reason })),
)
const table = computed(() => {
  const [head = [], ...rows] = preview.value?.rows ?? []
  if (preview.value?.report.spec.kind !== 'delivery') return { head, rows: rows.map((r) => r.map((c) => ({ text: rounded(c), bad: false }))) }
  const targets = preview.value.report.spec.targets ?? {}
  return {
    head: SHOWN.map(([, title]) => title),
    rows: rows.map((r, i) =>
      SHOWN.map(([key, , target]) => {
        // What is said of a device as a whole stands once, on its first line.
        const again = ['device', 'every', 'feed_percent', 'uptime_percent'].includes(key) && i > 0 && r[head.indexOf('stream')] !== 'messages'
        const text = again ? '' : (r[head.indexOf(key)] ?? '')
        const least = target && targets[target as keyof typeof targets]
        const about = key === 'every' && ['estimate', 'others'].includes(r[head.indexOf('every_from')])
        return { text: about && text ? `about ${text}` : text, bad: !!least && text !== '' && Number(text) < least }
      }),
    ),
  }
})
async function send(r: Report) {
  if (await confirm(`Send ${r.name} now?`, { text: `It goes to ${r.spec.recipients.join(', ')}.`, action: 'Send', danger: false })) await attempt(() => api.sendReport(r.id), 'Report sent')
}
const toggle = (r: Report) => attempt(() => api.updateReport({ ...r, enabled: !r.enabled }))
async function remove(r: Report) {
  if (await confirm(`Delete the report ${r.name}?`)) await attempt(() => api.deleteReport(r.id))
}
const schedule = (s: ReportSpec) =>
  (s.period === 'day' ? 'Daily' : s.period === 'week' ? `${DAYS[s.weekday ?? 1]}s` : 'Monthly, on the 1st') +
  ` at ${s.at ?? '07:00'} ${s.timezone ?? 'UTC'}`
</script>

<template>
  <PageHead title="Reports" scoped>
    Email a summary of the last day, week or month on a schedule: count, minimum, average, maximum and last value of each
    stream, with a CSV attached, and a list of devices that sent nothing. Or the high wind events and faults of a wind
    warning, with every period it looked at. Or data delivery and uptime: the messages and sensor readings expected and
    received, with a log of each, and how long each device and its data feed worked, against the targets of a contract.
    <template #actions>
      <button v-if="canEdit" @click="adding = true">New report</button>
    </template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>

  <Modal help="processing#send-reports" v-if="adding" title="New report" wide v-model:error="error" @close="adding = false">
  <form class="form" @submit.prevent="create">
    <label>Name <input v-model="form.name" required placeholder="Daily cold chain" /></label>
    <label>
      About
      <select v-model="form.kind">
        <option value="">readings</option>
        <option value="wind">high wind events</option>
        <option value="delivery">data delivery and uptime</option>
      </select>
    </label>
    <label class="wide">Devices with labels <input v-model="form.labels" required :placeholder="form.kind === 'wind' ? 'kind=wind-warning' : form.kind ? 'kind=weather-station' : 'kind=cold-storage'" /></label>
    <label v-if="!form.kind" class="wide">Streams (blank for all) <input v-model="form.streams" placeholder="temperature, door_open" /></label>
    <template v-if="form.kind === 'delivery'">
      <label class="wide row">Count only these sensors (blank for all, * for all with a line for each) <input v-model="form.streams" placeholder="air_temperature, wind_speed" /></label>
      <fieldset class="row">
        <legend>Timing</legend>
        <label>A device sends every <input v-model="form.every" size="12" placeholder="estimated" /></label>
        <label>Down after <input v-model="form.downAfter" size="12" placeholder="3 times that" /></label>
        <label>Late after <input v-model="form.lateAfter" size="12" placeholder="15m" /></label>
        <p class="hint">Such as <code>30s</code>, <code>5m</code> or <code>1h</code>. A device's own label <code>report_every</code> goes first.</p>
      </fieldset>
      <fieldset class="row">
        <legend>Targets of the contract, %</legend>
        <label>Data delivery <input v-model="form.delivery" type="number" min="0" max="100" step="any" placeholder="none" /></label>
        <label>Device uptime <input v-model="form.uptime" type="number" min="0" max="100" step="any" placeholder="none" /></label>
        <label>Data feed <input v-model="form.feed" type="number" min="0" max="100" step="any" placeholder="none" /></label>
      </fieldset>
    </template>
    <label>
      {{ form.kind === 'delivery' ? 'Report every' : 'Every' }}
      <select v-model="form.period">
        <option value="day">day</option>
        <option value="week">week</option>
        <option value="month">month</option>
      </select>
    </label>
    <label v-if="form.period === 'week'">
      On
      <select v-model="form.weekday"><option v-for="(d, i) in DAYS" :key="d" :value="i">{{ d }}</option></select>
    </label>
    <label>At <input v-model="form.at" type="time" required /></label>
    <label>Time zone <input v-model="form.timezone" required size="18" /></label>
    <label>
      Attach
      <select v-model="form.format">
        <option value="csv">CSV table</option>
        <option value="pdf">PDF with charts</option>
        <option value="both">Both</option>
      </select>
    </label>
    <label class="wide">Send to <input v-model="form.recipients" required placeholder="ops@example.com, lead@example.com" /></label>
    <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit">Create report</button></div>
  </form>
  </Modal>

  <table class="card">
    <thead><tr><th>Report</th><th>Schedule</th><th>Next</th><th></th></tr></thead>
    <tbody>
      <tr v-for="r in list" :key="r.id">
        <td>
          {{ r.name }} <span v-if="!r.enabled" class="pill">paused</span>
          <div class="hint">{{ formatLabels(r.spec.labels) || 'one device' }} to {{ r.spec.recipients.join(', ') }}</div>
        </td>
        <td>{{ schedule(r.spec) }}</td>
        <td>
          {{ r.enabled ? when(r.nextRunAt) : '' }}
          <div v-if="r.lastRunAt" class="hint">last sent {{ when(r.lastRunAt) }}</div>
          <div v-if="r.lastError" class="error">{{ r.lastError }}</div>
        </td>
        <td class="actions">
          <button class="small" @click="show(r)">Preview</button>
          <button class="small" @click="download(r, 'pdf')">PDF</button>
          <template v-if="canEdit">
            <button class="small" @click="send(r)">Send now</button>
            <button class="small" @click="toggle(r)">{{ r.enabled ? 'Pause' : 'Resume' }}</button>
            <button class="danger small" @click="remove(r)">Delete</button>
          </template>
        </td>
      </tr>
      <tr v-if="!list.length"><td colspan="4" class="empty">No reports yet.</td></tr>
    </tbody>
  </table>
  <InsideHint v-if="ready && !list.length" />

  <Modal v-if="preview" :title="preview.report.name" wide v-model:error="error" @close="preview = null">
    <div class="toolbar">
      <select aria-label="Period" :value="String(preview.current)" @change="show(preview.report, ($event.target as HTMLSelectElement).value === 'true')">
        <option value="false">{{ LAST[preview.report.spec.period] }}</option>
        <option value="true">{{ NOW[preview.report.spec.period] }}</option>
      </select>
      <button class="small" @click="download(preview.report, 'pdf', preview.current)">PDF</button>
      <button v-if="preview.failures" class="small" title="A line for each message that was due, with what became of it" @click="download(preview.report, 'log', preview.current)">Full log (CSV)</button>
    </div>
    <pre class="note">{{ preview.text }}</pre>
    <div class="scroll-x">
      <table>
        <thead><tr><th v-for="h in table.head" :key="h">{{ h }}</th></tr></thead>
        <tbody>
          <tr v-for="(row, i) in table.rows" :key="i"><td v-for="(c, j) in row" :key="j" :class="{ bad: c.bad }">{{ c.text }}</td></tr>
        </tbody>
      </table>
    </div>
    <template v-if="preview.failures">
      <h3>What failed</h3>
      <p v-if="!failures.length" class="hint">Nothing. Every message came in time with all its readings.</p>
      <div v-else class="scroll-x">
        <table>
          <thead><tr><th>Device</th><th>When</th><th>Status</th><th>Messages</th><th>Missing readings</th><th>Reason</th></tr></thead>
          <tbody>
            <tr v-for="(f, i) in failures" :key="i">
              <td>{{ f.device }}</td><td class="time">{{ short(f.from) }}<div class="hint">to {{ short(f.to) }}</div></td><td>{{ f.status }}</td><td>{{ f.messages }}</td>
              <td>{{ f.readings }}<div v-if="f.streams" class="hint">{{ f.streams }}</div></td><td class="reason">{{ f.reason }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-if="failures.length === MOST" class="hint">These are the newest {{ MOST }}. The full log has them all.</p>
    </template>
  </Modal>
</template>

<style scoped>
.scroll-x { overflow-x: auto; margin-top: 16px; }
.row { flex: 1 1 100%; }
fieldset .hint { margin: 0; flex: 1 1 100%; }
@media (min-width: 641px) { fieldset input { width: 150px; box-sizing: border-box; } }
.time { white-space: nowrap; }
.reason { min-width: 220px; }
.bad { color: var(--bad); font-weight: 600; }
</style>
