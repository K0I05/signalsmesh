<script setup lang="ts">
import type { CallRun } from '../api'
import { KINDS, standing, statusOf } from '../calls'
import { when } from '../composables'

// Every text and call of a run.
defineProps<{ run: CallRun }>()
</script>

<template>
  <p><strong>{{ standing(run) }}</strong></p>
  <p v-if="run.note" class="error">Nobody can be told right now: {{ run.note }}. It is tried again.</p>
  <table class="card">
    <thead><tr><th>When</th><th>Who</th><th>What</th><th>How it went</th></tr></thead>
    <tbody>
      <tr v-for="(m, i) in run.messages" :key="i">
        <td class="nowrap">{{ when(m.sentAt) || 'not yet' }}</td>
        <td>{{ m.person }}<div class="hint nowrap">{{ m.phone }}</div></td>
        <td>{{ m.way === 'call' ? 'Call' : 'Text' }}: {{ KINDS[m.kind] }}<div v-if="m.body" class="hint">{{ m.body }}</div></td>
        <td><span class="pill" :class="{ failed: m.failed && m.status !== 'canceled', done: m.answered }">{{ statusOf(m) }}</span><div v-if="m.error" class="hint">{{ m.error }}</div></td>
      </tr>
      <tr v-if="!run.messages.length"><td colspan="4" class="empty">Nobody was told yet.</td></tr>
    </tbody>
  </table>
</template>
