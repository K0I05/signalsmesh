<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, formatLabels, parseLabels, type Grant, type Workspace } from '../api'

const workspaces = ref<Workspace[]>([])
const allWorkspaces = ref<Workspace[]>([])
const owner = ref('')
const given = ref<Grant[]>([])
const received = ref<Grant[]>([])
const error = ref('')

const PERMS = ['view', 'read_data', 'write_attributes', 'command'] as const
const form = ref({
  labels: '',
  granteeKind: 'workspace' as Grant['granteeKind'],
  granteeId: '',
  permissions: ['read_data'] as string[],
  streams: '',
  dataFrom: '',
  expiresAt: '',
})

const adminOf = computed(() => workspaces.value.filter((w) => ['owner', 'admin'].includes(w.role ?? '')))
const wsName = (id?: string) => allWorkspaces.value.find((w) => w.id === id)?.name ?? id ?? ''

async function load() {
  error.value = ''
  try {
    workspaces.value = await api.listWorkspaces()
    allWorkspaces.value = workspaces.value
    if (!owner.value && adminOf.value[0]) owner.value = adminOf.value[0].id
    received.value = await api.grantsReceived()
    given.value = owner.value ? await api.grantsGiven(owner.value) : []
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(owner, load)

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
      streams: f.streams ? f.streams.split(',').map((s) => s.trim()).filter(Boolean) : [],
      dataFrom: f.dataFrom ? new Date(f.dataFrom).toISOString() : undefined,
      expiresAt: f.expiresAt ? new Date(f.expiresAt).toISOString() : undefined,
    })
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

const target = (g: Grant) => (g.resourceId ? `device ${g.resourceId.slice(0, 8)}` : `devices with ${formatLabels(g.selector?.labels)}`)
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
      <label v-if="form.granteeKind === 'workspace'">
        Workspace ID
        <input v-model="form.granteeId" required placeholder="workspace ID" />
      </label>
      <label v-else-if="form.granteeKind === 'user'">User ID <input v-model="form.granteeId" required /></label>
      <fieldset>
        <legend>Allow</legend>
        <label v-for="p in PERMS" :key="p" class="check"><input v-model="form.permissions" type="checkbox" :value="p" /> {{ p }}</label>
      </fieldset>
      <label>Only streams <input v-model="form.streams" placeholder="all, or temperature, humidity" /></label>
      <label>Data from <input v-model="form.dataFrom" type="date" /></label>
      <label>Ends <input v-model="form.expiresAt" type="date" /></label>
      <button type="submit">Share</button>
    </form>

    <h2>Shared by {{ wsName(owner) }}</h2>
    <table class="card">
      <thead><tr><th>What</th><th>With</th><th>Allows</th><th>Streams</th><th>Window</th><th></th></tr></thead>
      <tbody>
        <tr v-for="g in given" :key="g.id" :class="{ revoked: g.revokedAt }">
          <td>{{ target(g) }}</td>
          <td>{{ grantee(g) }}</td>
          <td>{{ g.permissions.join(', ') }}</td>
          <td>{{ g.streams?.length ? g.streams.join(', ') : 'all' }}</td>
          <td>{{ day(g.dataFrom) || 'all history' }} to {{ day(g.expiresAt) || 'no end' }}</td>
          <td>
            <span v-if="g.revokedAt">revoked</span>
            <button v-else class="danger small" @click="revoke(g)">Revoke</button>
          </td>
        </tr>
        <tr v-if="!given.length"><td colspan="6" class="empty">Nothing shared yet.</td></tr>
      </tbody>
    </table>
  </template>

  <h2>Shared with you</h2>
  <table class="card">
    <thead><tr><th>From</th><th>What</th><th>Allows</th><th>Streams</th><th>Ends</th></tr></thead>
    <tbody>
      <tr v-for="g in received" :key="g.id">
        <td>{{ wsName(g.ownerWorkspace) || 'another workspace' }}</td>
        <td>{{ target(g) }}</td>
        <td>{{ g.permissions.join(', ') }}</td>
        <td>{{ g.streams?.length ? g.streams.join(', ') : 'all' }}</td>
        <td>{{ day(g.expiresAt) || 'no end' }}</td>
      </tr>
      <tr v-if="!received.length"><td colspan="5" class="empty">Nothing is shared with you.</td></tr>
    </tbody>
  </table>
</template>
