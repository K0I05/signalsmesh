<script setup lang="ts">
import { computed } from 'vue'
import type { Command } from '../api'
import { ago } from '../widgets/format'

// How the last write commands to some streams went.
const props = defineProps<{ commands: Command[]; what: (stream: string, value: unknown) => string | undefined }>()
const sent = computed(() =>
  props.commands
    .flatMap((c) => {
      const p = c.params as { stream?: string; value?: unknown } | undefined
      const what = c.name === 'write' && p?.stream ? props.what(p.stream, p.value) : undefined
      const result = c.result as { error?: string } | undefined
      return what ? [{ id: c.id, what, status: c.status, problem: c.error || result?.error, at: c.createdAt }] : []
    })
    .slice(0, 5),
)
</script>

<template>
  <table v-if="sent.length">
    <tbody>
      <tr v-for="s in sent" :key="s.id">
        <td>{{ s.what }}<div v-if="s.problem" class="error">{{ s.problem }}</div></td>
        <td><span :class="['pill', s.status]">{{ s.status }}</span></td>
        <td>{{ ago(s.at) }}</td>
      </tr>
    </tbody>
  </table>
</template>
