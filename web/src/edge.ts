import type { EdgeDevice, EdgeNode } from './api'

// What an edge node can read, and how the form asks for it. The names of the
// settings are those of smedge's configuration file (internal/edge/config.go),
// and the server checks them; the form only has to offer them well.

export interface Field {
  key: string // where in the settings, like switchOn.url
  label: string
  // pairs is a list of names with values; numbers a list like 1, 2, 5; range
  // is two numbers; curve is lines of two numbers.
  kind?: 'text' | 'number' | 'check' | 'time' | 'select' | 'secret' | 'numbers' | 'range' | 'curve' | 'pairs' | 'long'
  options?: Record<string, string>
  placeholder?: string
  hint?: string
  need?: boolean
  on?: boolean // a check that is on unless switched off
  more?: boolean // seldom needed
  when?: (s: Spec, device: Spec) => boolean
}
export type Spec = Record<string, any>
// Stands for a password in the configuration file of the edge node, which only
// that has.
export const IN_FILE = '${FILE}'

// usedBy says which rules use something.
export const usedBy = (rules: string[]) =>
  rules.length > 1 ? `the warning rules ${rules.slice(0, -1).join(', ')} and ${rules[rules.length - 1]} use it` : `the warning rule ${rules[0]} uses it`
export interface Protocol {
  name: string
  about: string
  fields: Field[]
  points?: Field[] // the first ones make the table, the others open below a point
  find?: 'find-bacnet' | 'find-onvif'
  start: Spec
  kind?: (s: Spec) => string | undefined // the label kind that such a device gets
}

const every = (d: string): Field => ({ key: 'every', label: 'Read every', kind: 'time', placeholder: d })
const timeout = (d: string): Field => ({ key: 'timeout', label: 'Wait for an answer', kind: 'time', placeholder: d, more: true })
const user: Field = { key: 'username', label: 'User name' }
const password: Field = { key: 'password', label: 'Password', kind: 'secret' }
const skipTLS: Field = { key: 'skipTLSVerify', label: 'Accept a certificate that nobody has signed', kind: 'check', more: true, hint: 'For https addresses of equipment with a certificate of its own.' }

// What every point of a register or tag has.
const isRead = (p: Spec) => !p.writable
const measure: Field[] = [
  { key: 'offset', label: 'Offset', kind: 'number', placeholder: '0', hint: 'value = raw × scale + offset' },
  { key: 'min', label: 'Lowest to write', kind: 'number', when: (p) => p.writable },
  { key: 'max', label: 'Highest to write', kind: 'number', when: (p) => p.writable },
  { key: 'signal.range', label: 'Signal: stands for', kind: 'range', placeholder: '0, 120', when: isRead, hint: 'For an analog input such as 4-20 mA: the measurement at both ends. Then leave scale and offset empty. <stream>.fault tells of a broken wire.' },
  { key: 'signal.raw', label: 'Signal: register at both ends', kind: 'range', placeholder: '0, 27648', when: (p) => isRead(p) && p.signal, hint: 'Empty if the register holds mA or V.' },
  { key: 'signal.type', label: 'Signal: kind', kind: 'select', options: { '': '4-20 mA', '0-20mA': '0-20 mA', '1-5V': '1-5 V', '2-10V': '2-10 V', '0-10V': '0-10 V', '0-5V': '0-5 V' }, when: (p) => isRead(p) && p.signal },
  { key: 'signal.root', label: 'Take the square root (flow by pressure drop)', kind: 'check', when: (p) => isRead(p) && p.signal },
  { key: 'signal.faultBelow', label: 'Fault below (mA or V)', kind: 'number', when: (p) => isRead(p) && p.signal },
  { key: 'signal.faultAbove', label: 'Fault above (mA or V)', kind: 'number', when: (p) => isRead(p) && p.signal },
  { key: 'cutoff', label: 'Smaller values are 0', kind: 'number', placeholder: 'off', when: isRead },
  { key: 'total.stream', label: 'Add up in stream', placeholder: 'flow_total', when: isRead, hint: 'A total over time, for a flow or a power.' },
  { key: 'total.per', label: 'The value is per', kind: 'select', options: { '': 'Choose', s: 'second', min: 'minute', h: 'hour' }, when: (p) => isRead(p) && p.total },
  { key: 'lookup', label: 'Look up in a table', kind: 'curve', placeholder: '0, 0\n1.5, 20\n3, 60', when: isRead, hint: 'One line for each: measured, meaning. For the volume in a tank by its level, for example.' },
]
const stream: Field = { key: 'stream', label: 'Stream', need: true, placeholder: 'level' }
const scale: Field = { key: 'scale', label: 'Scale', kind: 'number', placeholder: '1' }
const writable: Field = { key: 'writable', label: 'Can be written', kind: 'check' }
const wordSwap: Field = { key: 'wordSwap', label: 'Low word first', kind: 'check', hint: 'For numbers of 32 bits and more that come out wrong.' }

