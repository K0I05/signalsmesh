<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type RadarWatch } from '../api'
import { say } from '../dialogs'
import { FALLS, STRENGTHS } from '../radar'
import { dayTime, stop } from '../road'

// Whether rain or snow is about to reach a device or a stretch of road.
const props = defineProps<{ resource: string; canEdit?: boolean; bump?: number }>()
const report = ref<RadarWatch>()
const error = ref('')
async function load() {
  try {
    report.value = await api.radarWatch(props.resource)
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [props.resource, props.bump], load, { immediate: true })
const timer = setInterval(load, 60_000)
onUnmounted(() => clearInterval(timer))

const FROM = ['very light', 'light', 'moderate', 'heavy']
const form = ref<{ enabled: boolean; within: number | ''; from: string }>({ enabled: false, within: '', from: '' })
let filled = false
watch(report, (r) => {
  if (!r || filled) return
  filled = true
  form.value = { enabled: r.enabled, within: r.setup?.within || '', from: r.setup?.from || '' }
})
const busy = ref(false)
async function save() {
  busy.value = true
  try {
    await api.putAttributes(props.resource, 'server', { radar_watch: { enabled: form.value.enabled, ...(form.value.within && { within: form.value.within }), ...(form.value.from && { from: form.value.from }) } })
    say(form.value.enabled ? 'Saved. The radar is looked at in about a minute.' : 'No longer watched')
    await load()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}

const clock = (t: string) => new Date(t).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
const o = computed(() => report.value?.outlook)
const sentence = computed(() => {
  if (!o.value) return ''
  const what = FALLS[o.value.kind] ?? 'Rain or snow'
  if (o.value.now) return `${what} ${o.value.kind === 'mixed' ? 'are' : 'is'} here now.`
  if (o.value.when) return stop(`${what} should arrive around ${clock(o.value.when)}`)
  return report.value!.soon ? 'The newest picture no longer shows it coming. If the next one agrees, the warning ends.' : (report.value!.problem ? `The last picture, from ${clock(o.value.moments[0]!.time)}, had nothing heading here.` : 'Nothing is heading here in the next hour.')
})
</script>

<template>
  <p v-if="error" class="error">{{ error }}</p>
  <template v-if="report">
    <p v-if="!report.available" class="hint">This server does not use the weather radar.</p>
    <p v-else-if="report.off" class="hint">The radar is switched off for this workspace, under <RouterLink :to="{ path: '/weather', query: { view: 'settings' } }">Weather alerts, Settings</RouterLink>.</p>
    <template v-else-if="report.enabled">
      <p v-if="report.problem" class="w-caution">{{ report.problem }}</p>
      <p v-if="report.problem && !o"><strong>The radar cannot say now whether anything is coming.</strong>{{ report.at ? ` ${stop(`The last picture is from ${dayTime(report.at)}`)}` : '' }}</p>
      <template v-if="o">
        <p class="radar-says" :class="{ bad: report.freezing }"><strong>{{ sentence }}</strong></p>
        <table>
          <thead><tr><th>Time</th><th>Strength</th><th class="n">At least</th></tr></thead>
          <tbody>
            <tr v-for="(m, i) in o.moments" :key="m.time">
              <td>{{ clock(m.time) }} <small class="hint">{{ i ? 'projected' : 'seen' }}</small></td>
              <td>{{ STRENGTHS[m.strength] }}</td>
              <td class="n">{{ m.rate ? `${m.rate} ${o.unit}` : '' }}</td>
            </tr>
          </tbody>
        </table>
        <p class="hint">The projection moves what the radar sees along its way. It does not know of showers that form or die on the way, and what is far off may still change from snow to rain.</p>
      </template>
      <p v-else-if="!report.problem" class="hint">The radar is looked at in about a minute.</p>
    </template>
    <p v-else class="hint">The server can watch the weather radar of North America for this place and warn up to an hour before rain or snow arrives.</p>
    <form v-if="canEdit && report.available && !report.off" class="form" @submit.prevent="save">
      <label class="check full"><input v-model="form.enabled" type="checkbox" /> Watch the radar for this place</label>
      <label>As far around as (km) <input v-model.number="form.within" type="number" min="1" max="50" :placeholder="String(report.usual.within || 5)" /></label>
      <label>Warn from <select v-model="form.from"><option value="">{{ report.usual.from || 'light' }}, as usual here</option><option v-for="f in FROM" :key="f" :value="f">{{ f }}</option></select></label>
      <button type="submit" :disabled="busy">Save</button>
      <p class="hint full">Freezing rain always counts, however weak. For alarms, install the starter pack Weather radar.</p>
    </form>
    <p class="hint"><a :href="report.creditUrl" target="_blank" rel="noopener">{{ report.credit }}</a></p>
  </template>
</template>
