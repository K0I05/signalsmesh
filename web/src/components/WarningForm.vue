<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type SystemDetail, type SystemTemplate, type SystemWarning, type WarningSpec, type WarningTrial } from '../api'
import { say } from '../dialogs'
import { preview, readSign, type Sign } from '../signs'
import { newSpec } from '../warning'
import Modal from './Modal.vue'
import SignPreview from './SignPreview.vue'
import WarningEditor from './WarningEditor.vue'
import WarningNowList from './WarningNowList.vue'

// Sets up the warning of one system, and tries it on what its equipment
// sends and sent before anything is saved.
const props = defineProps<{ system: SystemDetail; warning: SystemWarning }>()
const emit = defineEmits<{ close: []; saved: [w: SystemWarning] }>()
const copy = <T,>(v: T): T => JSON.parse(JSON.stringify(v))
const error = ref('')
const parts = computed(() => props.system.parts.map((p) => ({ key: p.key, name: p.name, items: p.items })))
const own = ref(props.warning.own || !props.warning.template)
const spec = ref<WarningSpec>(copy(props.warning.warning ?? newSpec(props.system.parts)))
const shown = computed(() => (own.value ? spec.value : props.warning.template!))

// ---- one to start from ----
const templates = ref<SystemTemplate[]>([])
onMounted(async () => (templates.value = (await api.systemTemplates(props.system.ownerWorkspace).catch(() => [])).filter((t) => t.design.warning)))
function start(id: string) {
  const w = templates.value.find((t) => t.id === id)?.design.warning
  if (w) spec.value = copy(w)
}