const PLC_ADDRESS: Record<string, string> = { s7: 'DB5.DBD0', logix: 'Program:Main.Speed', micro800: 'Speed', melsec: 'D100', 'melsec-fx': 'D100', 'omron-fins': 'D200', 'omron-nj': 'Speed' }
export const pointHint = (section: string, spec: Spec): Record<string, string> =>
  section === 'plc' ? { address: PLC_ADDRESS[spec.kind] ?? 'DB5.DBD0', type: /logix|micro800|nj/.test(spec.kind) ? 'from the tag' : 'real' } : {}

const NTCIP: Record<string, string> = {
  sign: 'Message sign (1203)', detector: 'Vehicle detector (1209)', weather: 'Road weather station (1204)', counter: 'Traffic counter (1206)', ramp: 'Ramp meter (1207)',
  lighting: 'Street lighting (1213)', rsu: 'Roadside unit (1218)', signal: 'Traffic signal (1202)', 'signal-master': 'Field master of signals (1210)',
}
const NTCIP_KIND: Record<string, string> = { sign: 'message-sign', detector: 'vehicle-detector', weather: 'road-weather', counter: 'traffic-counter', ramp: 'ramp-meter', lighting: 'lighting', rsu: 'roadside-unit', signal: 'traffic-signal', 'signal-master': 'signal-master' }
const is = (...kinds: string[]) => (s: Spec) => kinds.includes(s.kind)
const v3 = (s: Spec) => String(s.version ?? '') === '3'

const request = (key: string, label: string, more = false, when?: Field['when']): Field[] => [
  { key: `${key}.url`, label: `${label}: address`, placeholder: key === 'switchOn' ? 'http://10.20.0.70/on?minutes={{minutes}}' : 'http://10.20.0.70/', when },
  { key: `${key}.method`, label: `${label}: method`, kind: 'select', options: { '': 'GET, or POST with a body', GET: 'GET', POST: 'POST', PUT: 'PUT' }, more: true, when },
  { key: `${key}.body`, label: `${label}: body`, kind: 'long', more, when },
  { key: `${key}.headers`, label: `${label}: headers`, kind: 'pairs', more: true, when },
]
const written = (s: Spec) => !!s.writable

