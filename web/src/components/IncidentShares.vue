<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type IncidentDetail, type IncidentPartner, type IncidentShare } from '../api'
import { when } from '../composables'
import { confirm, say } from '../dialogs'
import { fromInput } from '../incident'
import { hasRole, workspaces } from '../workspace'
import Modal from './Modal.vue'
import WorkspacePicker from './WorkspacePicker.vue'

// With whom an incident is shared. The owner says how much they see and until
// when, and can end it at any time.
const props = defineProps<{ incident: IncidentDetail; now: number }>()
const emit = defineEmits<{ changed: [] }>()

const isAdmin = computed(() => hasRole(props.incident.workspaceId, 'admin'))
const lapsed = (s: IncidentShare) => !!s.expiresAt && Date.parse(s.expiresAt) <= props.now
const active = computed(() => (props.incident.shares ?? []).filter((s) => !s.endedAt && !lapsed(s)))
const past = computed(() => (props.incident.shares ?? []).filter((s) => s.endedAt || lapsed(s)))
const allows = (s: IncidentShare) =>
  ['Sees what happened, the times and notes meant for them', s.response && 'what was sent to devices'].filter(Boolean).join(', and ') + (s.notes ? '. May write notes.' : '.')

const adding = ref(false)
const partners = ref<IncidentPartner[]>([])
const other = ref(false) // an admin picks one that is no partner yet
const error = ref('')
const busy = ref(false)
const blank = () => ({ workspaceId: '', response: false, notes: true, end: '', partner: false })
const form = ref(blank())
async function start(s?: IncidentShare) {
  form.value = s ? { workspaceId: s.workspaceId, response: s.response, notes: s.notes, end: '', partner: false } : blank()
  adding.value = true
  try {
    partners.value = await api.incidentPartners(props.incident.workspaceId)
    other.value = isAdmin.value && !partners.value.length
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function share() {
  error.value = ''
  busy.value = true
  const f = form.value
  try {
    await api.shareIncident(props.incident.id, { workspaceId: f.workspaceId, response: f.response, notes: f.notes, expiresAt: f.end ? fromInput(f.end) : undefined, partner: other.value && f.partner })
    adding.value = false
    say('Shared')
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function end(s: IncidentShare) {
  if (!(await confirm(`Stop sharing with ${s.workspaceName}?`, { text: 'They stop seeing this incident at once. Notes they wrote stay in your log.', action: 'Stop sharing' }))) return
  try {
    await api.endIncidentShare(props.incident.id, s.id)
    say('No longer shared')
  } catch (e) {
    say((e as Error).message)
  }
  emit('changed')
}
</script>

<template>
  <section class="card incident-part">
    <div class="incident-head">
      <h2>Shared with</h2>
      <button v-if="incident.canEdit" type="button" class="secondary small" @click="start()">Share</button>
    </div>
    <ul class="incident-shares">
      <li v-for="s in active" :key="s.id">
        <div>
          <strong>{{ s.workspaceName }}</strong>
          <div class="hint">{{ allows(s) }}</div>
          <div class="hint" :title="`${when(s.createdAt)}, by ${s.createdBy}`">{{ s.expiresAt ? `Until ${when(s.expiresAt)}` : 'Until you end it' }}</div>
        </div>
        <button v-if="incident.canEdit" type="button" class="link" @click="end(s)">Stop</button>
      </li>
    </ul>
    <p v-if="!active.length" class="empty">Nobody outside this workspace sees it.</p>
    <details v-if="past.length">
      <summary>Before ({{ past.length }})</summary>
      <ul class="incident-shares"><li v-for="s in past" :key="s.id"><span class="hint">{{ s.workspaceName }}, until {{ when(s.endedAt ?? s.expiresAt) }}{{ s.endedBy ? `, ended by ${s.endedBy}` : '' }}</span></li></ul>
    </details>

    <Modal help="across-agencies#share-an-incident" v-if="adding" title="Share this incident" v-model:error="error" @close="adding = false">
      <form class="ask" @submit.prevent="share">
        <p>They follow it live: what happened, where, how bad it is, lanes and times. Your tasks, calls, plans and staff names stay with you.</p>
        <label v-if="!other">
          With
          <select v-model="form.workspaceId" required>
            <option value="" disabled>{{ partners.length ? 'Choose…' : 'No partners yet' }}</option>
            <option v-for="p in partners" :key="p.workspaceId" :value="p.workspaceId">{{ p.name }}</option>
          </select>
          <span v-if="!isAdmin && !partners.length" class="hint">An admin of this workspace picks partners under Sharing.</span>
        </label>
        <template v-else>
          <div class="ask-field">With <WorkspacePicker v-model="form.workspaceId" :mine="workspaces" :exclude="incident.workspaceId" /></div>
          <label class="check"><input v-model="form.partner" type="checkbox" /> Editors may share other incidents with them too</label>
        </template>
        <button v-if="isAdmin && partners.length" type="button" class="link" @click="((other = !other), (form.workspaceId = ''))">{{ other ? 'Choose a partner instead' : 'Someone who is no partner yet' }}</button>
        <label class="check"><input v-model="form.notes" type="checkbox" /> They may write notes</label>
        <label class="check"><input v-model="form.response" type="checkbox" /> They see what was sent to signs, signals and cameras</label>
        <label>Ends <input v-model="form.end" type="datetime-local" /><span class="hint">Leave it empty to end it by hand.</span></label>
        <div class="modal-foot">
          <button type="button" class="secondary" @click="adding = false">Cancel</button>
          <button type="submit" :disabled="busy || !form.workspaceId">Share</button>
        </div>
      </form>
    </Modal>
  </section>
</template>
