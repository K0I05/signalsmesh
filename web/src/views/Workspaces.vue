<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type Workspace } from '../api'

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
    <thead><tr><th>Name</th><th>Slug</th><th>Parent</th><th>Your role</th><th>Created</th></tr></thead>
    <tbody>
      <tr v-for="w in items" :key="w.id">
        <td>{{ w.name }}</td>
        <td><code>{{ w.slug }}</code></td>
        <td>{{ nameOf(w.parentId) }}</td>
        <td>{{ w.role }}</td>
        <td>{{ new Date(w.createdAt).toLocaleString() }}</td>
      </tr>
      <tr v-if="!items.length"><td colspan="5" class="empty">No workspaces yet.</td></tr>
    </tbody>
  </table>
</template>
