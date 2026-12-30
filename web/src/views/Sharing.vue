<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, formatLabels, parseLabels, type Grant, type IncidentPartner } from '../api'
import { confirm, copyText, say } from '../dialogs'
import { current as owner, hasRole, loadWorkspaces, nameOf, workspaces } from '../workspace'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'
import WorkspacePicker from '../components/WorkspacePicker.vue'

const isAdmin = computed(() => hasRole(owner.value, 'admin'))
const sharing = ref(false)
const given = ref<Grant[]>([])
const received = ref<Grant[]>([])
const error = ref('')
const dashboards = ref<Record<string, string>>({}) // names of dashboards that are shared

const PERMS = ['view', 'read_data', 'write_attributes', 'command']
const PERM: Record<string, string> = { view: 'See them', read_data: 'Read their data', write_attributes: 'Change attributes', command: 'Send commands', manage: 'Manage them' }
const allows = (g: Grant) => g.permissions.map((p) => PERM[p]?.toLowerCase() ?? p).join(', ')
// An asset, such as a stretch of road, or a system takes no commands and has no
// shared attributes. A work zone has no data either.
const perms = computed(() => (form.value.kind === 'work_zone' ? PERMS.slice(0, 1) : form.value.granteeKind === 'public' || form.value.kind !== 'device' ? PERMS.slice(0, 2) : PERMS))
const form = ref({
  kind: 'device' as 'device' | 'asset' | 'system' | 'work_zone',
  labels: '',
  granteeKind: 'workspace' as Grant['granteeKind'],
  granteeId: '',
  granteeEmail: '',
  permissions: ['read_data'] as string[],
  streams: '',
  dataFrom: '',
  expiresAt: '',
  reshare: false,
})

const noStreams = computed(() => form.value.kind === 'system' || form.value.kind === 'work_zone')

// Passing on a share this user's workspace received.
const passing = ref<Grant | null>(null)
const pass = ref({ granteeId: '', permissions: [] as string[], streams: '', expiresAt: '' })
function startPass(g: Grant) {
  passing.value = g
  pass.value = { granteeId: '', permissions: g.permissions.filter((p) => p !== 'manage'), streams: (g.streams ?? []).join(', '), expiresAt: '' }
}
const canPass = (g: Grant) =>
  g.reshare && g.granteeKind === 'workspace' && hasRole(g.granteeId, 'admin')
