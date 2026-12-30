<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, formatLabels, parseLabels, type WeatherPreview, type WeatherSettings, type WeatherSetup } from '../api'
import { confirm, say } from '../dialogs'
import { LEVELS } from '../weather'
import { nameOf } from '../workspace'

// What a workspace chose about weather alerts and the radar.
const props = defineProps<{ workspace: string }>()
const setup = ref<WeatherSetup>()
const error = ref('')
const busy = ref(false)
const preview = ref<WeatherPreview>()
const f = ref({ enabled: false, sources: [] as string[], regions: [] as string[], hazards: [] as string[], from: 1, within: 0, language: 'en', assets: true, devices: false, labels: '', begun: false, alarm: 0, mail: 0, emails: '', ended: false, radar: 'eccc', radarWithin: '' as number | '', radarFrom: '' })

function fill(s: WeatherSetup) {
  setup.value = s
  const { alerts: a, radar: r } = s.settings
  f.value = {
    enabled: a.enabled, sources: a.sources ?? [], regions: a.regions ?? [], hazards: s.hazards.map((h) => h.id).filter((h) => !a.skip?.includes(h)), from: a.from || 1, within: a.within ?? 0, language: a.language || 'en',
    assets: a.places.assets, devices: a.places.devices, labels: formatLabels(a.places.labels ?? {}), begun: !!a.begun, alarm: a.alarm.from ?? 0, mail: a.notify.from ?? 0, emails: (a.notify.emails ?? []).join(', '), ended: !!a.notify.ended,
    radar: r.source || 'eccc', radarWithin: r.within || '', radarFrom: r.from ?? '',
  }
  preview.value = undefined
}
function spec(): WeatherSettings {
  const v = f.value
  const offered = new Set(regions.value.map((r) => r.id))
  return {
    alerts: {
      enabled: v.enabled, sources: v.sources, regions: v.regions.filter((r) => offered.has(r)), skip: setup.value!.hazards.map((h) => h.id).filter((h) => !v.hazards.includes(h)), from: v.from, within: Number(v.within) || 0, language: v.language,
      places: { assets: v.assets, devices: v.devices, labels: parseLabels(v.labels) }, begun: v.begun, alarm: { from: v.alarm }, notify: { from: v.mail, emails: v.emails.split(/[\s,;]+/).filter(Boolean), ended: v.ended },
    },
    radar: { source: v.radar, within: Number(v.radarWithin) || 0, from: v.radarFrom },
  }
}
const regions = computed(() => setup.value?.regions.filter((r) => f.value.sources.includes(r.source)) ?? [])
const bySource = computed(() => (setup.value?.sources ?? []).filter((s) => f.value.sources.includes(s.id)).map((s) => ({ ...s, regions: regions.value.filter((r) => r.source === s.id) })))
const locked = computed(() => !setup.value?.canEdit)
watch(f, () => (preview.value = undefined), { deep: true })

