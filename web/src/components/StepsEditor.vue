<script setup lang="ts">
import type { Step, StepType } from '../api'
import JsonInput from './JsonInput.vue'
import TargetPicker from './TargetPicker.vue'

// Edits a list of automation steps, with nested lists for "if".
const model = defineModel<Step[]>({ required: true })
withDefaults(defineProps<{ depth?: number }>(), { depth: 1 })

const TYPES: [StepType, string][] = [
  ['email', 'Send an email'],
  ['webhook', 'Call a webhook'],
  ['command', 'Send a command'],
  ['write', 'Write a value'],
  ['ai', 'Ask Claude'],
  ['set', 'Set a variable'],
  ['if', 'If'],
  ['wait', 'Wait'],
]
function blank(type: StepType): Step {
  switch (type) {
    case 'email':
      return { type, emails: [], subject: '', text: '' }
    case 'webhook':
      return { type, url: '' }
    case 'command':
      return { type, command: '', params: {} }
    case 'write':
      return { type, stream: '', expr: '' }
    case 'ai':
      return { type, name: 'answer', prompt: '' }
    case 'set':
      return { type, name: '', expr: '' }
    case 'if':
      return { type, when: '', then: [] }
    case 'wait':
      return { type, for: '5m' }
  }
}
function add(e: Event) {
  const el = e.target as HTMLSelectElement
  model.value.push(blank(el.value as StepType))
  el.value = ''
}
function move(i: number, by: number) {
  const [s] = model.value.splice(i, 1)
  model.value.splice(i + by, 0, s)
}
const list = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean)
const value = (e: Event) => (e.target as HTMLInputElement).value
const isMessage = (s: Step) => s.command === 'write' && s.params?.stream === 'message'
function setEnd(s: Step, by: NonNullable<Step['end']>) {
  const end = { ...s.end, ...by }
  s.end = end.when || end.params ? end : undefined
}
function setField(s: Step, e: Event) {
  const isAttr = value(e) === 'attribute'
  const name = s.stream ?? s.attribute ?? ''
  s.stream = isAttr ? undefined : name
  s.attribute = isAttr ? name : undefined
  s.scope = undefined
}
</script>

