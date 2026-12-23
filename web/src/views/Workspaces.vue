<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type PlanItem, type Workspace } from '../api'
import MembersPanel from '../components/MembersPanel.vue'

const items = ref<Workspace[]>([])
const name = ref('')
const slug = ref('')
const parentId = ref('')
const error = ref('')
const busy = ref(false)

const autoSlug = computed(() =>
  name.value.toLowerCase().trim().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 64),
)
const nameOf = (id?: string) => items.value.find((w) => w.id === id)?.name ?? ''

async function load() {
  try {
    items.value = await api.listWorkspaces()
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function create() {
  error.value = ''
  busy.value = true
  try {
    await api.createWorkspace({
      name: name.value,
      slug: slug.value || autoSlug.value,
      parentId: parentId.value || undefined,
    })
    name.value = slug.value = parentId.value = ''
    await load()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}

// Templates: export a workspace as YAML, apply YAML to another workspace.
async function download(w: Workspace) {
  error.value = ''
  try {
    const text = await api.exportWorkspace(w.id)
    const a = document.createElement('a')
    a.href = URL.createObjectURL(new Blob([text], { type: 'application/yaml' }))
    a.download = `${w.slug}.yaml`
    a.click()
    URL.revokeObjectURL(a.href)
  } catch (e) {
    error.value = (e as Error).message
  }
}
const target = ref<Workspace | null>(null)
const yaml = ref('')
const plan = ref<PlanItem[] | null>(null)
const applied = ref(false)
function startApply(w: Workspace) {
  target.value = w
  yaml.value = ''
  plan.value = null
  applied.value = false
}
async function readFile(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (f) {
    yaml.value = await f.text()
    plan.value = null
  }
}
async function apply(dryRun: boolean) {
  error.value = ''
  try {
    const out = await api.applyBundle(target.value!.id, yaml.value, dryRun)
    plan.value = out.plan
    applied.value = !dryRun
  } catch (e) {
    error.value = (e as Error).message
  }
}
// ---- members and deletion ----
const people = ref<Workspace | null>(null)
const doomed = ref<Workspace | null>(null)
const confirmSlug = ref('')
async function remove() {
  const w = doomed.value!
  error.value = ''
  try {
    await api.deleteWorkspace(w.id, confirmSlug.value)
    doomed.value = null
    if (people.value?.id === w.id) people.value = null
    if (target.value?.id === w.id) target.value = null
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function left() {
  people.value = null
  await load()
}
const canEdit = (w: Workspace) => ['owner', 'admin', 'editor'].includes(w.role ?? '')

onMounted(load)
</script>

<template>
  <h1>Workspaces</h1>
  <p>Each workspace owns its devices and dashboards. Nest workspaces for installers, clients and sites.</p>

  <form class="card form" @submit.prevent="create">
    <label>Name <input v-model="name" required maxlength="200" placeholder="Acme Facilities" /></label>
    <label>Slug <input v-model="slug" :placeholder="autoSlug || 'acme-facilities'" /></label>
    <label>
      Parent
      <select v-model="parentId">
        <option value="">None (top level)</option>
        <option v-for="w in items" :key="w.id" :value="w.id">{{ w.name }}</option>
      </select>
    </label>
    <button type="submit" :disabled="busy || !name">Create workspace</button>
    <p v-if="error" class="error">{{ error }}</p>
  </form>

  <table class="card">
    <thead><tr><th>Name</th><th>Slug</th><th>Parent</th><th>Your role</th><th>Created</th><th></th></tr></thead>
    <tbody>
      <tr v-for="w in items" :key="w.id">
        <td>{{ w.name }}</td>
        <td><code>{{ w.slug }}</code></td>
        <td>{{ nameOf(w.parentId) }}</td>
        <td>{{ w.role }}</td>
        <td>{{ new Date(w.createdAt).toLocaleString() }}</td>
        <td class="actions">
          <button class="small" @click="people = w">Members</button>
          <button class="small" @click="download(w)">Export YAML</button>
          <button v-if="canEdit(w)" class="small" @click="startApply(w)">Apply YAML</button>
          <button v-if="w.role === 'owner'" class="danger small" @click="doomed = w; confirmSlug = ''">Delete</button>
        </td>
      </tr>
      <tr v-if="!items.length"><td colspan="6" class="empty">No workspaces yet.</td></tr>
    </tbody>
  </table>

  <form v-if="doomed" class="card detail form" @submit.prevent="remove">
    <h2 class="wide">Delete {{ doomed.name }}</h2>
    <p class="hint wide">
      This deletes every device, dashboard, flow and alarm rule in it, with all stored data, and ends its shares. It cannot be
      undone. Workspaces inside it have to be deleted first.
    </p>
    <label>Type <code>{{ doomed.slug }}</code> to confirm <input v-model="confirmSlug" autocomplete="off" /></label>
    <button type="submit" class="danger" :disabled="confirmSlug !== doomed.slug">Delete workspace</button>
    <button type="button" class="link" @click="doomed = null">Cancel</button>
    <p v-if="error" class="error">{{ error }}</p>
  </form>

  <MembersPanel v-if="people" :key="people.id" :workspace="people" @close="people = null" @left="left" />

  <div v-if="target" class="card detail form">
    <h2 class="wide">Apply a template to {{ target.name }}</h2>
    <p class="hint wide">
      Device types, flows, alarm rules and dashboards are created or updated by name; nothing else is removed. Devices
      are referenced as <code>@name</code> and must exist in this workspace.
    </p>
    <label class="wide">File <input type="file" accept=".yaml,.yml,.json" @change="readFile" /></label>
    <label class="wide">Or paste <textarea v-model="yaml" rows="8" @input="plan = null"></textarea></label>
    <button :disabled="!yaml" @click="apply(true)">Preview changes</button>
    <button :disabled="!plan || applied" @click="apply(false)">Apply</button>
    <button class="link" @click="target = null">Close</button>
    <table v-if="plan" class="wide">
      <thead><tr><th>Change</th><th>Kind</th><th>Name</th></tr></thead>
      <tbody>
        <tr v-for="p in plan" :key="p.kind + p.name"><td>{{ applied && p.action !== 'unchanged' ? p.action + 'd' : p.action }}</td><td>{{ p.kind }}</td><td>{{ p.name }}</td></tr>
      </tbody>
    </table>
  </div>
</template>