// ---- trying it ----
const hours = ref(24)
const values = ref<Record<string, string>>({})
const trial = ref<WarningTrial>()
const tried = ref('')
const busy = ref(false)
const signs = ref<Record<string, Sign>>({})
async function test() {
  error.value = ''
  busy.value = true
  try {
    const set = Object.fromEntries(Object.entries(values.value).filter(([k, v]) => v !== '' && shown.value.inputs.some((i) => i.key === k)).map(([k, v]) => [k, Number.isFinite(Number(v)) ? Number(v) : v]))
    trial.value = await api.tryWarning(props.system.id, { warning: own.value ? spec.value : null, hours: hours.value, values: set })
    tried.value = JSON.stringify(shown.value)
    for (const d of trial.value.does)
      if (d.text) for (const t of d.targets.slice(0, 6)) if (!signs.value[t.id]) signs.value[t.id] = await readSign(t)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
watch([own, spec], () => tried.value && tried.value !== JSON.stringify(shown.value) && (trial.value = undefined), { deep: true })
const spans = computed(() => {
  const t = trial.value
  if (!t || t.from === t.to) return []
  const [a, b] = [Date.parse(t.from), Date.parse(t.to)]
  return t.spans.map((s) => ({ ...s, left: (100 * (Date.parse(s.from) - a)) / (b - a), width: (100 * (Date.parse(s.to) - Date.parse(s.from))) / (b - a), level_: shown.value.levels[s.level - 1] }))
})
const at = (s: string) => new Date(s).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
const longFor = (a: string, b: string) => {
  const m = Math.round((Date.parse(b) - Date.parse(a)) / 60000)
  return m >= 60 ? `${Math.floor(m / 60)} h ${m % 60} min` : `${m} min`
}
const signOf = (id: string, text: string) => {
  const s = signs.value[id]
  return s ? { info: s.info, draft: preview(s, text) } : undefined
}

async function save() {
  error.value = ''
  busy.value = true
  try {
    const w = await api.setSystemWarning(props.system.id, { mode: props.warning.mode, warning: own.value ? spec.value : null })
    say(props.warning.mode ? 'Saved. It counts within a few seconds.' : 'Saved. Switch it on when it is ready.')
    emit('saved', w)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="warnings#change-the-warning" :title="`Warning of ${system.name}`" v-model:error="error" wide class="warning-form" @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <fieldset v-if="warning.template" class="choices full">
        <label><input v-model="own" type="radio" :value="false" /><span><strong>As in the template</strong><small>It changes when {{ system.templateName ? `“${system.templateName}”` : 'the template' }} does</small></span></label>
        <label><input v-model="own" type="radio" :value="true" /><span><strong>Its own</strong><small>Set up here, only for this system</small></span></label>
      </fieldset>
      <template v-if="own">
        <label v-if="templates.length" class="full start-from">Start again from
          <select value="" @change="(start(($event.target as HTMLSelectElement).value), (($event.target as HTMLSelectElement).value = ''))"><option value="">what is here</option><option v-for="t in templates" :key="t.id" :value="t.id">the template {{ t.name }}</option></select>
        </label>
        <WarningEditor v-model="spec" :parts="parts" />
      </template>
      <p v-else class="hint full">Change it in the template under Systems, or choose “Its own” to change it only here.</p>

      <section class="full try">
        <h3>Try it</h3>
        <p class="hint">Works out what it makes of the readings. Nothing is sent or saved.</p>
        <div class="step-body">
          <label v-for="i in shown.inputs.filter((x) => x.stream)" :key="i.key">{{ i.name || i.stream }}{{ i.unit ? ` (${i.unit})` : '' }} <input v-model="values[i.key]" size="10" placeholder="as it is now" /></label>
          <label>And the past
            <select v-model.number="hours"><option :value="0">not</option><option :value="6">6 hours</option><option :value="24">24 hours</option><option :value="72">3 days</option><option :value="168">7 days</option></select>
          </label>
          <button type="button" class="secondary" :disabled="busy" @click="test">Try it</button>
        </div>
        <template v-if="trial">
          <WarningNowList :spec="shown" :now="trial.now" />
          <template v-if="trial.now.level">
            <p v-if="!trial.does.length" class="hint">It would do nothing at this level.</p>
            <div v-for="d in trial.does" :key="d.key" class="does">
              <template v-if="d.text">
                <figure v-for="t in d.targets.slice(0, 6)" :key="t.id">
                  <template v-if="signOf(t.id, d.text)?.draft?.pages.length">
                    <SignPreview v-for="(page, n) in signOf(t.id, d.text)!.draft!.pages" :key="n" :info="signOf(t.id, d.text)!.info!" :page="page" :label="`${t.name} would show: ${d.text}`" />
                  </template>
                  <div v-else class="sign-text">{{ d.text }}</div>
                  <figcaption><strong>{{ t.name }}</strong><span v-for="p in signOf(t.id, d.text)?.draft?.problems ?? []" :key="p" class="error">{{ p }}</span></figcaption>
                </figure>
                <p v-if="!d.targets.length" class="error">No sign shows “{{ d.text.replace(/\s*\n\s*/g, ' ') }}”: none fits.</p>
              </template>
            </div>
          </template>
          <template v-if="spans.length">
            <h4>The past, from {{ at(trial.from) }}</h4>
            <div class="past" role="img" :aria-label="`${spans.filter((s) => s.level).length} times at a level`">
              <span v-for="(s, n) in spans" :key="n" :class="s.level_?.severity" :style="{ left: `${s.left}%`, width: `${s.width}%` }" :title="`${s.level ? s.name : 'No warning'}: ${at(s.from)} to ${at(s.to)}`"></span>
            </div>
            <ul v-if="spans.some((s) => s.level)" class="system-list">
              <li v-for="(s, n) in spans.filter((x) => x.level).slice(-12).reverse()" :key="n"><span class="pill" :class="s.level_?.severity === 'warning' ? 'sev-major' : 'sev-minor'">{{ s.name }}</span> {{ at(s.from) }}, for {{ longFor(s.from, s.to) }}</li>
            </ul>
            <p v-else class="hint">It would not have warned.</p>
          </template>
        </template>
      </section>
      <div class="modal-foot"><button type="button" class="secondary" @click="emit('close')">Cancel</button><button type="submit" :disabled="busy">Save</button></div>
    </form>
  </Modal>
</template>

<style>
.modal.wide.warning-form { width: min(980px, calc(100vw - 24px)); }
</style>
<style scoped>
.try { border-top: 1px solid var(--line); }
.try h3 { margin-top: 16px; }
.try h4 { margin: 14px 0 6px; font-size: 14px; }
.start-from { flex-direction: row !important; align-items: center; }
.start-from select { width: auto !important; }
.does { display: flex; flex-wrap: wrap; gap: 14px; margin: 10px 0; }
.does figure { margin: 0; max-width: 280px; }
.does figcaption { font-size: 13px; display: flex; flex-direction: column; }
.past { position: relative; height: 22px; background: color-mix(in srgb, var(--st-ok) 35%, var(--track)); border-radius: 4px; overflow: hidden; }
.past span { position: absolute; top: 0; bottom: 0; min-width: 2px; }
.past span:not(.advisory, .warning) { min-width: 0; }
.past .advisory { background: var(--st-attention); }
.past .warning { background: var(--st-urgent); }
</style>
