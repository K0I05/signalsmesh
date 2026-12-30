import { doubt, reached } from './connection'

export interface Workspace {
  id: string
  parentId?: string
  name: string
  slug: string
  createdAt: string
  role?: string
}

export interface Device {
  id: string
  kind: string
  ownerWorkspace: string
  name: string
  labels: Record<string, string>
  createdAt: string
  access?: 'owner' | 'shared'
  grantId?: string
  canCommand?: boolean // only when asked for one device
  deviceTypeId?: string
  // Only on owned devices, and in lists only when asked for with activity.
  lastSeen?: string
  openAlarms?: number
}

// An API token or a sign-in, without its secret.
export interface TokenRow {
  id: string
  name: string
  kind: 'api' | 'session'
  createdAt: string
  lastUsedAt?: string | null
  expiresAt?: string | null
  current: boolean
}

export interface Selector {
  kind?: string
  labels: Record<string, string>
}

export type LatestRows = LatestRow[] & { more?: boolean }

export interface Grant {
  id: string
  ownerWorkspace: string
  resourceId?: string
  selector?: Selector
  granteeKind: 'workspace' | 'team' | 'user' | 'public'
  granteeId?: string
  granteeEmail?: string // of a user
  permissions: string[]
  streams?: string[]
  dataFrom?: string
  expiresAt?: string
  revokedAt?: string
  reshare?: boolean
  parentGrantId?: string
  grantedBy?: string
  linkToken?: string
}

export type ValueType = 'number' | 'bool' | 'string' | 'json'
export interface StreamSpec {
  name: string
  type: ValueType
  unit?: string
  description?: string
}
// What the connections of all devices of a type have in common.
export interface ConnectionProfile {
  edge?: { section: string; spec: Record<string, any> }
  lorawan?: { class: 'A' | 'C'; codec: LoRaCodec }
  quietAfter?: string
  reportEvery?: string
}
export interface ProfileApplied {
  changed: number
  skipped: { id: string; name: string; why: string }[]
}
export interface DeviceType {
  id: string
  workspaceId: string
  name: string
  description: string
  spec: { streams: StreamSpec[]; attributes?: unknown[]; commands?: CommandSpec[]; strict: boolean; connection?: ConnectionProfile }
  createdAt: string
}
// A condition for sending a command, checked when it is sent.
export interface Interlock {
  allow: string
  when?: string
  message?: string
  inputs?: Record<string, string>
  maxAge?: string
}
export interface CommandSpec {
  name: string
  params?: { name: string; type: ValueType }[]
  interlocks?: Interlock[]
  [other: string]: unknown
}

// A note hung on a device. stop: nothing may be sent to it.
export interface Tag {
  id: string
  deviceId: string
  deviceName: string
  kind: 'stop' | 'caution'
  note: string
  setBy: string
  setAt: string
  canRemove?: boolean
}
export interface InterlockState {
  command: string
  allow: string
  when?: string
  ok: boolean
  why?: string
  depends?: boolean // on what is sent
}
export interface DeviceControl {
  canCommand: boolean
  tags: Tag[]
  interlocks: InterlockState[]
}

// An alarm that is set aside for a while.
export interface Shelf {
  id: string
  ruleName: string
  workspaceId: string
  workspaceName: string
  resourceId: string
  resourceName: string
  until: string
  reason: string
  setBy: string
  setAt: string
  open: boolean
}

export type LogKind = 'alarm' | 'command' | 'tag' | 'shelf' | 'note' | 'handover' | 'quality' | 'calibration'
export interface LogLine {
  id: string
  at: string
  kind: LogKind
  workspaceId: string
  workspaceName: string
  deviceId?: string
  deviceName?: string
  by?: string
  text: string
  severity?: string
  status?: string
}
export interface Calibration {
  id: string
  deviceId: string
  deviceName: string
  workspaceId: string
  stream: string
  doneOn: string // a day, like 2026-05-01
  dueOn?: string
  result: 'passed' | 'adjusted' | 'failed'
  foundError?: number
  leftError?: number
  doneBy?: string
  certificate?: string
  note?: string
  recordedBy: string
  recordedAt: string
  state?: 'failed' | 'overdue' | 'soon' | 'ok' | 'none' // of the newest one of a stream
}
export interface LogPage {
  items: LogLine[]
  next: string
  handover: LogLine | null
}

export interface Source {
  deviceId?: string
  labels?: Record<string, string>
  stream: string
  directionStream?: string
  shared?: boolean
}
export interface FlowSpec {
  source: Source
  aggregate: {
    fn: string
    window?: string
    calendar?: 'day' | 'week' | 'month' | 'quarter' | 'year'
    timezone?: string
    partial?: boolean
    across?: 'device' | 'group'
    grace?: string
    state?: unknown
  }
  output: { stream: string; resourceId?: string }
  detect?: { method?: 'mad' | 'zscore'; baseline?: number; seasonal?: '' | 'daily' | 'weekly'; threshold?: number }
}
export interface Flow {
  id: string
  workspaceId: string
  name: string
  spec: FlowSpec
  enabled: boolean
  watermark?: string
  lastRunAt?: string
  lastError: string
}

export interface PreviewPoint {
  ts: string
  value: number
}
export interface FlowPreview {
  from: string
  to: string
  matched: number
  sending: number
  used: number
  windows: string[] // where windows start, and where the last one ends
  inputs: { id: string; name: string; points: PreviewPoint[]; texts?: string[] }[]
  results: { id: string; name: string; streams?: Record<string, PreviewPoint[]> }[]
}

export interface AlarmPreview {
  from: string
  to: string
  matched: number
  sending: number
  used: number
  raised: number
  alarmed: number
  devices: {
    id: string
    name: string
    points: PreviewPoint[]
    texts?: string[]
    spans: { from: string; to: string; raisedAt?: string }[] // when the condition held
    raised: number
  }[]
}

// What a calculation or automation runs on, and where it writes.
export interface ResourceSelector {
  resourceId?: string
  labels?: Record<string, string>
  kind?: 'device' | 'asset'
}
export interface Target {
  resourceId?: string
  label?: string
  kind?: 'device' | 'asset'
  labels?: Record<string, string>
}
export interface CalcInput {
  stream?: string
  attribute?: string
  scope?: 'server' | 'shared' | 'client'
  from?: Target
  window?: string
  max?: number
  maxAge?: string
  default?: number | string | boolean
}
export interface CalcOutput {
  stream?: string
  attribute?: string
  scope?: 'server' | 'shared'
  expr: string
  fn?: string
}
export interface Zone {
  name: string
  shapes?: { polygon?: [number, number][]; circle?: { lat: number; lon: number; radius: number } }[]
  attribute?: string
  from?: Target
}
export interface CalcSpec {
  kind: 'expression' | 'rollup' | 'geofence' | 'levels' | 'quality'
  source: ResourceSelector
  inputs?: Record<string, CalcInput>
  when?: string
  outputs?: CalcOutput[]
  to?: Target
  every?: string
  position?: { lat: string; lon: string }
  zones?: Zone[]
  levels?: LevelsSpec
  quality?: QualitySpec
}
// What the numbers of a stream must keep to.
export interface QualityLimits {
  min?: number
  max?: number
  usual?: { months: number[]; min?: number; max?: number }[]
  jump?: { by: number; in: string }[]
  stuck?: { for: string; by?: number; except?: { min?: number; max?: number }; while?: { stream: string; above: number } }
  near?: number
  off?: boolean
}
export interface QualityRule {
  name: string
  ok: string
  inputs?: Record<string, string>
  marks?: string[]
  mark?: 'suspect' | 'bad'
}
// Checks that mark each reading good, suspect or bad as it arrives.
export interface QualitySpec {
  streams: Record<string, QualityLimits>
  agree?: QualityRule[]
  near?: { km: number; height?: number; atLeast?: number; within?: string }
  derived?: Record<string, string[]>
}
export interface QualityShare {
  readings: number
  suspect: number
  bad: number
}
export interface QualityStream {
  stream: string
  ts: string
  value: unknown
  mark: 'good' | 'suspect' | 'bad' | null
  checks?: string[]
  since?: string
  limits?: QualityLimits
  derived?: string[]
  day?: QualityShare
  week?: QualityShare
}
// What a person decided about a stream, whatever the checks say.
export interface QualityHold {
  stream: string
  mark: 'good' | 'bad'
  note: string
  since: string
  until?: string
  setBy: string
  setAt: string
}
// A device's own limits: what is there replaces that part of the usual
// limits, and null takes it away.
export type QualityChanges = Record<string, { [K in keyof QualityLimits]?: QualityLimits[K] | null }>
export interface DeviceQuality {
  calculation?: string
  name?: string
  changes?: QualityChanges
  problem?: string
  streams: QualityStream[]
  holds: QualityHold[]
  reports: number
  expected: number
  every: number
}
// Turns a value into 0, 1, 2, ... with separate limits to start and to end.
export interface LevelsSpec {
  value: string
  stream: string
  steps: { name: string; at?: number; clear?: number }[]
  below?: boolean
  raiseAfter?: string
  clearAfter?: string
}
export type StepType = 'set' | 'if' | 'ai' | 'wait' | 'write' | 'command' | 'webhook' | 'email'
export interface Step {
  type: StepType
  name?: string
  expr?: string
  when?: string
  then?: Step[]
  else?: Step[]
  prompt?: string
  fields?: { name: string; type?: 'text' | 'number' | 'bool'; choices?: string[]; description?: string }[]
  model?: string
  for?: string
  stream?: string
  attribute?: string
  scope?: 'server' | 'shared'
  to?: Target
  command?: string
  params?: Record<string, unknown>
  ttl?: string
  approval?: { within?: string; note?: string } // a person decides before the command is sent
  end?: { when?: string; params?: Record<string, unknown> } // takes back what a command with approval did
  url?: string
  method?: 'POST' | 'PUT'
  headers?: Record<string, string>
  body?: unknown
  emails?: string[]
  subject?: string
  text?: string
}
export interface AutomationSpec {
  source: ResourceSelector
  on?: 'data' | 'alarm'
  inputs?: Record<string, CalcInput>
  streams?: string[]
  when?: string
  mode?: 'change' | 'every'
  cooldown?: string
  maxPerHour?: number
  steps: Step[]
}
export interface Processor<S> {
  id: string
  workspaceId: string
  name: string
  spec: S
  enabled: boolean
  runs: number
  lastRunAt?: string
  lastError: string
}
export interface RunLogEntry {
  at: string
  step: string
  detail?: string
  error?: string
}
export interface Run {
  id: string
  resourceName: string
  ts: string
  status: 'queued' | 'waiting' | 'running' | 'done' | 'failed'
  attempts: number
  nextAt: string
  log: RunLogEntry[] | null
  error: string
  createdAt: string
  finishedAt?: string
}
export interface Trial {
  ts: string
  inputs: Record<string, unknown> | null
  holds: boolean
  members?: number
  streams?: Record<string, unknown>
  attributes?: Record<string, unknown>
  targets?: string[]
  steps?: RunLogEntry[]
  error?: string
  quality?: {
    from: string
    to: string
    reports: number
    cut?: boolean
    streams: (QualityShare & { stream: string; checks: { check: string; count: number; first: string; value: unknown }[] })[]
  }
}

// A picture from a camera; its bytes are read separately.
export interface CameraImage {
  id: string
  deviceId: string
  ts: string
  contentType: string
  size: number
  width: number
  height: number
  kept: boolean
  note: string
}
// How a traffic signal did, worked out from its event log.
export interface SignalPhase {
  phase: number
  greens: number
  greenSeconds: number
  gapOuts: number
  maxOuts: number
  forceOffs: number
  counted: boolean // it has a detector that counts arrivals
  cycles: number
  cycleSeconds: number
  cycleGreen: number
  vehicles: number
  onGreen: number
  onYellow: number
  onRed: number
  delaySeconds: number
  checked: number // greens that a stop line detector tells about
  failed: number
  walks: number
  walkWait: number
  walkWorst: number
}
export interface SignalLog {
  device: Device
  lastAt: string
  recorded: number // seconds
  phases: SignalPhase[]
}
// Where the weather of a road forecast comes from.
export type RoadSource = 'public' | 'nws' | 'airport' | 'own' | 'station' | 'between'
export interface RoadSetup {
  enabled: boolean
  weather?: RoadSource // empty for the one that did best here
  sensor?: number
  surface?: 'asphalt' | 'concrete'
  bridge?: boolean
  skyView?: number
  traffic?: number
  belowDepth?: number
  salt?: string // yes, no, or empty to learn it
  streams?: Record<string, string>
}
export interface RoadHour {
  time: string
  road: number
  roadRange: [number, number]
  condition: string
  grip: number
  gripRange: [number, number]
  ice: number // chance, 0 to 1
  air: number
  dew: number
  reason?: string
  unsalted?: string // what lies there if nobody salts, where that is frozen
}
export interface RoadForecast {
  source: RoadSource
  madeAt: string
  hours: RoadHour[]
  measured: boolean // the grip starts from a sensor's
  run?: string // when its weather forecast was made
  place?: string // whose it is, such as an airport
}
export interface RoadScore {
  source: RoadSource
  lead: number // hours
  n: number
  off: number // °C
  warm: number
  stayOff: number
  within: number // share
  coldHit: number
  coldMiss: number
  coldFalse: number
  gripN: number
  gripOff?: number
  airOff?: number // °C
}
export interface RoadReport {
  enabled: boolean
  setup?: RoadSetup
  at?: string
  problem?: string
  weatherProblem?: string
  forecasts: RoadForecast[]
  measured: { time: string; road?: number; air?: number; grip?: number; condition?: string }[]
  scores: RoadScore[]
  scoreDays: number
  used?: RoadSource // the one that alarms go by
  credits: Partial<Record<RoadSource, { text: string; url: string }>>
}
// Roads that are forecast stretch by stretch. Lists have an entry for each
// hour from `at` on.
export interface StretchPart {
  from: number // m
  to: number
  bridge?: boolean
  surface?: string
  skyView?: number
}
export interface StretchSetup {
  enabled: boolean
  length?: number // m
  surface?: string
  skyView?: number
  traffic?: number
  salt?: string
  parts?: StretchPart[]
}
export interface RoadStretch {
  from: number // m
  to: number
  line: [number, number][]
  bridge?: boolean
  concrete?: boolean
  sky: number
  height?: number // m
  km: number // to the nearest station, -1 if there is none
  road: number[]
  low: number[]
  high: number[]
  condition: string[]
  unsalted?: string[]
  grip: number[]
  ice: number[]
  air: number[]
  precip: number[]
  snow: number[]
  reason?: string[]
}
interface StretchState {
  enabled: boolean
  setup?: StretchSetup
  at?: string
  problem?: string
  note?: string
  soon: boolean
}
interface Credit { text: string; url: string }
export interface StretchReport extends StretchState {
  stretches: RoadStretch[]
  sureKm: number
  credits: Credit[]
}
export interface MapStretch {
  from: number
  to: number
  line: [number, number][]
  bridge?: boolean
  unsure?: boolean // no station near by
  codes: string // a digit for each hour, the place in conditions
  road: number[]
  ice: number[]
}
export interface MapRoad extends StretchState {
  id: string
  name: string
  workspaceId: string
  stretches: MapStretch[]
}
export interface StretchMap { roads: MapRoad[]; conditions: string[]; sureKm: number; credits: Credit[] }
// Fields: crops, the frost outlook for each and its days.
export interface CropStage { id: string; name: string; some?: number; most?: number }
export interface Crop {
  id: string
  name: string
  group: string
  stages: CropStage[]
  note?: string
  source: string
  url: string
  method: string
  base: number
  cap?: number
  water?: CropWater
}
// How a crop uses water, after FAO Irrigation and Drainage Paper 56.
export interface CropWater { kc: [number, number, number]; root: number; share: number; days: [number, number, number, number]; lives: boolean; own: boolean }
export interface Soil { id: string; name: string; holds: number; full: number }
export interface WaterSettings {
  enabled: boolean
  start: string
  full?: string
  short?: number
  soil?: string
  holds?: number
  fullAt?: number
  kc?: [number, number, number]
  root?: number
  share?: number
  days?: [number, number, number, number]
  height?: number
  windAt?: number
  rain?: string
  rainKind?: string
  sun?: string
  probe?: string
  probeStream?: string
  rate?: number
  use?: number
  most?: number
  valve?: string
  order?: string
  param?: string
  unit?: string
  pump?: string
  meter?: string
  counts?: string
  in?: string
}
export interface WaterAdvice {
  need: number // -1 season over, 0 enough, 1 soon, 2 tonight, 3 overdue
  on?: string
  net?: number
  give?: number
  minutes?: number
  capped?: boolean
  short: number
  limit: number
  until?: string
  next?: number
  rain?: number
  dry?: string
}
export interface WaterDay {
  day: string
  eto: number
  kc: number
  ks: number
  used: number
  rain: number
  water: number
  drained: number
  short: number
  limit: number
  holds: number
  root: number
  from: 'station' | 'forecast' | 'guess'
  soil?: number
  probe?: boolean
  byHand?: boolean
  over?: boolean
  ahead?: boolean
  noGauge?: boolean
}
export interface Watering {
  id: string
  fieldId: string
  valve: string
  status: 'planned' | 'sent' | 'running' | 'done' | 'failed' | 'missed' | 'skipped' | 'cancelled'
  startsAt: string
  seconds: number
  mm: number
  got?: number
  metered: boolean
  beganAt?: string
  endedAt?: string
  note?: string
  createdBy: string
  stoppedBy?: string
  createdAt: string
}
export interface FieldSoil {
  days: WaterDay[]
  missing: number
  advice?: WaterAdvice
  crop: CropWater
  holds: number
  full: number
  valve?: { id: string; name: string }
  meter?: { id: string; name: string }
  probe?: { id: string; name: string }
  canWater: boolean
  waterings: Watering[]
  problem?: string
}
export interface FieldSettings {
  enabled: boolean
  crop?: string
  cropName?: string
  stage?: string
  stageOn?: string
  some?: number // own limits, °C
  most?: number
  station?: string
  stream?: string
  low?: number
  weather?: string
  tz?: string
  since?: string
  method?: string
  base?: number
  cap?: number
  water?: WaterSettings
}
export interface FieldHour { time: string; air: number; wet: number; dew: number; wind: number; cloud: number }
export interface FrostOutlook {
  made: string
  hours?: FieldHour[]
  level: number
  low: number
  lowAt: string
  wet: number
  from?: string
  until?: string
  under: number
  sprinkle?: string
  raw: number
  offset: number
  station: number
  learned: number
  source: 'public' | 'nws' | 'own'
  place?: string
}
export interface Field {
  id: string
  name: string
  workspaceId: string
  setup?: FieldSettings
  area?: [number, number][]
  hectares?: number
  limits: { some?: number; most?: number }
  level: number // 0 to 3
  outlook?: FrostOutlook
  now?: { time: string; air: number; wet?: number; dew?: number; humidity?: number; wind?: number; low: number; level: number }
  problem?: string
  note?: string
  degrees?: number
  water?: WaterAdvice
  watering?: Watering
}
export interface FieldDay {
  day: string
  low?: number
  high?: number
  night?: number
  wet?: number
  under?: number
  some?: number
  said?: number
  raw?: number
  degrees?: number
  total?: number
  missing?: boolean
}
export interface FieldReport extends Field {
  station?: { id: string; name: string }
  day: string
  days: FieldDay[]
  missing: number
  score?: { nights: number; off: number; raw: number }
  canEdit: boolean
  soil?: FieldSoil
  credits: Credit[]
}