async function run(fn: () => Promise<unknown>) {
  busy.value = true
  error.value = ''
  try {
    await fn()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
onMounted(() => props.workspace && run(async () => fill(await api.weather(props.workspace))))
const save = () => run(async () => {
  fill(await api.putWeather(props.workspace, spec()))
  say(f.value.enabled ? 'Saved. Alerts are looked at again in about a minute.' : 'Saved')
})
const test = () => run(async () => (preview.value = await api.previewWeather(props.workspace, spec())))
async function drop() {
  if (await confirm('Drop these settings?', { text: 'This workspace then goes by the one above it, or by none.', action: 'Drop them' })) await run(async () => fill(await api.dropWeather(props.workspace)))
}
const STRENGTH = ['very light', 'light', 'moderate', 'heavy']
const sourceName = (id: string) => setup.value?.sources.find((s) => s.id === id)?.name ?? id
const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="setup">
    <p v-if="setup.from" class="hint">This workspace goes by the settings of {{ setup.from.name ?? 'a workspace above it' }}. {{ locked ? '' : 'Saving here gives it its own.' }}</p>
    <p v-else class="hint">Workspaces inside {{ nameOf(workspace) }} go by these settings too, unless they have their own.</p>
    <p v-if="setup.mailProblem" class="w-caution">The last email about an alert did not go out: {{ setup.mailProblem }}. It is tried again every minute.</p>
    <form class="wx-form" @submit.prevent="save">
      <fieldset :disabled="locked || busy">
        <section class="card">
          <h2>Which alerts</h2>
          <p v-if="!setup.alertsAvailable" class="w-caution">This server does not read weather alerts, so these settings do nothing now.</p>
          <label class="check"><input v-model="f.enabled" type="checkbox" /> Show official weather alerts</label>
          <template v-if="f.enabled">
            <h3>Source</h3>
            <label v-for="s in setup.sources" :key="s.id" class="check wx-line"><input v-model="f.sources" type="checkbox" :value="s.id" /> <span>{{ s.name }} <small class="hint">{{ s.covers }}. {{ s.languages }}.</small></span></label>
            <h3>Areas</h3>
            <p class="hint">Choose provinces, territories or states. With none chosen, all count.</p>
            <details v-for="s in bySource" :key="s.id" class="wx-regions" :open="s.regions.length < 20 || s.regions.some((r) => f.regions.includes(r.id))">
              <summary>{{ s.name }}: {{ s.regions.filter((r) => f.regions.includes(r.id)).map((r) => r.name).join(', ') || (f.regions.length ? 'none' : 'all') }}</summary>
              <div class="wx-grid"><label v-for="r in s.regions" :key="r.id" class="check"><input v-model="f.regions" type="checkbox" :value="r.id" /> {{ r.name }}</label></div>
            </details>
            <h3>Kinds</h3>
            <div class="wx-grid wx-kinds"><label v-for="h in setup.hazards" :key="h.id" class="check"><input v-model="f.hazards" type="checkbox" :value="h.id" /> {{ h.name }}</label></div>
            <div class="form">
              <label>From <select v-model.number="f.from"><option v-for="n in 4" :key="n" :value="n">{{ LEVELS[n] }}{{ n === 1 ? ', so all' : '' }}</option></select></label>
              <label>Also up to (km) around an area <input v-model.number="f.within" type="number" min="0" max="100" /></label>
              <label>Language <select v-model="f.language"><option value="en">English</option><option value="fr">French, where the issuer has it</option></select></label>
            </div>
            <details>
              <summary>What the four levels are</summary>
              <p class="hint">In Canada: extreme is a red alert, severe an orange one, moderate a yellow one or a warning without a colour, minor any other. In the US they are the issuer's own words, and “unknown” counts as minor. The official colour or word is always shown.</p>
            </details>
          </template>
        </section>
        <section v-if="f.enabled" class="card">
          <h2>What they do</h2>
          <p class="hint">The map and the list show alerts for all places. Alarms and emails are only for those you choose here.</p>
          <h3>For which places</h3>
          <label class="check"><input v-model="f.assets" type="checkbox" /> Assets, such as stretches of road</label>
          <label class="check"><input v-model="f.devices" type="checkbox" /> Devices with a position</label>
          <div class="form"><label class="wide">Only with these labels <input v-model="f.labels" placeholder="kind=road-segment" /></label></div>
          <label class="check"><input v-model="f.begun" type="checkbox" /> Wait until the weather begins. Otherwise an alert counts as soon as it is issued, which can be a day before.</label>
          <h3>Alarm</h3>
          <div class="form"><label>Raise an alarm at each place <select v-model.number="f.alarm"><option :value="0">never</option><option v-for="n in 4" :key="n" :value="n">from {{ LEVELS[n]!.toLowerCase() }}</option></select></label></div>
          <h3>Email</h3>
          <p v-if="f.mail && !setup.mail" class="w-caution">This server has no mail server set up, so no email goes out.</p>
          <div class="form">
            <label>One email for each alert <select v-model.number="f.mail"><option :value="0">never</option><option v-for="n in 4" :key="n" :value="n">from {{ LEVELS[n]!.toLowerCase() }}</option></select></label>
            <label v-if="f.mail" class="wide">To <input v-model="f.emails" required placeholder="roads@example.com, duty@example.com" /></label>
          </div>
          <label v-if="f.mail" class="check"><input v-model="f.ended" type="checkbox" /> Another one when it is over</label>
          <h3>Sign message</h3>
          <p class="hint">The starter pack <RouterLink to="/packs">Weather alert signs</RouterLink> proposes a message for the signs of a road when an alert touches it. An operator approves it first, unless you choose otherwise. Automations and warnings can use the streams <code>weather_alert.level</code> and <code>weather_alert.hazards</code> of each chosen place too.</p>
        </section>
        <section class="card">
          <h2>Radar</h2>
          <p v-if="!setup.radarAvailable" class="w-caution">This server does not use the weather radar, so these settings do nothing now.</p>
          <label class="check wx-line"><input v-model="f.radar" type="radio" value="eccc" /> <span>Environment and Climate Change Canada <small class="hint">Canada and the mainland US, 1 km, every 6 minutes. Rain, snow, and where they are going.</small></span></label>
          <label class="check wx-line"><input v-model="f.radar" type="radio" value="nexrad" :disabled="!setup.usRadarAvailable" /> <span>US radars (NEXRAD) <small class="hint">Mainland US, half a kilometre, every 5 minutes. Strength of the echo, only the past hour. Warnings for places still use Environment Canada, because this one does not look ahead.</small></span></label>
          <label class="check wx-line"><input v-model="f.radar" type="radio" value="off" /> <span>None <small class="hint">No radar on maps and no warnings from it.</small></span></label>
          <div v-if="f.radar !== 'off'" class="form">
            <label>Warn as far around as (km) <input v-model.number="f.radarWithin" type="number" min="1" max="50" placeholder="5" /></label>
            <label>Warn from <select v-model="f.radarFrom"><option value="">light, as usual</option><option v-for="s in STRENGTH" :key="s" :value="s">{{ s }}</option></select></label>
          </div>
          <p v-if="f.radar !== 'off'" class="hint">These count for each place that is watched and does not say otherwise in its tab Radar.</p>
        </section>
      </fieldset>
      <div v-if="preview" class="card wx-preview" role="status">
        <p v-if="preview.unread.length" class="w-caution">Not read yet for these settings: {{ preview.unread.map(sourceName).join(', ') }}. Its alerts come about a minute after you save.</p>
        <p><strong>{{ count(preview.alerts, 'alert') }}</strong> of those in force now would count. {{ count(preview.chosen, 'place is', 'places are') }} chosen, out of {{ preview.sites }} with a position. That would be {{ count(preview.alarms, 'alarm') }} and {{ count(preview.mails, 'email') }} right now.</p>
        <ul v-if="preview.rows.length"><li v-for="r in preview.rows" :key="r.name + r.level"><span class="pill" :class="`wx-pill-${r.level}`">{{ LEVELS[r.level] }}</span> {{ r.name }}: {{ count(r.places, 'place') }}</li></ul>
      </div>
      <p v-if="locked" class="hint">You need the editor role on this workspace to change this.</p>
      <div v-else class="wx-foot">
        <button type="submit" :disabled="busy">Save</button>
        <button v-if="f.enabled" type="button" class="secondary" :disabled="busy" @click="test">See what it would do now</button>
        <button v-if="setup.own" type="button" class="link" :disabled="busy" @click="drop">Drop these settings</button>
      </div>
    </form>
  </template>
</template>