export const PROTOCOLS: Record<string, Protocol> = {
  modbus: {
    name: 'Modbus TCP', about: 'Meters, drives, controllers and gateways with registers',
    start: { points: [{ stream: '', table: 'holding', address: 0 }] },
    fields: [
      { key: 'address', label: 'Address', need: true, placeholder: '192.168.1.20:502' },
      { key: 'unit', label: 'Unit', kind: 'number', placeholder: '1' },
      every('10s'),
    ],
    points: [
      stream,
      { key: 'table', label: 'Table', kind: 'select', need: true, options: { holding: 'Holding register', input: 'Input register', coil: 'Coil', discrete: 'Discrete input' } },
      { key: 'address', label: 'Number, from 0', kind: 'number', need: true },
      { key: 'type', label: 'Type', kind: 'select', options: { '': 'uint16', int16: 'int16', uint32: 'uint32', int32: 'int32', float32: 'float32', uint64: 'uint64', int64: 'int64', float64: 'float64' } },
      scale, writable, wordSwap, ...measure,
    ],
  },
  plc: {
    name: 'PLC', about: 'Siemens, Rockwell, Mitsubishi and Omron in their own protocols. Schneider and others: use Modbus',
    start: { kind: 's7', points: [{ stream: '', address: '' }] },
    fields: [
      { key: 'kind', label: 'Make', kind: 'select', need: true, options: { s7: 'Siemens S7', logix: 'Rockwell ControlLogix, CompactLogix', micro800: 'Rockwell Micro800', melsec: 'Mitsubishi iQ-R, Q, L', 'melsec-fx': 'Mitsubishi FX5', 'omron-fins': 'Omron CS, CJ, CP', 'omron-nj': 'Omron NJ, NX' } },
      { key: 'address', label: 'Address', need: true, placeholder: '192.168.1.50', hint: 'Mitsubishi needs the port that is set up in the PLC, like :5007.' },
      { key: 'slot', label: 'Slot of the CPU', kind: 'number', when: is('s7', 'logix'), hint: '2 for an S7-300. Empty: 1 for Siemens, 0 for Rockwell.' },
      { key: 'rack', label: 'Rack', kind: 'number', placeholder: '0', when: is('s7'), more: true },
      every('5s'), timeout('3s'),
    ],
    points: [
      stream,
      { key: 'address', label: 'Address or tag', need: true, hint: 'As in the programming tool of the PLC.' },
      { key: 'type', label: 'Type', placeholder: 'real', hint: 'bool, int, uint, dint, udint, real, lreal, bcd16, …' },
      scale, writable, wordSwap, ...measure,
    ],
  },
  dnp3: {
    name: 'DNP3', about: 'RTUs and protection relays, over TCP',
    start: { points: [{ stream: '', point: '' }] },
    fields: [
      { key: 'address', label: 'Address', need: true, placeholder: '10.20.0.14' },
      { key: 'outstation', label: 'DNP3 address of the RTU', kind: 'number', need: true, placeholder: '10' },
      { key: 'master', label: 'DNP3 address of the master', kind: 'number', placeholder: '1', hint: 'The one the RTU expects.' },
      every('10s'), timeout('5s'),
      { key: 'events', label: 'Fetch events', kind: 'check', on: true, more: true, hint: 'The RTU forgets them then. Switch it off if another master needs them.' },
      { key: 'setClock', label: 'Set the clock of the RTU when it asks', kind: 'check', on: true, more: true },
      { key: 'direct', label: 'Operate without a select first', kind: 'check', more: true },
    ],
    points: [
      stream,
      { key: 'point', label: 'Point', need: true, placeholder: 'analog-input:0', hint: 'binary-input, double-bit, binary-output, counter, analog-input or analog-output, and its number.' },
      scale, writable,
      { key: 'control', label: 'Operate by', kind: 'select', options: { '': 'Latch', pulse: 'Pulse', 'trip-close': 'Trip and close' }, when: (p) => p.writable && /^(bo|binary-output)/.test(p.point ?? '') },
      { key: 'pulse', label: 'For how long', kind: 'time', placeholder: '1s', when: (p) => p.writable && ['pulse', 'trip-close'].includes(p.control) },
      { key: 'type', label: 'Send as', kind: 'select', options: { '': 'float', double: 'double', int32: 'int32', int16: 'int16' }, when: (p) => p.writable && /^(ao|analog-output)/.test(p.point ?? '') },
      ...measure,
    ],
  },
  opcua: {
    name: 'OPC UA', about: 'Machines, SCADA servers and gateways',
    start: { points: [{ stream: '', node: '' }] },
    fields: [
      { key: 'endpoint', label: 'Endpoint', need: true, placeholder: 'opc.tcp://192.168.1.30:4840' },
      user, password,
      { key: 'security', label: 'Security', kind: 'select', options: { '': 'None', sign: 'Signed', encrypt: 'Signed and encrypted' } },
      { key: 'certFile', label: 'Certificate file', placeholder: 'edge.crt', when: (s) => !!s.security && s.security !== 'none', hint: 'Its name in the folder for certificates on the edge computer.' },
      { key: 'keyFile', label: 'Key file', placeholder: 'edge.key', when: (s) => !!s.security && s.security !== 'none' },
      { key: 'policy', label: 'Policy', placeholder: 'Basic256Sha256', more: true, when: (s) => !!s.security && s.security !== 'none' },
      { key: 'subscribe', label: 'Have it report changes as they happen', kind: 'check' },
      { key: 'publishInterval', label: 'Report every', kind: 'time', placeholder: '1s', when: (s) => s.subscribe },
      { ...every('10s'), when: (s) => !s.subscribe },
    ],
    points: [
      stream,
      { key: 'node', label: 'Node', need: true, placeholder: 'ns=2;s=Line1.Speed' },
      scale, writable,
      { key: 'deadband', label: 'Skip changes below', kind: 'number', when: (_, d) => d.subscribe },
      ...measure,
    ],
  },
  bacnet: {
    name: 'BACnet/IP', about: 'Ventilation, heating and building controllers',
    find: 'find-bacnet',
    start: { points: [{ stream: '', object: '' }] },
    fields: [
      { key: 'address', label: 'Address', need: true, placeholder: '192.168.1.40' },
      every('30s'),
      { key: 'network', label: 'Network behind a router', kind: 'number', more: true, hint: 'For a controller on MS/TP, for example.' },
      { key: 'mac', label: 'Its MAC there', placeholder: '0c', more: true },
      timeout('3s'),
    ],
    points: [
      stream,
      { key: 'object', label: 'Object', need: true, placeholder: 'ai:1', hint: 'analog-input:1 or ai:1, av, ao, bi, bv, bo and so on.' },
      scale, writable,
      { key: 'property', label: 'Property', placeholder: 'present-value' },
      { key: 'priority', label: 'Write with priority', kind: 'number', placeholder: '16', when: (p) => p.writable },
      ...measure,
    ],
  },
  ntcip: {
    name: 'NTCIP', about: 'Signs, detectors, weather stations, signals and other roadside equipment',
    start: { kind: 'sign' },
    kind: (s) => NTCIP_KIND[s.kind],
    fields: [
      { key: 'kind', label: 'Kind', kind: 'select', need: true, options: NTCIP },
      { key: 'address', label: 'Address', need: true, placeholder: '10.20.0.12' },
      every('30s'),
      { key: 'writable', label: 'Let the app control it', kind: 'check', when: (s) => !is('detector', 'counter')(s), hint: 'Show messages, choose plans, switch lights and so on.' },
      { key: 'allowFlash', label: 'Also put it in flash', kind: 'check', when: (s) => is('signal', 'signal-master')(s) && s.writable },
      { key: 'version', label: 'SNMP version', kind: 'select', options: { '': '1', '2c': '2c', '3': '3, with a user' } },
      { key: 'community', label: 'Community', kind: 'secret', placeholder: 'public', when: (s) => !v3(s) },
      { key: 'writeCommunity', label: 'Community for writing', kind: 'secret', placeholder: 'the same', when: (s) => !v3(s) && s.writable },
      { ...user, when: v3 },
      { key: 'authProtocol', label: 'Sign in with', kind: 'select', options: { '': 'Usual one', MD5: 'MD5', SHA: 'SHA', SHA256: 'SHA256', SHA512: 'SHA512' }, when: v3 },
      { key: 'authPassword', label: 'Password to sign in', kind: 'secret', when: v3 },
      { key: 'privProtocol', label: 'Encrypt with', kind: 'select', options: { '': 'Usual one', DES: 'DES', AES: 'AES', AES256: 'AES256' }, when: v3 },
      { key: 'privPassword', label: 'Password to encrypt', kind: 'secret', when: v3 },
      { key: 'zones', label: 'Only these zones', kind: 'numbers', placeholder: 'all', when: is('detector') },
      { key: 'outputs', label: 'Outputs to read every second', kind: 'numbers', placeholder: 'none', when: is('detector') },
      { key: 'outputsEvery', label: 'Read outputs every', kind: 'time', placeholder: '1s', when: is('detector'), more: true },
      { key: 'luminaires', label: 'Lights with streams of their own', kind: 'numbers', placeholder: 'all', when: is('lighting') },
      { key: 'events', label: 'Record every change, for the signal performance charts', kind: 'check', when: is('signal') },
      { key: 'eventsEvery', label: 'Look for changes every', kind: 'time', placeholder: '200ms', when: (s) => is('signal')(s) && s.events, more: true },
      { key: 'slot', label: 'Message number on the sign to use', kind: 'number', placeholder: 'its last one', when: is('sign'), more: true },
      { key: 'ftpUsername', label: 'FTP user', placeholder: 'anonymous', when: is('counter') },
      { key: 'ftpPassword', label: 'FTP password', kind: 'secret', when: is('counter') },
      { key: 'ftpPort', label: 'FTP port', kind: 'number', placeholder: '21', when: is('counter'), more: true },
      timeout('3s'),
    ],
  },
  sensors: {
    name: 'Visibility sensor', about: 'Campbell Scientific CS125 or CS120A on a serial line',
    start: { kind: 'cs125' },
    kind: () => 'visibility-sensor',
    fields: [
      { key: 'kind', label: 'What it is', kind: 'select', need: true, options: { cs125: 'Campbell Scientific CS125 or CS120A' } },
      { key: 'address', label: 'Address of its serial converter', placeholder: '10.20.0.80:4001', hint: 'A box that puts the serial line on the network.', when: (s) => !s.port },
      { key: 'port', label: 'Or the serial port of the edge node', placeholder: '/dev/ttyUSB0 or COM3', when: (s) => !s.address },
      { key: 'baud', label: 'Bits per second', kind: 'number', placeholder: '38400', when: (s) => !!s.port },
      { key: 'id', label: 'Sensor ID', kind: 'number', placeholder: '0' },
      every('30s'),
      { key: 'listen', label: 'Only listen, never ask', kind: 'check', more: true, hint: 'For a sensor that sends by itself and must not be asked, because something else is on the line.' },
      timeout('3s'),
    ],
  },
  beacons: {
    name: 'Flashing beacon', about: 'Switched by web requests (HTTP)',
    start: { writable: true },
    kind: () => 'beacon',
    fields: [
      { key: 'writable', label: 'Let the app switch it', kind: 'check' },
      every('10s'),
      ...request('switchOn', 'Switch on', false, written),
      ...request('switchOff', 'Switch off', false, written),
      ...request('status', 'State', true),
      { key: 'status.value', label: 'State: where in a JSON answer', placeholder: 'beacon.state' },
      { key: 'status.pattern', label: 'State: or a pattern for other answers', placeholder: '<relay1>(.*?)</relay1>', more: true },
      { key: 'status.streams', label: 'State: other values to keep', kind: 'pairs', more: true, hint: 'A stream and where its value is, like battery_voltage: power.battery.' },
      user, password,
      { key: 'headers', label: 'Headers for every request', kind: 'pairs', more: true, hint: 'An API key, for example. Their values are kept like passwords.' },
      { key: 'confirmWithin', label: 'Time to do as told', kind: 'time', placeholder: '5s', more: true },
      timeout('5s'), skipTLS,
    ],
  },
  cameras: {
    name: 'Camera', about: 'Pictures and live video over ONVIF, or still pictures from a web address',
    find: 'find-onvif',
    start: {},
    kind: () => 'camera',
    fields: [
      { key: 'onvif', label: 'ONVIF address', placeholder: '192.168.1.61' },
      { key: 'url', label: 'Or the address of a still picture', placeholder: 'http://192.168.1.60/snapshot.jpg' },
      user, password,
      { key: 'every', label: 'Take a picture every', kind: 'time', placeholder: '5m' },
      { key: 'snapshots', label: 'Take pictures regularly', kind: 'check', on: true, hint: 'Off: only when somebody asks.' },
      { key: 'live', label: 'Live video', kind: 'check', on: true, when: (s) => !!s.onvif },
      { key: 'ptz', label: 'Pan, tilt and zoom', kind: 'check', on: true, when: (s) => !!s.onvif },
      { key: 'profile', label: 'Profile for pictures', placeholder: 'the first', more: true, when: (s) => !!s.onvif },
      { key: 'liveProfile', label: 'Profile for live video', placeholder: 'H.264, at most 1280 wide', more: true, when: (s) => !!s.onvif },
      skipTLS,
    ],
  },
}