// Floods: places where water may reach a road. Heights are in metres.
export interface FloodSettings {
  enabled: boolean
  device: string
  stream: string
  reads?: 'level' | 'distance'
  unit?: string
  zero?: number
  road: number
  watch?: number
  lead?: number // minutes
  rain?: { device: string; stream: string; counts?: 'rate' | 'amount' | 'counter' }
}
export interface FloodState { time: string; height: number; below: number; rise: number; until?: string; level: number; since: string; better?: string }
export interface Flood {
  id: string
  name: string
  workspaceId: string
  setup?: FloodSettings
  state?: FloodState
  lost?: boolean
  rain?: { time: string; h1: number; h6: number; h24: number }
  problem?: string
  position?: [number, number]
}
export interface FloodEvent { began: string; last: string; ended: boolean; peak: number; peakAt: string; reached?: string; minutes: number; road: number; warned?: string }
export interface FloodReport extends Flood { names: Record<string, string>; events: FloodEvent[]; pending?: boolean; canEdit: boolean }

// Parking: streets and lots, how full they are and usually are.
export interface ParkingSettings {
  enabled: boolean
  spaces: number
  counts: 'spaces' | 'gates' | 'taken' | 'free'
  sensors?: Record<string, string> // labels
  device?: string
  stream?: string
  gates?: { device: string; stream: string; out?: boolean }[]
  counted?: { at: string; taken: number }
  almost?: number // % taken
  full?: number
  limit?: number // minutes
  from?: string
  to?: string
  days?: number[] // 1 is Monday
  tz?: string
}
export interface ParkingState { time: string; taken: number; known: number; free: number; used: number; level: number; since: string; silent?: number; over?: number; kinds?: Record<string, { free: number; known: number }> }
export interface Parking {
  id: string
  name: string
  workspaceId: string
  setup?: ParkingSettings
  state?: ParkingState
  problem?: string
  position?: [number, number]
}
export interface ParkingSpace { id: string; name: string; kind?: string; taken?: boolean; since?: string; seen?: string; until?: string; position?: [number, number] }
export interface ParkingUsual { used: number; full: number; days: number } // % taken, and % of the time full
export interface ParkingHour { hour: string; used: number; full: number; known: number; came: number }
export interface ParkingReport extends Parking {
  names: Record<string, string>
  spaces: ParkingSpace[]
  week: (ParkingUsual | null)[][] // from Monday, by hour
  hours: ParkingHour[]
  pending?: boolean
  canEdit: boolean
}

// Waste bins: how full they are, when they will be full, and a round.
export interface WasteSettings {
  enabled: boolean
  bins: Record<string, string> // labels
  stream: string
  empty?: number // what a sensor of distances reads
  full?: number
  limit?: number // % full
  ahead?: number // days
  start?: [number, number]
  tz?: string
}
export interface WasteState { time: string; bins: number; due: number; soon: number; full: number; silent: number; average: number }
export interface WasteArea { id: string; name: string; workspaceId: string; setup?: WasteSettings; state?: WasteState; problem?: string }
export interface WasteBin { id: string; name: string; known: boolean; fill: number; seen?: string; pace?: number; due?: string; emptied?: string; doubt?: number; position?: [number, number] }
export interface WasteReport extends WasteArea {
  bins: WasteBin[]
  round: { ahead: number; stops: string[]; nowhere: string[]; metres: number; all: number }
  emptied: { device: string; time: string; before: number; after: number; days?: number }[]
  pending?: boolean
  canEdit: boolean
}

// Buildings: when they are open, what runs although they are closed, and their
// energy.
export interface BuildingPoint { device: string; stream: string }
export interface BuildingItem extends BuildingPoint {
  over?: number
  kind: string
  fuel?: string
  power?: string
  unit?: string
  rating?: number
}
export interface BuildingMeter extends BuildingPoint { fuel: string; now?: boolean; unit: string }
export interface BuildingTariff { price?: number; unit?: string; carbon?: number }
export interface BuildingHours { days: number[]; from: string; to: string }
export interface BuildingException { from: string; to: string; open?: string; till?: string; note?: string }
export interface BuildingSettings {
  enabled: boolean
  type: string
  area?: number
  region?: string
  tz: string
  hours: BuildingHours[] | null
  holidays?: string[]
  exceptions?: BuildingException[]
  before: number
  after: number
  equipment?: BuildingItem[]
  room?: BuildingPoint
  heatTo?: number
  coolTo?: number
  outside?: BuildingPoint
  meters?: BuildingMeter[]
  tariffs?: Record<string, BuildingTariff>
  currency?: string
  limit?: { perArea: number; price?: number } // kg CO₂e per m² in a year, and what a tonne above it costs
  alone?: boolean
}
export interface Setpoint extends BuildingPoint { min: number; max: number; usual?: number }
export interface Room {
  name: string
  corners?: [number, number][] // from 0 to 1 across and down the drawing
  inside?: BuildingPoint
  low?: number
  high?: number
  setpoint?: Setpoint
  air?: BuildingPoint // its CO₂, if not from the device that measures its temperature
  airMax?: number
}
export interface RoomNow extends Room {
  temperature?: number
  at?: string
  old?: boolean
  set?: number
  co2?: number
  alarm?: string
  asked?: Approval
  changed?: Approval
}
export interface Floor<R extends Room = RoomNow> { id: string; name: string; rooms: R[]; width: number; height: number; drawnAt?: string }
export interface Floors { items: Floor[]; inUse: boolean; canEdit: boolean }
export interface BuildingFuel { id: string; name: string; units: { id: string; kwh: number }[]; carbon?: number }
export interface BuildingRegion { id: string; name: string; carbon: number; holidays: string[] | null }
export interface BuildingOptions {
  types: { id: string; name: string }[]
  kinds: string[]
  fuels: BuildingFuel[]
  regions: BuildingRegion[]
  holidays: { id: string; name: string }[]
}
export interface BuildingEpisode { start: string; end: string; hours: number; kwh: number }
export interface BuildingRunning extends BuildingPoint, BuildingEpisode { name: string; longer?: boolean }
export interface Building {
  id: string
  name: string
  workspaceId: string
  setup?: BuildingSettings
  open: boolean
  inUse: boolean
  next?: string
  running: BuildingRunning[]
  runningCost: (number | null)[]
  last: { days: number; used: number; off: number; lost: number; cost?: number; offCost?: number; lostCost?: number; carbon?: number; perArea?: number }
  change?: { days: number; used: number; usual: number; clear: boolean }
  problem?: string
  pending?: boolean
  floors?: boolean
}
export interface BuildingFinding {
  kind: 'always' | 'closed' | 'holidays' | 'early' | 'late'
  days?: number[]
  from?: string
  to?: string
  times: number
  of: number
  hours: number
  kwh: number
}
export interface BuildingEquipment extends BuildingItem {
  name: string
  week: ({ ran: number; off: number } | null)[][]
  findings: BuildingFinding[]
  episodes: BuildingEpisode[]
  used: number
  lost: number
  lostCost?: number
  hours: number
  since?: string
  sinceFirst?: boolean
}
export interface BuildingDayUse {
  day: string
  open: boolean
  known: number
  fuels: Record<string, { used: number; off: number }> | null
  outside?: number
  usual?: number
}
export interface BuildingReport extends Building {
  names: Record<string, string> | null
  equipment: BuildingEquipment[]
  baseline?: { closed: number; open: number; heat: number; cool: number; fit: number; days: number; spread: number }
  days: BuildingDayUse[]
  rates: Record<string, { cost?: number; carbon?: number }>
  coming: { day: string; open?: { start: string; end: string }[]; why?: string }[]
  today: string
  canEdit: boolean
}

export type EnergySum = Building['last']
// Tenants of a building, for its own people.
export interface TenantSettings { name: string; place?: string; area?: number; starts: string; ends?: string; meters: BuildingMeter[]; workspaceId?: string }
export interface Tenant extends TenantSettings { id: string; workspace?: string; there: boolean; last: EnergySum }
export interface Tenants {
  items: Tenant[]
  span: number
  whole: { days: number; used: number; rest: Record<string, number> } // of days when everything was counted; rest is without the tenants, by fuel
  names: Record<string, string>
  canEdit: boolean
}
export interface BuildingYear {
  year: number
  today: string
  currency: string
  months: (EnergySum & { from: string; to: string; of: number; fuels: Record<string, number> })[]
  fuels: { id: string; name: string; unit: string; kwh: number }[]
  limit?: { carbon: number; price: number } // kg CO₂e in a year
}
// A tenancy is what one tenant sees of itself.
export interface TenancyItem { id: string; building: string; name: string; place?: string; starts: string; ends?: string }
export interface Tenancy extends TenancyItem {
  area?: number
  tz: string
  currency: string
  span: number
  last: EnergySum
  before: EnergySum
  months: (EnergySum & { month: string; of: number; fuels: Record<string, { used: number; off: number }> })[]
  days: BuildingDayUse[]
  today: string
  shape: { open: (number | null)[]; closed: (number | null)[] } // kW in each hour of the day
  rates: BuildingReport['rates']
  baseline?: BuildingReport['baseline']
  change?: Building['change']
  meters: number
  pending: boolean
  watched: boolean
}

// Winter maintenance: routes, the advice for each and the record of both.
export type WinterMaterial = 'salt' | 'brine' | 'sand'
export interface WinterSetup {
  enabled: boolean
  roads: string[]
  lanes?: number
  target?: 'bare' | 'wheels' | 'snow'
  trucks?: number
  load?: number // t
  speed?: number // km/h
  round?: number // hours, 0 or left out is worked out
  salt: boolean
  brine?: boolean
  sand?: boolean
  dry?: boolean
}
export interface WinterPart { road: string; from: number; to: number } // m
export interface WinterAct {
  at: string
  hours: number
  plow: boolean
  material?: WinterMaterial
  rate?: number // kg on a km of lane
  litres?: number // of brine on a km of lane
  whole: boolean
  parts?: WinterPart[]
  laneKm: number
  kg?: number
  why: { kind: string; temp: number; water: number; from: string; condition: string; snowCm?: number; least?: number; most?: number; cold?: boolean; noHelp?: boolean }
}
export interface WinterOption {
  key: 'advised' | 'now' | 'wait' | 'plow' | 'nothing'
  wait?: number
  same?: boolean
  acts: WinterAct[]
  hours: { good: number; snow: number; ice: number; grip: number }[]
  bad: number // hours
  ice: number
  salt: number // t
  sand: number
  laneKm: number
}
export interface WinterRoute {
  id: string
  name: string
  workspaceId: string
  setup?: WinterSetup
  at?: string
  problem?: string
  note?: string
  km?: number
  round?: number
  options?: WinterOption[]
  risk?: { at: string; chance: number }
}
export interface WinterRate { kind: string; from: number; to: number; least: number; most: number }
export interface WinterGuide { rates: WinterRate[]; sand: number; plough: number; between: number }
export interface WinterRouteReport extends WinterRoute {
  roads: { id: string; name: string; km?: number; forecast: boolean }[]
  guide: WinterGuide
  canEdit: boolean
  credits: Credit[]
}
export interface WinterEntry {
  id: string
  kind: 'advice' | 'done'
  at: string
  again?: string
  act: WinterAct
  decision?: 'follow' | 'change' | 'decline'
  note?: string
  by?: string
  saidAt?: string
  served?: { plowed: number; treated: number; kg: number; litres?: number; first?: string }
}
export interface WinterLog {
  items: WinterEntry[]
  sums: { advisedKg: number; spreadKg: number; recordedKg: number; advised: number; followed: number; changed: number; declined: number; vehicleKm: number; amountKnown: boolean }
  more: boolean
}
export interface WinterGuideReport { guide: WinterGuide & { workspace?: string; updatedBy?: string; updatedAt?: string }; usual: WinterGuide; canEdit: boolean }
export interface RoadFile {
  roads: { name: string; km: number; bridges: number; id?: string; skipped?: string }[]
  nameless: number
  created: number
}
// Public stations that can become devices.
export interface FeedSource {
  id: string
  name: string
  about: string
  every: number // seconds
  credit: string
  creditUrl: string
}
export interface FeedStation {
  id: string
  name: string
  lat: number
  lon: number
  kind: string
  owner?: string
}
// The public station that a device is read from; feed is null for our own.
// How a device sends its data.
export interface DeviceConnection {
  how: 'station' | 'node' | 'edge' | 'lorawan' | 'tracker' | 'integration' | 'itself'
  tokenAt?: string
  via?: 'mqtt' | 'http' | 'integration' | 'tracker'
  viaAt?: string
  refused: { ts: string; reason: string }[]
  server: string
  network?: string // the server's address in its network, when it was opened as localhost
  mqtt?: { addr?: string; tlsAddr?: string }
  topics: { streams: string; attributes: string; commands: string; results: string; shared: string; images: string }
  lorawan?: { region: string; addr: string }
  profile?: { typeId: string; typeName: string; has: boolean; differs: ('edge' | 'lorawan' | 'times')[] }
}
export interface DeviceFeed {
  feed: { source: string; station: string; checkedAt?: string; problem?: string } | null
  from?: FeedSource
  units?: Record<string, string>
}

