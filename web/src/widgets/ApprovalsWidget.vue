<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Approval } from '../api'
import { says, timeLeft } from '../approval'
import ApprovalCard from '../components/ApprovalCard.vue'
import LiveCard from '../components/LiveCard.vue'
import Modal from '../components/Modal.vue'

// What waits for approval in the dashboard's workspace, to answer from here,
// and what automations did that is in effect, to override.
const props = defineProps<{ workspace: string; tick: number }>()
const list = ref<Approval[]>([])
const live = ref<Approval[]>([])
const error = ref('')
const openId = ref('')
const open = computed(() => list.value.find((a) => a.id === openId.value))
const openLive = computed(() => live.value.find((a) => a.id === openId.value))
async function load() {
  try {
    ;[list.value, live.value] = await Promise.all([
      api.approvals(props.workspace, { pending: true, below: true }),
      api.approvals(props.workspace, { live: true, below: true }),
    ])
    error.value = ''
  } catch {
    error.value = 'Approvals of this workspace are not visible to you.'
  }
}
watch(() => [props.workspace, props.tick], load, { immediate: true })
const now = ref(Date.now())
const timer = setInterval(() => {
  now.value = Date.now()
  if (list.value.some((a) => new Date(a.expiresAt).getTime() < now.value)) load()
}, 10000)
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <div class="w-table">
    <p v-if="error" class="muted">{{ error }}</p>
    <table v-else>
      <tbody>
        <tr v-for="a in list" :key="a.id">
          <td>{{ says(a.command, a.params) }}<div class="hint">{{ a.note || a.automationName }}</div></td>
          <td class="hint nowrap">{{ timeLeft(a, now) }}</td>
          <td class="actions"><button type="button" class="small" @click="openId = a.id">{{ a.canDecide ? 'Review' : 'View' }}</button></td>
        </tr>
        <tr v-for="a in live" :key="a.id">
          <td>{{ says(a.command, a.sentParams ?? a.params) }}<div class="hint">{{ a.note || a.automationName }}</div></td>
          <td class="nowrap"><span class="pill done">{{ a.decidedBy ? 'approved' : 'automatic' }}</span></td>
          <td class="actions"><button type="button" class="small" @click="openId = a.id">{{ a.canDecide ? 'Override' : 'View' }}</button></td>
        </tr>
        <tr v-if="!list.length && !live.length"><td class="empty">Nothing waits for approval or is in effect.</td></tr>
      </tbody>
    </table>
    <Modal v-if="open" title="Waiting for approval" wide @close="openId = ''"><ApprovalCard :approval="open" @done="((openId = ''), load())" /></Modal>
    <Modal v-if="openLive" title="In effect" wide @close="openId = ''"><LiveCard :approval="openLive" @done="((openId = ''), load())" /></Modal>
  </div>
</template>
