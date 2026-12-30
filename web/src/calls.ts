import type { CallMessage, CallRun } from './api'

// How a text or call went, in words.
const STATUS: Record<string, string> = {
  '': 'waiting to be sent',
  queued: 'on its way', accepted: 'on its way', sending: 'on its way', scheduled: 'on its way', initiated: 'on its way',
  sent: 'sent', delivered: 'delivered', undelivered: 'not delivered', failed: 'failed', canceled: 'not needed any more',
  ringing: 'ringing', 'in-progress': 'on the phone', completed: 'picked up', busy: 'busy', 'no-answer': 'no answer',
}
export const statusOf = (m: CallMessage) => (m.answered ? 'answered' : (STATUS[m.status] ?? m.status))
export const KINDS: Record<CallMessage['kind'], string> = { alarm: 'Alarm', more: 'One more alarm', taken: 'Somebody has it', over: 'It is over', test: 'Test' }

const clock = (s: string) => new Date(s).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })

// How a run stands, in one line.
export function standing(r: CallRun): string {
  const told = r.messages.filter((m) => m.kind === 'alarm' || m.kind === 'test')
  const last = told.at(-1)
  switch (r.state) {
    case 'calling':
      if (r.test) return 'Waiting for an answer'
      if (!last) return 'About to be told'
      return `Told ${last.person}, no answer yet.` + (r.next && r.nextAt ? ` ${r.next} is next at ${clock(r.nextAt)}`.replace(/\.?$/, '.') : '')
    case 'taken':
      return r.test ? 'The answer came back: it works' : `${r.takenBy || 'Somebody'} takes care of it`
    case 'nobody':
      return r.test ? 'No answer came back' : `Nobody answered, ${new Set(told.map((m) => m.phone)).size} told`
    default:
      return r.takenBy ? `Over, ${r.takenBy} took care of it` : 'Over before anybody answered'
  }
}
