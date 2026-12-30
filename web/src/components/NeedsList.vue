<script setup lang="ts">
import type { Need } from '../api'
import { when } from '../composables'
import { hasChildren, nameOf } from '../workspace'
import { ago } from '../widgets/format'
import StatusDot from './StatusDot.vue'

// What needs someone, the most urgent first. A system stands for its devices.
defineProps<{ needs: Need[]; count: number; ready: boolean; filtered: boolean; at?: string }>()
const emit = defineEmits<{ pick: [n: Need] }>()

const plural = (n: number, one: string) => `${n.toLocaleString()} ${one}${n === 1 ? '' : 's'}`
function what(n: Need): string {
  const said: string[] = []
  if (n.kind === 'approval') return `Waits for approval${n.label ? `, for ${n.label}` : ''}`
  if (n.kind === 'incident') return n.label ? `Open incident, ${n.label}` : 'Open incident'
  if (n.kind === 'calibration') return 'Overdue or failed'
  if (n.kind === 'quiet') return 'No data for longer than usual'
  if (n.level && n.level !== 'normal' && n.label) said.push(n.label)
  // An alarm that says the same as the state is not said twice.
  if (n.alarms && !(n.alarms === 1 && said.includes(n.alarm ?? ''))) said.push(n.alarms === 1 && n.alarm ? n.alarm : plural(n.alarms, 'alarm') + (n.alarm ? `, the worst: ${n.alarm}` : ''))
  if (n.kind === 'system' && n.silent) said.push(`${plural(n.silent, 'device')} quiet`)
  else if (n.silent) said.push('No data for longer than usual')
  if (n.acked) said.push('acknowledged')
  return said.join(' · ')
}
</script>

<template>
  <ul class="needs">
    <li v-for="n in needs" :key="n.kind + (n.id ?? n.workspaceId)">
      <button type="button" :class="{ acked: n.acked }" @click="emit('pick', n)">
        <StatusDot :status="n.status" />
        <span class="grow-name">
          <strong>{{ n.kind === 'quiet' ? plural(n.count ?? 0, 'quiet device') : n.kind === 'calibration' ? plural(n.count ?? 0, 'calibration') : n.name }}</strong>
          <span>{{ what(n) }}</span>
          <small v-if="hasChildren || n.count">{{ nameOf(n.workspaceId) || 'shared with you' }}</small>
        </span>
        <small v-if="n.since" class="nowrap" :title="when(n.since)">{{ ago(n.since, at) }}</small>
      </button>
    </li>
    <li v-if="count > needs.length" class="empty pad">and {{ (count - needs.length).toLocaleString() }} more. Filter to see them.</li>
    <li v-if="!needs.length" class="empty pad">{{ !ready ? 'Loading…' : filtered ? 'Nothing that fits the filter needs anyone.' : at ? 'Nothing needed anyone then.' : 'Nothing needs anyone now.' }}</li>
  </ul>
</template>
