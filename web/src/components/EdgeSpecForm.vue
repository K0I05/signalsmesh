<script setup lang="ts">
import { computed, ref } from 'vue'
import { PROTOCOLS, isOwn, pointHint, type Field, type Spec } from '../edge'
import EdgeField from './EdgeField.vue'
import JsonInput from './JsonInput.vue'

// The settings of a device that an edge node reads, as part of a form. shared
// leaves out those that each device has for itself, such as its address; all
// shows them as text.
const props = defineProps<{ section: string; spec: Spec; all?: boolean; secrets?: boolean; shared?: boolean }>()
const emit = defineEmits<{ all: [spec: Spec] }>()
const protocol = computed(() => PROTOCOLS[props.section])
const fields = computed(() => (protocol.value?.fields ?? []).filter((f) => !props.shared || !isOwn(props.section, f)))
const shown = (list: Field[], s: Spec, more: boolean) => list.filter((f) => !!f.more === more && (!f.when || f.when(s, props.spec)))

const COLUMNS = computed(() => {
  const list = protocol.value?.points ?? []
  return list.slice(0, list.findIndex((f) => f.key === 'writable') + 1)
})
const EXTRA = computed(() => (protocol.value?.points ?? []).slice(COLUMNS.value.length))
const extra = (p: Spec) => EXTRA.value.filter((f) => !f.when || f.when(p, props.spec))
const open = ref<Spec | null>(null)
function addPoint() {
  const last = props.spec.points?.at(-1)
  const next: Spec = JSON.parse(JSON.stringify(protocol.value!.start.points[0]))
  if (last) for (const k of ['table', 'type']) if (last[k] !== undefined) next[k] = last[k]
  if (typeof last?.address === 'number') next.address = last.address + (/64/.test(last.type) ? 4 : /32/.test(last.type) ? 2 : 1)
  props.spec.points = [...(props.spec.points ?? []), next]
}
const dropPoint = (i: number) => props.spec.points.splice(i, 1)
const hints = computed<Record<string, string>>(() => pointHint(props.section, props.spec))
</script>

<template>
  <label v-if="all" class="full">
    <JsonInput :model-value="spec" :rows="18" @update:model-value="emit('all', $event)" />
    <span class="hint">The same names as in the configuration file of the edge node, as JSON.</span>
  </label>
  <template v-else>
    <EdgeField v-for="f in shown(fields, spec, false)" :key="section + f.key" :field="f" :spec="spec" />
    <p v-if="!secrets && fields.some((f) => f.kind === 'secret')" class="hint full">
      This server can't keep passwords, as it has no <code>SIGNALSMESH_SECRET_KEY</code>. Write <code>${SMEDGE_NAME}</code> instead, and set that variable on the edge computer.
    </p>
    <details v-if="shown(fields, spec, true).length" class="full">
      <summary>More settings</summary>
      <div class="form"><EdgeField v-for="f in shown(fields, spec, true)" :key="section + f.key" :field="f" :spec="spec" /></div>
    </details>

    <template v-if="protocol!.points">
      <h3 class="full">What to read</h3>
      <div class="full edge-points">
        <table>
          <thead><tr><th v-for="f in COLUMNS" :key="f.key" :title="f.hint">{{ f.label }}</th><th></th></tr></thead>
          <tbody v-for="(p, i) in spec.points" :key="i">
            <tr>
              <td v-for="f in COLUMNS" :key="f.key"><EdgeField bare :field="f" :spec="p" :placeholder="hints[f.key]" /></td>
              <td class="nowrap">
                <button type="button" class="small secondary" :aria-expanded="open === p" @click="open = open === p ? null : p">More</button>
                <button type="button" class="link edge-drop" :aria-label="`Remove ${p.stream || 'this point'}`" title="Remove" @click="dropPoint(Number(i))">×</button>
              </td>
            </tr>
            <tr v-if="open === p"><td :colspan="COLUMNS.length + 1"><div class="form"><EdgeField v-for="f in extra(p)" :key="f.key" :field="f" :spec="p" /></div></td></tr>
          </tbody>
        </table>
        <button type="button" class="small secondary" @click="addPoint">Add a line</button>
      </div>
    </template>
  </template>
</template>
