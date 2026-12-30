<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { api, type WeatherAlerts } from '../api'
import { troubles, wordsOf } from '../weather'
import AlertText from './AlertText.vue'

// The official weather alerts for one device or asset.
const props = defineProps<{ resource: string; bump?: number }>()
const report = ref<WeatherAlerts>()
const error = ref('')
async function load() {
  try {
    report.value = await api.resourceAlerts(props.resource)
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [props.resource, props.bump], load, { immediate: true })
const timer = setInterval(load, 60_000)
onUnmounted(() => clearInterval(timer))
const settings = { path: '/weather', query: { view: 'settings' } }
</script>

<template>
  <p v-if="error" class="error">{{ error }}</p>
  <template v-if="report">
    <p v-if="!report.available" class="hint">This server does not read weather alerts.</p>
    <p v-else-if="!report.enabled" class="hint">Official weather alerts are not switched on for this workspace. <RouterLink :to="settings">Settings</RouterLink></p>
    <template v-else>
      <p v-for="t in troubles(report.sources)" :key="t" class="w-caution">{{ t }}</p>
      <p v-if="!report.items.length">No weather alert that you chose touches this place now.</p>
      <details v-for="(a, i) in report.items" :key="a.id" class="wx-one" :open="!i">
        <summary><span class="wx-dot" :class="`wx-dot-${a.level}`"></span>{{ wordsOf(a, report.language).name }}</summary>
        <AlertText :alert="a" :language="report.language" />
      </details>
      <p class="hint">{{ report.chosen ? 'Alerts raise alarms and send emails for this place, as chosen under' : 'Alerts are only shown for this place: no alarm, no email. That is chosen under' }} <RouterLink :to="settings">Weather alerts, Settings</RouterLink>. A place without a position is never touched.</p>
    </template>
  </template>
</template>
