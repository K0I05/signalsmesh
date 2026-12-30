import { formatLabels, parseLabels, type AlarmSpec } from '../api'
import { shortDuration } from './spec'

export const OPS = [
  ['gt', 'above'],
  ['gte', 'at or above'],
  ['lt', 'below'],
  ['lte', 'at or below'],
  ['eq', 'equal to'],
  ['ne', 'not equal to'],
  ['silent', 'silent'],
] as const
// SILENT holds when a stream has stopped arriving. It has no limit, only a time.
export const SILENT = 'silent'
export const SEVERITIES = ['info', 'warning', 'minor', 'major', 'critical']
export const blankAlarm = () => ({
  name: '',
  pick: 'labels' as 'labels' | 'one',
  labels: '',
  except: '',
  assets: false,
  deviceId: '',
  stream: '',
  op: 'gt',
  value: '' as number | '',
  for: '5m',
  severity: 'warning',
  webhook: '',
  emails: '',
  callList: '',
})
export type AlarmForm = ReturnType<typeof blankAlarm>

export const toAlarmSpec = (f: AlarmForm, was?: AlarmSpec): AlarmSpec => ({
  source: { ...(f.pick === 'one' ? { deviceId: f.deviceId } : { labels: parseLabels(f.labels) }), stream: f.stream },
  except: f.pick === 'labels' && f.except.trim() ? parseLabels(f.except) : undefined,
  assets: (f.pick === 'labels' && f.assets) || undefined,
  condition: { op: f.op, value: f.op === SILENT ? 0 : Number(f.value) },
  for: f.for.trim() || undefined,
  severity: f.severity,
  notify: {
    webhook: f.webhook.trim() || undefined,
    headers: f.webhook.trim() ? was?.notify.headers : undefined, // not shown here, so kept
    emails: f.emails ? f.emails.split(',').map((e) => e.trim()).filter(Boolean) : undefined,
    callList: f.callList || undefined,
  },
})
export const toAlarmForm = (name: string, s: AlarmSpec): AlarmForm => ({
  name,
  pick: s.source.deviceId ? 'one' : 'labels',
  labels: formatLabels(s.source.labels),
  except: formatLabels(s.except),
  assets: !!s.assets,
  deviceId: s.source.deviceId ?? '',
  stream: s.source.stream,
  op: s.condition.op,
  value: s.condition.op === SILENT ? '' : s.condition.value,
  for: s.for && s.for !== '0s' ? shortDuration(s.for) : '',
  severity: s.severity,
  webhook: s.notify.webhook ?? '',
  emails: (s.notify.emails ?? []).join(', '),
  callList: s.notify.callList ?? '',
})
// Whom a rule tells, in a few words.
export const tells = (n: AlarmSpec['notify']) => [n.callList ? `call list ${n.callList}` : '', ...(n.emails ?? []), n.webhook ? 'a webhook' : ''].filter(Boolean)
export const describeAlarm = (s: AlarmSpec) =>
  s.condition.op === SILENT ? `${s.source.stream} silent for ${shortDuration(s.for ?? '')}` :
  `${s.source.stream} ${OPS.find(([v]) => v === s.condition.op)?.[1] ?? s.condition.op} ${s.condition.value}` + (s.for && s.for !== '0s' ? ` for ${shortDuration(s.for)}` : '')
