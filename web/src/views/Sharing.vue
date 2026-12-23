<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, formatLabels, parseLabels, type Grant, type Workspace } from '../api'
import WorkspacePicker from '../components/WorkspacePicker.vue'

const workspaces = ref<Workspace[]>([])
const allWorkspaces = ref<Workspace[]>([])
const owner = ref('')
const given = ref<Grant[]>([])
const received = ref<Grant[]>([])
const error = ref('')
const dashboards = ref<Record<string, string>>({}) // names of dashboards that are shared

const PERMS = ['view', 'read_data', 'write_attributes', 'command']
const perms = computed(() => (form.value.granteeKind === 'public' ? PERMS.slice(0, 2) : PERMS))
const form = ref({
  labels: '',
  granteeKind: 'workspace' as Grant['granteeKind'],
  granteeId: '',
  permissions: ['read_data'] as string[],
  streams: '',
  dataFrom: '',
  expiresAt: '',
  reshare: false,
})

// Passing on a share this user's workspace received.
const passing = ref<Grant | null>(null)
const pass = ref({ granteeId: '', permissions: [] as string[], streams: '', expiresAt: '' })
function startPass(g: Grant) {
  passing.value = g
  pass.value = { granteeId: '', permissions: g.permissions.filter((p) => p !== 'manage'), streams: (g.streams ?? []).join(', '), expiresAt: '' }
}
const canPass = (g: Grant) =>
  g.reshare && g.granteeKind === 'workspace' && workspaces.value.some((w) => w.id === g.granteeId && ['owner', 'admin'].includes(w.role ?? ''))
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
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
const splitList = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean)

const adminOf = computed(() => workspaces.value.filter((w) => ['owner', 'admin'].includes(w.role ?? '')))
const wsName = (id?: string) => allWorkspaces.value.find((w) => w.id === id)?.name ?? id ?? ''

