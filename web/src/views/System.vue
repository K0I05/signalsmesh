<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type SystemDetail } from '../api'
import { confirm, say } from '../dialogs'
import PageHead from '../components/PageHead.vue'
import SystemForm from '../components/SystemForm.vue'
import SystemView from '../components/SystemView.vue'

const route = useRoute()
const router = useRouter()
const y = ref<SystemDetail>()
const error = ref('')
const editing = ref(false)
const viewer = ref<InstanceType<typeof SystemView>>()
async function remove() {
  if (!y.value || !(await confirm(`Delete “${y.value.name}”?`, { text: 'Its devices stay as they are.' }))) return
  try {
    await api.deleteSystem(y.value.id)
    say('System deleted')
    router.push('/systems')
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <PageHead :title="y?.name ?? 'System'">
    <template v-if="y" #actions>
      <RouterLink class="button secondary" :to="{ path: '/', query: { system: y.id } }">On the map</RouterLink>
      <button v-if="y.canEdit" class="secondary" @click="editing = true">Edit</button>
      <button v-if="y.canEdit" class="secondary" @click="remove">Delete</button>
    </template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <SystemView :id="String(route.params.id)" ref="viewer" full @loaded="(d) => (y = d)" />
  <SystemForm v-if="editing && y" :system="y" @close="editing = false" @saved="((editing = false), viewer?.load())" />
</template>