// The weather radar on maps.
export type RadarPicture = 'rain' | 'snow' | 'type' | 'reflectivity'
export interface RadarFrame {
  id: string
  time: string
  ahead?: boolean // where it is going, not seen yet
  plain?: boolean // does not tell rain from snow
}
export interface RadarInfo {
  enabled: boolean
  source: '' | 'eccc' | 'nexrad' | 'off' // what the workspace chose
  pictures: RadarPicture[] | null
  problem?: string
  frames: RadarFrame[]
  scales: Record<RadarPicture, { color: string; from?: number; kind?: string }[]>
  maxZoom: number
  credit: string
  creditUrl: string
}
export interface RadarSetup {
  enabled: boolean
  within?: number // km
  from?: string
}
// What the radar has for one device or road.
export interface RadarWatch {
  available: boolean
  off?: boolean // by the workspace
  usual: { within?: number; from?: string } // limits of the workspace
  enabled: boolean
  setup?: RadarSetup
  at?: string
  problem?: string
  soon: boolean
  freezing: boolean
  outlook?: { kind: string; unit: string; moments: { time: string; rate: number; strength: number }[]; when?: string; now: boolean; freezing: boolean }
  credit: string
  creditUrl: string
}

// Official weather alerts.
export interface AlertWords {
  name: string
  headline?: string
  text: string
  instruction?: string
  area: string
  severity?: string
  issuer: string
}
export interface AlertPlace {
  id: string
  name: string
  kind: 'device' | 'asset'
  workspaceId: string
  acts: boolean
}
export interface WeatherAlert {
  id: string
  source: string
  level: number // 1 minor to 4 extreme
  hazard: string
  certainty?: string
  words: Record<string, AlertWords>
  url?: string
  sent: string
  begins?: string
  until?: string
  gone?: boolean
  places?: AlertPlace[]
}
export interface MapAlert {
  id: string
  source: string
  level: number
  hazard: string
  words: AlertWords
  begins?: string
  until?: string
  places: number
  shape: [number, number][][][] // longitude first
}
export interface AlertSource {
  id: string
  name: string
  covers: string
  languages: string
  credit: string
  creditUrl: string
  page: string
  readAt?: string
  problem?: string
  late?: boolean
  pending?: number // alerts whose area is not read yet
}
export interface WeatherAlerts {
  available: boolean
  enabled: boolean
  chosen?: boolean // of one place: alerts act for it
  language: string
  items: WeatherAlert[]
  sources: AlertSource[]
}
export interface WeatherSettings {
  alerts: {
    enabled: boolean
    sources?: string[]
    regions?: string[]
    skip?: string[]
    from?: number
    within?: number
    language?: string
    places: { assets: boolean; devices: boolean; labels?: Record<string, string> }
    begun?: boolean
    alarm: { from?: number }
    notify: { from?: number; emails?: string[]; ended?: boolean }
  }
  radar: { source?: string; within?: number; from?: string }
}
export interface WeatherSetup {
  alertsAvailable: boolean
  radarAvailable: boolean
  usRadarAvailable: boolean
  mail: boolean
  own: boolean
  from?: { id: string; name?: string } // the workspace above that these come from
  canEdit: boolean
  settings: WeatherSettings
  mailProblem?: string
  sources: AlertSource[]
  regions: { id: string; name: string; source: string }[]
  hazards: { id: string; name: string }[]
}
export interface WeatherPreview {
  unread: string[]
  alerts: number
  sites: number
  chosen: number
  alarms: number
  mails: number
  rows: { name: string; level: number; places: number }[]
}
export interface SignalDetector {
  detector: number
  phase: number
  use: 'arrivals' | 'stop_line'
  seconds?: number
}
export interface SignalGreen {
  phase: number
  start: number
  seconds: number
  split: number
  why?: 'gap_out' | 'max_out' | 'force_off'
  walk?: boolean
  pattern?: number
  failed?: boolean
}
// Times are in milliseconds since from.
export interface SignalReport {
  from: string
  to: string
  recorded: number
  phases: SignalPhase[]
  greens: SignalGreen[]
  preempts: number
  phase?: number
  cycles?: { red: number; green: number; yellow: number; end: number }[]
  arrivals?: number[]
  bins?: { start: number; green: number; yellow: number; red: number }[]
  setup: SignalDetector[]
  problem?: string
}
export interface Camera {
  device: Device
  latest: CameraImage | null
}
export interface CameraUse {
  keepDays: number | null // null follows the default, 0 is for good
  defaultKeepDays: number
  count: number
  bytes: number
}
export interface ImageQuery {
  from?: string
  to?: string
  after?: string // the next of an earlier page
  order?: 'oldest'
  kept?: boolean
  limit?: number
}

export type WidgetType = 'value' | 'chart' | 'table' | 'alarms' | 'text' | 'diagram' | 'gauge' | 'status' | 'map' | 'control' | 'loop' | 'camera' | 'approvals' | 'incidents'
export interface Threshold {
  value: number
  label?: string
  color?: string
}
export interface Control {
  label: string
  kind: 'button' | 'switch' | 'number'
  target?: 'command' | 'attribute'
  name: string
  params?: unknown
  param?: string
  stream?: string
  min?: number
  max?: number
  step?: number
  unit?: string
  confirm?: boolean
  reason?: boolean // ask why, for the operator log
  ttl?: string // how long the device has to collect it
}
// A control loop of a controller; all but the numbers and units are streams.
export interface Loop {
  value: string
  setpoint: string
  output?: string
  auto?: string // on in automatic
  manual?: string // or on in manual
  min?: number
  max?: number
  outputMin?: number
  outputMax?: number
  outputUnit?: string
  change?: ('setpoint' | 'mode' | 'output')[]
  reason?: boolean
}
export interface WidgetOptions {
  loop?: Loop
  unit?: string
  decimals?: number
  fn?: string
  text?: string
  svg?: string
  bindings?: unknown[]
  clicks?: unknown[]
  style?: string
  stack?: boolean
  bucket?: string
  compare?: string
  right?: string[]
  rightUnit?: string
  thresholds?: Threshold[]
  min?: number
  max?: number
  rules?: string
  lat?: string
  lon?: string
  trail?: boolean
  assets?: boolean // map: assets with the labels too
  incidents?: boolean // map: also show open incidents
  radar?: boolean // map: the weather radar on top
  alerts?: boolean // map: official weather alerts
  overview?: boolean // map: also on the Overview page of the workspace
  staleAfter?: string // older readings are shown as old
  names?: Record<string, string> // table, value: what to call the readings
  controls?: Control[]
  groupBy?: string
  live?: boolean
}
// Opens a page; set picks label values by variable name.
export interface PageLink {
  page: string
  set?: Record<string, string>
}
export interface DashboardPage {
  id: string
  name: string
  hidden?: boolean
}
export interface Widget {
  id: string
  type: WidgetType
  title?: string
  x: number
  y: number
  w: number
  h: number
  source: { deviceId?: string; variable?: string; labels?: Record<string, string> }
  streams?: string[]
  options?: WidgetOptions
  page?: string
  open?: PageLink
}
export interface DashboardVariable {
  name: string
  title?: string
  labels: Record<string, string>
  by?: string // picks a value of this label instead of a device
}
export interface DashboardSpec {
  range?: string
  staleAfter?: string // for tiles without their own
  timezone?: string
  pages?: DashboardPage[]
  variables?: DashboardVariable[]
  widgets: Widget[]
}
export interface Dashboard {
  id: string
  ownerWorkspace: string
  name: string
  labels: Record<string, string>
  spec: DashboardSpec
  updatedAt: string
  access: 'owner' | 'shared'
  canEdit: boolean
  public?: boolean
}
export interface LatestRow {
  device: Device
  access: 'owner' | 'shared'
  streams: Record<string, Point>
}
export interface Bucket {
  ts: string
  value: number
  min: number
  max: number
  count: number
  suspect?: number // how many were marked; bad ones count nowhere else
  bad?: number
}

// How long a stream was in one category, from an interval's start on.
export interface SortRule {
  op: string
  value?: number | string | boolean
}
export interface StateTime {
  ts: string
  rule?: number // which rule fits
  value?: number | string // the reading itself, when asked without rules
  seconds: number
}

export interface AlarmSpec {
  source: Source
  except?: Record<string, string> // devices with all of these labels are left out
  assets?: boolean // also watch assets with the labels, such as stretches of road
  condition: { op: string; value: number }
  for?: string
  severity: string
  notify: { webhook?: string; headers?: Record<string, string>; emails?: string[]; callList?: string }
}

// People to text and call about alarms, one after the other.
export interface CallPerson {
  name: string
  phone: string
  text: boolean
  call: boolean
}
export interface CallListSpec {
  people: CallPerson[]
  wait?: string
  rounds: number
  perHour: number
}
export interface CallList {
  id: string
  workspaceId: string
  workspaceName?: string
  name: string
  spec: CallListSpec
  canEdit: boolean
  rules: string[]
}
export interface PhoneService {
  account: string
  key?: string
  from: string
  url?: string
  reachable?: boolean
}
export interface CallLists {
  items: CallList[]
  /** Lists that alarm rules ask for and that do not exist, with those rules. */
  missing: Record<string, string[]>
  canEdit: boolean
  canSetUp: boolean
  secrets: boolean
  publicUrl: string
  service?: { own: boolean; from: string; reachable: boolean; workspaceName?: string; settings?: PhoneService }
}
export interface CallMessage {
  person: string
  phone: string
  way: 'text' | 'call'
  kind: 'alarm' | 'more' | 'taken' | 'over' | 'test'
  body: string
  status: string
  failed?: boolean
  error?: string
  sentAt?: string
  answered?: string
}
export interface CallRun {
  id: string
  listId: string
  listName: string
  test?: boolean
  startedAt: string
  state: 'calling' | 'taken' | 'nobody' | 'over'
  nextAt?: string
  next?: string
  takenBy?: string
  takenAt?: string
  note?: string
  alarms: string[]
  messages: CallMessage[]
}
export interface AlarmRule {
  id: string
  workspaceId: string
  name: string
  spec: AlarmSpec
  enabled: boolean
}
export interface Alarm {
  id: string
  ruleId: string
  ruleName: string
  workspaceId: string
  workspaceName: string
  resourceId: string
  resourceName: string
  severity: string
  raisedAt: string
  raiseValue?: number
  suspect?: boolean // raised by a suspect reading
  unsure?: boolean // open, but the newest reading is bad
  clearedAt?: string
  ackedAt?: string
  ackedByName?: string
  ackNote?: string
  shelved?: { id: string; until: string; reason: string; setBy: string }
  silent?: boolean // it says that nothing comes
  // While it is open: the alarm that likely explains it, and what it affects.
  cause?: { id: string; ruleName: string; resourceId: string; resourceName: string; severity: string; raisedAt: string }
  affects?: { names: string[]; more?: number; hidden?: number }
  about?: { source: string; alertId: string; issuer: string; headline?: string; text: string; area: string; until?: string; url?: string } // the official weather alert behind it
}

// How devices and assets hang together. An end that is not shared with the
// caller is null.
export type RelationKind = 'contains' | 'feeds' | 'measures' | 'controls' | 'serves'
export interface Relation {
  id: string
  from: string | null
  to: string | null
  kind: RelationKind
  medium?: string
  startsAt: string
  endsAt?: string
  note?: string
  canEdit: boolean
}
export interface Thing {
  id: string
  name: string
  kind: 'device' | 'asset'
  type?: string
  workspaceId: string
  alarm?: string // the severity of its worst open alarm
}
export interface Relations {
  items: Relation[]
  things: Record<string, Thing>
  cut?: boolean
}
export interface Affected extends Partial<Omit<Thing, 'kind'>> {
  via: RelationKind
  medium?: string
  from: string | null
  depth: number
  partly?: boolean
}
export interface Affects {
  items: Affected[]
  hidden: number
  cut: boolean
  causes: Alarm[]
}
export interface RelationSuggestion {
  from: Thing
  to: Thing
  kind: RelationKind
  medium?: string
  why: string
}

export interface Member {
  workspaceId: string
  userId: string
  email: string
  role: string
}
export interface Invite {
  id: string
  workspaceId: string
  workspaceName: string
  email: string
  role: string
  createdAt: string
  expiresAt: string
}
export interface SharedLink {
  workspace: string
  expiresAt?: string
  truncated: boolean
  items: { id: string; name: string; streams: Record<string, Point> }[]
  // Set instead of items when the link shows a dashboard.
  dashboard?: { name: string; spec: DashboardSpec }
  devices?: { id: string; kind?: 'asset'; name: string; labels: Record<string, string> }[]
  map?: { tiles: string; attribution: string }
}

export interface User {
  id: string
  email: string
  name: string
  isAdmin: boolean
  createdAt: string
}
export interface UserRow extends User {
  hasPassword: boolean
  twoFactor: boolean
  disabled: boolean
  lastSeenAt?: string
}
export interface Branding {
  name: string
  logoUrl?: string
  primaryColor?: string
  supportEmail?: string
  footer?: string
  hosts?: Record<string, Omit<Branding, 'hosts'>>
}
export interface Quota {
  workspaceId?: string
  maxDevices?: number | null
  maxDashboards?: number | null
  maxFlows?: number | null
  maxPointsPerDay?: number | null
  maxImageMB?: number | null
}
export interface SignupSettings {
  enabled: boolean
  allowedDomains: string[]
  quota: Quota
  requireVerification?: boolean
}
export interface Attribute {
  scope: 'server' | 'shared' | 'client'
  key: string
  value: unknown
  updatedAt: string
}
export interface UsageDay {
  day: string
  pointsIn: number
  notifications: number
}
export interface Secret {
  workspaceId: string
  name: string
  updatedAt: string
}
export interface ConverterSpec {
  preset?: '' | 'ttn' | 'chirpstack' | 'traccar'
  items?: string
  device?: string
  match?: string
  time?: string
  values?: string
  fields?: Record<string, string>
  prefix?: string
  createDevices?: boolean
  deviceType?: string
  labels?: Record<string, string>
  verify?: { header: string; secret: string }
  remote?: string
  app?: string
  downlink?: { kind: 'ttn' | 'chirpstack' | 'webhook'; url: string; secret?: string; webhook?: string }
  fetch?: { url: string; every: number; headers?: Record<string, string> } // every is in seconds
}
// Edge nodes whose devices are set up in the app.
export interface EdgeNode {
  id: string
  name: string
  workspaceId: string
  seenAt?: string
  revision: string // of what it should use
  devices: number
  report?: {
    version: string
    revision: string // of what it uses
    allowWrites: boolean
    problem?: string
    devices: Record<string, { problem?: string; lastPoll?: string; lastError?: string; backlogBytes?: number }>
    file: { kind: string; name: string; address: string; lastPoll?: string; lastError?: string }[] | null
    rules?: string[]
  }
}
export interface EdgeDevice {
  id: string
  deviceName: string
  workspaceId: string
  nodeId: string
  section: string
  name: string
  spec?: Record<string, any> // for admins
  enabled: boolean
  fromFile: boolean // taken over from its configuration file
  updatedBy: string
  updatedAt: string
}
// A device that it reads as its configuration file says.
export interface EdgeFileDevice {
  section: string
  name: string // in the file
  spec?: Record<string, any> // for admins
  reason?: string // why the app can't take it over
  rules?: string[] // of the file that use it
  deviceId?: string
  deviceName?: string
  workspaceId?: string
  canTake: boolean
}
export interface EdgeResult {
  values?: Record<string, unknown>
  lines?: string[]
  errors?: string[]
  found?: { name: string; spec: Record<string, any> }[]
}
export interface EdgeDeviceNew {
  section: string
  spec: Record<string, any>
  enabled?: boolean
  deviceId?: string
  fromFile?: boolean
  name?: string
  workspaceId?: string
  labels?: Record<string, string>
  deviceTypeId?: string
}

