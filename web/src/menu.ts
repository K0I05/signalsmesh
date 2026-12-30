// Every page of the app, grouped as the side menu shows them.
export interface Page {
  to: string
  name: string
  icon: string
  help: string // the guide about it, with the heading to start at
  also?: string // other words people may search for
  admin?: boolean
}
export const MENU: { title: string; pages: Page[] }[] = [
  {
    title: 'Monitor',
    pages: [
      { to: '/', name: 'Overview', icon: 'overview', help: 'finding-your-way#overview', also: 'home start map attention' },
      { to: '/systems', name: 'Systems', icon: 'systems', help: 'systems', also: 'high wind warning corridor templates sites groups equipment' },
      { to: '/replay', name: 'Replay', icon: 'replay', help: 'replay', also: 'history past back in time playback timeline slider rewind night before review what happened digital twin' },
      { to: '/dashboards', name: 'Dashboards', icon: 'dashboards', help: 'dashboards', also: 'charts tiles maps' },
      { to: '/devices', name: 'Devices', icon: 'devices', help: 'devices', also: 'sensors streams attributes commands' },
      { to: '/assets', name: 'Assets', icon: 'assets', help: 'devices#device-types-and-assets', also: 'sites roads segments buildings map position' },
      { to: '/relationships', name: 'Relationships', icon: 'relations', help: 'relationships', also: 'digital twin contains feeds measures controls serves affects cause topology dependencies building floor room graph diagram import export' },
      { to: '/cameras', name: 'Cameras', icon: 'cameras', help: 'highway-corridor#look-at-the-equipment', also: 'pictures images photos snapshots' },
      { to: '/roads', name: 'Road forecast', icon: 'road', help: 'road-network', also: 'ice snow winter weather temperature highway stretches salt import geojson' },
      { to: '/weather', name: 'Weather alerts', icon: 'weather', help: 'weather-alerts', also: 'warnings watches advisories official environment canada nws storm freezing rain snow wind radar settings source' },
      { to: '/winter', name: 'Winter maintenance', icon: 'winter', help: 'winter-maintenance', also: 'plow plough salt brine sand treatment routes snow ice mdss advice spreading' },
      { to: '/fields', name: 'Fields', icon: 'fields', help: 'fields-and-frost', also: 'farm farming agriculture frost orchard vineyard blueberry crop growth stage wet bulb degree days gdd irrigation watering water soil moisture evapotranspiration valve sprinkler drip potato heat units night' },
      { to: '/floods', name: 'Floods', icon: 'floods', help: 'floods', also: 'flood flooding water level stream river culvert underpass creek storm rain gauge high water road closed' },
      { to: '/parking', name: 'Parking', icon: 'parking', help: 'parking', also: 'car park lot garage street spaces free full occupancy gate counter accessible charging overstay time limit city' },
      { to: '/waste', name: 'Waste bins', icon: 'waste', help: 'waste-bins', also: 'garbage trash rubbish litter recycling refuse collection round route truck container dumpster fill level emptied city' },
      { to: '/buildings', name: 'Buildings', icon: 'buildings', help: 'buildings', also: 'town hall arena library office facility energy electricity gas heating ventilation hvac opening hours holidays schedule cost carbon waste comparison benchmark meter bms' },
      { to: '/signals', name: 'Signals', icon: 'signals', help: 'highway-corridor#see-how-the-signals-do', also: 'traffic lights performance split phase green arrivals coordination' },
      { to: '/vehicles', name: 'Vehicles', icon: 'vehicles', help: 'vehicles', also: 'fleet trucks avl gps tracker trips plow salt spreader winter maintenance roads teltonika traccar' },
      { to: '/alarms', name: 'Alarms', icon: 'alarms', help: 'alarms', also: 'rules alerts notifications shelve acknowledge' },
      { to: '/log', name: 'Operator log', icon: 'log', help: 'alarms#the-operator-log', also: 'logbook shift handover notes history who did what commands tags audit' },
      { to: '/calibrations', name: 'Calibrations', icon: 'calibrations', help: 'measurement#keep-track-of-calibrations', also: 'instruments certificates due overdue maintenance' },
      { to: '/incidents', name: 'Incidents', icon: 'incidents', help: 'highway-corridor#work-on-an-incident', also: 'crash accident event response plan log emergency' },
      { to: '/work-zones', name: 'Work zones', icon: 'work', help: 'across-agencies#plan-road-work', also: 'road work construction lanes closed closures wzdx feed roadwork' },
      { to: '/approvals', name: 'Approvals', icon: 'approvals', help: 'highway-corridor#decide-what-goes-up', also: 'approve proposals operator signs automatic live messages override hold take down' },
      { to: '/assistant', name: 'Ask', icon: 'ask', help: 'finding-your-way#ask', also: 'assistant ai chat' },
    ],
  },
  {
    title: 'Process',
    pages: [
      { to: '/flows', name: 'Flows', icon: 'flows', help: 'processing#build-a-flow', also: 'aggregation averages totals map' },
      { to: '/calculations', name: 'Calculations', icon: 'calculations', help: 'processing#write-a-calculation', also: 'formula geofence rollup levels warning hysteresis' },
      { to: '/automations', name: 'Automations', icon: 'automations', help: 'processing#let-something-happen', also: 'actions webhook' },
      { to: '/reports', name: 'Reports', icon: 'reports', help: 'processing#send-reports', also: 'email pdf csv schedule' },
    ],
  },
  {
    title: 'Connect',
    pages: [
      { to: '/edge-nodes', name: 'Edge nodes', icon: 'edge', help: 'devices#the-edge-node', also: 'smedge device connection settings configuration protocols serial cs125 modbus plc siemens s7 rockwell dnp3 opc ua bacnet ntcip onvif camera gateway connect equipment' },
      { to: '/device-types', name: 'Device types', icon: 'types', help: 'devices#device-types-and-assets', also: 'device profiles configuration units streams commands' },
      { to: '/integrations', name: 'Integrations', icon: 'integrations', help: 'devices#integrations', also: 'webhook ttn chirpstack secrets' },
      { to: '/lorawan', name: 'LoRaWAN', icon: 'lorawan', help: 'lorawan', also: 'gateways' },
      { to: '/firmware', name: 'Firmware', icon: 'firmware', help: 'devices#firmware', also: 'ota update rollout' },
    ],
  },
  {
    title: 'Manage',
    pages: [
      { to: '/workspaces', name: 'Workspaces', icon: 'workspaces', help: 'sharing#workspaces', also: 'members invite tenants yaml' },
      { to: '/sharing', name: 'Sharing', icon: 'sharing', help: 'sharing#share-with-another-organization', also: 'grants public link' },
      { to: '/packs', name: 'Starter packs', icon: 'packs', help: 'starter-packs', also: 'templates' },
      { to: '/admin', name: 'Admin', icon: 'admin', help: 'administration#users-limits-and-looks', also: 'users quotas branding', admin: true },
    ],
  },
]
