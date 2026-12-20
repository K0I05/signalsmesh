<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, type Workspace } from '../api'

// Picks a workspace from the ones the user belongs to, or finds another by
// its slug (workspaces the user is not in are only found by exact slug).
const props = defineProps<{ mine: Workspace[]; exclude?: string }>()
const model = defineModel<string>({ required: true })

const mode = ref<'mine' | 'slug'>('mine')
const slug = ref('')
const found = ref<{ id: string; name: string } | null>(null)
const error = ref('')

watch(mode, () => {
  model.value = ''
  found.value = null
  error.value = ''
})

async function find() {
  error.value = ''
  found.value = null
  model.value = ''
  try {
    const w = await api.lookupWorkspace(slug.value.trim())
    if (w.id === props.exclude) throw new Error('That is the workspace you are sharing from.')
    found.value = w
    model.value = w.id
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <div class="picker">
    <select v-model="mode" aria-label="How to choose the workspace">
      <option value="mine">One of my workspaces</option>
      <option value="slug">Another workspace, by its slug</option>
    </select>
    <select v-if="mode === 'mine'" v-model="model" required aria-label="Workspace">
      <option value="" disabled>Choose…</option>
      <option v-for="w in props.mine.filter((w) => w.id !== props.exclude)" :key="w.id" :value="w.id">{{ w.name }}</option>
    </select>
    <template v-else>
      <input v-model="slug" placeholder="acme-ops" aria-label="Workspace slug" @keydown.enter.prevent="find" />
      <button type="button" class="small" :disabled="!slug.trim()" @click="find">Find</button>
      <span v-if="found" class="pill shared">{{ found.name }}</span>
    </template>
    <span v-if="error" class="error">{{ error }}</span>
  </div>
</template>
