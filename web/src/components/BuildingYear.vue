<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type BuildingSettings, type BuildingYear } from '../api'
import { amount, carbon, dayName, money, saveCsv, spelled } from '../building'
import { say } from '../dialogs'
import { wall } from '../widgets/timerange'

// A calendar year by month, as cities ask for it, and its limit of carbon.
const props = defineProps<{ building: string; setup: BuildingSettings }>()
const now = wall(Date.now(), props.setup.tz)
// In the first months cities ask for the year before.
const year = ref(now.m <= 6 ? now.y - 1 : now.y)
const years = [now.y, now.y - 1, now.y - 2]
const got = ref<BuildingYear>()
const error = ref('')
async function load() {
  const y = year.value
  try {
    const x = await api.buildingYear(props.building, y)
    if (y === year.value) (got.value = x), (error.value = '')
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [year.value, props.building, JSON.stringify(props.setup)], load, { immediate: true })

const months = computed(() => got.value?.months ?? [])
const shown = computed(() => months.value.filter((m) => m.days))
const empty = computed(() => months.value.filter((m) => !m.days).map((m) => name(m.from)))
const over = (m: BuildingYear['months'][number]) => m.to < got.value!.today
const whole = computed(() => months.value.filter((m) => over(m) && m.days === m.of).length)
const cash = (v?: number) => (v === undefined ? '' : money(v, got.value!.currency))
const name = (from: string) => dayName(from, { month: 'long' })
const used = computed(() => months.value.reduce((a, m) => a + (m.carbon ?? 0), 0))
const known = computed(() => months.value.some((m) => m.days) && months.value.every((m) => !m.days || m.carbon !== undefined))
// A limit is for a whole year, so a part of one is only compared with it.
const verdict = computed(() => {
  const l = got.value?.limit
  if (!l || !known.value) return undefined
  const above = used.value - l.carbon
  const ended = whole.value === 12
  if (above > 0) return { level: 'bad', text: `Above its limit of ${carbon(l.carbon)} by ${carbon(above)}${ended ? '' : ', and that is without what is missing'}.${l.price ? ` That costs about ${cash((above / 1000) * l.price)}.` : ''}` }
  // Winter and summer differ, so the pace of a few months is only a hint.
  const days = months.value.reduce((a, m) => a + m.days, 0)
  const pace = (used.value / days) * 365
  if (!ended && days >= 30 && pace > l.carbon) return { level: 'warn', text: `${carbon(used.value)} in ${days} days with readings. At this pace a whole year comes to about ${carbon(pace)}, above its limit of ${carbon(l.carbon)}.${l.price ? ` That would cost about ${cash(((pace - l.carbon) / 1000) * l.price)}.` : ''}` }
  return { level: 'good', text: `${carbon(used.value)} of the ${carbon(l.carbon)} that it may give off in a year${ended ? '.' : ', from the days that have readings.'}` }
})
async function csv(fuel: string) {
  try {
    saveCsv(await api.buildingYearCsv(props.building, year.value, fuel), `${fuel}-${year.value}.csv`)
  } catch (e) {
    say((e as Error).message)
  }
}
</script>

<template>
  <div class="section-head"><h2>The year, for the city</h2>
    <span class="segmented"><button v-for="y in years" :key="y" type="button" :aria-pressed="year === y" @click="year = y">{{ y }}</button></span></div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="got">
    <p v-if="verdict" class="build-find"><i class="stretch-dot" :class="verdict.level"></i><span>{{ verdict.text }}</span></p>
    <table v-if="shown.length" class="card">
      <thead><tr><th>Month</th><th v-for="f in got.fuels" :key="f.id" class="n">{{ f.name }}</th><th class="n opt">Cost</th><th class="n opt">CO₂e</th></tr></thead>
      <tbody>
        <tr v-for="m in shown" :key="m.from">
          <td>{{ name(m.from) }}<small v-if="m.days < m.of" class="sub">{{ m.of - m.days }} of {{ m.of }} days are missing</small><small v-else-if="!over(m)" class="sub">so far</small></td>
          <td v-for="f in got.fuels" :key="f.id" class="n">{{ amount((m.fuels[f.id] ?? 0) / f.kwh) }} {{ f.unit }}</td>
          <td class="n opt">{{ cash(m.cost) }}</td><td class="n opt">{{ m.carbon !== undefined ? carbon(m.carbon) : '' }}</td>
        </tr>
      </tbody>
    </table>
    <p v-else class="hint">There are no whole days with readings in {{ year }}.</p>
    <p v-if="whole"><template v-for="f in got.fuels" :key="f.id"><button type="button" class="link year-file" @click="csv(f.id)">{{ f.name }} {{ year }} as CSV</button> </template></p>
    <p class="hint"><template v-if="shown.length && empty.length">No readings in {{ spelled(empty) }}. </template>{{ whole }} of 12 months are complete. Only these are in the files, because cities want no estimates: take the others from your bills. Each line has the first and the last day, the use and the cost, in the order in which ENERGY STAR Portfolio Manager asks for them.</p>
  </template>
</template>
