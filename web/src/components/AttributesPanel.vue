<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Attribute } from '../api'
import { when } from '../composables'

// canShared: may change shared attributes (write_attributes or owner editor).
// canServer: may change server attributes (manage).
const props = defineProps<{ resourceId: string; canServer: boolean; canShared: boolean; isDevice: boolean; bump?: number }>()

const attrs = ref<Attribute[]>([])
const error = ref('')
const form = ref({ scope: 'shared' as 'server' | 'shared', key: '', value: '' })

const scopes = computed(() => (props.isDevice ? (['server', 'shared', 'client'] as const) : (['server'] as const)))
const writable = computed(() =>
  (props.isDevice ? (['server', 'shared'] as const) : (['server'] as const)).filter((s) => (s === 'server' ? props.canServer : props.canShared)),
)
const byScope = (s: string) => attrs.value.filter((a) => a.scope === s)

async function load() {
  error.value = ''
  try {
    attrs.value = await api.attributes(props.resourceId)
  } catch (e) {
    attrs.value = []
    error.value = (e as Error).message
  }
}
watch(() => props.resourceId, load, { immediate: true })
watch(() => props.bump, load) // a live change elsewhere
watch(writable, (w) => {
  if (w.length && !w.includes(form.value.scope)) form.value.scope = w[0]
}, { immediate: true })

// Values are JSON when they parse as JSON, otherwise plain text.
function parseValue(v: string): unknown {
  try {
    return JSON.parse(v)
  } catch {
    return v
  }
}
const show = (v: unknown) => (typeof v === 'string' ? v : JSON.stringify(v))

async function save() {
  error.value = ''
  try {
    const out = await api.putAttributes(props.resourceId, form.value.scope, { [form.value.key.trim()]: parseValue(form.value.value) })
    attrs.value = out.items
    form.value.key = ''
    form.value.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
function edit(a: Attribute) {
  if (a.scope === 'client') return
  form.value = { scope: a.scope, key: a.key, value: show(a.value) }
}
async function remove(a: Attribute) {
  error.value = ''
  try {
    await api.deleteAttribute(props.resourceId, a.scope, a.key)
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}
const canDelete = (a: Attribute) => (a.scope === 'shared' ? props.canShared : props.canServer)
const scopeHint: Record<string, string> = {
  server: 'Kept on the server, for flows, dashboards and people.',
  shared: 'Pushed to the device when it changes.',
  client: 'Reported by the device.',
}
</script>

<template>
  <h3>Attributes</h3>
  <p v-if="error" class="error">{{ error }}</p>
  <table>
    <thead><tr><th>Scope</th><th>Key</th><th>Value</th><th>Updated</th><th></th></tr></thead>
    <tbody>
      <template v-for="s in scopes" :key="s">
        <tr v-for="a in byScope(s)" :key="s + a.key" :class="{ clickable: a.scope !== 'client' && canDelete(a) }" @click="canDelete(a) && edit(a)">
          <td><span class="pill" :title="scopeHint[s]">{{ s }}</span></td>
          <td><code>{{ a.key }}</code></td>
          <td class="attr-value" :title="show(a.value)">{{ show(a.value).slice(0, 120) }}</td>
          <td>{{ when(a.updatedAt) }}</td>
          <td class="actions"><button v-if="canDelete(a)" class="small" @click.stop="remove(a)">Delete</button></td>
        </tr>
      </template>
      <tr v-if="!attrs.length"><td colspan="5" class="empty">No attributes.</td></tr>
    </tbody>
  </table>
  <form v-if="writable.length" class="form" @submit.prevent="save">
    <label v-if="writable.length > 1">
      Scope
      <select v-model="form.scope">
        <option v-for="s in writable" :key="s" :value="s">{{ s }}</option>
      </select>
    </label>
    <label>Key <input v-model="form.key" required pattern="[A-Za-z0-9_.\-]{1,64}" placeholder="setpoint" /></label>
    <label class="wide">Value (text or JSON) <input v-model="form.value" required placeholder='21.5 or {"lat": 45.1}' /></label>
    <button type="submit">Set</button>
  </form>
  <p v-if="isDevice" class="hint">
    Devices read shared attributes from <code>GET /api/v1/device/attributes</code> or MQTT topic <code>sm/v1/attributes/&lt;id&gt;</code>, and report
    their own on <code>sm/v1/attributes</code>.
  </p>
</template>
