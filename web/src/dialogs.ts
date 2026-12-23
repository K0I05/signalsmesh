import { ref, shallowRef } from 'vue'

// Questions asked in the app's own dialog, one at a time.
export interface Question {
  title: string
  text?: string
  action: string
  danger?: boolean
  input?: { label: string; value: string; type?: string; optional?: boolean; readonly?: boolean; minlength?: number }
  answer: (v: string | null) => void
}
export const asking = shallowRef<Question | null>(null)

function put(q: Omit<Question, 'answer'>): Promise<string | null> {
  asking.value?.answer(null)
  return new Promise((resolve) => {
    asking.value = {
      ...q,
      answer: (v) => {
        asking.value = null
        resolve(v)
      },
    }
  })
}

// confirm asks before something that is hard to take back.
export const confirm = async (title: string, o: { text?: string; action?: string; danger?: boolean } = {}) =>
  (await put({ title, text: o.text, action: o.action ?? 'Delete', danger: o.danger ?? true })) !== null

// ask asks for one value; null if the user gave up.
export const ask = (title: string, o: { label: string; value?: string; type?: string; text?: string; action?: string; optional?: boolean; minlength?: number }) =>
  put({ title, text: o.text, action: o.action ?? 'OK', input: { label: o.label, value: o.value ?? '', type: o.type, optional: o.optional, minlength: o.minlength } })

export const daysAgo = (n: number) => new Date(Date.now() - n * 864e5).toISOString().slice(0, 10)

// Short notes in the corner that go away by themselves.
export const notes = ref<{ id: number; text: string }[]>([])
let last = 0
export function say(text: string) {
  const id = ++last
  notes.value.push({ id, text })
  setTimeout(() => (notes.value = notes.value.filter((n) => n.id !== id)), 5000)
}

// copyText copies, or shows the text to copy by hand: browsers only allow
// the clipboard over HTTPS. True if it was copied.
export async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    say('Copied')
    return true
  } catch {
    await put({ title: 'Copy this', action: 'Done', input: { label: 'Select it and copy', value: text, readonly: true } })
    return false
  }
}
