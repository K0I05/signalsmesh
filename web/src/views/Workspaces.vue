<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, type PlanItem, type Workspace } from '../api'
import { when } from '../composables'
import { say } from '../dialogs'
import { current, hasRole, loadWorkspaces, pick, tree, workspaces as items } from '../workspace'
import MembersPanel from '../components/MembersPanel.vue'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'

const adding = ref(!!useRoute().query.new)
const name = ref('')
const slug = ref('')
const parentId = ref('')
const error = ref('')
const busy = ref(false)

const autoSlug = computed(() =>
  name.value.toLowerCase().trim().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 64),
)

async function load() {
  try {
    await loadWorkspaces(true)
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function create() {
  error.value = ''
  busy.value = true
  try {
    const made = await api.createWorkspace({
      name: name.value,
      slug: slug.value || autoSlug.value,
      parentId: parentId.value || undefined,
    })
    name.value = slug.value = parentId.value = ''
    adding.value = false
    await load()
    pick(made.id)
    say(`Created ${made.name} and switched to it`)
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
    say(`Deleted ${w.name}`)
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

onMounted(load)
</script>

<template>
  <PageHead title="Workspaces">
    Each workspace owns its devices and dashboards. Nest workspaces for installers, clients and sites.
    <template #actions><button @click="adding = true">New workspace</button></template>
  </PageHead>
  <p v-if="error && !adding && !doomed && !target" class="error">{{ error }}</p>

  <Modal help="sharing#workspaces" v-if="adding" title="New workspace" v-model:error="error" @close="adding = false">
  <form class="form" @submit.prevent="create">
    <label class="full">Name <input v-model="name" required maxlength="200" placeholder="Acme Facilities" autofocus /></label>
    <label class="full">Short name, used in addresses and files <input v-model="slug" :placeholder="autoSlug || 'acme-facilities'" /></label>
    <label class="full">
      Inside
      <select v-model="parentId">
        <option value="">None (top level)</option>
        <option v-for="t in tree" :key="t.ws.id" :value="t.ws.id">{{ '\u00a0\u00a0\u00a0'.repeat(t.depth) }}{{ t.ws.name }}</option>
      </select>
    </label>
    <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit" :disabled="busy || !name">Create workspace</button></div>
  </form>
  </Modal>

  <table class="card">
    <thead><tr><th>Name</th><th>Short name</th><th>Your role</th><th>Created</th><th></th></tr></thead>
    <tbody>
      <tr v-for="{ ws: w, depth } in tree" :key="w.id">
        <td :style="{ paddingLeft: `${12 + depth * 22}px` }"><button class="link name" title="Switch to this workspace" @click="pick(w.id)">{{ w.name }}</button> <span v-if="w.id === current" class="pill shared">current</span></td>
        <td><code>{{ w.slug }}</code></td>
        <td>{{ w.role }}</td>
        <td :title="when(w.createdAt)">{{ new Date(w.createdAt).toLocaleDateString() }}</td>
        <td class="actions">
          <button class="small" @click="people = w">Members</button>
          <button class="small" @click="download(w)">Export YAML</button>
          <button v-if="hasRole(w.id, 'editor')" class="small" @click="startApply(w)">Apply YAML</button>
          <button v-if="w.role === 'owner'" class="danger small" @click="doomed = w; confirmSlug = ''">Delete</button>
        </td>
      </tr>
      <tr v-if="!items.length"><td colspan="5" class="empty">No workspaces yet.</td></tr>
    </tbody>
  </table>

  <Modal v-if="doomed" :title="`Delete ${doomed.name}`" v-model:error="error" @close="doomed = null">
  <form class="form" @submit.prevent="remove">
    <p class="full">
      This deletes every device, dashboard, flow and alarm rule in it, with all stored data, and ends its shares. It cannot be
      undone. Workspaces inside it have to be deleted first.
    </p>
    <label class="full"><span>Type <code>{{ doomed.slug }}</code> to confirm</span> <input v-model="confirmSlug" autocomplete="off" /></label>
    <div class="modal-foot"><button type="button" class="secondary" @click="doomed = null">Cancel</button><button type="submit" class="danger" :disabled="confirmSlug !== doomed.slug">Delete workspace</button></div>
  </form>
  </Modal>

  <MembersPanel v-if="people" :key="people.id" :workspace="people" @close="people = null" @left="left" />

  <Modal v-if="target" :title="`Apply a template to ${target.name}`" wide v-model:error="error" @close="target = null">
  <div class="form">
    <p class="hint wide">
      Device types, flows, alarm rules and dashboards are created or updated by name; nothing else is removed. Devices
      are referenced as <code>@name</code> and must exist in this workspace.
    </p>
    <label class="wide">File <input type="file" accept=".yaml,.yml,.json" @change="readFile" /></label>
    <label class="wide">Or paste <textarea v-model="yaml" rows="8" @input="plan = null"></textarea></label>
    <table v-if="plan" class="wide">
      <thead><tr><th>Change</th><th>Kind</th><th>Name</th></tr></thead>
      <tbody>
        <tr v-for="p in plan" :key="p.kind + p.name"><td>{{ applied && p.action !== 'unchanged' ? p.action + 'd' : p.action }}</td><td>{{ p.kind }}</td><td>{{ p.name }}</td></tr>
      </tbody>
    </table>
  </div>
  <div class="modal-foot">
    <button class="secondary" @click="target = null">Close</button>
    <button class="secondary" :disabled="!yaml" @click="apply(true)">Preview changes</button>
    <button :disabled="!plan || applied" @click="apply(false)">{{ applied ? 'Applied' : 'Apply' }}</button>
  </div>
  </Modal>
</template>
