<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type Automatic } from '../api'
import { says } from '../approval'
import { when } from '../composables'
import { confirm, say } from '../dialogs'

// Which automations ask first, and which may go ahead, for each device they
// run on.
const props = defineProps<{ list: Automatic[]; place: (workspace: string) => string | undefined }>()
const emit = defineEmits<{ done: [] }>()

const groups = computed(() => {
  const by = new Map<string, Automatic[]>()
  for (const a of props.list) by.set(a.resourceId, [...(by.get(a.resourceId) ?? []), a])
  return [...by.values()].sort((a, b) => a[0].resourceName.localeCompare(b[0].resourceName))
})
const labels = (a: Automatic) => Object.entries(a.labels ?? {}).map(([k, v]) => `${k}=${v}`).join(', ')

const error = ref('')
const busy = ref(false)
async function set(items: Automatic[], automatic: boolean) {
  const change = items.filter((a) => a.canSet && a.automatic !== automatic)
  if (!change.length) return
  if (automatic) {
    const what = change.length === 1 ? `“${change[0].automationName}”` : `${change.length} automations`
    if (!(await confirm(`Send ${what} without asking?`, {
      text: `From now on nobody looks at it before it goes out for ${change[0].resourceName}. You see it under Live, and can take it down there at any time.`, action: 'Send automatically', danger: false,
    }))) return
  }
  error.value = ''
  busy.value = true
  try {
    for (const a of change) await api.setAutomatic(a.automationId, [a.resourceId], automatic)
    say(automatic ? 'Goes out automatically from now on' : 'Asks first from now on')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
    emit('done')
  }
}
async function choose(a: Automatic, el: HTMLSelectElement) {
  await set([a], el.value === 'true')
  el.value = String(a.automatic) // until the list is read again
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <section v-for="g in groups" :key="g[0].resourceId" class="card pad automatic">
    <header>
      <div><h2>{{ g[0].resourceName }}</h2><span class="hint">{{ [place(g[0].workspaceId), labels(g[0])].filter(Boolean).join(' · ') }}</span></div>
      <div v-if="g.some((a) => a.canSet)" class="actions">
        <button type="button" class="small" :disabled="busy || g.every((a) => a.automatic || !a.canSet)" @click="set(g, true)">All automatic</button>
        <button type="button" class="small" :disabled="busy || g.every((a) => !a.automatic)" @click="set(g, false)">All ask first</button>
      </div>
    </header>
    <table>
      <tbody>
        <tr v-for="a in g" :key="a.automationId">
          <td>
            <strong>{{ a.automationName }}</strong> <span v-if="!a.enabled" class="pill">paused</span>
            <div v-for="(c, i) in a.commands" :key="i" class="hint">{{ says(c.command, c.params) }}, to {{ a.targets }} device{{ a.targets === 1 ? '' : 's' }}</div>
          </td>
          <td class="answer">
            <select :value="String(a.automatic)" :disabled="busy || !a.canSet" :aria-label="`${a.automationName}: ask first or send automatically`" @change="choose(a, $event.target as HTMLSelectElement)">
              <option value="false">Ask first</option>
              <option value="true">Send automatically</option>
            </select>
            <div v-if="a.automatic" class="hint">by {{ a.setBy }}, {{ when(a.setAt) }}</div>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>
