<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type Command, type Point } from '../api'
import { confirm, say } from '../dialogs'
import { ago } from '../widgets/format'

// A message sign: what is wrong with it, and the fonts and graphics it
// holds. smedge reads and stores them.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[] }>()
const emit = defineEmits<{ sent: [] }>()

const lines = (stream: string) => String(props.latest[stream]?.value ?? '').split('\n').filter(Boolean)
const faults = computed(() => lines('faults'))
const KINDS = ['graphic', 'font'] as const
type Kind = (typeof KINDS)[number]
const TITLES = { graphic: 'Graphics', font: 'Fonts' }
// Each line is like "3 arrow (24 x 7)" or "1 Standard (7 high, built in)".
const files = computed(() => KINDS.filter((k) => props.latest[`${k}s`]).map((kind) => ({ kind, list: lines(`${kind}s`) })))

const error = ref('')
const busy = ref(false)
const file = ref<File | null>(null)
const form = ref({ number: 1, name: '', oneColor: false, invert: false })
const isFont = computed(() => /\.bdf$/i.test(file.value?.name ?? ''))
const picker = ref<HTMLInputElement>()
const pick = (e: Event) => (file.value = (e.target as HTMLInputElement).files?.[0] ?? null)

// Commands take 64 KiB. Signs use only the printable Latin-1 characters of
// a font, so the rest stays here.
function trimFont(bdf: string) {
  const at = bdf.search(/^STARTCHAR/m)
  if (at < 0) return bdf
  const chars = bdf.slice(at).split(/^(?=STARTCHAR)/m).filter((c) => {
    const n = Number(/^ENCODING\s+(-?\d+)/m.exec(c)?.[1] ?? -1)
    return (n >= 32 && n < 127) || (n >= 160 && n <= 255)
  })
  const kept = chars.map((c) => c.replace(/^(STARTCHAR|SWIDTH|SWIDTH1|DWIDTH1|VVECTOR)\b.*\r?\n/gm, (l) => (l.startsWith('STARTCHAR') ? 'STARTCHAR c\n' : '')))
  return bdf.slice(0, at) + kept.join('')
}
async function base64(f: File) {
  let s = ''
  for (const b of new Uint8Array(await f.arrayBuffer())) s += String.fromCharCode(b)
  return btoa(s)
}

async function write(kind: Kind, value: Record<string, unknown>, done: string) {
  error.value = ''
  busy.value = true
  try {
    const params = { stream: kind, value }
    if (JSON.stringify(params).length > 64 * 1024) throw new Error(`This file is too large to send. ${kind === 'font' ? 'Store it with smedge sign on the edge node instead.' : 'Make the picture as small as the sign: one pixel for each of its pixels.'}`)
    await api.sendCommand(props.device, { name: 'write', params, ttl: '10m' })
    say(done)
    emit('sent')
    return true
  } catch (e) {
    error.value = (e as Error).message
    return false
  } finally {
    busy.value = false
  }
}
async function send() {
  const f = file.value
  if (!f) return
  const { number, name, oneColor, invert } = form.value
  const ok = isFont.value
    ? await write('font', { number, name, bdf: trimFont(await f.text()) }, 'Font sent to the sign')
    : await write('graphic', { number, name, oneColor, invert, image: await base64(f) }, 'Graphic sent to the sign')
  if (!ok) return
  file.value = null
  form.value.name = ''
  if (picker.value) picker.value.value = ''
}
async function remove(kind: Kind, line: string) {
  if (!(await confirm(`Delete ${kind} ${line} from the sign?`, { text: 'Messages that use it can no longer be shown.' }))) return
  await write(kind, { number: parseInt(line), delete: true }, 'Asked the sign to delete it')
}

// How the last few went.
const sent = computed(() =>
  props.commands
    .flatMap((c) => {
      const p = c.params as { stream?: string; value?: { number?: number; delete?: boolean } } | undefined
      if (c.name !== 'write' || !KINDS.includes(p?.stream as Kind)) return []
      const result = c.result as { ok?: boolean; error?: string } | undefined
      const problem = c.error || result?.error
      return [{ id: c.id, what: `${p!.value?.delete ? 'Delete' : 'Store'} ${p!.stream} ${p!.value?.number ?? ''}`, status: c.status, problem, at: c.createdAt }]
    })
    .slice(0, 5),
)
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="latest.faults">
    <h3>Faults</h3>
    <ul v-if="faults.length"><li v-for="f in faults" :key="f">{{ f }}</li></ul>
    <p v-else class="hint">The sign reports none.</p>
  </template>

  <template v-for="g in files" :key="g.kind">
    <h3>{{ TITLES[g.kind] }}</h3>
    <table v-if="g.list.length">
      <tbody>
        <tr v-for="l in g.list" :key="l">
          <td>{{ l }}</td>
          <td class="code">[{{ g.kind === 'font' ? 'fo' : 'g' }}{{ parseInt(l) }}]</td>
          <td class="actions"><button v-if="!l.endsWith(', built in)')" type="button" class="small" :disabled="busy" @click="remove(g.kind, l)">Delete</button></td>
        </tr>
      </tbody>
    </table>
    <p v-else class="hint">The sign has none.</p>
  </template>

  <h3>Store a graphic or font</h3>
  <p class="hint">
    A graphic is a PNG, GIF or JPEG picture with one pixel for each pixel of the sign. A font is a BDF file. Show them in a message with the codes above, such as
    <code>{"stream": "message", "value": {"multi": "[g1]"}}</code> in a write command.
  </p>
  <form class="form" @submit.prevent="send">
    <label class="wide">File <input ref="picker" type="file" required accept="image/png,image/gif,image/jpeg,.bdf" @change="pick" /></label>
    <label>Number <input v-model.number="form.number" type="number" min="1" max="255" required /></label>
    <label class="wide">Name <input v-model="form.name" maxlength="64" /></label>
    <template v-if="!isFont">
      <label class="check wide"><input v-model="form.oneColor" type="checkbox" /> In the color of the text</label>
      <label class="check wide"><input v-model="form.invert" type="checkbox" /> Light the dark pixels</label>
    </template>
    <button type="submit" :disabled="busy || !file">Send to the sign</button>
  </form>
  <table v-if="sent.length">
    <tbody>
      <tr v-for="s in sent" :key="s.id">
        <td>{{ s.what }}<div v-if="s.problem" class="error">{{ s.problem }}</div></td>
        <td><span :class="['pill', s.status]">{{ s.status }}</span></td>
        <td>{{ ago(s.at) }}</td>
      </tr>
    </tbody>
  </table>
</template>