async function passOn() {
  const g = passing.value
  if (!g) return
  error.value = ''
  try {
    await api.createGrant({
      parentGrantId: g.id,
      resourceId: g.resourceId,
      selector: g.selector,
      granteeKind: 'workspace',
      granteeId: pass.value.granteeId,
      permissions: pass.value.permissions,
      streams: splitList(pass.value.streams),
      dataFrom: g.dataFrom,
      expiresAt: pass.value.expiresAt ? new Date(pass.value.expiresAt).toISOString() : g.expiresAt,
    })
    passing.value = null
    say('Passed on')
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
const splitList = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean)

const wsName = (id?: string) => nameOf(id) || (id ?? '')

async function load() {
  error.value = ''
  try {
    await loadWorkspaces()
    received.value = await api.grantsReceived()
    dashboards.value = Object.fromEntries((await api.dashboards()).map((d) => [d.id, `dashboard ${d.name}`]))
    given.value = isAdmin.value ? await api.grantsGiven(owner.value) : []
    partners.value = hasRole(owner.value, 'editor') ? await api.incidentPartners(owner.value) : []
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(owner, load)
watch(
  () => [form.value.granteeKind, form.value.kind],
  () => (form.value.permissions = form.value.kind === 'work_zone' ? ['view'] : form.value.permissions.filter((p) => perms.value.includes(p))),
)

const linkOf = (g: Grant) => `${location.origin}/shared/${g.linkToken}`
const live = (g: Grant) => !g.revokedAt && (!g.expiresAt || new Date(g.expiresAt) > new Date())
const copied = ref('')
async function copyLink(g: Grant) {
  if (await copyText(linkOf(g))) copied.value = g.id
}

async function share() {
  error.value = ''
  const f = form.value
  try {
    await api.createGrant({
      ownerWorkspace: owner.value,
      selector: { kind: f.kind, labels: parseLabels(f.labels) },
      granteeKind: f.granteeKind,
      granteeId: f.granteeKind === 'workspace' ? f.granteeId : undefined,
      granteeEmail: f.granteeKind === 'user' ? f.granteeEmail : undefined,
      permissions: f.permissions,
      streams: noStreams.value ? [] : splitList(f.streams),
      dataFrom: f.dataFrom && f.kind !== 'work_zone' ? new Date(f.dataFrom).toISOString() : undefined,
      expiresAt: f.expiresAt ? new Date(f.expiresAt).toISOString() : undefined,
      reshare: f.reshare,
    })
    f.granteeId = f.granteeEmail = ''
    f.reshare = false
    f.labels = f.streams = f.dataFrom = f.expiresAt = ''
    sharing.value = false
    say('Shared')
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function revoke(g: Grant) {
  if (!(await confirm('Revoke this share?', { text: 'Access ends immediately.', action: 'Revoke' }))) return
  try {
    await api.revokeGrant(g.id)
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

// Workspaces that editors may share incidents with.
const partners = ref<IncidentPartner[]>([])
const adding = ref(false)
const partner = ref('')
async function change(fn: () => Promise<unknown>, done: string) {
  error.value = ''
  try {
    await fn()
    adding.value = false
    say(done)
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function removePartner(p: IncidentPartner) {
  if (await confirm(`Remove ${p.name}?`, { text: 'Editors cannot share new incidents with them. Those shared now stay shared until someone ends that on the incident.', action: 'Remove' }))
    await change(() => api.removeIncidentPartner(owner.value, p.workspaceId), 'Removed')
}

const target = (g: Grant) => (g.resourceId ? (dashboards.value[g.resourceId] ?? `device ${g.resourceId.slice(0, 8)}`) : `${g.selector?.kind ? g.selector.kind.replace('_', ' ') + 's' : 'everything'} with ${formatLabels(g.selector?.labels)}`)
const grantee = (g: Grant) => (g.granteeKind === 'public' ? 'anyone with the link' : g.granteeKind === 'workspace' ? wsName(g.granteeId) : (g.granteeEmail ?? `${g.granteeKind} ${g.granteeId}`))
const day = (s?: string) => (s ? new Date(s).toLocaleDateString() : '')

onMounted(load)
</script>

<template>
  <PageHead title="Sharing" scoped>
    Share devices, assets, systems or work zones with another workspace without copying anything. A share covers all whose labels
    match, including those added later, and can be limited to some streams, a data window and an end date. A camera's
    pictures are its stream <code>image</code>, so they are shared too unless you list other streams. A share of only some
    streams leaves out the attributes.
    <template v-if="isAdmin" #actions><button @click="sharing = true">Share</button></template>
  </PageHead>
  <p v-if="error && !sharing && !passing && !adding" class="error">{{ error }}</p>

  <template v-if="isAdmin">
    <Modal help="sharing#share-with-another-organization" v-if="sharing" :title="`Share from ${wsName(owner)}`" wide v-model:error="error" @close="sharing = false">
    <form class="form" @submit.prevent="share">
      <label>
        What
        <select v-model="form.kind" :disabled="form.granteeKind === 'public'">
          <option value="device">Devices</option>
          <option value="asset">Assets</option>
          <option value="system">Systems</option>
          <option value="work_zone">Work zones</option>
        </select>
      </label>
      <label class="wide">With labels <input v-model="form.labels" required placeholder="site=hangar-7" /></label>
      <label>
        Share with
        <select v-model="form.granteeKind">
          <option value="workspace">Workspace</option>
          <option value="user">One person</option>
          <option v-if="form.kind === 'device'" value="public">Public link</option>
        </select>
      </label>
      <label v-if="form.granteeKind === 'workspace'" class="wide">
        Workspace
        <WorkspacePicker v-model="form.granteeId" :mine="workspaces" :exclude="owner" />
      </label>
      <label v-else-if="form.granteeKind === 'user'" class="wide">Email of their account <input v-model="form.granteeEmail" type="email" required placeholder="sam@example.com" /></label>
      <fieldset>
        <legend>Allow</legend>
        <label v-for="p in perms" :key="p" class="check"><input v-model="form.permissions" type="checkbox" :value="p" /> {{ PERM[p] ?? p }}</label>
      </fieldset>
      <label v-if="!noStreams">Only streams <input v-model="form.streams" placeholder="all, or temperature, humidity" /></label>
      <label v-if="form.kind !== 'work_zone'">Data from <input v-model="form.dataFrom" type="date" /></label>
      <label>Ends <input v-model="form.expiresAt" type="date" /></label>
      <p v-if="form.kind === 'work_zone'" class="hint wide">They see each work zone on their map and list, live, without its devices and labels.</p>
      <p v-if="form.kind === 'system'" class="hint wide">They see each system on the map with its state. To let them see its equipment too, share those devices as well.</p>
      <label v-if="form.granteeKind === 'workspace'" class="check">
        <input v-model="form.reshare" type="checkbox" /> They may pass it on (narrower only)
      </label>
      <p v-if="form.granteeKind === 'public'" class="hint wide">
        Anyone who has the link can see these devices without signing in, until the end date or until you revoke it. To
        share a whole dashboard this way, open it and choose Share.
      </p>
      <div class="modal-foot"><button type="button" class="secondary" @click="sharing = false">Cancel</button><button type="submit" :disabled="form.granteeKind === 'workspace' && !form.granteeId">Share</button></div>
    </form>
    </Modal>

    <h2>Shared by {{ wsName(owner) }}</h2>
    <table class="card">
      <thead><tr><th>What</th><th>With</th><th>Allows</th><th>Streams</th><th>Window</th><th></th></tr></thead>
      <tbody>
        <tr v-for="g in given" :key="g.id" :class="{ revoked: g.revokedAt }">
          <td>{{ target(g) }}</td>
          <td>
            <a v-if="g.linkToken && live(g)" :href="linkOf(g)" target="_blank" rel="noopener">{{ grantee(g) }}</a>
            <template v-else>{{ grantee(g) }}</template>
            <span v-if="g.parentGrantId" class="hint"><br />passed on by {{ wsName(g.grantedBy) || 'a partner' }}</span>
          </td>
          <td>{{ allows(g) }}<span v-if="g.reshare" class="pill">may pass on</span></td>
          <td>{{ g.streams?.length ? g.streams.join(', ') : 'all' }}</td>
          <td>{{ day(g.dataFrom) || 'all history' }} to {{ day(g.expiresAt) || 'no end' }}</td>
          <td>
            <span v-if="g.revokedAt">revoked</span>
            <span v-else class="actions">
              <button v-if="g.linkToken && live(g)" class="small" @click="copyLink(g)">{{ copied === g.id ? 'Copied' : 'Copy link' }}</button>
              <button class="danger small" @click="revoke(g)">Revoke</button>
            </span>
          </td>
        </tr>
        <tr v-if="!given.length"><td colspan="6" class="empty">Nothing shared yet.</td></tr>
      </tbody>
    </table>
  </template>

  <template v-if="hasRole(owner, 'editor')">
    <h2>Partners for incidents</h2>
    <p class="hint">
      Editors can share an incident with these workspaces, from the incident itself, while it is going on. Each share says how much they see and can be ended at any time.
    </p>
    <table class="card">
      <thead><tr><th>Workspace</th><th>Added</th><th></th></tr></thead>
      <tbody>
        <tr v-for="p in partners" :key="p.workspaceId">
          <td>{{ p.name }}</td>
          <td>{{ day(p.addedAt) }} by {{ p.addedBy }}</td>
          <td class="actions"><button v-if="isAdmin" class="danger small" @click="removePartner(p)">Remove</button></td>
        </tr>
        <tr v-if="!partners.length"><td colspan="3" class="empty">None yet. Admins can share an incident with any workspace.</td></tr>
      </tbody>
    </table>
    <p v-if="isAdmin"><button type="button" class="secondary" @click="((partner = ''), (adding = true))">Add a partner</button></p>
    <Modal v-if="adding" title="Add a partner for incidents" v-model:error="error" @close="adding = false">
      <form class="ask" @submit.prevent="change(() => api.addIncidentPartner(owner, partner), 'Added')">
        <p>Adding a workspace shares nothing by itself. It lets editors of {{ wsName(owner) }} share incidents with it.</p>
        <WorkspacePicker v-model="partner" :mine="workspaces" :exclude="owner" />
        <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit" :disabled="!partner">Add</button></div>
      </form>
    </Modal>
  </template>

  <h2>Shared with you</h2>
  <table class="card">
    <thead><tr><th>From</th><th>What</th><th>Allows</th><th>Streams</th><th>Ends</th><th></th></tr></thead>
    <tbody>
      <tr v-for="g in received" :key="g.id">
        <td>{{ wsName(g.ownerWorkspace) || 'another workspace' }}</td>
        <td>{{ target(g) }}</td>
        <td>{{ allows(g) }}</td>
        <td>{{ g.streams?.length ? g.streams.join(', ') : 'all' }}</td>
        <td>{{ day(g.expiresAt) || 'no end' }}</td>
        <td><button v-if="canPass(g)" class="small" @click="startPass(g)">Pass on</button></td>
      </tr>
      <tr v-if="!received.length"><td colspan="6" class="empty">Nothing is shared with you.</td></tr>
    </tbody>
  </table>

  <Modal v-if="passing" :title="`Pass on ${target(passing)}`" wide v-model:error="error" @close="passing = null">
  <form class="form" @submit.prevent="passOn">
    <p class="hint wide">
      The new share can only be narrower than the one you received: the same or fewer permissions and streams, and an end
      date no later than {{ day(passing.expiresAt) || 'yours' }}. If {{ wsName(passing.ownerWorkspace) || 'the owner' }} revokes
      your share, this one ends too.
    </p>
    <label class="wide">Workspace <WorkspacePicker v-model="pass.granteeId" :mine="workspaces" :exclude="passing.granteeId" /></label>
    <fieldset>
      <legend>Allow</legend>
      <label v-for="p in passing.permissions.filter((p) => p !== 'manage')" :key="p" class="check">
        <input v-model="pass.permissions" type="checkbox" :value="p" /> {{ PERM[p] ?? p }}
      </label>
    </fieldset>
    <label v-if="form.kind !== 'system'">Only streams <input v-model="pass.streams" :placeholder="passing.streams?.length ? passing.streams.join(', ') : 'all'" /></label>
    <label>Ends <input v-model="pass.expiresAt" type="date" /></label>
    <div class="modal-foot"><button type="button" class="secondary" @click="passing = null">Cancel</button><button type="submit" :disabled="!pass.granteeId || !pass.permissions.length">Pass on</button></div>
  </form>
  </Modal>
</template>
