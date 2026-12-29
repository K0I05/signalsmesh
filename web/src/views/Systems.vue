<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, type SystemRow, type SystemTemplate } from '../api'
import { useWorkspace } from '../composables'
import { confirm } from '../dialogs'
import { STATUS, STATUSES } from '../systems'
import { hasChildren, hasRole, nameOf, scope } from '../workspace'
import { ago } from '../widgets/format'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'
import SitesForm from '../components/SitesForm.vue'
import StatusDot from '../components/StatusDot.vue'
import SystemForm from '../components/SystemForm.vue'
import TemplateForm from '../components/TemplateForm.vue'

const router = useRouter()
const systems = ref<SystemRow[]>([])
const templates = ref<SystemTemplate[]>([])
const { current, error, ready, reload, attempt } = useWorkspace(async (ws) => {
  const [l, t] = await Promise.all([api.systems(ws), api.systemTemplates(ws)])
  if (ws !== current.value) return
  ;[systems.value, templates.value] = [l, t]
})
const timer = setInterval(() => !document.hidden && reload(), 15000)
onUnmounted(() => clearInterval(timer))
const mayAdd = computed(() => [...scope.value].some((id) => hasRole(id, 'editor')))

const tab = ref<'systems' | 'templates'>('systems')
const search = ref('')
const type = ref('')
const types = computed(() => [...new Set(systems.value.map((y) => y.type).filter(Boolean))].sort())
const found = computed(() => {
  const words = search.value.toLowerCase().split(/[\s,]+/).filter(Boolean)
  return systems.value
    .filter((y) => (!type.value || y.type === type.value) && words.every((w) => [y.name, y.type, y.label, ...Object.entries(y.labels).map(([k, v]) => `${k}=${v}`)].join(' ').toLowerCase().includes(w)))
    .sort((a, b) => STATUSES.indexOf(a.status) - STATUSES.indexOf(b.status) || a.name.localeCompare(b.name, undefined, { numeric: true }))
})
const SIZE = 50
const page = ref(0)
watch([search, type, current], () => (page.value = 0))

const adding = ref(false)
const many = ref<SystemTemplate | null>(null)
const editing = ref<SystemTemplate | 'new' | null>(null)
async function remove(t: SystemTemplate) {
  if (await confirm(`Delete the template “${t.name}”?`)) attempt(() => api.deleteSystemTemplate(t.id), 'Template deleted')
}
</script>

<template>
  <PageHead title="Systems" scoped>
    Equipment that does one job, such as the stations, signs and beacons of a high wind warning. A system is one item on the
    map, with one state. A template sets up many of the same sort at once.
    <template v-if="mayAdd" #actions>
      <button v-if="tab === 'systems'" @click="adding = true">Add system</button>
      <button v-else-if="hasRole(current, 'editor')" @click="editing = 'new'">Add template</button>
    </template>
  </PageHead>
  <div class="tabs" role="tablist">
    <button type="button" role="tab" :aria-selected="tab === 'systems'" @click="tab = 'systems'">Systems <small>{{ systems.length }}</small></button>
    <button type="button" role="tab" :aria-selected="tab === 'templates'" @click="tab = 'templates'">Templates <small>{{ templates.length }}</small></button>
  </div>
  <p v-if="error" class="error">{{ error }}</p>

  <template v-if="tab === 'systems'">
    <div class="toolbar">
      <select v-if="types.length > 1" v-model="type" aria-label="Type"><option value="">All types</option><option v-for="t in types" :key="t">{{ t }}</option></select>
      <input v-model="search" type="search" placeholder="Search by name, type or label" aria-label="Search systems" />
    </div>
    <table class="card">
      <thead><tr><th>System</th><th>State</th><th class="opt">Type</th><th class="n opt">Equipment</th><th class="n">Alarms</th><th class="n opt">Quiet</th><th v-if="hasChildren" class="opt">Workspace</th></tr></thead>
      <tbody>
        <tr v-for="y in found.slice(page * SIZE, (page + 1) * SIZE)" :key="y.id" class="clickable" @click="router.push(`/systems/${y.id}`)">
          <td><StatusDot :status="y.status" /> <RouterLink class="name" :to="`/systems/${y.id}`" @click.stop>{{ y.name }}</RouterLink></td>
          <td>{{ y.label || STATUS[y.status].name }} <small v-if="y.since && y.status !== 'ok'" class="muted">{{ ago(y.since) }}</small></td>
          <td class="opt">{{ y.type }}</td><td class="n opt">{{ y.equipment }}</td><td class="n">{{ y.alarms || '' }}</td><td class="n opt">{{ y.silent || '' }}</td>
          <td v-if="hasChildren" class="opt">{{ nameOf(y.ownerWorkspace) || 'shared with you' }}</td>
        </tr>
        <tr v-if="!found.length"><td colspan="7" class="empty">
          {{ !ready ? 'Loading…' : systems.length ? 'No system matches.' : 'No systems yet.' }}
          <template v-if="ready && !systems.length && mayAdd">
            <button v-if="templates.length" class="link" @click="tab = 'templates'">Make them from a template</button>
            <template v-else>The starter packs “High wind warning” and “Highway corridor” bring a template: <RouterLink to="/packs">see the packs</RouterLink>.</template>
          </template>
        </td></tr>
      </tbody>
    </table>
    <Pager v-model="page" :total="found.length" :size="SIZE" />
  </template>

  <table v-else class="card">
    <thead><tr><th>Template</th><th class="opt">Type</th><th class="opt">Parts</th><th class="n">Systems</th><th></th></tr></thead>
    <tbody>
      <tr v-for="t in templates" :key="t.id">
        <td><strong>{{ t.name }}</strong><br v-if="t.ownerWorkspace !== current" /><small v-if="t.ownerWorkspace !== current" class="muted">of {{ nameOf(t.ownerWorkspace) || 'the workspace above' }}</small></td>
        <td class="opt">{{ t.design.type }}</td><td class="opt">{{ t.design.parts.map((p) => p.name).join(', ') }}</td><td class="n">{{ t.systems || '' }}</td>
        <td class="actions">
          <button v-if="mayAdd" class="small" @click="many = t">Make systems</button>
          <template v-if="hasRole(t.ownerWorkspace, 'editor')">
            <button class="small" @click="editing = t">Edit</button>
            <button class="small danger" :disabled="t.systems > 0" :title="t.systems ? 'Systems still follow it' : ''" @click="remove(t)">Delete</button>
          </template>
        </td>
      </tr>
      <tr v-if="!templates.length"><td colspan="5" class="empty">{{ ready ? 'No templates yet. The starter packs “Road condition warning”, “High wind warning” and “Highway corridor” bring one.' : 'Loading…' }}</td></tr>
    </tbody>
  </table>

  <SystemForm v-if="adding" @close="adding = false" @saved="(id) => router.push(`/systems/${id}`)" />
  <SitesForm v-if="many" :template="many" @close="many = null" @saved="((many = null), (tab = 'systems'), reload())" />
  <TemplateForm v-if="editing" :template="editing === 'new' ? undefined : editing" @close="editing = null" @saved="((editing = null), reload())" />
</template>