async function load() {
  error.value = ''
  try {
    workspaces.value = await api.listWorkspaces()
    allWorkspaces.value = workspaces.value
    if (!owner.value && adminOf.value[0]) owner.value = adminOf.value[0].id
    received.value = await api.grantsReceived()
    dashboards.value = Object.fromEntries((await api.dashboards()).map((d) => [d.id, `dashboard ${d.name}`]))
    given.value = owner.value ? await api.grantsGiven(owner.value) : []
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(owner, load)
watch(
  () => form.value.granteeKind,
  () => (form.value.permissions = form.value.permissions.filter((p) => perms.value.includes(p))),
)

const linkOf = (g: Grant) => `${location.origin}/shared/${g.linkToken}`
const live = (g: Grant) => !g.revokedAt && (!g.expiresAt || new Date(g.expiresAt) > new Date())
const copied = ref('')
async function copyLink(g: Grant) {
  try {
    await navigator.clipboard.writeText(linkOf(g))
    copied.value = g.id
  } catch {
    window.prompt('Copy this link', linkOf(g)) // the clipboard needs HTTPS
  }
}

async function share() {
  error.value = ''
  const f = form.value
  try {
    await api.createGrant({
      ownerWorkspace: owner.value,
      selector: { kind: 'device', labels: parseLabels(f.labels) },
      granteeKind: f.granteeKind,
      granteeId: f.granteeKind === 'public' ? undefined : f.granteeId,
      permissions: f.permissions,
      streams: splitList(f.streams),
      dataFrom: f.dataFrom ? new Date(f.dataFrom).toISOString() : undefined,
      expiresAt: f.expiresAt ? new Date(f.expiresAt).toISOString() : undefined,
      reshare: f.reshare,
    })
    f.granteeId = ''
    f.reshare = false
    f.labels = f.streams = f.dataFrom = f.expiresAt = ''
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function revoke(g: Grant) {
  if (!window.confirm('Revoke this share? Access ends immediately.')) return
  try {
    await api.revokeGrant(g.id)
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

const target = (g: Grant) => (g.resourceId ? (dashboards.value[g.resourceId] ?? `device ${g.resourceId.slice(0, 8)}`) : `devices with ${formatLabels(g.selector?.labels)}`)
const grantee = (g: Grant) => (g.granteeKind === 'public' ? 'anyone with the link' : g.granteeKind === 'workspace' ? wsName(g.granteeId) : `${g.granteeKind} ${g.granteeId}`)
const day = (s?: string) => (s ? new Date(s).toLocaleDateString() : '')

onMounted(load)
</script>

<template>
  <h1>Sharing</h1>
  <p>
    Share devices with another workspace without copying anything. A share covers every device whose labels
    match, including devices added later, and can be limited to some streams, a data window and an end date.
  </p>
  <p v-if="error" class="error">{{ error }}</p>

  <template v-if="adminOf.length">
    <label class="inline">
      Sharing from
      <select v-model="owner">
        <option v-for="w in adminOf" :key="w.id" :value="w.id">{{ w.name }}</option>
      </select>
    </label>

    <form class="card form" @submit.prevent="share">
      <label class="wide">Devices with labels <input v-model="form.labels" required placeholder="site=hangar-7" /></label>
      <label>
        Share with
        <select v-model="form.granteeKind">
          <option value="workspace">Workspace</option>
          <option value="user">User (ID)</option>
          <option value="public">Public link</option>
        </select>
      </label>
      <label v-if="form.granteeKind === 'workspace'" class="wide">
        Workspace
        <WorkspacePicker v-model="form.granteeId" :mine="allWorkspaces" :exclude="owner" />
      </label>
      <label v-else-if="form.granteeKind === 'user'">User ID <input v-model="form.granteeId" required /></label>
      <fieldset>
        <legend>Allow</legend>
        <label v-for="p in perms" :key="p" class="check"><input v-model="form.permissions" type="checkbox" :value="p" /> {{ p }}</label>
      </fieldset>
      <label>Only streams <input v-model="form.streams" placeholder="all, or temperature, humidity" /></label>
      <label>Data from <input v-model="form.dataFrom" type="date" /></label>
      <label>Ends <input v-model="form.expiresAt" type="date" /></label>
      <label v-if="form.granteeKind === 'workspace'" class="check">
        <input v-model="form.reshare" type="checkbox" /> They may pass it on (narrower only)
      </label>
      <p v-if="form.granteeKind === 'public'" class="hint wide">
        Anyone who has the link can see these devices without signing in, until the end date or until you revoke it. To
        share a whole dashboard this way, open it and choose Share.
      </p>
      <button type="submit" :disabled="form.granteeKind !== 'public' && !form.granteeId">Share</button>
    </form>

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
          <td>{{ g.permissions.join(', ') }}<span v-if="g.reshare" class="pill">may pass on</span></td>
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

  <h2>Shared with you</h2>
  <table class="card">
    <thead><tr><th>From</th><th>What</th><th>Allows</th><th>Streams</th><th>Ends</th><th></th></tr></thead>
    <tbody>
      <tr v-for="g in received" :key="g.id">
        <td>{{ wsName(g.ownerWorkspace) || 'another workspace' }}</td>
        <td>{{ target(g) }}</td>
        <td>{{ g.permissions.join(', ') }}</td>
        <td>{{ g.streams?.length ? g.streams.join(', ') : 'all' }}</td>
        <td>{{ day(g.expiresAt) || 'no end' }}</td>
        <td><button v-if="canPass(g)" class="small" @click="startPass(g)">Pass on</button></td>
      </tr>
      <tr v-if="!received.length"><td colspan="6" class="empty">Nothing is shared with you.</td></tr>
    </tbody>
  </table>

  <form v-if="passing" class="card form detail" @submit.prevent="passOn">
    <h2 class="wide">Pass on {{ target(passing) }}</h2>
    <p class="hint wide">
      The new share can only be narrower than the one you received: the same or fewer permissions and streams, and an end
      date no later than {{ day(passing.expiresAt) || 'yours' }}. If {{ wsName(passing.ownerWorkspace) || 'the owner' }} revokes
      your share, this one ends too.
    </p>
    <label class="wide">Workspace <WorkspacePicker v-model="pass.granteeId" :mine="allWorkspaces" :exclude="passing.granteeId" /></label>
    <fieldset>
      <legend>Allow</legend>
      <label v-for="p in passing.permissions.filter((p) => p !== 'manage')" :key="p" class="check">
        <input v-model="pass.permissions" type="checkbox" :value="p" /> {{ p }}
      </label>
    </fieldset>
    <label>Only streams <input v-model="pass.streams" :placeholder="passing.streams?.length ? passing.streams.join(', ') : 'all'" /></label>
    <label>Ends <input v-model="pass.expiresAt" type="date" /></label>
    <button type="submit" :disabled="!pass.granteeId || !pass.permissions.length">Pass on</button>
    <button type="button" class="link" @click="passing = null">Cancel</button>
  </form>
</template>
