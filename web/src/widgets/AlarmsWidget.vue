<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { byUrgency } from '../alarm'
import AlarmDoubt from '../components/AlarmDoubt.vue'
import { ago } from './format'
import { timeCells, timeHead, type Csv } from './csv'
import { useReader } from '../reader'

const reader = useReader()
const props = defineProps<{ workspace: string; timezone: string; tick: number }>()
const all = ref<Awaited<ReturnType<typeof reader.openAlarms>>>([])
const alarms = computed(() => byUrgency(all.value.filter((a) => !a.shelved)))
const shelved = computed(() => all.value.length - alarms.value.length)
const error = ref('')
async function load() {
  try {
    all.value = await reader.openAlarms(props.workspace)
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
          <td>{{ a.ruleName }}<AlarmDoubt :alarm="a" /></td>
          <td>{{ a.resourceName }}<div v-if="a.workspaceId && a.workspaceId !== workspace" class="hint">{{ a.workspaceName }}</div></td>
          <td class="hint">{{ ago(a.raisedAt) }}{{ a.ackedAt ? ' · acked' : '' }}</td>
        </tr>
        <tr v-if="!alarms.length"><td class="empty">No open alarms.</td></tr>
        <tr v-if="shelved"><td colspan="4" class="hint">{{ shelved === 1 ? '1 more is' : `${shelved} more are` }} shelved.</td></tr>
      </tbody>
    </table>
  </div>
</template>
