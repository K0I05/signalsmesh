<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { api, formatLabels, parseLabels, type Firmware, type NewRollout, type Rollout, type RolloutTarget } from '../api'
import { useWorkspace, when } from '../composables'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'
import { confirm } from '../dialogs'
import Modal from '../components/Modal.vue'

const images = ref<Firmware[]>([])
const rollouts = ref<Rollout[]>([])
const { current, error, ready, isAdmin, attempt, reload } = useWorkspace(async (ws) => {
  ;[images.value, rollouts.value] = await Promise.all([api.firmware(ws), api.rollouts(ws)])
  if (open.value) await show(open.value.rollout)
})
const fwName = (id: string) => {
  const f = images.value.find((x) => x.id === id)
  return f ? `${f.name} ${f.version}` : 'firmware from a parent workspace'
}
const size = (n: number) => (n > 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MiB` : `${Math.ceil(n / 1024)} KiB`)

// ---- upload ----
const uploading = ref(false)
const starting = ref(false)
const up = ref({ name: '', version: '', notes: '' })
const file = ref<File | null>(null)
const pick = (e: Event) => (file.value = (e.target as HTMLInputElement).files?.[0] ?? null)
async function upload() {
  if (!file.value) return
  const f = file.value
  if (await attempt(() => api.uploadFirmware(current.value, up.value, f), 'Firmware uploaded')) {
    uploading.value = false
    up.value = { name: '', version: '', notes: '' }
    file.value = null
  }
}
async function removeImage(f: Firmware) {
  if (await confirm(`Delete ${f.name} ${f.version}?`)) await attempt(() => api.deleteFirmware(f.id))
}

// ---- rollouts ----
const blank = () => ({ name: '', firmwareId: '', labels: '', waveSize: 10, waveEvery: '1h', maxFailurePct: 10 })
const form = ref(blank())
const plan = ref<{ devices: number; waves: number } | null>(null)
const spec = (): NewRollout => ({
  name: form.value.name,
  firmwareId: form.value.firmwareId,
  labels: parseLabels(form.value.labels),
  waveSize: Number(form.value.waveSize),
  waveEvery: form.value.waveEvery,
  maxFailurePct: Number(form.value.maxFailurePct),
})
async function previewRollout() {
  plan.value = null
  await attempt(async () => (plan.value = await api.previewRollout(current.value, spec())))
}
async function start() {
  if (await attempt(() => api.createRollout(current.value, spec()), 'Rollout started')) {
    starting.value = false
    form.value = blank()
    plan.value = null
  }
}
const act = async (r: Rollout, a: 'pause' | 'resume' | 'cancel') => {
  if (a === 'cancel' && !(await confirm(`Cancel ${r.name}?`, { text: 'Devices not yet updated will be skipped.', action: 'Cancel rollout' }))) return
  return attempt(() => api.rolloutAction(r.id, a))
}
const done = (r: Rollout) => (r.counts.succeeded ?? 0) + (r.counts.failed ?? 0)
const total = (r: Rollout) => Object.values(r.counts).reduce((a, b) => a + b, 0)

const open = ref<{ rollout: Rollout; targets: RolloutTarget[] } | null>(null)
async function show(r: Rollout) {
  open.value = await api.rollout(r.id)
}

// Keep running rollouts fresh while the page is open.
const timer = setInterval(() => {
  if (rollouts.value.some((r) => r.status === 'running')) reload()
}, 10000)
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <PageHead title="Firmware updates" scoped>
    Upload a firmware image, then roll it out to devices by label in waves. Each device gets an
    <code>ota_update</code> command with a download link and SHA-256. If too many devices in a wave fail, the rollout
    pauses until you resume it.
    <template #actions>
      <button v-if="isAdmin" class="secondary" @click="uploading = true">Upload firmware</button>
      <button v-if="isAdmin && images.length" @click="starting = true">New rollout</button>
    </template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>

  <h2>Images</h2>
  <Modal v-if="uploading" title="Upload firmware" v-model:error="error" @close="uploading = false">
  <form class="form" @submit.prevent="upload">
    <label>Name <input v-model="up.name" required placeholder="th-200" /></label>
    <label>Version <input v-model="up.version" required placeholder="1.4.2" size="10" /></label>
    <label class="wide">Notes <input v-model="up.notes" placeholder="Fixes sensor drift" /></label>
    <label>File (up to 32 MiB) <input type="file" required @change="pick" /></label>
    <div class="modal-foot"><button type="button" class="secondary" @click="uploading = false">Cancel</button><button type="submit" :disabled="!file">Upload</button></div>
  </form>
  </Modal>
  <table class="card">
    <thead><tr><th>Firmware</th><th>Size</th><th>SHA-256</th><th>Uploaded</th><th></th></tr></thead>
    <tbody>
      <tr v-for="f in images" :key="f.id">
        <td>{{ f.name }} <strong>{{ f.version }}</strong><div v-if="f.notes" class="hint">{{ f.notes }}</div></td>
        <td>{{ size(f.size) }}</td>
        <td><code :title="f.sha256">{{ f.sha256.slice(0, 12) }}…</code></td>
        <td>{{ when(f.createdAt) }}</td>
        <td class="actions">
          <button v-if="isAdmin && f.workspaceId === current" class="danger small" @click="removeImage(f)">Delete</button>
        </td>
      </tr>
      <tr v-if="!images.length"><td colspan="5" class="empty">No firmware yet.</td></tr>
    </tbody>
  </table>

  <h2>Rollouts</h2>
  <Modal help="devices#firmware" v-if="starting" title="New rollout" wide v-model:error="error" @close="starting = false">
  <form class="form" @submit.prevent="start" @input="plan = null">
    <label>Name <input v-model="form.name" required placeholder="th-200 1.4.2 to hangar 7" /></label>
    <label>
      Firmware
      <select v-model="form.firmwareId" required>
        <option v-for="f in images" :key="f.id" :value="f.id">{{ f.name }} {{ f.version }}</option>
      </select>
    </label>
    <label class="wide">Devices with labels <input v-model="form.labels" required placeholder="model=th-200, site=hangar-7" /></label>
    <label>Devices per wave <input v-model="form.waveSize" type="number" min="1" max="10000" /></label>
    <label>Wait between waves <input v-model="form.waveEvery" placeholder="1h" size="6" /></label>
    <label>Pause if failures over % <input v-model="form.maxFailurePct" type="number" min="0" max="100" /></label>
    <p v-if="plan" class="wide">This reaches <strong>{{ plan.devices }}</strong> device(s) in {{ plan.waves }} wave(s).</p>
    <p v-else class="hint wide">Preview first to see how many devices this reaches.</p>
    <div class="modal-foot"><button type="button" class="secondary" @click="previewRollout">Preview</button><button type="submit" :disabled="!plan || !plan.devices">Start rollout</button></div>
  </form>
  </Modal>
  <table class="card">
    <thead><tr><th>Rollout</th><th>Progress</th><th>Status</th><th></th></tr></thead>
    <tbody>
      <tr v-for="r in rollouts" :key="r.id">
        <td>
          <a href="#" @click.prevent="show(r)">{{ r.name }}</a>
          <div class="hint">{{ fwName(r.firmwareId) }} to {{ formatLabels(r.labels) }}</div>
        </td>
        <td>
          <progress :value="done(r)" :max="total(r) || 1"></progress>
          <div class="hint">
            wave {{ Math.min(r.currentWave + 1, r.waves) }} of {{ r.waves }}: {{ r.counts.succeeded ?? 0 }} updated,
            {{ r.counts.failed ?? 0 }} failed, {{ (r.counts.pending ?? 0) + (r.counts.sent ?? 0) }} to go
          </div>
        </td>
        <td>
          <span :class="['pill', r.status]">{{ r.status }}</span>
          <div v-if="r.pauseReason" class="error">{{ r.pauseReason }}</div>
        </td>
        <td class="actions">
          <template v-if="isAdmin">
            <button v-if="r.status === 'running'" class="small" @click="act(r, 'pause')">Pause</button>
            <button v-if="r.status === 'paused'" class="small" @click="act(r, 'resume')">Resume</button>
            <button v-if="r.status === 'running' || r.status === 'paused'" class="danger small" @click="act(r, 'cancel')">
              Cancel
            </button>
          </template>
        </td>
      </tr>
      <tr v-if="!rollouts.length"><td colspan="4" class="empty">No rollouts yet.</td></tr>
    </tbody>
  </table>
  <InsideHint v-if="ready && !images.length && !rollouts.length" />

  <Modal v-if="open" :title="open.rollout.name" side @close="open = null">
    <table>
      <thead><tr><th>Device</th><th>Wave</th><th>Status</th><th>Error</th></tr></thead>
      <tbody>
        <tr v-for="t in open.targets" :key="t.deviceId">
          <td>{{ t.name }}</td>
          <td>{{ t.wave + 1 }}</td>
          <td><span :class="['pill', t.status]">{{ t.status }}</span></td>
          <td class="error">{{ t.error }}</td>
        </tr>
      </tbody>
    </table>
  </Modal>
</template>
