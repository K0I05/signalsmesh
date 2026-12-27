<script setup lang="ts">
import { ref } from 'vue'
import { api, parseLabels, formatLabels, reportPDF, type Report, type ReportSpec } from '../api'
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
  kind: '' as '' | 'wind',
  name: '',
  labels: '',
  streams: '',
  period: 'day' as ReportSpec['period'],
  at: '07:00',
  weekday: 1,
  timezone: zone,
  recipients: '',
  format: 'csv' as NonNullable<ReportSpec['format']>,
})
const form = ref(blank())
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
  if (streams.length && !f.kind) spec.streams = streams
  if (f.period === 'week') spec.weekday = Number(f.weekday)
  if (await attempt(() => api.createReport(current.value, { name: f.name, spec }), `Created ${f.name}`)) {
    form.value = blank()
    adding.value = false
  }
}

async function openPDF(r: Report) {
  await attempt(async () => {
    // A download link works after an await, where a pop-up would be blocked.
    const url = URL.createObjectURL(await reportPDF(r.id))
    const a = document.createElement('a')
    a.href = url
    a.download = `${r.name.replace(/[^\w-]+/g, '-')}.pdf`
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

const preview = ref<{ name: string; text: string; rows: string[][] } | null>(null)
async function show(r: Report) {
  await attempt(async () => {
    const p = await api.previewReport(r.id)
    preview.value = { name: r.name, text: p.text, rows: p.csv.trim().split('\n').map((l) => l.split(',')) }
  })
}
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
    warning, with every period it looked at.
    <template #actions>
      <button v-if="canEdit" @click="adding = true">New report</button>
    </template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>

  <Modal v-if="adding" title="New report" wide v-model:error="error" @close="adding = false">
  <form class="form" @submit.prevent="create">
    <label>Name <input v-model="form.name" required placeholder="Daily cold chain" /></label>
    <label>
      About
      <select v-model="form.kind">
        <option value="">readings</option>
        <option value="wind">high wind events</option>
      </select>
    </label>
    <label class="wide">Devices with labels <input v-model="form.labels" required :placeholder="form.kind ? 'kind=wind-warning' : 'kind=cold-storage'" /></label>
    <label v-if="!form.kind" class="wide">Streams (blank for all) <input v-model="form.streams" placeholder="temperature, door_open" /></label>
    <label>
      Every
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
          <button class="small" @click="openPDF(r)">PDF</button>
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

  <Modal v-if="preview" :title="preview.name" wide @close="preview = null">
    <pre class="note">{{ preview.text }}</pre>
    <table>
      <thead><tr><th v-for="h in preview.rows[0]" :key="h">{{ h }}</th></tr></thead>
      <tbody>
        <tr v-for="(row, i) in preview.rows.slice(1)" :key="i"><td v-for="(c, j) in row" :key="j">{{ rounded(c) }}</td></tr>
      </tbody>
    </table>
  </Modal>
</template>