export interface Integration {
  id: string
  workspaceId: string
  name: string
  spec: ConverterSpec
  enabled: boolean
  received: number
  lastSeenAt?: string
  lastError: string
}
export interface ReportSpec {
  kind?: 'wind' | 'delivery'
  deviceId?: string
  labels?: Record<string, string>
  streams?: string[]
  period: 'day' | 'week' | 'month'
  at?: string
  weekday?: number
  timezone?: string
  recipients: string[]
  title?: string
  format?: 'csv' | 'pdf' | 'both'
  every?: string
  downAfter?: string
  lateAfter?: string
  targets?: { delivery?: number; uptime?: number; feed?: number }
}
export interface Report {
  id: string
  workspaceId: string
  name: string
  spec: ReportSpec
  enabled: boolean
  nextRunAt: string
  lastRunAt?: string
  lastError: string
}
export interface Pack {
  name: string
  title: string
  description: string
  label: string
}
export interface Command {
  id: string
  deviceId: string
  name: string
  params: Record<string, unknown>
  status: 'queued' | 'sent' | 'succeeded' | 'failed' | 'expired' | 'cancelled'
  rolloutId?: string
  createdAt: string
  sentAt?: string
  doneAt?: string
  expiresAt: string
  result?: unknown
  error?: string
  reason?: string
}
export interface ApprovalCommand {
  id: string
  deviceId: string
  status: Command['status']
  error?: string
  result?: unknown
}
// A command that an automation proposes, or sent without asking, and what became of it.
export interface Approval {
  id: string
  workspaceId: string
  automationId?: string
  automationName: string
  resourceId?: string
  resourceName: string
  resourceKind?: string
  note: string
  values: Record<string, unknown>
  command: string
  params: Record<string, unknown> | null
  targets: { id: string; name: string }[]
  status: 'pending' | 'approved' | 'rejected' | 'withdrawn' | 'expired' | 'sent'
  createdAt: string
  expiresAt: string
  decidedAt?: string
  decidedBy?: string
  reason?: string
  sentParams?: Record<string, unknown> | null
  commands: ApprovalCommand[]
  canDecide: boolean
  // What it did can be taken back while it is in effect.
  endWhen?: string
  lastsUntil?: string
  endedAt?: string
  endedBy?: string // missing when no person did it
  endReason?: string
  endCommands?: ApprovalCommand[]
  showing?: Record<string, boolean> // by device, once it has reported
  // Missing when an automation proposed it, and not a person.
  askedBy?: string
  second?: boolean // somebody else has to approve it
  mine?: boolean
  backAt?: string // when it goes back, to what undo says
  undo?: Record<string, unknown> | null
}
// Automatic commands are kept off a device until then.
export interface Hold {
  deviceId: string
  deviceName: string
  until: string
  reason?: string
  setBy: string
  setAt: string
  incident?: { id?: string; number: number } // it uses the device; no ID when that is another workspace's
}

// One event that people respond to.
export type IncidentSeverity = 'minor' | 'intermediate' | 'major'
export type IncidentTime = 'confirmed' | 'responded' | 'lanesOpen' | 'cleared'
export interface Incident {
  id: string
  workspaceId: string
  number: number
  title: string
  kind: string
  severity: IncidentSeverity
  location: string
  lanes: string
  labels: Record<string, string>
  lat?: number
  lon?: number
  resourceId?: string
  resourceName?: string
  alarmId?: string
  createdAt: string
  createdBy: string
  startedAt: string
  confirmedAt?: string
  respondedAt?: string
  lanesOpenAt?: string
  clearedAt?: string
  closedAt?: string
  closedBy?: string
  outcome?: 'resolved' | 'false-alarm' | 'duplicate'
  active: number // devices that do something for it now
  sharedBy?: string // the workspace that shares it, if it is not one's own
}
// How an incident is shared with another workspace.
export interface IncidentShare {
  id: string
  workspaceId: string
  workspaceName: string
  response: boolean
  notes: boolean
  expiresAt?: string
  createdAt: string
  createdBy: string
  endedAt?: string
  endedBy?: string
}
export interface IncidentPartner {
  workspaceId: string
  name: string
  addedAt: string
  addedBy: string
}
export interface IncidentInput {
  title?: string
  kind?: string
  severity?: IncidentSeverity
  location?: string
  lanes?: string
  labels?: Record<string, string>
  position?: number[]
  startedAt?: string
  resourceId?: string
  alarmId?: string
  times?: Partial<Record<IncidentTime, string | null>>
}
export interface IncidentAction {
  id: string
  planName?: string
  title: string
  deviceId?: string
  deviceName: string
  command: string
  params: Record<string, unknown>
  undo?: Record<string, unknown>
  createdAt: string
  createdBy: string
  sentAt: string
  renewals: number
  lastsUntil?: string
  endedAt?: string
  endedBy?: string // missing when no person did it
  endReason?: string
  sent?: ApprovalCommand
  end?: ApprovalCommand
  active: boolean
  showing?: boolean
}
export interface PlanContact {
  name: string
  role?: string
  phone?: string
  email?: string
}
export interface IncidentTask {
  id: string
  planName?: string
  title: string
  contact?: PlanContact
  doneAt?: string
  doneBy?: string
  result?: string
}
export interface IncidentDetail extends Incident {
  canEdit: boolean
  actions: IncidentAction[]
  tasks: IncidentTask[]
  log: { id: number; at: string; by?: string; kind: 'note' | 'status' | 'change' | 'action' | 'task' | 'share'; text: string; shared?: boolean; from?: string }[]
  plans: { id: string; name: string; about?: string; suggested: boolean }[]
  alarm?: Alarm
  shares?: IncidentShare[] // only for the owner
  shared?: { by: string; with: string; response: boolean; notes: boolean; expiresAt?: string } // only for the others
}

// A stretch of road where people work.
export type WorkState = 'planned' | 'active' | 'overdue' | 'ended' | 'cancelled'
export interface WorkLane {
  type: string
  status: string
}
export interface WorkZoneSpec {
  description?: string
  roads?: string[]
  direction?: string
  path: [number, number][]
  starts: string
  ends?: string
  beganAt?: string
  endedAt?: string
  cancelled?: boolean
  lanes?: WorkLane[]
  impact?: string
  moves?: string
  work?: string[]
  workers?: boolean
  workersAt?: string
  speedKph?: number
  from?: string
  to?: string
  devices?: string[]
  publish?: boolean
}
export interface WorkZone {
  id: string
  ownerWorkspace: string
  name: string
  labels: Record<string, string>
  spec: WorkZoneSpec
  state: WorkState
  effect: string
  sharedBy?: string
  updatedAt: string
}
export interface WorkZoneDetail extends WorkZone {
  canEdit: boolean
  devices: { id: string; name: string }[]
}
export interface MapWorkZone {
  id?: string // missing for those of feeds
  name: string
  state: WorkState
  effect: string
  path: [number, number][]
  starts: string
  ends?: string
  description?: string
  workers?: boolean
  lanes?: WorkLane[]
  from?: string
}
// The feed of work zones a workspace publishes, and those it reads.
export interface WorkZoneOutput {
  token: string // empty for viewers
  publisher: string
  contactName: string
  contactEmail: string
  publicDomain: boolean
  readAt?: string
}
export interface WorkZoneSource {
  id: string
  workspaceId: string
  name: string
  url?: string // only for admins
  area?: number[]
  enabled: boolean
  checkedAt?: string
  readAt?: string
  problem?: string
  publisher?: string
  version?: string
  skipped?: number
  zones: number
}
export interface PlanAction {
  title: string
  to?: Target
  command: string
  params?: Record<string, unknown>
  undo?: Record<string, unknown>
  ttl?: string
}
export interface PlanSpec {
  about?: string
  kinds?: string[]
  from?: IncidentSeverity
  actions?: PlanAction[]
  tasks?: string[]
  contacts?: PlanContact[]
}
export interface ResponsePlan {
  id: string
  workspaceId: string
  name: string
  spec: PlanSpec
  enabled: boolean
  updatedAt: string
}
// What a plan would send to one device.
export interface ProposedAction {
  title: string
  command: string
  params?: Record<string, unknown>
  undo?: Record<string, unknown>
  ttl?: string
  deviceId?: string
  deviceName?: string
  problem?: string
  inUse?: { id?: string; number: number }
  shows?: string
}
export type SendAction = Pick<ProposedAction, 'title' | 'command' | 'params' | 'undo' | 'ttl' | 'deviceId'>
// Whether an automation asks first, for one of the devices it runs on.
export interface Automatic {
  automationId: string
  automationName: string
  workspaceId: string
  enabled: boolean
  resourceId: string
  resourceName: string
  labels: Record<string, string> | null
  commands: { command: string; params: Record<string, unknown> | null }[]
  targets: number
  automatic: boolean
  setBy?: string
  setAt?: string
  canSet: boolean
}
export interface Firmware {
  id: string
  workspaceId: string
  name: string
  version: string
  notes: string
  size: number
  sha256: string
  createdAt: string
}
export interface Rollout {
  id: string
  workspaceId: string
  firmwareId: string
  name: string
  labels: Record<string, string>
  waveSize: number
  waveEverySeconds: number
  maxFailurePct: number
  status: 'running' | 'paused' | 'done' | 'cancelled'
  currentWave: number
  waveStartedAt?: string
  pauseReason: string
  createdAt: string
  counts: Record<string, number>
  waves: number
}
export interface RolloutTarget {
  deviceId: string
  name: string
  wave: number
  status: string
  commandId?: string
  error?: string
}
export interface NewRollout {
  name: string
  firmwareId: string
  labels: Record<string, string>
  waveSize?: number
  waveEvery?: string
  maxFailurePct?: number
}

export type LoginResult = { token: string; user: User } | { challenge: string; methods: string[] }

export interface Point {
  ts: string
  value: unknown
  scope?: string // of an attribute
  mark?: 'good' | 'suspect' | 'bad' // not there when nothing checked it
  checks?: string[]
}

const TOKEN_KEY = 'signalsmesh.token'
export const auth = {
  get token() {
    return localStorage.getItem(TOKEN_KEY) ?? ''
  },
  set(token: string) {
    localStorage.setItem(TOKEN_KEY, token)
  },
  clear() {
    localStorage.removeItem(TOKEN_KEY)
  },
}

export class ApiError extends Error {
  constructor(
    message: string,
    public status: number,
  ) {
    super(message)
  }
}

export interface LoRaField {
  stream: string
  offset: number
  type: string
  bit?: number
  scale?: number
  add?: number
}

export interface LoRaCodec {
  format: '' | 'hex' | 'cayenne' | 'fields'
  fields?: LoRaField[]
  ports?: number[]
}

export interface LoRaDevice {
  deviceId: string
  mode: 'otaa' | 'abp'
  devEui: string
  joinEui: string
  devAddr: string
  joined: boolean
  fcntUp: number
  fcntDown: number
  relaxFCnt: boolean
  codec: LoRaCodec
  joinedAt?: string
  lastSeen?: string
  lastRssi?: number
  lastSnr?: number
  lastGateway?: string
  class: 'A' | 'C'
  adr?: { dr: number; txPower: number; pending: boolean; history: number } | null
}

export interface LoRaDeviceInput {
  devEui: string
  joinEui?: string
  appKey?: string
  devAddr?: string
  nwkSKey?: string
  appSKey?: string
  relaxFCnt?: boolean
  class?: 'A' | 'C'
  codec?: LoRaCodec
}

export interface Gateway {
  eui: string
  workspaceId: string
  name: string
  lastSeen?: string
  lastAddr?: string
  createdAt: string
}

export interface PlanItem {
  kind: string
  name: string
  action: 'create' | 'update' | 'unchanged'
}

// reportFile fetches a report's PDF, or the log of a delivery report, for the last full period or the present one so far.
export async function reportFile(id: string, what: 'pdf' | 'log', current = false): Promise<Blob> {
  const res = await fetch(`/api/v1/reports/${id}/${what}${current ? '?current=true' : ''}`, { headers: { Authorization: `Bearer ${auth.token}` } })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new ApiError(body.error ?? `Request failed (${res.status})`, res.status)
  }
  return res.blob()
}

// floorPicture fetches the drawing of a floor.
export async function floorPicture(building: string, f: Pick<Floor, 'id' | 'drawnAt'>): Promise<Blob> {
  const res = await fetch(`/api/v1/buildings/${building}/floors/${f.id}/picture?at=${encodeURIComponent(f.drawnAt ?? '')}`, { headers: { Authorization: `Bearer ${auth.token}` } })
  if (!res.ok) throw new ApiError('The drawing could not be read.', res.status)
  return res.blob()
}

// Text endpoints (YAML export and apply).
export async function requestText(path: string, init?: RequestInit): Promise<string> {
  const res = await fetch(path, { ...init, headers: { Authorization: `Bearer ${auth.token}`, ...(init?.headers ?? {}) } })
  const text = await res.text()
  if (!res.ok) {
    let msg = `Request failed (${res.status})`
    try {
      msg = JSON.parse(text).error ?? msg
    } catch {
      /* not JSON */
    }
    throw new ApiError(msg, res.status)
  }
  return text
}

// Vehicles and the roads they serve.
export type VehicleState = 'moving' | 'stopped' | 'parked' | 'quiet' | 'none'
export interface VehicleInput {
  stream: string
  scale?: number
  offset?: number
  invert?: boolean
  signed?: boolean
}
export interface VehicleSetup {
  kind?: string
  plate?: string
  inputs?: Record<string, VehicleInput>
}
export interface Tracker {
  imei: string
  seenAt?: string
  values?: Record<string, number>
  problem?: string
}
export interface Vehicle {
  device: Device
  setup?: VehicleSetup // only for members, like tracker
  problem?: string
  tracker?: Tracker
  state: VehicleState
  at?: string
  lat?: number
  lon?: number
  speed?: number
  heading?: number
  ignition?: boolean
  plow?: boolean
  spread?: boolean
  rate?: number
  liquid?: number
  material?: string
}
export interface WorkDone {
  plowedKm: number
  treatedKm: number
  kg: number
  litres: number
}
export interface Trip extends WorkDone {
  start: string
  end: string
  from: [number, number]
  to: [number, number]
  km: number
  topSpeed: number
  ongoing?: boolean
}
export interface TrackStep {
  t: string
  lat: number
  lon: number
  speed?: number
  plow?: boolean
  spread?: boolean
  gap?: boolean
}
export interface RoadSide {
  plowedAt?: string
  treatedAt?: string
  plowedShare: number
  treatedShare: number
  lastPass?: string
}
export interface ServedRoad {
  road: Device
  path: [number, number][]
  oneWay?: boolean
  service: { length: number; along: RoadSide; against?: RoadSide }
  plowedAt?: string // all of it, in both directions
  treatedAt?: string
  sums: WorkDone & { passes: number }
  lastVehicle?: string
  lastPass?: string
}
export interface RoadPass {
  vehicleId: string
  vehicle?: string
  back: boolean
  start: string
  end: string
  metres: number
  plowed: [number, number][]
  treated: [number, number][]
  kg?: number
  litres?: number
  material?: string
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (auth.token) headers.Authorization = `Bearer ${auth.token}`
  const res = await fetch(path, { ...init, headers: { ...headers, ...(init?.headers ?? {}) } }).catch((e) => {
    doubt()
    throw new Error('The server cannot be reached.', { cause: e })
  })
  // A proxy in front of the server answers for it when it is down.
  if ([502, 503, 504].includes(res.status)) doubt()
  else reached()
  if (res.status === 204) return undefined as T
  const body = await res.json().catch(() => ({}))
  // The sign-in ran out: the app shell sends the user to sign in again.
  if (res.status === 401 && headers.Authorization) window.dispatchEvent(new Event('signed-out'))
  if (!res.ok) throw new ApiError(body.error ?? `Request failed (${res.status})`, res.status)
  return body as T
}

const put = <T>(path: string, body: unknown) => request<T>(path, { method: 'PUT', body: JSON.stringify(body) })
const del = (path: string) => request<void>(path, { method: 'DELETE' })
const items = <T>(path: string) => request<{ items: T[] }>(path).then((r) => r.items)

