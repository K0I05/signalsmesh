<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, type Incident } from '../api'
import { kindName, lasted, severityClass } from '../incident'

// Open incidents of the dashboard's workspace and what is inside it.
const props = defineProps<{ workspace: string; tick: number }>()
const list = ref<Incident[]>([])
const error = ref('')
const now = ref(Date.now())
async function load() {
  now.value = Date.now()
  try {
    list.value = await api.incidents(props.workspace)
    error.value = ''
  } catch {
    error.value = 'Incidents of this workspace are not visible to you.'
  }
}
watch(() => [props.workspace, props.tick], load, { immediate: true })
</script>

<template>
  <div class="w-table">
    <p v-if="error" class="muted">{{ error }}</p>
    <table v-else>
      <tbody>
        <tr v-for="i in list" :key="i.id">
          <td><RouterLink class="name" :to="`/incidents/${i.id}`">{{ i.title }}</RouterLink><div class="hint">{{ [kindName(i.kind), i.location].filter(Boolean).join(', ') }}</div></td>
          <td><span class="pill" :class="severityClass(i.severity)">{{ i.severity }}</span></td>
          <td class="hint nowrap">{{ lasted(i.startedAt, now) }}</td>
        </tr>
        <tr v-if="!list.length"><td class="empty">No open incidents.</td></tr>
      </tbody>
    </table>
  </div>
</template>
