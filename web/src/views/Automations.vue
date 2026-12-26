<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, formatLabels, type AutomationSpec, type Processor, type Run, type Step } from '../api'
import { when } from '../composables'
import { blankAutomation, useProcessors } from '../processing'
import AutomationFields from '../components/AutomationFields.vue'
import TrialPanel from '../components/TrialPanel.vue'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'

const {
  workspaces, current, error, ready, canEdit, attempt, list, devices, waiting, name, spec, editing, asJson, json, open,
  reset, edit, toggleJson, save, toggle, remove, test, deviceName,
} = useProcessors<AutomationSpec>('automation', api.automations, blankAutomation)

const shown = ref<Processor<AutomationSpec> | null>(null)
const runs = ref<Run[]>([])
async function showRuns(p: Processor<AutomationSpec>) {
  if (shown.value?.id === p.id) {
    shown.value = null
    return
  }
  await attempt(async () => {
    runs.value = await api.automations.runs(p.id)
    shown.value = p
  })
}
watch(current, () => (shown.value = null))

const NAMES: Record<string, string> = { ai: 'ask Claude', if: 'branch', write: 'write a value', set: 'set a variable' }
const stepNames = (steps: Step[]) => steps.map((s) => (s.approval ? 'command after approval' : (NAMES[s.type] ?? s.type))).join(', then ')
const from = (s: AutomationSpec) =>
  s.source.resourceId ? (deviceName.value.get(s.source.resourceId) ?? 'one resource') : formatLabels(s.source.labels)
const trigger = (s: AutomationSpec) =>
  s.on === 'alarm' ? `on alarms${s.when ? ` where ${s.when}` : ''}` : s.when ? `when ${s.when}` : `on new ${s.streams?.join(', ')}`
</script>

<template>
  <PageHead title="Automations" scoped>
    An automation does something when data arrives or an alarm changes: send a command to another device, ask Claude to
    judge a reading, call a webhook, or wait and check again. Steps that fail are tried again and the run goes on from there.
    <template #actions>
      <button v-if="canEdit && !open" @click="open = true">New automation</button>
    </template>
  </PageHead>
  <p v-if="waiting" class="hint">{{ waiting }} changes are waiting to be worked through.</p>
  <p v-if="error" class="error">{{ error }}</p>

  <form v-if="canEdit && open" class="card form" @submit.prevent="save">
    <label>Name <input v-model="name" required placeholder="Cool the server room" /></label>
    <template v-if="!asJson">
      <AutomationFields v-model="spec" :devices="devices" :saved="!!editing" />
    </template>
    <label v-else class="full">Definition <textarea v-model="json" rows="22" spellcheck="false" required /></label>

    <TrialPanel :devices="devices" :run="test" :condition="!!spec.when" />
    <div class="full actions">
      <button type="submit">{{ editing ? 'Save changes' : 'Create automation' }}</button>
      <button type="button" class="secondary" @click="toggleJson">{{ asJson ? 'Back to the form' : 'Edit as JSON' }}</button>
      <button type="button" class="secondary" @click="reset">Cancel</button>
    </div>
  </form>

  <table class="card">
    <thead><tr><th>Automation</th><th>Runs on</th><th>Last run</th><th></th></tr></thead>
    <tbody>
      <template v-for="p in list" :key="p.id">
        <tr>
          <td>
            {{ p.name }} <span v-if="!p.enabled" class="pill">paused</span>
            <div class="hint"><code>{{ trigger(p.spec) }}</code><br />{{ stepNames(p.spec.steps) }}</div>
          </td>
          <td>{{ from(p.spec) }}</td>
          <td>
            {{ when(p.lastRunAt) || 'not yet' }}
            <div v-if="p.runs" class="hint">{{ p.runs.toLocaleString() }} run{{ p.runs === 1 ? '' : 's' }}</div>
            <div v-if="p.lastError" class="error">{{ p.lastError }}</div>
          </td>
          <td class="actions">
            <button class="small" @click="showRuns(p)">{{ shown?.id === p.id ? 'Hide runs' : 'Runs' }}</button>
            <template v-if="canEdit">
              <button class="small" @click="edit(p)">Edit</button>
              <button class="small" @click="toggle(p)">{{ p.enabled ? 'Pause' : 'Resume' }}</button>
              <button class="danger small" @click="remove(p)">Delete</button>
            </template>
          </td>
        </tr>
        <tr v-if="shown?.id === p.id">
          <td colspan="4" class="runs">
            <p v-if="!runs.length" class="empty">No runs in the last 7 days.</p>
            <details v-for="r in runs" :key="r.id">
              <summary>
                <span class="pill" :class="r.status">{{ r.status }}</span> {{ r.resourceName }}, {{ when(r.createdAt) }}
                <span v-if="r.status === 'waiting' || (r.status === 'queued' && r.attempts)" class="hint">goes on {{ when(r.nextAt) }}</span>
              </summary>
              <p v-if="r.error" class="error">{{ r.error }}</p>
              <ol>
                <li v-for="(l, i) in r.log ?? []" :key="i">
                  <span class="muted">{{ new Date(l.at).toLocaleTimeString() }}</span> {{ l.step }}: {{ l.detail }}
                  <span v-if="l.error" class="error">{{ l.error }}</span>
                </li>
              </ol>
            </details>
          </td>
        </tr>
      </template>
      <tr v-if="!list.length"><td colspan="4" class="empty">No automations yet.</td></tr>
    </tbody>
  </table>
  <InsideHint v-if="ready && !list.length" />
</template>
