<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Site, type SystemTemplate } from '../api'
import { say } from '../dialogs'
import { current, hasRole, nameOf, scope, tree } from '../workspace'
import Modal from './Modal.vue'

// Makes systems from a template: one for each value of a label, such as each
// site or corridor, or one of the whole workspace.
const props = defineProps<{ template: SystemTemplate }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const error = ref('')
const editable = computed(() => tree.value.filter((t) => scope.value.has(t.ws.id) && hasRole(t.ws.id, 'editor')))
const ws = ref(hasRole(current.value, 'editor') ? current.value : (editable.value[0]?.ws.id ?? ''))
const how = ref<'label' | 'whole'>(props.template.design.by ? 'label' : 'whole')
const by = ref(props.template.design.by ?? '')
const sites = ref<Site[]>()
const picked = ref<string[]>([])
const name = ref('{site}')
const wholeName = ref(props.template.name)
let run = 0
watch(
  [ws, by, how],
  async () => {
    const mine = ++run
    sites.value = undefined
    if (how.value !== 'label' || !by.value.trim() || !ws.value) return
    try {
      const list = await api.sites(props.template.id, ws.value, by.value.trim())
      if (mine !== run) return
      sites.value = list
      picked.value = list.filter((s) => !s.system).map((s) => s.value)
    } catch (e) {
      if (mine === run) error.value = (e as Error).message
    }
  },
  { immediate: true },
)
const open = computed(() => (sites.value ?? []).filter((s) => !s.system))
const all = computed({ get: () => open.value.length > 0 && picked.value.length === open.value.length, set: (on) => (picked.value = on ? open.value.map((s) => s.value) : []) })
const partsOf = (s: Site) => props.template.design.parts.filter((p) => s.parts[p.key]).map((p) => `${p.name} ${s.parts[p.key]}`).join(', ')
const example = computed(() => name.value.replaceAll('{site}', picked.value[0] ?? open.value[0]?.value ?? 'north'))
const busy = ref(false)
async function save() {
  error.value = ''
  busy.value = true
  try {
    if (how.value === 'whole') {
      await api.createSystem({ workspaceId: ws.value, name: wholeName.value, labels: {}, templateId: props.template.id, spec: { whole: true } })
      say('System added')
    } else {
      const r = await api.createSites(props.template.id, { workspaceId: ws.value, by: by.value.trim(), values: picked.value, name: name.value })
      say(`${r.created.length} system${r.created.length === 1 ? '' : 's'} added${r.skipped.length ? `, ${r.skipped.length} left out: the name is taken` : ''}`)
    }
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="systems#set-up-systems" :title="`Make systems: ${template.name}`" v-model:error="error" wide @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label v-if="editable.length > 1" class="full">Workspace
        <select v-model="ws"><option v-for="t in editable" :key="t.ws.id" :value="t.ws.id">{{ '\u00a0\u00a0\u00a0'.repeat(t.depth) }}{{ t.ws.name }}</option></select>
        <span class="hint">Devices of this workspace and of those inside it are used.</span>
      </label>
      <fieldset class="choices full">
        <label><input v-model="how" type="radio" value="label" /><span><strong>One for each site</strong><small>Devices of a site share a label, like site=km-12</small></span></label>
        <label><input v-model="how" type="radio" value="whole" /><span><strong>One for the whole workspace</strong><small>All its devices that fit are one system</small></span></label>
      </fieldset>
      <template v-if="how === 'label'">
        <label>Label that tells the sites apart <input v-model.lazy="by" required placeholder="site" /></label>
        <label class="grow">Name of each <input v-model="name" required maxlength="180" :pattern="picked.length > 1 ? '.*\\{site\\}.*' : undefined" title="It needs {site} in it, so that each is different" /><span class="hint">{site} is the value of the label: “{{ example }}”</span></label>
        <div class="full sites">
          <p v-if="!sites" class="empty">{{ by.trim() ? 'Looking…' : 'Name a label.' }}</p>
          <p v-else-if="!sites.length" class="empty">No device that fits this template has the label {{ by }} in {{ nameOf(ws) }}. Give the devices of each site one, on the Devices page.</p>
          <table v-else class="card">
            <thead><tr><th class="tick"><input v-model="all" type="checkbox" aria-label="All" :disabled="!open.length" /></th><th>{{ by }}</th><th>Equipment</th><th></th></tr></thead>
            <tbody>
              <tr v-for="s in sites" :key="s.value">
                <td class="tick"><input v-model="picked" type="checkbox" :value="s.value" :disabled="!!s.system" :aria-label="s.value" /></td>
                <td>{{ s.value }}</td><td>{{ partsOf(s) }}</td><td class="hint">{{ s.system ? `is “${s.system}”` : '' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
      <label v-else class="full">Name <input v-model="wholeName" required maxlength="200" /></label>
      <p class="hint full">Devices that get the labels later join by themselves.</p>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy || !ws || (how === 'label' && !picked.length)">{{ how === 'whole' ? 'Add system' : `Add ${picked.length} system${picked.length === 1 ? '' : 's'}` }}</button>
      </div>
    </form>
  </Modal>
</template>
