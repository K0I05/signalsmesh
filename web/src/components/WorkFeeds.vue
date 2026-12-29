<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type WorkZoneOutput, type WorkZoneSource } from '../api'
import { when } from '../composables'
import { confirm, copyText, say } from '../dialogs'
import { current, currentWorkspace, hasRole, nameOf } from '../workspace'
import Modal from './Modal.vue'

// The feeds of work zones that a workspace reads, and the one it publishes.
const isAdmin = computed(() => hasRole(current.value, 'admin'))
const out = ref<WorkZoneOutput | null>(null)
const sources = ref<WorkZoneSource[]>([])
const loaded = ref(false)
const error = ref('')
async function load() {
  const ws = current.value
  if (!ws) return
  try {
    const [o, l] = await Promise.all([api.workZoneOutput(ws), api.workZoneSources(ws)])
    if (ws !== current.value) return
    out.value = o
    sources.value = l
    loaded.value = true
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(current, () => ((loaded.value = false), (out.value = null), (sources.value = []), load()), { immediate: true })
const formError = ref('')
const busy = ref(false)
async function attempt(fn: () => Promise<unknown>, done: string, into = error) {
  into.value = ''
  busy.value = true
  try {
    await fn()
    say(done)
    await load()
    return true
  } catch (e) {
    into.value = (e as Error).message
    return false
  } finally {
    busy.value = false
  }
}

// ---- the one for others ----
const address = computed(() => (out.value?.token ? `${location.origin}/api/v1/feeds/work-zones/${out.value.token}` : ''))
const publishing = ref(false)
const pub = ref({ publisher: '', contactName: '', contactEmail: '', publicDomain: false })
function startPublish() {
  const o = out.value
  pub.value = { publisher: o?.publisher ?? currentWorkspace.value?.name ?? '', contactName: o?.contactName ?? '', contactEmail: o?.contactEmail ?? '', publicDomain: o?.publicDomain ?? false }
  publishing.value = true
}
async function publish() {
  if (await attempt(() => api.publishWorkZones(current.value, pub.value), 'Feed saved', formError)) publishing.value = false
}
async function renew() {
  if (await confirm('Make a new address?', { text: 'The old address stops working at once. Everyone who reads the feed needs the new one.', action: 'New address' }))
    await attempt(() => api.publishWorkZones(current.value, { ...out.value!, renew: true }), 'New address made')
}
async function stop() {
  if (await confirm('Stop publishing?', { text: 'The address stops working at once.', action: 'Stop' })) await attempt(() => api.stopWorkZoneOutput(current.value), 'Feed stopped')
}

// ---- those of others ----
const editing = ref<Partial<WorkZoneSource> | null>(null)
const form = ref({ name: '', url: '', area: '', enabled: true })
function edit(s?: WorkZoneSource) {
  form.value = { name: s?.name ?? '', url: s?.url ?? '', area: (s?.area ?? []).join(', '), enabled: s?.enabled ?? true }
  editing.value = s ?? {}
}
async function around() {
  const b = (await api.overview(current.value).catch(() => null))?.totals.bounds
  if (!b) return void (formError.value = 'Nothing in this workspace has a position yet.')
  // About 50 km more on each side.
  const wide = 0.5 / Math.max(0.2, Math.cos((b[0] * Math.PI) / 180))
  form.value.area = [Math.max(-90, b[0] - 0.5), Math.max(-180, b[1] - wide), Math.min(90, b[2] + 0.5), Math.min(180, b[3] + wide)].map((n) => n.toFixed(2)).join(', ')
}
async function save() {
  const f = form.value
  const area = f.area.trim() ? f.area.split(',').map(Number) : undefined
  if (area && (area.length !== 4 || area.some(Number.isNaN))) return void (formError.value = 'The area is four numbers: south, west, north, east.')
  const id = editing.value?.id
  const body = { name: f.name, url: f.url, area, enabled: f.enabled }
  const ok = await attempt(async () => {
    const s = id ? await api.updateWorkZoneSource(id, body) : await api.createWorkZoneSource(current.value, body)
    editing.value = s // saved, so that another try does not make a second one
    if (s.enabled) await api.readWorkZoneSource(s.id)
  }, 'Feed saved', formError)
  if (ok) editing.value = null
}
const read = (s: WorkZoneSource) => attempt(() => api.readWorkZoneSource(s.id), `Read ${s.name}`)
const toggle = (s: WorkZoneSource) => attempt(() => api.updateWorkZoneSource(s.id, { name: s.name, url: s.url!, area: s.area, enabled: !s.enabled }), s.enabled ? `Paused ${s.name}` : `Resumed ${s.name}`)
async function remove(s: WorkZoneSource) {
  if (await confirm(`Delete the feed ${s.name}?`, { text: 'Its work zones leave the map.' })) await attempt(() => api.deleteWorkZoneSource(s.id), `Deleted ${s.name}`)
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <h2>Feeds you read</h2>
  <p class="hint">Work zones that other agencies publish as WZDx version 4 are read every five minutes and shown on the map. They cannot be changed here.</p>
  <table class="card">
    <thead><tr><th>Feed</th><th>Work zones</th><th class="opt">Last read</th><th></th></tr></thead>
    <tbody>
      <tr v-for="s in sources" :key="s.id">
        <td>
          {{ s.name }} <span v-if="!s.enabled" class="pill paused">paused</span>
          <div class="hint">{{ [s.publisher, s.version && `WZDx ${s.version}`, s.workspaceId !== current ? `of ${nameOf(s.workspaceId) || 'a workspace above'}` : ''].filter(Boolean).join(' · ') }}</div>
          <div v-if="s.problem" class="error">Not read since {{ when(s.readAt) || 'it was added' }}: {{ s.problem }}</div>
        </td>
        <td>{{ s.zones.toLocaleString() }}<div v-if="s.skipped" class="hint">{{ s.skipped }} could not be read</div></td>
        <td class="opt">{{ when(s.readAt) || 'never' }}</td>
        <td class="actions">
          <template v-if="hasRole(s.workspaceId, 'admin') && s.url">
            <button v-if="s.enabled" class="small" :disabled="busy" @click="read(s)">Read now</button>
            <button class="small" @click="edit(s)">Edit</button>
            <button class="small" @click="toggle(s)">{{ s.enabled ? 'Pause' : 'Resume' }}</button>
            <button class="danger small" @click="remove(s)">Delete</button>
          </template>
        </td>
      </tr>
      <tr v-if="!sources.length"><td colspan="4" class="empty">{{ loaded ? 'No feeds yet.' : 'Loading…' }}</td></tr>
    </tbody>
  </table>
  <p v-if="isAdmin"><button type="button" @click="edit()">Add a feed</button></p>

  <h2>Your feed for others</h2>
  <section class="card incident-part">
    <template v-if="out">
      <p>Navigation companies, neighbours and travel information sites can read the work zones that are marked for the feed, as WZDx 4.2 from <strong>{{ out.publisher }}</strong>.</p>
      <p v-if="address" class="work-address"><code>{{ address }}</code> <button type="button" class="small" @click="copyText(address)">Copy</button></p>
      <p v-else-if="loaded" class="hint">Editors of this workspace can see its address.</p>
      <p class="hint">Whoever has the address can read it without signing in. {{ out.readAt ? `Last read ${when(out.readAt)}.` : 'Nobody has read it yet.' }} {{ out.publicDomain ? 'It is dedicated to the public domain (CC0).' : 'It names no licence.' }}</p>
      <p v-if="isAdmin" class="work-do">
        <button type="button" class="secondary small" @click="startPublish">Change</button>
        <button type="button" class="secondary small" :disabled="busy" @click="renew">New address</button>
        <button type="button" class="danger small" :disabled="busy" @click="stop">Stop publishing</button>
      </p>
    </template>
    <template v-else>
      <p>This workspace does not publish its work zones. A feed gives them to navigation companies and other agencies in the form they expect, WZDx 4.2.</p>
      <p v-if="isAdmin"><button type="button" @click="startPublish">Publish a feed</button></p>
      <p v-else class="hint">An admin of the workspace can.</p>
    </template>
  </section>

  <Modal v-if="publishing" title="Your feed for others" v-model:error="formError" @close="publishing = false">
    <form class="ask" @submit.prevent="publish">
      <p>Only work zones marked for the feed are in it, with where, when, lanes and whether workers are there. Devices, labels and staff names never are.</p>
      <label>Publisher <input v-model="pub.publisher" required maxlength="200" placeholder="Name of your agency" /></label>
      <label>Contact <input v-model="pub.contactName" maxlength="200" placeholder="Optional: a desk or a role" /></label>
      <label>Email for questions <input v-model="pub.contactEmail" type="email" placeholder="Optional" /></label>
      <p class="hint">What you write here is public.</p>
      <label class="check"><input v-model="pub.publicDomain" type="checkbox" /> <span>Dedicate it to the public domain (CC0). Many readers, the US DOT registry among them, expect this. It cannot be taken back for data that was read already.</span></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="publishing = false">Cancel</button><button type="submit" :disabled="busy">{{ out ? 'Save' : 'Publish' }}</button></div>
    </form>
  </Modal>
  <Modal v-if="editing" :title="editing.id ? 'Change the feed' : 'Add a feed'" v-model:error="formError" @close="editing = null">
    <form class="ask" @submit.prevent="save">
      <label>Name <input v-model="form.name" required maxlength="200" placeholder="State road agency" /></label>
      <label>Address <input v-model="form.url" type="text" required maxlength="2000" placeholder="https://…" /><span class="hint">If it needs a key, keep that under Integrations as a secret, and write <code>${secret:NAME}</code> in its place.</span></label>
      <label>Only this area <input v-model="form.area" placeholder="everything" /><span class="hint">South, west, north, east in degrees. <button type="button" class="link" @click="around">Around our devices</button></span></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="editing = null">Cancel</button><button type="submit" :disabled="busy">{{ busy ? 'Reading it…' : 'Save and read it' }}</button></div>
    </form>
  </Modal>
</template>