export const protocolName = (section: string) => PROTOCOLS[section]?.name ?? section
export const addressOf = (s: Spec = {}): string => s.address || s.port || s.endpoint || s.onvif || s.url || s.status?.url || s.switchOn?.url || ''

// Reads and changes a setting by its path. Empty ones go, and so do the
// groups they leave empty.
export const get = (s: Spec, path: string): any => path.split('.').reduce((o: any, k) => o?.[k], s)
export function set(s: Spec, path: string, v: unknown) {
  const [k, ...rest] = path.split('.') as [string, ...string[]]
  if (rest.length) {
    s[k] ??= {}
    set(s[k], rest.join('.'), v)
    if (!Object.keys(s[k]).length) delete s[k]
  } else if (v === undefined || v === '' || (typeof v === 'number' && isNaN(v)) || (Array.isArray(v) && !v.length)) delete s[k]
  else s[k] = v
}

// tidy leaves out what does not belong to the settings as they are now, such
// as limits for writing on a point that is only read.
export function tidy(section: string, spec: Spec): Spec {
  const p = PROTOCOLS[section]!
  const out: Spec = JSON.parse(JSON.stringify(spec))
  const drop = (o: Spec, fields: Field[]) => {
    for (const f of fields) if (f.when && !f.when(o, out)) set(o, f.key, undefined)
  }
  drop(out, p.fields)
  if (p.points) for (const x of out.points ?? []) drop(x, p.points)
  return out
}

