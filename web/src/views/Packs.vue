<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, type Pack, type PlanItem } from '../api'
import { useWorkspace } from '../composables'
import PageHead from '../components/PageHead.vue'
import Modal from '../components/Modal.vue'

const packs = ref<Pack[]>([])
const { workspaces, current, error, canEdit, attempt } = useWorkspace(async () => {})
const plan = ref<{ pack: Pack; items: PlanItem[]; dry: boolean } | null>(null)

onMounted(() => attempt(async () => (packs.value = await api.packs())))

async function preview(p: Pack) {
  await attempt(async () => {
    plan.value = { pack: p, items: (await api.installPack(current.value, p.name, true)).plan, dry: true }
  })
}
async function install() {
  if (!plan.value) return
  const p = plan.value.pack
  await attempt(async () => {
    plan.value = { pack: p, items: (await api.installPack(current.value, p.name, false)).plan, dry: false }
  })
}
const changes = (items: PlanItem[]) => items.filter((i) => i.action !== 'unchanged').length
</script>

<template>
  <PageHead title="Starter packs" scoped>
    Ready-made device types, flows, alarm rules and dashboards for common jobs. A pack works on every device in the
    workspace with its label, so label your devices and they show up. Installing again updates the pack's items and leaves
    the rest of the workspace alone.
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>

  <div class="packs">
    <div v-for="p in packs" :key="p.name" class="card pack">
      <h2>{{ p.title }}</h2>
      <p>{{ p.description }}</p>
      <p class="hint">Devices need the label <code>{{ p.label }}</code>.</p>
      <button v-if="canEdit" class="small" @click="preview(p)">Preview</button>
    </div>
  </div>

  <Modal help="starter-packs" v-if="plan" :title="plan.pack.title" wide v-model:error="error" @close="plan = null">
    <p v-if="plan.dry">{{ changes(plan.items) }} change(s) would be made in this workspace:</p>
    <p v-else class="ok">Installed: {{ changes(plan.items) }} change(s) made. Add the label {{ plan.pack.label }} to your devices.</p>
    <table>
      <thead><tr><th>Action</th><th>Kind</th><th>Name</th></tr></thead>
      <tbody><tr v-for="i in plan.items" :key="i.kind + i.name"><td>{{ i.action }}</td><td>{{ i.kind }}</td><td>{{ i.name }}</td></tr></tbody>
    </table>
    <div class="modal-foot">
      <button class="secondary" @click="plan = null">{{ plan.dry ? 'Cancel' : 'Close' }}</button>
      <button v-if="plan.dry" @click="install">Install</button>
    </div>
  </Modal>
</template>
