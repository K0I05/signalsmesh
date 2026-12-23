<script setup lang="ts">
import { watch } from 'vue'
import type { AutomationSpec, Device } from '../api'
import InputsEditor from './InputsEditor.vue'
import SourcePicker from './SourcePicker.vue'
import StepsEditor from './StepsEditor.vue'

// The settings of an automation, as fields inside a form.
const props = defineProps<{ devices: Device[]; saved: boolean }>()
const spec = defineModel<AutomationSpec>({ required: true })

function setOn(on: 'data' | 'alarm') {
  spec.value = { ...spec.value, on, mode: undefined, streams: undefined }
}
const setStreams = (text: string) => {
  const s = text.split(',').map((x) => x.trim()).filter(Boolean)
  spec.value.streams = s.length ? s : undefined
}
// How often it runs depends on there being a condition; the server fills in
// the default.
watch(() => !!spec.value.when, (has, had) => has !== had && !props.saved && (spec.value.mode = undefined))
</script>

<template>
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
