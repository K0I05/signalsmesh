<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, formatLabels, type AutomationSpec, type Processor, type Run, type Step } from '../api'
import { when } from '../composables'
import { useProcessors } from '../processing'
import InputsEditor from '../components/InputsEditor.vue'
import SourcePicker from '../components/SourcePicker.vue'
import StepsEditor from '../components/StepsEditor.vue'
import TrialPanel from '../components/TrialPanel.vue'

const blank = (): AutomationSpec => ({ source: { kind: 'device' }, on: 'data', when: '', steps: [] })
const {
  workspaces, current, error, canEdit, attempt, list, devices, waiting, name, spec, editing, asJson, json, open,
  reset, edit, toggleJson, save, toggle, remove, test, deviceName,
} = useProcessors<AutomationSpec>('automation', api.automations, blank)

function setOn(on: 'data' | 'alarm') {
  spec.value = { ...spec.value, on, mode: undefined, streams: undefined }
}
const setStreams = (text: string) => {
  const s = text.split(',').map((x) => x.trim()).filter(Boolean)
  spec.value.streams = s.length ? s : undefined
}
// How often it runs depends on there being a condition; the server fills in
// the default.
watch(() => !!spec.value.when, (has, had) => has !== had && !editing.value && (spec.value.mode = undefined))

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
const stepNames = (steps: Step[]) => steps.map((s) => NAMES[s.type] ?? s.type).join(', then ')
const from = (s: AutomationSpec) =>
  s.source.resourceId ? (deviceName.value.get(s.source.resourceId) ?? 'one resource') : formatLabels(s.source.labels)
const trigger = (s: AutomationSpec) =>
  s.on === 'alarm' ? `on alarms${s.when ? ` where ${s.when}` : ''}` : s.when ? `when ${s.when}` : `on new ${s.streams?.join(', ')}`
</script>

<template>
  <h1>Automations</h1>
  <p>
    An automation does something when data arrives or an alarm changes: send a command to another device, ask Claude to
    judge a reading, call a webhook, or wait and check again. Steps that fail are tried again and the run goes on from there.
  </p>
  <label class="inline">
    Workspace
    <select v-model="current"><option v-for="w in workspaces" :key="w.id" :value="w.id">{{ w.name }}</option></select>
  </label>
  <p v-if="waiting" class="hint">{{ waiting }} changes are waiting to be worked through.</p>
  <p v-if="error" class="error">{{ error }}</p>

  <button v-if="canEdit && !open" class="gap" @click="open = true">New automation</button>
  <form v-if="canEdit && open" class="card form" @submit.prevent="save">
    <label>Name <input v-model="name" required placeholder="Cool the server room" /></label>
    <template v-if="!asJson">
      <SourcePicker v-model="spec.source" :devices="devices" />
      <label>
        Start on
        <select :value="spec.on ?? 'data'" @change="setOn(($event.target as HTMLSelectElement).value as 'data' | 'alarm')">
          <option value="data">New data</option>
          <option value="alarm">An alarm raised or cleared</option>
        </select>
      </label>
      <label class="wide">
        When
        <input v-model="spec.when" class="code" :placeholder="spec.on === 'alarm' ? `event.kind == 'raised' and event.severity == 'critical'` : 'temperature > 30 and door == 0'" />
      </label>
      <template v-if="spec.on !== 'alarm'">
        <label>
          Run
          <select
            :value="spec.when && spec.mode === 'every' ? 'every' : ''"
            @change="spec.mode = ($event.target as HTMLSelectElement).value === 'every' ? 'every' : undefined"
          >
            <option value="">{{ spec.when ? 'Once, when it becomes true' : 'For every new value' }}</option>
            <option v-if="spec.when" value="every">For every value while it is true</option>
          </select>
        </label>
        <label>
          Watch streams
          <input
            :value="spec.streams?.join(', ')"
            :required="!spec.when"
            :placeholder="spec.when ? 'those in the condition' : 'temperature'"
            @change="setStreams(($event.target as HTMLInputElement).value)"
          />
        </label>
      </template>
      <label>Rest between runs <input v-model="spec.cooldown" size="6" placeholder="none" /></label>
      <label>Most runs an hour <input v-model.number="spec.maxPerHour" type="number" min="1" class="num" placeholder="1000" /></label>
      <div class="full"><div class="field">Inputs</div><InputsEditor v-model="spec.inputs" /></div>
      <div class="full">
        <div class="field">Steps</div>
        <StepsEditor v-model="spec.steps" />
      </div>
      <p class="hint full">
        Texts can hold <code v-pre>{{ temperature }}</code> or any expression, and <code v-pre>{{ device.name }}</code>. The AI
        step uses the workspace's <code>ANTHROPIC_API_KEY</code> secret and sends its prompt to Anthropic.
      </p>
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
</template>
