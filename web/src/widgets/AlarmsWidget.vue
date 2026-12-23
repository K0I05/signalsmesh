<script setup lang="ts">
import { ref, watch } from 'vue'
import { ago } from './format'
import { timeCells, timeHead, type Csv } from './csv'
import { useReader } from '../reader'

const reader = useReader()
const props = defineProps<{ workspace: string; timezone: string; tick: number }>()
const alarms = ref<Awaited<ReturnType<typeof reader.openAlarms>>>([])
const error = ref('')
async function load() {
  try {
    alarms.value = await reader.openAlarms(props.workspace)
    error.value = ''
  } catch {
    error.value = 'Alarms of this workspace are not visible to you.'
  }
}
watch(() => [props.workspace, props.tick], load, { immediate: true })

defineExpose({
  csv: (): Csv => [
    ['Severity', 'Alarm', 'Device', 'Workspace', 'Acknowledged', ...timeHead(props.timezone)],
    ...alarms.value.map((a) => [a.severity, a.ruleName, a.resourceName, a.workspaceName ?? '', !!a.ackedAt, ...timeCells(a.raisedAt, props.timezone)]),
  ],
})
</script>

<template>
  <div class="w-table">
    <p v-if="error" class="muted">{{ error }}</p>
    <table v-else>
      <tbody>
        <tr v-for="a in alarms" :key="a.id">
          <td><span class="pill" :class="'sev-' + a.severity">{{ a.severity }}</span></td>
          <td>{{ a.ruleName }}</td>
          <td>{{ a.resourceName }}<div v-if="a.workspaceId && a.workspaceId !== workspace" class="hint">{{ a.workspaceName }}</div></td>
          <td class="hint">{{ ago(a.raisedAt) }}{{ a.ackedAt ? ' · acked' : '' }}</td>
        </tr>
        <tr v-if="!alarms.length"><td class="empty">No open alarms.</td></tr>
      </tbody>
    </table>
  </div>
</template>
