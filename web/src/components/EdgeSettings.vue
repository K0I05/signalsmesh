<script setup lang="ts">
import { computed } from 'vue'
import { IN_FILE, PROTOCOLS, get, type Field, type Spec } from '../edge'

// How an edge node reads a device, to look at: every setting that it has.
const props = defineProps<{ section: string; spec: Spec }>()
const protocol = computed(() => PROTOCOLS[props.section])
type Row = [string, string]

const text = (v: any, f?: Field): string =>
  f?.kind === 'secret' ? (v === IN_FILE ? 'kept in the file on the edge computer' : String(v).startsWith('$') ? v : 'set')
  : typeof v === 'boolean' ? (v ? 'yes' : 'no')
  : f?.options?.[v] !== undefined ? f.options[v]!
  : f?.kind === 'curve' ? v.map((l: number[]) => l.join(' → ')).join('; ')
  : f?.kind === 'pairs' ? Object.entries(v).map(([k, x]) => `${k}: ${x === IN_FILE ? 'kept in the file' : x}`).join(', ')
  : Array.isArray(v) && v.every((x) => typeof x !== 'object') ? v.join(', ')
  : typeof v === 'object' ? JSON.stringify(v) : String(v)

// rows lists the settings by the names of the form, and after them those that
// the form does not have.
function rows(s: Spec, fields: Field[], skip: string[] = []): Row[] {
  const rest: Spec = JSON.parse(JSON.stringify(s))
  const out: Row[] = []
  for (const f of fields) {
    const v = get(s, f.key)
    if (v === undefined || v === '') continue
    out.push([f.label, text(v, f)])
    const path = f.key.split('.')
    const last = path.pop()!
    const at = path.length ? get(rest, path.join('.')) : rest
    if (at) delete at[last]
  }
  for (const [k, v] of Object.entries(rest)) if (!skip.includes(k) && !(typeof v === 'object' && v && !Object.keys(v).length)) out.push([k, text(v)])
  return out
}
const main = computed(() => rows(props.spec, protocol.value?.fields ?? [], ['points']))
const COLUMNS = computed(() => {
  const list = protocol.value?.points ?? []
  return list.slice(0, list.findIndex((f) => f.key === 'writable') + 1)
})
const points = computed(() =>
  ((props.spec.points ?? []) as Spec[]).map((p) => ({
    cells: COLUMNS.value.map((f) => (get(p, f.key) === undefined ? '' : text(get(p, f.key), f))),
    more: rows(p, (protocol.value?.points ?? []).slice(COLUMNS.value.length), COLUMNS.value.map((f) => f.key)),
  })),
)
</script>

<template>
  <div class="edge-settings">
    <dl>
      <template v-for="[k, v] in main" :key="k"><dt>{{ k }}</dt><dd>{{ v }}</dd></template>
      <template v-if="!main.length"><dt>Settings</dt><dd>all as usual</dd></template>
    </dl>
    <div v-if="points.length" class="edge-points">
      <table>
        <thead><tr><th v-for="f in COLUMNS" :key="f.key" :title="f.hint">{{ f.label }}</th><th></th></tr></thead>
        <tbody>
          <tr v-for="(p, i) in points" :key="i">
            <td v-for="(c, j) in p.cells" :key="j">{{ c }}</td>
            <td class="hint">{{ p.more.map(([k, v]) => `${k}: ${v}`).join(' · ') }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