export type NodeState = 'live' | 'quiet' | 'never'
export const nodeState = (n: EdgeNode): NodeState => (!n.seenAt ? 'never' : Date.now() - Date.parse(n.seenAt) < 90000 ? 'live' : 'quiet')
export const NODE_STATE: Record<NodeState, string> = { live: 'Connected', quiet: 'Not connected', never: 'Has never connected' }

// problems counts what is wrong with the devices from the app.
export const problems = (n: EdgeNode) => Object.values(n.report?.devices ?? {}).filter((d) => d.problem || d.lastError).length

export const configFile = (server: string, token: string) => `server: ${server}
token: ${token}
dataDir: /var/lib/smedge    # its buffer; on Windows C:/ProgramData/smedge
app:                        # read what is set up in the app
  allowWrites: false        # true lets the app write to equipment
`

// deviceState says how a device that an edge node reads for the app does.
export function deviceState(n: EdgeNode, d: EdgeDevice): { mark: string; text: string; why?: string } {
  const live = nodeState(n) === 'live'
  const r = n.report?.devices[d.id]
  if (!d.enabled) return { mark: 'paused', text: 'paused' }
  if (!r) return { mark: 'waiting', text: live ? 'being taken over' : 'waits for the edge node' }
  if (r.problem) return { mark: 'failed', text: 'not read', why: r.problem }
  if (r.lastError) return { mark: 'failed', text: 'problem', why: r.lastError }
  if (!live) return { mark: 'waiting', text: 'unknown' }
  return r.lastPoll ? { mark: 'succeeded', text: 'works' } : { mark: 'waiting', text: 'not read yet' }
}

// What each device has for itself, so that the others of its kind can share
// the rest. The server has the same list (internal/edge/profile.go).
const OWN: Record<string, string[]> = {
  modbus: ['address', 'unit'], plc: ['address'], dnp3: ['address', 'outstation'], opcua: ['endpoint', 'username'], bacnet: ['address', 'network', 'mac'],
  ntcip: ['address', 'username', 'ftpUsername'], sensors: ['address', 'port', 'id'], cameras: ['onvif', 'url', 'username'],
}
export const canShare = (section: string) => !!OWN[section]
export const isOwn = (section: string, f: Pick<Field, 'key' | 'kind'>) => f.kind === 'secret' || f.key === 'headers' || !!OWN[section]?.includes(f.key)
const ownKeys = (section: string) => [...(OWN[section] ?? []), 'headers', ...PROTOCOLS[section]!.fields.filter((f) => f.kind === 'secret').map((f) => f.key)]

// withShared gives a device the settings of a profile and keeps its own.
export function withShared(section: string, own: Spec, shared: Spec): Spec {
  const out: Spec = JSON.parse(JSON.stringify(shared))
  for (const k of ownKeys(section)) if (own[k] !== undefined) out[k] = own[k]
  return out
}
