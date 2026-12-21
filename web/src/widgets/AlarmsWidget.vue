<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, type Alarm } from '../api'
import { ago } from './format'

const props = defineProps<{ workspace: string; tick: number }>()
const alarms = ref<Alarm[]>([])
const error = ref('')
async function load() {
  try {
    alarms.value = await api.alarms(props.workspace, true)
    error.value = ''
  } catch {
    error.value = 'Alarms of this workspace are not visible to you.'
  }
}
watch(() => [props.workspace, props.tick], load, { immediate: true })
</script>

<template>
  <div class="w-table">
    <p v-if="error" class="muted">{{ error }}</p>
    <table v-else>
      <tbody>
        <tr v-for="a in alarms" :key="a.id">
          <td><span class="pill" :class="'sev-' + a.severity">{{ a.severity }}</span></td>
          <td>{{ a.ruleName }}</td>
          <td>{{ a.resourceName }}</td>
          <td class="hint">{{ ago(a.raisedAt) }}{{ a.ackedAt ? ' · acked' : '' }}</td>
        </tr>
        <tr v-if="!alarms.length"><td class="empty">No open alarms.</td></tr>
      </tbody>
    </table>
  </div>
</template>
