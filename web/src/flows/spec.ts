import { formatLabels, parseLabels, type FlowSpec } from '../api'

export const FNS = [
  ['avg', 'Average'],
  ['min', 'Minimum'],
  ['max', 'Maximum'],
  ['sum', 'Sum'],
  ['count', 'Count of samples'],
  ['first', 'First value'],
  ['last', 'Last value'],
  ['stddev', 'Standard deviation'],
  ['delta', 'Increase of a counter (handles resets)'],
  ['rate', 'Rate per second of a counter'],
  ['twa', 'Time-weighted average'],
  ['integral', 'Integral per hour (W to Wh)'],
  ['time_in_state', 'Seconds in a state'],
  ['wind', 'Wind: speed and direction as vectors'],
] as const
export const WIND_EXTRA = ['.min', '.max', '.max_dir', '.stddev', '.dir', '.unit_dir', '.dir_stddev', '.dir_stddev_w', '.vector_speed']

// The builder's fields. A new flow can list several windows.
export const blankForm = () => ({
  name: '',
  pick: 'labels' as 'labels' | 'one',
  labels: '',
  deviceId: '',
  stream: '',
  direction: '',
  fn: 'avg' as string,
  window: '15m',
  period: '' as '' | 'day' | 'week' | 'month' | 'quarter' | 'year',
  timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  partial: false,
  across: 'device' as 'device' | 'group',
  output: '',
  resourceId: '',
  shared: false,
  state: '',
  grace: '',
  detect: false,
  seasonal: '' as '' | 'daily' | 'weekly',
  threshold: 3.5 as number | string,
})
export type FlowForm = ReturnType<typeof blankForm>

// "1h0m0s", as the server writes durations, to "1h".
export const shortDuration = (d = '') => d.replace(/(\d+[hm])0s$/, '$1').replace(/(\d+h)0m$/, '$1')

export const windowsOf = (f: FlowForm): string[] =>
  f.period ? [f.period] : [...new Set(f.window.split(',').map((w) => w.trim()).filter(Boolean))]

export function outputFor(f: FlowForm, window: string): string {
  if (f.output) return windowsOf(f).length > 1 ? `${f.output}_${window}` : f.output
  if (!f.stream) return ''
  return f.fn === 'wind' ? `wind_${window}` : `${f.stream}_${f.fn}_${window}`
}

function stateValue(s: string): unknown {
  if (s === 'true' || s === 'false') return s === 'true'
  return s !== '' && !Number.isNaN(Number(s)) ? Number(s) : s
}

// was is the flow being changed; settings the builder does not show are kept.
export function toSpec(f: FlowForm, window: string, was?: FlowSpec): FlowSpec {
  const group = f.across === 'group'
  return {
    source: {
      ...(f.pick === 'one' ? { deviceId: f.deviceId } : { labels: parseLabels(f.labels) }),
      stream: f.stream,
      ...(f.fn === 'wind' ? { directionStream: f.direction } : {}),
      ...(group && f.shared ? { shared: true } : {}),
    },
    aggregate: {
      fn: f.fn,
      ...(f.period ? { calendar: f.period, timezone: f.timezone } : { window }),
      across: f.across,
      ...(f.partial ? { partial: true } : {}),
      ...(f.grace ? { grace: f.grace } : {}),
      ...(f.fn === 'time_in_state' ? { state: stateValue(f.state) } : {}),
    },
    output: { stream: outputFor(f, window), ...(group ? { resourceId: f.resourceId } : {}) },
    ...(f.detect && !f.period
      ? { detect: { method: was?.detect?.method, baseline: f.seasonal === (was?.detect?.seasonal ?? '') ? was?.detect?.baseline : undefined, seasonal: f.seasonal || undefined, threshold: Number(f.threshold) } }
      : {}),
  }
}

export function toForm(name: string, s: FlowSpec): FlowForm {
  const blank = blankForm()
  const a = s.aggregate
  return {
    name,
    pick: s.source.deviceId ? 'one' : 'labels',
    labels: formatLabels(s.source.labels),
    deviceId: s.source.deviceId ?? '',
    stream: s.source.stream,
    direction: s.source.directionStream ?? '',
    fn: a.fn,
    window: a.calendar ? blank.window : shortDuration(a.window),
    period: a.calendar ?? '',
    timezone: a.calendar ? (a.timezone ?? '') : blank.timezone,
    partial: !!a.partial,
    across: a.across ?? 'device',
    output: s.output.stream,
    resourceId: s.output.resourceId ?? '',
    shared: !!s.source.shared,
    state: a.state === undefined ? '' : String(a.state),
    grace: shortDuration(a.grace),
    detect: !!s.detect,
    seasonal: s.detect?.seasonal ?? '',
    threshold: s.detect?.threshold ?? blank.threshold,
  }
}

export const describe = (s: FlowSpec) =>
  `${s.aggregate.fn} of ${s.source.stream}${s.source.directionStream ? ` and ${s.source.directionStream}` : ''} every ${s.aggregate.calendar ?? shortDuration(s.aggregate.window)}` +
  (s.aggregate.timezone ? ` (${s.aggregate.timezone})` : '') +
  (s.aggregate.partial ? ', updated as it goes' : '') +
  (s.aggregate.across === 'group' ? ', across the group' : ', per device') +
  (s.source.shared ? ', including shared devices' : '')
