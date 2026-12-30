// Every page of the app, grouped as the side menu shows them.
export interface Page {
  to: string
  name: string
  icon: string
  also?: string // other words people may search for
  admin?: boolean
}
export const MENU: { title: string; pages: Page[] }[] = [
  {
    title: 'Monitor',
    pages: [
      { to: '/', name: 'Overview', icon: 'overview', also: 'home start map attention' },
      { to: '/systems', name: 'Systems', icon: 'systems', also: 'high wind warning corridor templates sites groups equipment' },
      { to: '/dashboards', name: 'Dashboards', icon: 'dashboards', also: 'charts tiles maps' },
      { to: '/devices', name: 'Devices', icon: 'devices', also: 'sensors streams attributes commands' },
      { to: '/assets', name: 'Assets', icon: 'assets', also: 'sites roads segments buildings map position' },
      { to: '/relationships', name: 'Relationships', icon: 'relations', also: 'digital twin contains feeds measures controls serves affects cause topology dependencies building floor room graph diagram import export' },
      { to: '/cameras', name: 'Cameras', icon: 'cameras', also: 'pictures images photos snapshots' },
      { to: '/roads', name: 'Road forecast', icon: 'road', also: 'ice snow winter weather temperature highway stretches salt import geojson' },
      { to: '/weather', name: 'Weather alerts', icon: 'weather', also: 'warnings watches advisories official environment canada nws storm freezing rain snow wind radar settings source' },
      { to: '/winter', name: 'Winter maintenance', icon: 'winter', also: 'plow plough salt brine sand treatment routes snow ice mdss advice spreading' },
      { to: '/fields', name: 'Fields', icon: 'fields', also: 'farm farming agriculture frost orchard vineyard blueberry crop growth stage wet bulb degree days gdd heat units night' },
      { to: '/signals', name: 'Signals', icon: 'signals', also: 'traffic lights performance split phase green arrivals coordination' },
      { to: '/vehicles', name: 'Vehicles', icon: 'vehicles', also: 'fleet trucks avl gps tracker trips plow salt spreader winter maintenance roads teltonika traccar' },
      { to: '/alarms', name: 'Alarms', icon: 'alarms', also: 'rules alerts notifications shelve acknowledge' },
      { to: '/log', name: 'Operator log', icon: 'log', also: 'logbook shift handover notes history who did what commands tags audit' },
      { to: '/calibrations', name: 'Calibrations', icon: 'calibrations', also: 'instruments certificates due overdue maintenance' },
      { to: '/incidents', name: 'Incidents', icon: 'incidents', also: 'crash accident event response plan log emergency' },
      { to: '/work-zones', name: 'Work zones', icon: 'work', also: 'road work construction lanes closed closures wzdx feed roadwork' },
      { to: '/approvals', name: 'Approvals', icon: 'approvals', also: 'approve proposals operator signs automatic live messages override hold take down' },
      { to: '/assistant', name: 'Ask', icon: 'ask', also: 'assistant ai chat' },
    ],
  },
  {
    title: 'Process',
    pages: [
      { to: '/flows', name: 'Flows', icon: 'flows', also: 'aggregation averages totals map' },
      { to: '/calculations', name: 'Calculations', icon: 'calculations', also: 'formula geofence rollup levels warning hysteresis' },
      { to: '/automations', name: 'Automations', icon: 'automations', also: 'actions webhook' },
      { to: '/reports', name: 'Reports', icon: 'reports', also: 'email pdf csv schedule' },
    ],
  },
  {
    title: 'Connect',
    pages: [
      { to: '/edge-nodes', name: 'Edge nodes', icon: 'edge', also: 'smedge device connection settings configuration protocols serial cs125 modbus plc siemens s7 rockwell dnp3 opc ua bacnet ntcip onvif camera gateway connect equipment' },
      { to: '/device-types', name: 'Device types', icon: 'types', also: 'device profiles configuration units streams commands' },
      { to: '/integrations', name: 'Integrations', icon: 'integrations', also: 'webhook ttn chirpstack secrets' },
      { to: '/lorawan', name: 'LoRaWAN', icon: 'lorawan', also: 'gateways' },
      { to: '/firmware', name: 'Firmware', icon: 'firmware', also: 'ota update rollout' },
    ],
  },
  {
    title: 'Manage',
    pages: [
      { to: '/workspaces', name: 'Workspaces', icon: 'workspaces', also: 'members invite tenants yaml' },
      { to: '/sharing', name: 'Sharing', icon: 'sharing', also: 'grants public link' },
      { to: '/packs', name: 'Starter packs', icon: 'packs', also: 'templates' },
      { to: '/admin', name: 'Admin', icon: 'admin', also: 'users quotas branding', admin: true },
    ],
  },
]