const post = <T>(path: string, body?: unknown) =>
  request<T>(path, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) })

// Calculations and automations have the same endpoints.
const processors = <S>(kind: 'calculations' | 'automations') => ({
  list: (ws: string) => items<Processor<S>>(`/api/v1/workspaces/${ws}/${kind}`),
  create: (ws: string, p: { name: string; spec: S; enabled?: boolean }) => post<Processor<S>>(`/api/v1/workspaces/${ws}/${kind}`, p),
  update: (p: Pick<Processor<S>, 'id' | 'name' | 'spec' | 'enabled'>) =>
    put<Processor<S>>(`/api/v1/${kind}/${p.id}`, { name: p.name, spec: p.spec, enabled: p.enabled }),
  remove: (id: string) => del(`/api/v1/${kind}/${id}`),
  test: (ws: string, spec: S, resourceId: string) => post<Trial>(`/api/v1/workspaces/${ws}/${kind}/test`, { spec, resourceId }),
})

// ---- systems and the map of everything ----

export type Status = 'hidden' | 'ok' | 'none' | 'quiet' | 'attention' | 'urgent'
export type Level = 'normal' | 'advisory' | 'fault' | 'warning'

export interface SystemPart {
  key: string
  name: string
  labels?: Record<string, string>
  streams?: string[]
  open?: string // a tab of the device page
  follows?: boolean // its assets show the state of the system
}
export interface StateRule { op: 'eq' | 'ne' | 'gt' | 'gte' | 'lt' | 'lte'; value: number | string | boolean; level: Level; label: string }
export interface SystemSetting {
  key: string
  name: string
  part: string
  unit?: string
  min?: number
  max?: number
  default?: number
  stream?: string // written with a command; otherwise it is an attribute
  shown?: string
}
export interface SystemDesign {
  type: string
  about?: string
  by?: string
  parts: SystemPart[]
  state?: { parts: string[]; stream: string; rules: StateRule[]; maxAge?: string }
  settings?: SystemSetting[]
  warning?: WarningSpec
}
export interface SystemSpec {
  design?: SystemDesign
  site?: Record<string, string>
  whole?: boolean
  members?: Record<string, string[]>
  position?: number[]
}
export interface SystemRow {
  id: string
  ownerWorkspace: string
  name: string
  labels: Record<string, string>
  type: string
  templateId?: string
  access: 'owner' | 'shared'
  status: Status
  level?: Level | 'unknown'
  label?: string
  stateAt?: string
  equipment: number
  alarms: number
  silent: number
  since?: string
  lat?: number
  lon?: number
}
export interface SystemItem {
  id: string
  kind: 'device' | 'asset'
  name: string
  workspaceId: string
  type?: string
  status: Status
  level?: Level
  label?: string
  lastSeen?: string
  alarms?: number
  streams: Record<string, Point>
  settings?: Record<string, unknown>
}
export interface SystemDetail extends SystemRow {
  spec?: SystemSpec
  design?: SystemDesign
  templateName?: string
  canEdit: boolean
  parts: (SystemPart & { count: number; statuses: Partial<Record<Status, number>>; items: SystemItem[] })[]
  openAlarms: { id: string; workspaceId: string; rule?: string; severity: string; raisedAt: string; acked?: boolean; deviceId: string; deviceName: string }[]
}
// ---- the warning of a system ----

export interface WarningInput {
  key: string
  name?: string
  unit?: string
  part: string
  devices?: string[] // only these of the part
  stream: string
  over?: string // a period, such as "10m"; without it the newest reading counts
  fn?: 'max' | 'min' | 'avg' | 'median' | 'sum' | 'change'
  combine?: 'max' | 'min' | 'avg' | 'median' | 'sum'
  maxAge?: string
  atLeast?: number
  lost?: 'keep' | 'yes' | 'no'
  skipSuspect?: boolean
}
export type ConditionOp = 'lt' | 'lte' | 'gt' | 'gte' | 'eq' | 'ne' | 'in' | 'contains'
export interface WarningCondition { input?: string; op?: ConditionOp; value?: number | string | (number | string)[]; end?: number; expr?: string }
export interface WarningGroup { need?: number; of: WarningCondition[] }
export interface WarningLevel { key: string; name: string; severity: 'advisory' | 'warning'; any: WarningGroup[]; raiseAfter?: string; clearAfter?: string }
export type WarningAction = 'message' | 'beacon' | 'camera' | 'snapshot' | 'command' | 'email'
export interface WarningResponse {
  key: string
  name?: string
  levels: string[]
  action: WarningAction
  part?: string
  devices?: string[]
  labels?: Record<string, string>
  text?: string
  minutes?: number
  priority?: number
  flash?: boolean
  preset?: string
  endPreset?: string
  command?: string
  params?: Record<string, unknown>
  endParams?: Record<string, unknown>
  emails?: string[]
  subject?: string
  repeat?: string
}
export interface WarningSpec { inputs: WarningInput[]; levels: WarningLevel[]; responses?: WarningResponse[]; keep?: string; timezone?: string }
export type WarningMode = '' | 'watch' | 'on'
export interface WarningNow {
  level: number // with what a person set
  worked: number // what the readings say
  missing: string[]
  levels: { key: string; on: boolean; turning?: string; any: { met: boolean; known: boolean; error?: string }[][] }[]
  inputs: Record<string, { value: number | string | null; at?: string; from: number; devices: number }>
}
export interface WarningDoes {
  key: string
  automationId?: string
  targets: { id: string; name: string }[]
  asks: boolean
  automatic: boolean
  setBy?: string
  setAt?: string
  canSet: boolean
  lastRunAt?: string
  lastError?: string
}
export interface SystemWarning {
  mode: WarningMode
  own: boolean // false: it follows the template
  template: WarningSpec | null
  warning: WarningSpec | null
  now?: WarningNow
  since?: string
  lookedAt?: string
  problem?: string
  manual?: { level: string; until: string; by: string; reason?: string; setAt: string }
  canEdit: boolean
  canLevel: boolean
  responses: WarningDoes[]
  changes: { at: string; level: number; name: string }[]
}
export interface WarningTrial {
  now: WarningNow
  from: string
  to: string
  spans: { from: string; to: string; level: number; name: string }[]
  does: { key: string; targets: { id: string; name: string }[]; text: string }[]
}

export interface SystemInput { workspaceId: string; name: string; labels: Record<string, string>; templateId?: string; spec: SystemSpec }
export interface SystemTemplate { id: string; ownerWorkspace: string; name: string; design: SystemDesign; updatedAt: string; systems: number }
export interface Site { value: string; parts: Record<string, number>; system?: string }

// What the map and the lists beside it can be narrowed by.
export interface MapFilter {
  labels?: Record<string, string>
  deviceType?: string
  systemType?: string
  statuses?: Status[]
  q?: string
}
export interface MapView { id: string; name: string; shared: boolean; spec: MapFilter & { center?: number[]; zoom?: number } }
export interface Need {
  kind: 'system' | 'device' | 'asset' | 'quiet' | 'calibration' | 'approval' | 'incident'
  id?: string
  name: string
  workspaceId: string
  status: Status
  type?: string
  level?: Level | 'unknown'
  label?: string
  alarm?: string
  alarms?: number
  acked?: boolean
  silent?: number
  count?: number
  since?: string
  lat?: number
  lon?: number
}
export interface Overview {
  at: string
  totals: {
    systems: Partial<Record<Status, number>>
    devices: Partial<Record<Status, number>>
    assets: Partial<Record<Status, number>>
    unplaced: { systems: number; devices: number }
    placed: number
    bounds: [number, number, number, number] | null // south, west, north, east
  }
  facets: { labels: { key: string; values: { value: string; count: number }[] }[]; deviceTypes: { value: string; count: number }[]; systemTypes: { value: string; count: number }[] }
  needs: Need[]
  needsCount: number
}
export interface Marker {
  kind: 'system' | 'device' | 'asset'
  lat: number
  lon: number
  status: Status
  id?: string
  name?: string
  type?: string
  level?: string
  label?: string
  count?: number // of a group
  statuses?: Partial<Record<Status, number>>
  bounds?: [number, number, number, number]
  items?: Marker[]
}
export interface MapPart {
  markers: Marker[]
  lines: { id: string; name: string; status: Status; level?: Level; label?: string; points: [number, number][]; area?: boolean }[]
  more?: boolean
}
// ---- replay ----
export interface ReplaySpan { id: string; resourceId: string; name: string; rule: string; severity: string; raisedAt: string; clearedAt?: string }
export interface ReplayIncident { id: string; title: string; severity: string; openedAt: string; closedAt?: string }
export interface ReplayLine { alarms: ReplaySpan[]; more: boolean; incidents: ReplayIncident[] }
export interface ReplayThing {
  id: string
  kind: 'device' | 'asset'
  name: string
  workspaceId: string
  labels?: Record<string, string>
  at: string
  lastSeen: string | null
  quiet: boolean
  streams: Record<string, Point>
  alarms: { id: string; rule: string; severity: string; raisedAt: string; acked?: boolean }[]
}
// then adds a past moment to an address.
const then = (path: string, at?: string) => (at ? `${path}${path.includes('?') ? '&' : '?'}at=${encodeURIComponent(at)}` : path)

const filterQuery = (ws: string, f: MapFilter) => {
  const q = new URLSearchParams({ workspace: ws })
  for (const [k, v] of Object.entries(f.labels ?? {})) q.append('label', `${k}=${v}`)
  for (const s of f.statuses ?? []) q.append('status', s)
  if (f.deviceType) q.set('deviceType', f.deviceType)
  if (f.systemType) q.set('systemType', f.systemType)
  if (f.q) q.set('q', f.q)
  return q
}