<template>
  <ol class="steps">
    <li v-for="(s, i) in model" :key="i" class="step">
      <div class="step-head">
        <strong>{{ TYPES.find(([t]) => t === s.type)?.[1] ?? s.type }}</strong>
        <span class="actions">
          <button type="button" class="link" :disabled="i === 0" @click="move(i, -1)">Up</button>
          <button type="button" class="link" :disabled="i === model.length - 1" @click="move(i, 1)">Down</button>
          <button type="button" class="link" @click="model.splice(i, 1)">Remove</button>
        </span>
      </div>
      <div class="step-body">
        <template v-if="s.type === 'email'">
          <label class="wide">To <input :value="s.emails?.join(', ')" required placeholder="ops@example.com" @change="s.emails = list(value($event))" /></label>
          <label class="wide">Subject <input v-model="s.subject" required placeholder="{{device.name}} is at {{temperature}}" /></label>
          <label class="full">Text <textarea v-model="s.text" rows="3" /></label>
        </template>
        <template v-else-if="s.type === 'webhook'">
          <label class="wide">URL <input v-model="s.url" required placeholder="https://hooks.example.com/x" /></label>
          <label class="full">
            Body (JSON, empty sends the device and inputs)
            <JsonInput v-model="s.body" placeholder='{"text": "{{device.name}} is at {{temperature}}"}' />
          </label>
          <label class="full">Headers (JSON) <JsonInput v-model="s.headers" :rows="1" placeholder='{"Authorization": "Bearer ${secret:HOOK_TOKEN}"}' /></label>
        </template>
        <template v-else-if="s.type === 'command'">
          <label>Command <input v-model="s.command" required placeholder="set_speed" /></label>
          <label>To <TargetPicker v-model="s.to" self="the device itself" kind="device" /></label>
          <label class="full">Parameters (JSON) <JsonInput v-model="s.params" :rows="1" placeholder='{"speed": "{{level}}"}' /></label>
          <label class="check full"><input type="checkbox" :checked="!!s.approval" @change="s.approval = ($event.target as HTMLInputElement).checked ? { within: '15m' } : (s.end = undefined)" /> Send it only after someone approves it</label>
          <template v-if="s.approval">
            <label>Wait for an answer <input v-model.trim="s.approval.within" size="6" placeholder="15m" /></label>
            <label class="wide">Reason to show <input v-model="s.approval.note" maxlength="500" placeholder="{{device.name}} reports ice" /></label>
            <span class="hint full">It appears on the Approvals page, and goes away by itself when the condition ends. There you can also let it go out without asking.</span>
            <label class="wide">Take it back when <input :value="s.end?.when" placeholder="surface_level == 0" @change="setEnd(s, { when: value($event).trim() || undefined })" /></label>
            <label v-if="s.end && !isMessage(s)" class="full">Parameters that take it back (JSON) <JsonInput :model-value="s.end.params" :rows="1" placeholder='{"stream": "pattern", "value": null}' @update:model-value="setEnd(s, { params: $event as Record<string, unknown> })" /></label>
            <span v-if="isMessage(s)" class="hint full">The message then comes off the signs that still show it.</span>
          </template>
        </template>
        <template v-else-if="s.type === 'write'">
          <label>
            Write to
            <span class="picker">
              <select :value="s.attribute !== undefined ? 'attribute' : 'stream'" aria-label="Stream or attribute" @change="setField(s, $event)">
                <option value="stream">stream</option>
                <option value="attribute">attribute</option>
              </select>
              <input v-if="s.attribute !== undefined" v-model.trim="s.attribute" required aria-label="Attribute" />
              <input v-else v-model.trim="s.stream" required aria-label="Stream" />
            </span>
          </label>
          <label class="wide">Value <input v-model="s.expr" class="code" required placeholder="round(temperature, 1)" /></label>
          <label>On <TargetPicker v-model="s.to" self="the device itself" /></label>
        </template>
        <template v-else-if="s.type === 'ai'">
          <label>Keep the answer as <input v-model.trim="s.name" required size="10" /></label>
          <label>Model <input v-model.trim="s.model" placeholder="server default" /></label>
          <label class="full">
            Prompt
            <textarea v-model="s.prompt" rows="4" required placeholder="{{device.name}} reads {{temperature}} °C. In one sentence, what should the technician check first?" />
          </label>
          <div class="full">
            <div v-for="(f, j) in s.fields ?? []" :key="j" class="binding">
              <input v-model.trim="f.name" required size="10" placeholder="cause" aria-label="Field name" />
              <select v-model="f.type" aria-label="Field type">
                <option value="text">text</option>
                <option value="number">number</option>
                <option value="bool">yes or no</option>
              </select>
              <input
                v-if="f.type === 'text'"
                :value="f.choices?.join(', ')"
                placeholder="one of (optional): low, high"
                aria-label="Allowed answers"
                @change="f.choices = list(value($event)).length ? list(value($event)) : undefined"
              />
              <input v-model="f.description" placeholder="what it means" aria-label="Description" />
              <button type="button" class="link" @click="s.fields!.splice(j, 1)">Remove</button>
            </div>
            <button type="button" class="secondary small" @click="(s.fields ??= []).push({ name: '', type: 'text' })">Add an answer field</button>
            <span class="hint">
              {{ s.fields?.length ? `Later steps use ${s.name}.${s.fields[0].name || 'field'}` : `Without fields, later steps use ${s.name}.text` }}
            </span>
          </div>
        </template>
        <template v-else-if="s.type === 'set'">
          <label>Name <input v-model.trim="s.name" required size="10" /></label>
          <label class="wide">Value <input v-model="s.expr" class="code" required /></label>
        </template>
        <template v-else-if="s.type === 'wait'">
          <label>For <input v-model="s.for" required size="6" /></label>
          <span class="hint">Later steps see the newest values.</span>
        </template>
        <template v-else-if="s.type === 'if'">
          <label class="full">Condition <input v-model="s.when" class="code" required placeholder="temperature > 8" /></label>
          <div class="full">Then <StepsEditor v-model="s.then!" :depth="depth + 1" v-if="s.then" /></div>
          <div class="full">
            Otherwise <StepsEditor v-if="s.else" v-model="s.else" :depth="depth + 1" />
            <button v-else type="button" class="link" @click="s.else = []">add steps</button>
          </div>
        </template>
      </div>
    </li>
    <li class="step-add">
      <select aria-label="Add a step" @change="add">
        <option value="">Add a step…</option>
        <option v-for="[t, l] in TYPES.filter(([t]) => t !== 'if' || depth < 5)" :key="t" :value="t">{{ l }}</option>
      </select>
    </li>
  </ol>
</template>