export const api = {
  replay: (ws: string, from: number, to: number) => request<ReplayLine>(`/api/v1/replay?${new URLSearchParams({ workspace: ws, from: new Date(from).toISOString(), to: new Date(to).toISOString() })}`),
  replayThing: (id: string, at: string) => request<ReplayThing>(then(`/api/v1/resources/${id}/replay`, at)),
  // With at, all as it was at that moment.
  overview: (ws: string, f: MapFilter = {}, at?: string) => request<Overview>(then(`/api/v1/overview?${filterQuery(ws, f)}`, at)),
  overviewMap: (ws: string, f: MapFilter, bbox: number[], zoom: number, at?: string) => {
    const q = filterQuery(ws, f)
    q.set('bbox', bbox.map((n) => n.toFixed(5)).join(','))
    q.set('zoom', String(zoom))
    return request<MapPart>(then(`/api/v1/overview/map?${q}`, at))
  },
  systems: (ws: string, f: MapFilter = {}, at?: string) => items<SystemRow>(then(`/api/v1/systems?${filterQuery(ws, f)}`, at)),
  system: (id: string, at?: string) => request<SystemDetail>(then(`/api/v1/systems/${id}`, at)),
  systemEvents: (id: string) => items<LogLine>(`/api/v1/systems/${id}/events`),
  createSystem: (y: SystemInput) => post<{ id: string }>('/api/v1/systems', y),
  updateSystem: (id: string, y: SystemInput) => put<{ id: string }>(`/api/v1/systems/${id}`, y),
  deleteSystem: (id: string) => del(`/api/v1/systems/${id}`),
  systemWarning: (id: string) => request<SystemWarning>(`/api/v1/systems/${id}/warning`),
  setSystemWarning: (id: string, w: { mode: WarningMode; warning: WarningSpec | null }) => put<SystemWarning>(`/api/v1/systems/${id}/warning`, w),
  setWarningLevel: (id: string, l: { level: string | null; for?: string; reason?: string }) => put<SystemWarning>(`/api/v1/systems/${id}/warning/level`, l),
  tryWarning: (id: string, t: { warning: WarningSpec | null; hours?: number; values?: Record<string, number | string | null> }) => post<WarningTrial>(`/api/v1/systems/${id}/warning/try`, t),
  systemTemplates: (ws: string) => items<SystemTemplate>(`/api/v1/workspaces/${ws}/system-templates`),
  createSystemTemplate: (ws: string, t: { name: string; design: SystemDesign }) => post<SystemTemplate>(`/api/v1/workspaces/${ws}/system-templates`, t),
  updateSystemTemplate: (id: string, t: { name: string; design: SystemDesign }) => put<SystemTemplate>(`/api/v1/system-templates/${id}`, t),
  deleteSystemTemplate: (id: string) => del(`/api/v1/system-templates/${id}`),
  sites: (template: string, ws: string, by: string) => items<Site>(`/api/v1/system-templates/${template}/sites?${new URLSearchParams({ workspace: ws, by })}`),
  createSites: (template: string, b: { workspaceId: string; by: string; values: string[]; name: string }) =>
    post<{ created: string[]; skipped: string[] }>(`/api/v1/system-templates/${template}/systems`, b),
  mapViews: (ws: string) => items<MapView>(`/api/v1/workspaces/${ws}/map-views`),
  saveMapView: (ws: string, v: Omit<MapView, 'id'>) => post<MapView>(`/api/v1/workspaces/${ws}/map-views`, v),
  deleteMapView: (id: string) => del(`/api/v1/map-views/${id}`),

  health: () => request<{ status: string; version: string }>('/healthz'),
  me: () => request<{ user: User }>('/api/v1/me'),

  // Sign-in and account
  providers: () =>
    request<{ providers: { id: string; name: string }[]; signup: boolean; branding: Branding }>('/api/v1/auth/providers'),
  branding: () => request<Branding>('/api/v1/branding'),
  login: (email: string, password: string) => post<LoginResult>('/api/v1/auth/login', { email, password }),
  loginVerify: (challenge: string, code: string) => post<{ token: string }>('/api/v1/auth/login/verify', { challenge, code }),
  ssoExchange: (code: string) => post<{ token: string }>('/api/v1/auth/sso/exchange', { code }),
  signup: (b: { email: string; name: string; password: string; workspace: string }) =>
    post<{ token?: string; verificationSent?: boolean; email?: string }>('/api/v1/auth/signup', b),
  verifyEmail: (token: string) => post<{ token?: string; verified?: boolean }>('/api/v1/auth/verify', { token }),
  resendVerification: (email: string) => post<{ sent: boolean }>('/api/v1/auth/verify/resend', { email }),
  logout: () => post<void>('/api/v1/auth/logout'),
  account: () => request<{ user: User; hasPassword: boolean; twoFactor: boolean; recoveryCodesLeft: number }>('/api/v1/me/account'),
  changePassword: (current: string, next: string) => post<void>('/api/v1/me/password', { current, new: next }),
  totpSetup: () => post<{ secret: string; url: string }>('/api/v1/me/totp/setup'),
  totpEnable: (code: string) => post<{ recoveryCodes: string[] }>('/api/v1/me/totp/enable', { code }),
  totpDisable: (b: { code?: string; password?: string }) => post<void>('/api/v1/me/totp/disable', b),
  newRecoveryCodes: () => post<{ recoveryCodes: string[] }>('/api/v1/me/recovery-codes'),
  tokens: () => items<TokenRow>('/api/v1/me/tokens'),
  revokeToken: (id: string) => del(`/api/v1/me/tokens/${id}`),
  createToken: (name: string, days: number) => post<{ token: string }>('/api/v1/me/tokens', { name, days }),

  // Install admin
  users: () => items<UserRow>('/api/v1/users'),
  createUser: (u: { email: string; name: string; password?: string; isAdmin: boolean }) =>
    post<{ user: User; token: string }>('/api/v1/users', u),
  setUserPassword: (id: string, password: string) => post<void>(`/api/v1/users/${id}/password`, { password }),
  setUserDisabled: (id: string, disabled: boolean) => post<void>(`/api/v1/users/${id}/disabled`, { disabled }),
  settings: () => request<{ signup: SignupSettings; branding: Branding; secretsEnabled: boolean }>('/api/v1/settings'),
  saveSignup: (s: SignupSettings) => put<SignupSettings>('/api/v1/settings/signup', s),
  saveBranding: (b: Branding) => put<Branding>('/api/v1/settings/branding', b),
  quota: (ws: string) =>
    request<{ topWorkspaceId: string; quota: Quota; used: { devices: number; dashboards: number; flows: number; imageMB: number }; usage: UsageDay[] }>(
      `/api/v1/workspaces/${ws}/quota`,
    ),
  saveQuota: (ws: string, q: Quota) => put<Quota>(`/api/v1/workspaces/${ws}/quota`, q),

  // Edge nodes
  edgeNodes: (ws: string) => items<EdgeNode>(`/api/v1/workspaces/${ws}/edge-nodes?below=true`),
  createEdgeNode: (ws: string, n: { name?: string; deviceId?: string }) => post<{ node: EdgeNode; token?: string; server: string }>(`/api/v1/workspaces/${ws}/edge-nodes`, n),
  edgeNodesFor: (device: string) => items<EdgeNode>(`/api/v1/devices/${device}/edge-nodes`),
  edgeNode: (id: string) => request<{ node: EdgeNode; items: EdgeDevice[]; file: EdgeFileDevice[]; secrets: boolean; server: string }>(`/api/v1/edge-nodes/${id}`),
  addEdgeDevice: (node: string, d: EdgeDeviceNew) => post<EdgeDevice>(`/api/v1/edge-nodes/${node}/devices`, d),
  updateEdgeDevice: (d: { id: string; nodeId: string; section?: string; spec?: Record<string, any>; enabled?: boolean }) =>
    put<EdgeDevice>(`/api/v1/edge-nodes/${d.nodeId}/devices/${d.id}`, { section: d.section, spec: d.spec, enabled: d.enabled }),
  removeEdgeDevice: (d: EdgeDevice) => del(`/api/v1/edge-nodes/${d.nodeId}/devices/${d.id}`),
  startEdgeJob: (node: string, j: { kind: string; section?: string; spec?: Record<string, any>; deviceId?: string; fromFile?: boolean }) => post<{ id: string }>(`/api/v1/edge-nodes/${node}/jobs`, j),
  edgeJob: (node: string, id: string) => request<{ job: { result?: EdgeResult }; late: boolean }>(`/api/v1/edge-nodes/${node}/jobs/${id}`),
  deviceEdge: (id: string) => request<{ device: EdgeDevice | null; file?: EdgeFileDevice; nodeId?: string; nodeName?: string; canEdit?: boolean; isNode: boolean }>(`/api/v1/devices/${id}/edge`),

  // Secrets and integrations
  secrets: (ws: string) => request<{ items: Secret[]; enabled: boolean }>(`/api/v1/workspaces/${ws}/secrets`),
  putSecret: (ws: string, name: string, value: string) => put<void>(`/api/v1/workspaces/${ws}/secrets/${encodeURIComponent(name)}`, { value }),
  deleteSecret: (ws: string, name: string) => del(`/api/v1/workspaces/${ws}/secrets/${encodeURIComponent(name)}`),
  integrations: (ws: string) => items<Integration>(`/api/v1/workspaces/${ws}/integrations`),
  createIntegration: (ws: string, i: { name: string; spec: ConverterSpec; enabled?: boolean }) =>
    post<{ integration: Integration; url?: string }>(`/api/v1/workspaces/${ws}/integrations`, i),
  updateIntegration: (i: Integration) =>
    put<Integration>(`/api/v1/integrations/${i.id}`, { name: i.name, spec: i.spec, enabled: i.enabled }),
  deleteIntegration: (id: string) => del(`/api/v1/integrations/${id}`),
  rotateIntegration: (id: string) => post<{ url: string }>(`/api/v1/integrations/${id}/token`),
  testIntegration: (id: string, body: string) =>
    requestText(`/api/v1/integrations/${id}/test`, { method: 'POST', body, headers: { 'Content-Type': 'application/json' } }).then(
      (t) => JSON.parse(t) as { messages: { device: string; ts: string; values: Record<string, unknown> }[]; skipped: number },
    ),

  // Reports
  reports: (ws: string) => items<Report>(`/api/v1/workspaces/${ws}/reports`),
  createReport: (ws: string, r: { name: string; spec: ReportSpec; enabled?: boolean }) => post<Report>(`/api/v1/workspaces/${ws}/reports`, r),
  updateReport: (r: Report) => put<Report>(`/api/v1/reports/${r.id}`, { name: r.name, spec: r.spec, enabled: r.enabled }),
  deleteReport: (id: string) => del(`/api/v1/reports/${id}`),
  previewReport: (id: string, current = false) =>
    request<{ from: string; to: string; text: string; csv: string; failures?: string }>(`/api/v1/reports/${id}/preview${current ? '?current=true' : ''}`),
  sendReport: (id: string) => post<void>(`/api/v1/reports/${id}/send`),

  // Starter packs
  packs: () => items<Pack>('/api/v1/packs'),
  installPack: (ws: string, name: string, dryRun: boolean) =>
    post<{ dryRun: boolean; plan: PlanItem[] }>(`/api/v1/workspaces/${ws}/packs/${name}${dryRun ? '?dryRun=true' : ''}`),

  listWorkspaces: () => request<{ items: Workspace[] }>('/api/v1/workspaces').then((r) => r.items),
  createWorkspace: (w: { name: string; slug: string; parentId?: string }) => post<Workspace>('/api/v1/workspaces', w),

  deleteWorkspace: (id: string, slug: string) => del(`/api/v1/workspaces/${id}?confirm=${encodeURIComponent(slug)}`),
  members: (ws: string) => items<Member>(`/api/v1/workspaces/${ws}/members`),
  setMember: (ws: string, email: string, role: string) => post<Member>(`/api/v1/workspaces/${ws}/members`, { email, role }),
  removeMember: (ws: string, user: string) => del(`/api/v1/workspaces/${ws}/members/${user}`),
  invites: (ws: string) => items<Invite>(`/api/v1/workspaces/${ws}/invites`),
  // Adds a person with an account at once; emails anyone else a link. The
  // token comes back only to install admins when the server cannot send mail.
  invite: (ws: string, email: string, role: string) =>
    post<{ member?: Member; invite?: Invite; emailed?: boolean; token?: string }>(`/api/v1/workspaces/${ws}/invites`, { email, role }),
  deleteInvite: (ws: string, id: string) => del(`/api/v1/workspaces/${ws}/invites/${id}`),
  showInvite: (token: string) =>
    request<{ workspace: string; email: string; role: string; hasAccount: boolean }>(`/api/v1/auth/invites/${encodeURIComponent(token)}`),
  acceptInvite: (token: string, b: { name?: string; password?: string }) =>
    post<{ token?: string; joined?: boolean }>(`/api/v1/auth/invites/${encodeURIComponent(token)}`, b),

  // Public links: no sign-in needed.
  sharedLink: (token: string) => request<SharedLink>(`/api/v1/shared/${encodeURIComponent(token)}`),
  sharedBuckets: (token: string, device: string, stream: string, from: Date, bucket: string) =>
    request<{ buckets: { ts: string; value: number }[] }>(
      `/api/v1/shared/${encodeURIComponent(token)}/devices/${device}/streams/${encodeURIComponent(stream)}?` +
        new URLSearchParams({ from: from.toISOString().replace(/\.\d+Z$/, 'Z'), bucket, fn: 'avg' }),
    ).then((r) => r.buckets),
  sharedAlarms: (token: string) => items<Alarm>(`/api/v1/shared/${encodeURIComponent(token)}/alarms`),

  getResource: (id: string) => request<Device>(`/api/v1/devices/${id}`), // a device or an asset
  listDevices: (labels: Record<string, string> = {}, activity = false) => {
    const q = new URLSearchParams()
    if (activity) q.set('activity', 'true')
    for (const [k, v] of Object.entries(labels)) q.append('label', `${k}=${v}`)
    return request<{ items: Device[] }>(`/api/v1/devices?${q}`).then((r) => r.items)
  },
  lookupWorkspace: (slug: string) =>
    request<{ id: string; name: string; slug: string }>(`/api/v1/workspaces/lookup?slug=${encodeURIComponent(slug)}`),
  createDevice: (d: { workspaceId: string; name: string; labels: Record<string, string>; deviceTypeId?: string }) =>
    post<{ device: Device; token: string }>('/api/v1/devices', d),
  bulkDevices: (b: {
    workspace?: string
    labels?: Record<string, string>
    ids?: string[]
    action: 'label' | 'set_type' | 'delete'
    addLabels?: Record<string, string>
    removeLabels?: string[]
    deviceTypeId?: string
    dryRun?: boolean
  }) => post<{ matched: number; changed: number; items: { id: string; name: string }[] }>('/api/v1/devices/bulk', b),
  importDevices: (ws: string, csv: string, dryRun: boolean) =>
    requestText(`/api/v1/devices/import?workspace=${ws}${dryRun ? '&dryRun=true' : ''}`, {
      method: 'POST',
      body: csv,
      headers: { 'Content-Type': 'text/csv' },
    }).then(
      (t) =>
        JSON.parse(t) as {
          created: { line: number; name: string; id?: string; token?: string }[]
          skipped: { line: number; name: string; reason: string }[]
        },
    ),
  updateDevice: (id: string, d: { name?: string; labels?: Record<string, string>; deviceTypeId?: string }) =>
    request<Device>(`/api/v1/devices/${id}`, { method: 'PATCH', body: JSON.stringify(d) }),
  newDeviceToken: (id: string) => post<{ token: string }>(`/api/v1/devices/${id}/token`),
  deleteDevice: (id: string) => request<void>(`/api/v1/devices/${id}`, { method: 'DELETE' }),
  moveDevice: (id: string, workspaceId: string, newToken: boolean) =>
    post<{ device: Device; typeCleared: boolean; token?: string }>(`/api/v1/devices/${id}/move`, { workspaceId, newToken }),
  latest: (id: string) =>
    request<{ streams: Record<string, Point> }>(`/api/v1/devices/${id}/latest`).then((r) => r.streams),

  grantsGiven: (ws: string) => request<{ items: Grant[] }>(`/api/v1/workspaces/${ws}/grants`).then((r) => r.items),
  grantsReceived: () => request<{ items: Grant[] }>('/api/v1/grants/received').then((r) => r.items),
  createGrant: (g: Partial<Grant>) => post<Grant>('/api/v1/grants', g),
  revokeGrant: (id: string) => post<Grant>(`/api/v1/grants/${id}/revoke`),

  assets: (labels: Record<string, string> = {}) =>
    items<Device>(`/api/v1/assets?${new URLSearchParams(Object.entries(labels).map(([k, v]) => ['label', `${k}=${v}`]))}`),
  createAsset: (a: { workspaceId: string; name: string; labels?: Record<string, string> }) => post<Device>('/api/v1/assets', a),

  relations: (ws: string, ended = false, at?: string) => request<Relations>(then(`/api/v1/relations?workspace=${ws}&ended=${ended}`, at)),
  relationsOf: (id: string) => request<Relations>(`/api/v1/resources/${id}/relations`),
  affects: (id: string, at?: string) => request<Affects>(then(`/api/v1/resources/${id}/affects`, at)),
  addRelation: (r: { from: string; to: string; kind: RelationKind; medium?: string; startsAt?: string; endsAt?: string; note?: string }) => post<Relation>('/api/v1/relations', r),
  updateRelation: (id: string, r: { medium?: string; startsAt?: string; endsAt?: string; note?: string }) =>
    request<Relation>(`/api/v1/relations/${id}`, { method: 'PATCH', body: JSON.stringify(r) }),
  deleteRelation: (id: string) => del(`/api/v1/relations/${id}`),
  relationSuggestions: (ws: string) => request<{ items: RelationSuggestion[]; total: number }>(`/api/v1/relations/suggestions?workspace=${ws}`),
  refuseRelation: (r: { from: string; to: string; kind: RelationKind }) => post<void>('/api/v1/relations/suggestions/refuse', r),
  relationsCsv: (ws: string) => requestText(`/api/v1/relations/export.csv?ended=true&workspace=${ws}`),
  importRelations: (ws: string, csv: string, dryRun: boolean) =>
    post<{ added: number; same: number; problems: { line: number; text: string }[] }>(`/api/v1/relations/import?workspace=${ws}`, { csv, dryRun }),

  deviceTypes: (ws: string) => items<DeviceType>(`/api/v1/workspaces/${ws}/device-types`),
  deviceType: (id: string) => request<DeviceType>(`/api/v1/device-types/${id}`),
  createDeviceType: (ws: string, t: Pick<DeviceType, 'name' | 'description' | 'spec'>) =>
    post<DeviceType>(`/api/v1/workspaces/${ws}/device-types`, t),
  updateDeviceType: (t: Pick<DeviceType, 'id' | 'name' | 'description' | 'spec'>) =>
    put<DeviceType & { applied?: ProfileApplied }>(`/api/v1/device-types/${t.id}`, { name: t.name, description: t.description, spec: t.spec }),
  applyDeviceType: (id: string, ids: string[]) => post<ProfileApplied>(`/api/v1/device-types/${id}/apply`, { ids }),
  deleteDeviceType: (id: string) => del(`/api/v1/device-types/${id}`),

  flows: (ws: string) => items<Flow>(`/api/v1/workspaces/${ws}/flows`),
  createFlow: (ws: string, f: { name: string; spec: FlowSpec; enabled?: boolean }) => post<Flow>(`/api/v1/workspaces/${ws}/flows`, f),
  previewFlow: (ws: string, spec: FlowSpec) => post<FlowPreview>(`/api/v1/workspaces/${ws}/flows/preview`, { spec }),
  updateFlow: (f: Pick<Flow, 'id' | 'name' | 'spec' | 'enabled'>) => put<Flow>(`/api/v1/flows/${f.id}`, { name: f.name, spec: f.spec, enabled: f.enabled }),
  deleteFlow: (id: string) => del(`/api/v1/flows/${id}`),
  runFlow: (id: string) => post<Flow>(`/api/v1/flows/${id}/run`),
  backfillFlow: (id: string, from: string) => post<Flow>(`/api/v1/flows/${id}/backfill`, { from }),

  calculations: {
    ...processors<CalcSpec>('calculations'),
    backfill: (id: string, from: string) => post<{ queued: number }>(`/api/v1/calculations/${id}/backfill`, { from }),
  },
  automations: {
    ...processors<AutomationSpec>('automations'),
    runs: (id: string) => items<Run>(`/api/v1/automations/${id}/runs`),
  },
  processing: (ws: string) =>
    request<{ waiting: number; backfillWaiting: number; oldest?: string }>(`/api/v1/workspaces/${ws}/processing`),

  alarmRules: (ws: string) => items<AlarmRule>(`/api/v1/workspaces/${ws}/alarm-rules`),
  createAlarmRule: (ws: string, r: { name: string; spec: AlarmSpec; enabled?: boolean }) =>
    post<AlarmRule>(`/api/v1/workspaces/${ws}/alarm-rules`, r),
  previewAlarmRule: (ws: string, spec: AlarmSpec, hours: number) =>
    post<AlarmPreview>(`/api/v1/workspaces/${ws}/alarm-rules/preview`, { spec, hours }),
  updateAlarmRule: (r: Pick<AlarmRule, 'id' | 'name' | 'spec' | 'enabled'>) => put<AlarmRule>(`/api/v1/alarm-rules/${r.id}`, { name: r.name, spec: r.spec, enabled: r.enabled }),
  deleteAlarmRule: (id: string) => del(`/api/v1/alarm-rules/${id}`),
  // below also lists the alarms of the workspaces inside ws.
  alarms: (ws: string, q: { open?: boolean; below?: boolean; limit?: number } = {}) =>
    items<Alarm>(`/api/v1/workspaces/${ws}/alarms?` + new URLSearchParams({ open: String(!!q.open), below: String(!!q.below), limit: String(q.limit ?? 200) })),
  ackAlarm: (id: string, note = '') => post<Alarm>(`/api/v1/alarms/${id}/ack`, note ? { note } : undefined),
  shelveAlarm: (id: string, s: { for: string; reason: string }) => post<Alarm>(`/api/v1/alarms/${id}/shelve`, s),
  shelves: (ws: string) => items<Shelf>(`/api/v1/workspaces/${ws}/shelves?below=true`),
  callLists: (ws: string) => request<CallLists>(`/api/v1/workspaces/${ws}/call-lists`),
  saveCallList: (ws: string, id: string, l: { name: string; spec: CallListSpec }) => (id ? put<CallList>(`/api/v1/call-lists/${id}`, l) : post<CallList>(`/api/v1/workspaces/${ws}/call-lists`, l)),
  deleteCallList: (id: string) => del(`/api/v1/call-lists/${id}`),
  testCallList: (id: string, phone: string) => post<{ id: string }>(`/api/v1/call-lists/${id}/test`, { phone }),
  callListRuns: (id: string) => items<CallRun>(`/api/v1/call-lists/${id}/runs`),
  callRuns: (ws: string) => items<CallRun>(`/api/v1/workspaces/${ws}/call-runs?below=true`),
  setPhoneService: (ws: string, s: PhoneService & { token?: string }) => put<CallLists>(`/api/v1/workspaces/${ws}/phone-service`, s),
  deletePhoneService: (ws: string) => del(`/api/v1/workspaces/${ws}/phone-service`),
  unshelve: (id: string) => del(`/api/v1/shelves/${id}`),
  calibrations: (device: string) => request<{ items: Calibration[]; canEdit: boolean }>(`/api/v1/devices/${device}/calibrations`),
  addCalibration: (device: string, c: Partial<Calibration>) => post<Calibration>(`/api/v1/devices/${device}/calibrations`, c),
  deleteCalibration: (device: string, id: string) => del(`/api/v1/devices/${device}/calibrations/${id}`),
  workspaceCalibrations: (ws: string) => items<Calibration>(`/api/v1/workspaces/${ws}/calibrations?below=true`),
  calibrationsCsv: (ws: string) => requestText(`/api/v1/workspaces/${ws}/calibrations.csv?below=true`),
  quality: (device: string) => request<{ quality: DeviceQuality; canEdit: boolean }>(`/api/v1/devices/${device}/quality`),
  setQualityLimits: (device: string, limits: QualityChanges) => request<void>(`/api/v1/devices/${device}/quality/limits`, { method: 'PUT', body: JSON.stringify({ limits }) }),
  holdQuality: (device: string, stream: string, h: { mark: 'good' | 'bad'; note: string; since?: string; until?: string }) =>
    request<QualityHold>(`/api/v1/devices/${device}/quality/holds/${encodeURIComponent(stream)}`, { method: 'PUT', body: JSON.stringify(h) }),
  endQualityHold: (device: string, stream: string, undo: boolean) =>
    request<void>(`/api/v1/devices/${device}/quality/holds/${encodeURIComponent(stream)}${undo ? '?undo=true' : ''}`, { method: 'DELETE' }),
  control: (device: string) => request<DeviceControl>(`/api/v1/devices/${device}/control`),
  addTag: (device: string, t: { kind: Tag['kind']; note: string }) => post<{ tag: Tag; cancelled: number }>(`/api/v1/devices/${device}/tags`, t),
  removeTag: (id: string, note = '') => post<void>(`/api/v1/tags/${id}/remove`, { note }),
  tags: (ws: string) => items<Tag>(`/api/v1/workspaces/${ws}/tags?below=true`),
  log: (ws: string, q: Record<string, string>) => request<LogPage>(`/api/v1/workspaces/${ws}/log?${new URLSearchParams({ below: 'true', ...q })}`),
  logCsv: (ws: string, q: Record<string, string>) => requestText(`/api/v1/workspaces/${ws}/log.csv?${new URLSearchParams({ below: 'true', ...q })}`),
  writeLog: (ws: string, n: { text: string; handover: boolean }) => post<void>(`/api/v1/workspaces/${ws}/log`, n),

  approvals: (ws: string, q: { pending?: boolean; live?: boolean; below?: boolean; limit?: number } = {}) =>
    items<Approval>(`/api/v1/workspaces/${ws}/approvals?` + new URLSearchParams({ pending: String(!!q.pending), live: String(!!q.live), below: String(!!q.below), limit: String(q.limit ?? 100) })),
  approve: (id: string, params?: Record<string, unknown>) => post<Approval>(`/api/v1/approvals/${id}/approve`, { params }),
  reject: (id: string, reason: string) => post<Approval>(`/api/v1/approvals/${id}/reject`, { reason }),
  // override takes back what an automation did, or sends params instead, and keeps automatic commands off for a while.
  override: (id: string, o: { for: string; reason?: string; params?: Record<string, unknown> }) => post<Approval>(`/api/v1/approvals/${id}/override`, o),
  automatic: (ws: string) => items<Automatic>(`/api/v1/workspaces/${ws}/automatic?below=true`),
  setAutomatic: (automation: string, resourceIds: string[], automatic: boolean) => put<void>(`/api/v1/automations/${automation}/automatic`, { resourceIds, automatic }),
  incidents: (ws: string, closed = false, limit = 200) => items<Incident>(`/api/v1/workspaces/${ws}/incidents?below=true&closed=${closed}&limit=${limit}`),
  incident: (id: string) => request<IncidentDetail>(`/api/v1/incidents/${id}`),
  openIncident: (ws: string, i: IncidentInput) => post<Incident>(`/api/v1/workspaces/${ws}/incidents`, i),
  updateIncident: (id: string, i: IncidentInput) => request<Incident>(`/api/v1/incidents/${id}`, { method: 'PATCH', body: JSON.stringify(i) }),
  addIncidentNote: (id: string, text: string, shared = false) => post<void>(`/api/v1/incidents/${id}/notes`, { text, shared }),
  shareIncident: (id: string, s: { workspaceId: string; response: boolean; notes: boolean; expiresAt?: string; partner?: boolean }) =>
    post<void>(`/api/v1/incidents/${id}/shares`, s),
  endIncidentShare: (id: string, share: string) => request<void>(`/api/v1/incidents/${id}/shares/${share}`, { method: 'DELETE' }),
  incidentPartners: (ws: string) => items<IncidentPartner>(`/api/v1/workspaces/${ws}/incident-partners`),
  addIncidentPartner: (ws: string, partner: string) => request<void>(`/api/v1/workspaces/${ws}/incident-partners/${partner}`, { method: 'PUT' }),
  removeIncidentPartner: (ws: string, partner: string) => request<void>(`/api/v1/workspaces/${ws}/incident-partners/${partner}`, { method: 'DELETE' }),

  workZones: (ws: string, over = false) => items<WorkZone>(`/api/v1/workspaces/${ws}/work-zones?below=true&over=${over}`),
  workZone: (id: string) => request<WorkZoneDetail>(`/api/v1/work-zones/${id}`),
  workZoneMap: (ws: string, bbox: number[]) =>
    request<{ items: MapWorkZone[]; more: boolean }>(`/api/v1/workspaces/${ws}/work-zones/map?below=true&bbox=${bbox.map((n) => n.toFixed(5)).join(',')}`),
  createWorkZone: (ws: string, z: Pick<WorkZone, 'name' | 'labels' | 'spec'>) => post<WorkZone>(`/api/v1/workspaces/${ws}/work-zones`, z),
  updateWorkZone: (id: string, z: Pick<WorkZone, 'name' | 'labels' | 'spec'>) => put<WorkZone>(`/api/v1/work-zones/${id}`, z),
  progressWorkZone: (id: string, p: { beganAt?: string | null; endedAt?: string | null; workers?: boolean | null; cancelled?: boolean }) =>
    request<WorkZone>(`/api/v1/work-zones/${id}`, { method: 'PATCH', body: JSON.stringify(p) }),
  deleteWorkZone: (id: string) => request<void>(`/api/v1/work-zones/${id}`, { method: 'DELETE' }),
  workZoneOutput: (ws: string) => request<{ feed: WorkZoneOutput | null }>(`/api/v1/workspaces/${ws}/work-zone-feed`).then((r) => r.feed),
  publishWorkZones: (ws: string, o: { publisher: string; contactName: string; contactEmail: string; publicDomain: boolean; renew?: boolean }) =>
    put<{ feed: WorkZoneOutput }>(`/api/v1/workspaces/${ws}/work-zone-feed`, o).then((r) => r.feed),
  stopWorkZoneOutput: (ws: string) => request<void>(`/api/v1/workspaces/${ws}/work-zone-feed`, { method: 'DELETE' }),
  workZoneSources: (ws: string) => items<WorkZoneSource>(`/api/v1/workspaces/${ws}/work-zone-sources`),
  createWorkZoneSource: (ws: string, f: { name: string; url: string; area?: number[]; enabled: boolean }) => post<WorkZoneSource>(`/api/v1/workspaces/${ws}/work-zone-sources`, f),
  updateWorkZoneSource: (id: string, f: { name: string; url: string; area?: number[]; enabled: boolean }) => put<WorkZoneSource>(`/api/v1/work-zone-sources/${id}`, f),
  deleteWorkZoneSource: (id: string) => request<void>(`/api/v1/work-zone-sources/${id}`, { method: 'DELETE' }),
  readWorkZoneSource: (id: string) => post<WorkZoneSource>(`/api/v1/work-zone-sources/${id}/read`),
  addIncidentTask: (id: string, t: { title?: string; contact?: PlanContact }) => post<void>(`/api/v1/incidents/${id}/tasks`, t),
  finishIncidentTask: (id: string, task: string, done: boolean, result = '') => put<void>(`/api/v1/incidents/${id}/tasks/${task}`, { done, result }),
  proposeResponse: (id: string, plan: string) =>
    request<{ plan: string; about?: string; actions: ProposedAction[]; tasks: string[]; contacts: PlanContact[] }>(`/api/v1/incidents/${id}/plans/${plan}`),
  respond: (id: string, planId: string | undefined, actions: SendAction[]) => post<void>(`/api/v1/incidents/${id}/actions`, { planId, actions }),
  endResponse: (id: string, ids?: string[], reason = '') => post<{ ended: number }>(`/api/v1/incidents/${id}/actions/end`, { ids, reason }),
  closeIncident: (id: string, outcome: string, note: string) => post<Incident>(`/api/v1/incidents/${id}/close`, { outcome, note }),
  reopenIncident: (id: string) => post<Incident>(`/api/v1/incidents/${id}/reopen`),
  responsePlans: (ws: string) => items<ResponsePlan>(`/api/v1/workspaces/${ws}/response-plans`),
  savePlan: (ws: string, p: Pick<ResponsePlan, 'name' | 'spec' | 'enabled'> & { id?: string }) =>
    p.id ? put<ResponsePlan>(`/api/v1/response-plans/${p.id}`, { name: p.name, spec: p.spec, enabled: p.enabled })
      : post<ResponsePlan>(`/api/v1/workspaces/${ws}/response-plans`, { name: p.name, spec: p.spec, enabled: p.enabled }),
  deletePlan: (id: string) => del(`/api/v1/response-plans/${id}`),
  holds: (ws: string) => items<Hold>(`/api/v1/workspaces/${ws}/holds?below=true`),
  hold: (device: string) => request<{ hold: Hold | null }>(`/api/v1/devices/${device}/hold`).then((r) => r.hold),
  setHold: (device: string, o: { for: string; reason?: string }) => put<{ hold: Hold }>(`/api/v1/devices/${device}/hold`, o),
  release: (device: string) => del(`/api/v1/devices/${device}/hold`),

  exportWorkspace: (ws: string) => requestText(`/api/v1/workspaces/${ws}/export`),
  applyBundle: (ws: string, yaml: string, dryRun: boolean) =>
    requestText(`/api/v1/workspaces/${ws}/apply${dryRun ? '?dryRun=true' : ''}`, {
      method: 'POST',
      body: yaml,
      headers: { 'Content-Type': 'application/yaml' },
    }).then((t) => JSON.parse(t) as { dryRun: boolean; plan: PlanItem[] }),

  dashboards: () => items<Dashboard>('/api/v1/dashboards'),
  dashboard: (id: string) => request<Dashboard>(`/api/v1/dashboards/${id}`),
  createDashboard: (d: { workspaceId: string; name: string; labels?: Record<string, string>; spec: DashboardSpec }) =>
    post<Dashboard>('/api/v1/dashboards', d),
  saveDashboard: (d: Dashboard) =>
    put<Dashboard>(`/api/v1/dashboards/${d.id}`, { name: d.name, labels: d.labels, spec: d.spec, ifUpdatedAt: d.updatedAt }),
  deleteDashboard: (id: string) => del(`/api/v1/dashboards/${id}`),

  // Device commands and firmware updates
  commands: (device: string) => items<Command>(`/api/v1/devices/${device}/commands`),
  sendCommand: (device: string, c: { name: string; params?: unknown; ttl?: string; reason?: string }) =>
    post<Command>(`/api/v1/devices/${device}/commands`, c),
  cancelCommand: (id: string) => post<Command>(`/api/v1/commands/${id}/cancel`),
  // Attributes
  attributes: (resource: string) => items<Attribute>(`/api/v1/resources/${resource}/attributes`),
  putAttributes: (resource: string, scope: 'server' | 'shared', values: Record<string, unknown>) =>
    put<{ items: Attribute[] }>(`/api/v1/resources/${resource}/attributes/${scope}`, values),
  deleteAttribute: (resource: string, scope: string, key: string) =>
    del(`/api/v1/resources/${resource}/attributes/${scope}/${encodeURIComponent(key)}`),

  // LoRaWAN
  lorawanInfo: () => request<{ enabled: boolean; region?: string; addr?: string }>('/api/v1/lorawan'),
  lorawanDevice: (device: string) => request<LoRaDevice>(`/api/v1/devices/${device}/lorawan`),
  putLorawanDevice: (device: string, d: LoRaDeviceInput) => put<LoRaDevice>(`/api/v1/devices/${device}/lorawan`, d),
  deleteLorawanDevice: (device: string) => del(`/api/v1/devices/${device}/lorawan`),
  rejoinLorawanDevice: (device: string) => post<LoRaDevice>(`/api/v1/devices/${device}/lorawan/rejoin`),
  gateways: (ws: string) => items<Gateway>(`/api/v1/workspaces/${ws}/gateways`),
  createGateway: (ws: string, g: { eui: string; name: string }) => post<Gateway>(`/api/v1/workspaces/${ws}/gateways`, g),
  deleteGateway: (eui: string) => del(`/api/v1/gateways/${eui}`),
  firmware: (ws: string) => items<Firmware>(`/api/v1/workspaces/${ws}/firmware`),
  uploadFirmware: (ws: string, meta: { name: string; version: string; notes?: string }, file: Blob) =>
    request<Firmware>(`/api/v1/workspaces/${ws}/firmware?` + new URLSearchParams({ notes: '', ...meta }), {
      method: 'POST',
      body: file,
      headers: { 'Content-Type': 'application/octet-stream' },
    }),
  deleteFirmware: (id: string) => del(`/api/v1/firmware/${id}`),
  rollouts: (ws: string) => items<Rollout>(`/api/v1/workspaces/${ws}/rollouts`),
  previewRollout: (ws: string, r: NewRollout) =>
    post<{ devices: number; waves: number }>(`/api/v1/workspaces/${ws}/rollouts`, { ...r, dryRun: true }),
  createRollout: (ws: string, r: NewRollout) => post<Rollout>(`/api/v1/workspaces/${ws}/rollouts`, r),
  rollout: (id: string) => request<{ rollout: Rollout; targets: RolloutTarget[] }>(`/api/v1/rollouts/${id}`),
  rolloutAction: (id: string, action: 'pause' | 'resume' | 'cancel') => post<Rollout>(`/api/v1/rollouts/${id}/${action}`),

  // Assistant (Claude, with the workspace's own API key)
  assistantStatus: (ws: string) => request<{ ready: boolean; model: string }>(`/api/v1/workspaces/${ws}/assistant`),
  ask: (ws: string, messages: { role: 'user' | 'assistant'; text: string }[], timeZone: string) =>
    post<{ reply: string; toolCalls: { name: string; input: unknown; error?: string }[]; model: string }>(
      `/api/v1/workspaces/${ws}/assistant`,
      { messages, timeZone },
    ),

  // base is /api/v1, or a public link's address. The list says when there were more than one answer holds.
  latestMany: (q: { labels?: Record<string, string>; devices?: string[]; streams?: string[]; assets?: boolean }, base = '/api/v1') => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries(q.labels ?? {})) p.append('label', `${k}=${v}`)
    for (const d of q.devices ?? []) p.append('device', d)
    for (const s of q.streams ?? []) p.append('stream', s)
    if (q.assets) p.set('assets', 'true')
    return request<{ items: LatestRow[]; more: boolean }>(`${base}/latest?${p}`).then((r): LatestRows => Object.assign(r.items, { more: r.more }))
  },
  mapSettings: () => request<{ tiles: string; attribution: string }>('/api/v1/map'),
  // History in buckets that start at local midnight in tz.
  roadForecast: (device: string) => request<RoadReport>(`/api/v1/devices/${device}/road-forecast`),
  signals: () => items<SignalLog>('/api/v1/signals'),
  vehicles: (ws: string) => request<{ items: Vehicle[]; trackers?: { addr?: string; tlsAddr?: string } }>(`/api/v1/vehicles?workspace=${ws}`),
  trips: (device: string, from: Date, to: Date) =>
    request<{ from: string; to: string; trips: Trip[]; track: TrackStep[] }>(`/api/v1/devices/${device}/trips?${new URLSearchParams({ from: from.toISOString(), to: to.toISOString() })}`),
  setTracker: (device: string, imei: string) => put<void>(`/api/v1/devices/${device}/tracker`, { imei }),
  deleteTracker: (device: string) => del(`/api/v1/devices/${device}/tracker`),
  roadService: (ws: string) => request<{ items: ServedRoad[]; sums: ServedRoad['sums'] }>(`/api/v1/road-service?workspace=${ws}`),
  roadPasses: (road: string, from: Date, to: Date) =>
    request<{ items: RoadPass[]; more: boolean }>(`/api/v1/road-service/${road}?${new URLSearchParams({ from: from.toISOString(), to: to.toISOString() })}`),
  signalReport: (device: string, from: number, to: number, phase = 0) =>
    request<SignalReport>(
      `/api/v1/devices/${device}/signal-performance?` +
        new URLSearchParams({ from: new Date(from).toISOString(), to: new Date(to).toISOString(), ...(phase ? { phase: String(phase) } : {}) }),
    ),
  uploadSignalLog: (device: string, file: File, timezone: string) =>
    request<{ events: number; added: number; from: string; to: string }>(
      `/api/v1/devices/${device}/signal-events?timezone=${encodeURIComponent(timezone)}`,
      { method: 'POST', body: file, headers: { 'Content-Type': 'text/csv' } },
    ),
  // The devices that send pictures; ids narrows them down.
  cameras: (ids: string[] = [], base = '/api/v1') => items<Camera>(`${base}/cameras?${new URLSearchParams(ids.map((id) => ['device', id]))}`),
  images: (device: string, q: ImageQuery, base = '/api/v1') => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries(q)) if (v) p.set(k, String(v))
    return request<{ items: CameraImage[]; next: string }>(`${base}/devices/${device}/images?${p}`)
  },
  radar: (workspace = '', base = '/api/v1') => request<RadarInfo>(`${base}/radar${workspace && `?workspace=${workspace}`}`),
  weather: (ws: string) => request<WeatherSetup>(`/api/v1/workspaces/${ws}/weather`),
  putWeather: (ws: string, s: WeatherSettings) => put<WeatherSetup>(`/api/v1/workspaces/${ws}/weather`, s),
  dropWeather: (ws: string) => request<WeatherSetup>(`/api/v1/workspaces/${ws}/weather`, { method: 'DELETE' }),
  previewWeather: (ws: string, s: WeatherSettings) => post<WeatherPreview>(`/api/v1/workspaces/${ws}/weather/preview`, s),
  weatherAlerts: (ws: string) => request<WeatherAlerts>(`/api/v1/workspaces/${ws}/weather-alerts?below=true`),
  weatherAlert: (source: string, id: string) => request<WeatherAlert>(`/api/v1/weather-alerts/${encodeURIComponent(source)}/${encodeURIComponent(id)}`),
  resourceAlerts: (id: string) => request<WeatherAlerts>(`/api/v1/resources/${id}/weather-alerts`),
  weatherMap: (ws: string, bbox: number[], zoom: number, shared = '') =>
    request<{ enabled: boolean; items: MapAlert[]; more: boolean; sources: AlertSource[] }>(`${shared || `/api/v1/workspaces/${ws}`}/weather-alerts/map?below=true&zoom=${zoom}&bbox=${bbox.map((n) => n.toFixed(5)).join(',')}`),
  radarTile: async (picture: RadarPicture, frame: string, z: number, x: number, y: number, signal: AbortSignal, base = '/api/v1') => {
    const res = await fetch(`${base}/radar/${picture}/${frame}/${z}/${x}/${y}`, { signal, headers: auth.token ? { Authorization: `Bearer ${auth.token}` } : {} })
    if (!res.ok) throw new ApiError((await res.json().catch(() => ({}))).error ?? `Request failed (${res.status})`, res.status)
    return res.blob()
  },
  feedSources: () => items<FeedSource>('/api/v1/feeds'),
  feedStations: (source: string, area: string) => request<{ items: FeedStation[]; more: boolean }>(`/api/v1/feeds/${source}/stations?area=${area}`),
  addFeedStations: (ws: string, source: string, what: { area: string; stations: string[]; labels: Record<string, string> }) =>
    post<{ items: Device[]; had: number }>(`/api/v1/workspaces/${ws}/feeds/${source}`, what),
  deviceConnection: (id: string) => request<DeviceConnection>(`/api/v1/devices/${id}/connection`),
  deviceFeed: (id: string) => request<DeviceFeed>(`/api/v1/devices/${id}/feed`),
  radarWatch: (id: string) => request<RadarWatch>(`/api/v1/resources/${id}/radar`),
  roadStretches: (id: string) => request<StretchReport>(`/api/v1/resources/${id}/stretches`),
  stretches: (ws: string) => request<StretchMap>(`/api/v1/stretches${ws ? `?workspace=${ws}` : ''}`),
  crops: () => items<Crop>('/api/v1/crops'),
  soils: () => request<{ soils: Soil[] }>('/api/v1/crops').then((r) => r.soils),
  setWaterDay: (id: string, day: string, v: { rain?: number; water?: number }) => request<void>(`/api/v1/fields/${id}/water-days/${day}`, { method: 'PUT', body: JSON.stringify(v) }),
  orderWatering: (id: string, v: { startsAt?: string; minutes: number }) => post<Watering>(`/api/v1/fields/${id}/waterings`, v),
  stopWatering: (id: string, watering: string) => request<Watering>(`/api/v1/fields/${id}/waterings/${watering}`, { method: 'DELETE' }),
  waterCsv: (id: string) => requestText(`/api/v1/fields/${id}/water.csv`),
  fields: (ws: string) => items<Field>(`/api/v1/fields?workspace=${ws}`),
  field: (id: string) => request<FieldReport>(`/api/v1/fields/${id}`),
  fieldDaysCsv: (id: string) => requestText(`/api/v1/fields/${id}/days.csv`),
  buildingOptions: () => request<BuildingOptions>('/api/v1/building-options'),
  floods: (ws: string) => items<Flood>(`/api/v1/floods?workspace=${ws}`),
  flood: (id: string) => request<FloodReport>(`/api/v1/floods/${id}`),
  floodEventsCsv: (id: string) => requestText(`/api/v1/floods/${id}/events.csv`),
  parkings: (ws: string) => items<Parking>(`/api/v1/parkings?workspace=${ws}`),
  parking: (id: string) => request<ParkingReport>(`/api/v1/parkings/${id}`),
  parkingHoursCsv: (id: string) => requestText(`/api/v1/parkings/${id}/hours.csv`),
  wasteAreas: (ws: string) => items<WasteArea>(`/api/v1/waste-areas?workspace=${ws}`),
  wasteArea: (id: string, ahead?: number) => request<WasteReport>(`/api/v1/waste-areas/${id}${ahead === undefined ? '' : `?ahead=${ahead}`}`),
  wasteRoundCsv: (id: string, ahead: number) => requestText(`/api/v1/waste-areas/${id}/round.csv?ahead=${ahead}`),
  wasteEmptiedCsv: (id: string) => requestText(`/api/v1/waste-areas/${id}/emptied.csv`),
  buildings: (ws: string) => request<{ items: Building[]; span: number }>(`/api/v1/buildings?workspace=${ws}`),
  building: (id: string) => request<BuildingReport>(`/api/v1/buildings/${id}`),
  floors: (id: string, at?: string) => request<Floors>(then(`/api/v1/buildings/${id}/floors`, at)),
  saveFloor: (id: string, floor: string, f: { name: string; rooms: Room[] }) =>
    floor ? put<{ id: string }>(`/api/v1/buildings/${id}/floors/${floor}`, f) : post<{ id: string }>(`/api/v1/buildings/${id}/floors`, f),
  deleteFloor: (id: string, floor: string) => del(`/api/v1/buildings/${id}/floors/${floor}`),
  drawFloor: (id: string, floor: string, picture: Blob | null) =>
    picture ? request<void>(`/api/v1/buildings/${id}/floors/${floor}/picture`, { method: 'PUT', body: picture, headers: { 'Content-Type': picture.type } }) : del(`/api/v1/buildings/${id}/floors/${floor}/picture`),
  askSetpoint: (id: string, r: { floor: string; room: string; value: number; until?: string; reason: string }) => post<Approval>(`/api/v1/buildings/${id}/setpoints`, r),
  tenants: (id: string) => request<Tenants>(`/api/v1/buildings/${id}/tenants`),
  saveTenant: (id: string, tenant: string, t: TenantSettings) =>
    tenant ? put<{ id: string }>(`/api/v1/buildings/${id}/tenants/${tenant}`, t) : post<{ id: string }>(`/api/v1/buildings/${id}/tenants`, t),
  deleteTenant: (id: string, tenant: string) => del(`/api/v1/buildings/${id}/tenants/${tenant}`),
  tenancies: (ws: string) => items<TenancyItem>(`/api/v1/tenancies?workspace=${ws}`),
  tenancy: (id: string) => request<Tenancy>(`/api/v1/tenancies/${id}`),
  tenancyCsv: (id: string, by: 'day' | 'month') => requestText(`/api/v1/tenancies/${id}/energy.csv?by=${by}`),
  buildingYear: (id: string, year: number) => request<BuildingYear>(`/api/v1/buildings/${id}/year?year=${year}`),
  buildingYearCsv: (id: string, year: number, fuel: string) => requestText(`/api/v1/buildings/${id}/year.csv?year=${year}&fuel=${fuel}`),
  buildingDaysCsv: (id: string) => requestText(`/api/v1/buildings/${id}/days.csv`),
  contents: (id: string) => request<{ devices: string[] }>(`/api/v1/resources/${id}/contains`).then((r) => r.devices),
  winterRoutes: (ws: string) => items<WinterRoute>(`/api/v1/winter-routes?workspace=${ws}`),
  winterRoute: (id: string, wait: number) => request<WinterRouteReport>(`/api/v1/winter-routes/${id}?wait=${wait}`),
  winterLog: (id: string, from: Date, to: Date) => request<WinterLog>(`/api/v1/winter-routes/${id}/log?${new URLSearchParams({ from: from.toISOString(), to: to.toISOString() })}`),
  winterLogCsv: (id: string, from: Date, to: Date) => requestText(`/api/v1/winter-routes/${id}/log.csv?${new URLSearchParams({ from: from.toISOString(), to: to.toISOString() })}`),
  addWinterRound: (id: string, r: { at: string; plow: boolean; material: string; rate: number; note: string }) => post<WinterEntry>(`/api/v1/winter-routes/${id}/log`, r),
  decideWinter: (id: string, entry: string, decision: string, note: string) => put<WinterEntry>(`/api/v1/winter-routes/${id}/log/${entry}`, { decision, note }),
  deleteWinterRound: (id: string, entry: string) => del(`/api/v1/winter-routes/${id}/log/${entry}`),
  winterGuide: (ws: string) => request<WinterGuideReport>(`/api/v1/workspaces/${ws}/winter-guide`),
  setWinterGuide: (ws: string, g: WinterGuide) => put<WinterGuideReport>(`/api/v1/workspaces/${ws}/winter-guide`, g),
  resetWinterGuide: (ws: string) => request<WinterGuideReport>(`/api/v1/workspaces/${ws}/winter-guide`, { method: 'DELETE' }),
  importRoads: (ws: string, file: File, o: { name?: string; dryRun?: boolean; only?: string[] }) => {
    const q = new URLSearchParams([...(o.name ? [['name', o.name]] : []), ...(o.dryRun ? [['dryRun', 'true']] : []), ...(o.only ?? []).map((n) => ['only', n])])
    return requestText(`/api/v1/workspaces/${ws}/roads?${q}`, { method: 'POST', body: file, headers: { 'Content-Type': 'application/geo+json' } }).then((t) => JSON.parse(t) as RoadFile)
  },
  // full is the picture as it was sent; otherwise a small one.
  picture: async (device: string, image: string, full: boolean, base = '/api/v1') => {
    const res = await fetch(`${base}/devices/${device}/images/${image}/${full ? 'file' : 'thumb'}`, {
      headers: auth.token ? { Authorization: `Bearer ${auth.token}` } : {},
    })
    if (!res.ok) throw new ApiError(`Request failed (${res.status})`, res.status)
    return res.blob()
  },
  uploadImage: (device: string, file: File) =>
    request<CameraImage>(`/api/v1/devices/${device}/images`, { method: 'POST', body: file, headers: { 'Content-Type': file.type } }),
  updateImage: (device: string, image: string, patch: { kept?: boolean; note?: string }) =>
    request<CameraImage>(`/api/v1/devices/${device}/images/${image}`, { method: 'PATCH', body: JSON.stringify(patch) }),
  deleteImages: (device: string, ids: string[]) => post<{ deleted: number }>(`/api/v1/devices/${device}/images/delete`, { ids }),
  imageSettings: (device: string) => request<CameraUse>(`/api/v1/devices/${device}/images/settings`),
  saveImageSettings: (device: string, keepDays: number | null) => put<CameraUse>(`/api/v1/devices/${device}/images/settings`, { keepDays }),

  buckets: (device: string, stream: string, q: { from: number; to: number; bucket: string; fn?: string; tz: string }, base = '/api/v1') =>
    request<{ buckets: Bucket[]; lost?: { ts: string; bad: number }[]; clamped: boolean }>(
      `${base}/devices/${device}/streams/${encodeURIComponent(stream)}?` +
        new URLSearchParams({ from: new Date(q.from).toISOString(), to: new Date(q.to).toISOString(), bucket: q.bucket, fn: q.fn || 'avg', tz: q.tz }),
    ),
  // The time in each category, for each interval or, without a bucket, the whole period.
  states: (device: string, stream: string, q: { from: number; to: number; bucket?: string; rules: SortRule[]; hold?: string; tz: string }, base = '/api/v1') =>
    request<{ to: string; states: StateTime[] }>(
      `${base}/devices/${device}/streams/${encodeURIComponent(stream)}?` +
        new URLSearchParams({
          from: new Date(q.from).toISOString(), to: new Date(q.to).toISOString(), tz: q.tz,
          states: q.rules.length ? JSON.stringify(q.rules.map(({ op, value }) => ({ op, value }))) : '',
          ...(q.bucket ? { bucket: q.bucket } : {}), ...(q.hold ? { hold: q.hold } : {}),
        }),
    ),
  // Readings as stored, oldest first.
  points: (device: string, stream: string, from: string, to: string, limit: number, base = '/api/v1') =>
    request<{ points: Point[] }>(
      `${base}/devices/${device}/streams/${encodeURIComponent(stream)}?` + new URLSearchParams({ from, to, limit: String(limit) }),
    ).then((r) => r.points),
}

// "site=hangar-7, model=th-200" <-> { site: 'hangar-7', model: 'th-200' }
export function parseLabels(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of text.split(',')) {
    const [k, ...rest] = part.split('=')
    if (k?.trim()) out[k.trim()] = rest.join('=').trim()
  }
  return out
}
export const formatLabels = (l: Record<string, string> = {}) =>
  Object.entries(l)
    .map(([k, v]) => `${k}=${v}`)
    .join(', ')
