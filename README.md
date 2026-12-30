<p align="center"><img src="docs/brand/logo.svg" alt="SignalsMesh logo" width="112"></p>

# SignalsMesh

SignalsMesh is an open-source (Apache 2.0) IoT platform for collecting, processing, visualizing and
acting on device data, on-premise or in the cloud. It is built for operators who run hundreds to
tens of thousands of devices and dashboards across many organizations.

What makes it different:

- **Share without copying.** Every device, stream and dashboard has one owner workspace. Owners hand
  out revocable grants to other workspaces, teams or users, limited by stream, data window and expiry.
- **Manage by rule, not by click.** Labels, smart groups and templates let one change reach a whole fleet.
- **Aggregation built in.** Time windows, counters, group and hierarchy rollups are flow steps, not scripts.
- **Processing without a rule graph.** Formulas, geofences and automations are short, testable definitions.
- **Configuration as code.** Every resource has a YAML form for review, diff and Git sync.
- **Light to run.** One binary plus PostgreSQL (with TimescaleDB) for a site; the same code scales out.

## Guides

**[Step-by-step guides with pictures](docs/README.md)** show how to install SignalsMesh and use it. This page is the reference for
every setting. Both are in the app as well, under **Help and guides**, and work there without the internet.

[<img src="docs/images/corridor-dashboard.png" width="700" alt="The dashboard of a road with its map, camera, signs and alarms">](docs/highway-corridor.md)

| Guide | |
| --- | --- |
| [Getting started](docs/getting-started.md) | install it, add a device, see its readings |
| [Finding your way](docs/finding-your-way.md) | menu, workspaces, search, your account, on a phone |
| [How do I …?](docs/how-to.md) | short answers to what people want to do, with links |
| [The ideas behind it](docs/ideas.md) | what the words mean, which tool is for which job, good habits |
| [When something does not work](docs/troubleshooting.md) | no data, no alarm, no message on the sign: what to look at first |
| [The map and systems](docs/systems.md) | hundreds of devices on one map, equipment that does one job as one item, templates |
| [Replay](docs/replay.md) | go back to any moment and see the map, alarms and equipment as they were |
| [Dashboards](docs/dashboards.md) | tiles, pickers, drawings, public links |
| [Alarms](docs/alarms.md) | rules, acknowledging, shelving, the operator log |
| [Alarms by text and phone call](docs/alarm-calls.md) | call people one after the other until somebody answers |
| [Flows, automations and reports](docs/processing.md) | averages, formulas, actions, emailed summaries |
| [Relationships](docs/relationships.md) | what feeds, measures, controls and serves what, what a failure affects, and which alarm explains others |
| [Warnings you set up yourself](docs/warnings.md) | which readings, which levels, what each sign shows |
| [Data quality](docs/data-quality.md) | which readings to trust, and what happens with the others |
| [Data delivery and uptime](docs/data-delivery.md) | monthly figures for a contract: expected and received, feed, outages |
| [Devices](docs/devices.md) | labels, CSV import, equipment behind an edge node, attributes, commands, tags, other networks, firmware |
| [LoRaWAN sensors](docs/lorawan.md) | gateways, sensors, payload formats, and what to do when one does not join |
| [Public stations](docs/public-stations.md) | airports, roads, buoys, rivers, tide gauges and air quality of others as devices |
| [Measurement and calibration](docs/measurement.md) | 4-20 mA signals, broken sensors, tanks, flow totals, when each instrument is due |
| [Starter packs](docs/starter-packs.md) | ready-made rules and dashboards for one kind of work |
| [Workspaces and sharing](docs/sharing.md) | who sees what, inside and outside your organization |
| [Running a server](docs/administration.md) | users, quotas, safety, backups, updates |
| [A highway corridor](docs/highway-corridor.md) | signs, weather, detectors, signals, cameras, approvals, incidents |
| [Incidents and work zones across agencies](docs/across-agencies.md) | share a live incident, plan road work, read and publish work zone feeds |
| [High wind warnings](docs/high-wind.md) | gusts on signs, beacons above a limit |
| [Road forecast](docs/road-forecast.md) | ice and grip in the next 24 hours, and how far to trust it |
| [Road forecast for a network](docs/road-network.md) | which kilometre freezes first, on a map by the hour |
| [Winter maintenance](docs/winter-maintenance.md) | when to plow and salt each route, why, and what was done |
| [Vehicles](docs/vehicles.md) | trucks on the map, their trips, and when each road was last plowed and salted |
| [Weather radar](docs/weather-radar.md) | rain and snow on maps, warnings before they reach a road |
| [Weather alerts](docs/weather-alerts.md) | official alerts of Canada and the US on your roads: alarms, emails, sign messages |
| [Floods](docs/floods.md) | when water gets onto a road, signs before it does |
| [Parking](docs/parking.md) | free spaces now, how full each street and lot usually is, cars that stay too long |
| [Waste bins](docs/waste-bins.md) | when each bin will be full, and a round of those that need it |
| [Fields and frost](docs/fields-and-frost.md) | which field gets a harmful frost tonight, by crop and growth stage |
| [Irrigation](docs/irrigation.md) | when a field needs water, how much, and a valve that a person opens |
| [Livestock barns](docs/barns.md) | heat stress, stale air, fans, power and water, with a call when a fan stops |
| [Buildings](docs/buildings.md) | what runs although nobody is there, since when and at what cost, how buildings compare, a page for each tenant, rooms on a drawing, and other temperatures that a second person approves |
| [Air, water and sea](docs/air-water-sea.md) | air quality indexes, river and lake probes, buoys and tide gauges |

> Status: in development. The features on this page are built and tested, the roadside equipment with simulators only.
> [docs/design.md](docs/design.md) has the design and the roadmap.

## Quick start

Requirements: Go 1.26+, Node 22+, Docker.

```sh
make db        # start TimescaleDB in Docker
make web       # build the Vue app (embedded into the binary)
make run       # build and start the server on http://localhost:8080
```

Or everything in containers:

```sh
make up        # writes deploy/.env with a new password and key the first time
```

Without `make`, run `sh deploy/init-env.sh` or fill in a copy of `deploy/.env.example` as `deploy/.env`, and then
`docker compose -f deploy/docker-compose.yml up --build`. Read [Running it safely](#running-it-safely) before others
can reach the server.

Web development with hot reload: run the server, then `cd web && npm run dev` (proxies `/api` to :8080).

## First sign-in

On an empty database the server creates an install admin (`SIGNALSMESH_ADMIN_EMAIL`). Set
`SIGNALSMESH_ADMIN_PASSWORD` to sign in with email and password; either way a one-time API token is
printed in the log, which also works on the sign-in page ("Use an API token") and as
`Authorization: Bearer <token>`.

People sign in with:

- **Email and password** (Argon2id hashes, lockout after 10 failures for 15 minutes), with optional
  **two-factor codes** from any authenticator app and ten one-time recovery codes. Set it up under
  your account page.
- **Single sign-on** with any OpenID Connect provider (Google, Microsoft Entra ID, Okta, Keycloak,
  Authentik ...). New users can be created on first sign-in, join a workspace with a role, and get
  roles from the provider's groups (`groupRoles`, raised on every sign-in, never lowered).
- **API tokens** for scripts, `smctl` and GitOps. They last a year unless you choose 30 or 90 days, or no end.

Web sign-ins are sessions that end after `SIGNALSMESH_SESSION_TTL` or on sign-out; changing a
password ends the others. **Your account** lists them and your API tokens, and can end each. Ten wrong
passwords or codes in a row lock an account for 15 minutes. Install admins can add users, set passwords and disable accounts on the
Admin page, and can open **self-registration** (optionally only for some email domains): each new
account gets its own top-level workspace with the quotas the admin chose. With **email confirmation**
on (it needs `SIGNALSMESH_PUBLIC_URL` and SMTP), a new account can sign in only after opening the link
emailed to it; the sign-in page can send the link again, at most once a minute.

Single sign-on providers are a JSON array in `SIGNALSMESH_OIDC` (or a file in `SIGNALSMESH_OIDC_FILE`):

```json
[{"id": "corp", "name": "Company login", "issuer": "https://login.example.com/realms/corp",
  "clientId": "signalsmesh", "clientSecret": "...", "autoCreate": true,
  "allowedDomains": ["example.com"], "workspace": "main", "role": "viewer",
  "groupsClaim": "groups", "groupRoles": {"iot-admins": "main:admin"}}]
```

The provider's redirect URL is `<SIGNALSMESH_PUBLIC_URL>/api/v1/auth/oidc/<id>/callback`.

## Sending data

Each device gets an access token when it is created.

```sh
# HTTP
curl -X POST http://localhost:8080/api/v1/ingest \
  -H "Authorization: Device <device-token>" -d '{"temperature": 21.5, "door": true}'

# MQTT: username = device token, topic sm/v1/streams (port 8883 with encryption, see "Running it safely")
mosquitto_pub -h localhost -u <device-token> -t sm/v1/streams -m '{"ts": 1798772645000, "values": {"kwh": 12.4}}'
```

A payload is either a flat object of stream values or `{"ts": ..., "values": {...}}`, where `ts` is
Unix milliseconds or RFC 3339. Times more than a day ahead or before 1970 are refused: the clock of such a
device needs setting.

### Cameras

Any device can send pictures as well as readings. Pictures are JPEG or PNG, up to 10 MiB and
25 megapixels each. Network cameras that speak ONVIF, fixed or pan-tilt-zoom, can also be watched live and
moved; see [below](#live-video-and-pan-tilt-zoom-onvif).

```sh
# HTTP; ?ts= gives the time it was taken, otherwise it is now
curl --data-binary @photo.jpg -H "Authorization: Device <device-token>" \
  "http://localhost:8080/api/v1/device/images?ts=1798772645000"

# MQTT: the file itself on sm/v1/images
mosquitto_pub -h localhost -u <device-token> -t sm/v1/images -f photo.jpg
```

Cameras that upload by themselves can use the same address with the token as password (Basic
sign-in), and may send the picture as a form file. Cameras that only serve a picture on their own
network are read by the [edge node](#edge-node-plcs-modbus-dnp3-opc-ua-and-bacnet). The same picture sent
twice for the same time is stored once.

**Looking at them.** The Cameras page shows the newest picture of every camera. A device's Pictures tab
goes back in time, filters by day, adds a note, downloads, deletes and marks pictures to keep for good.
A `camera` dashboard tile shows one camera or every camera with certain labels.

**How long they stay.** Pictures are deleted after 30 days (`SIGNALSMESH_IMAGE_KEEP_DAYS`), or after
the time set on the camera's Pictures tab, except those marked to keep. They are stored in PostgreSQL,
so they are in its backups and they make it grow: a camera that sends a 200 kB picture every five minutes
adds about 1.7 GB in 30 days. Install admins can limit the megabytes per top-level workspace.

**Quiet cameras and sharing.** Each picture also writes its size in kB to the stream `image`. A camera
that stops sending shows up as quiet on the Overview page after an hour (or what its label `quiet_after` says, like `10m`), but alarm rules compare values and
cannot raise an alarm for silence. Shares treat pictures like that stream: a share without a list of
streams includes them, a share with one includes them only if it lists `image`, and its start date applies.
Pictures are stored as sent, including any location the camera wrote into the file.

#### Live video and pan-tilt-zoom (ONVIF)

The [edge node](#edge-node-plcs-modbus-dnp3-opc-ua-and-bacnet) reaches cameras on its network over ONVIF (Profile S, and
the media service of Profile T), so the server needs no way in to them:

```yaml
cameras:
  - name: gate-camera
    onvif: 192.168.1.60            # smedge discover onvif lists the cameras on a network
    username: viewer
    password: ${GATE_CAMERA_PASSWORD}
    token: smd_...
```

On the camera's Pictures tab you can then:

- **set how often it takes a picture**, from every second to every 7 days, or only when asked. This is the shared
  attribute `snapshot_every` (`"30s"` or `"off"`) and goes before `every` in the file;
- **watch it live**, which starts in a second or two and needs the same permission as the pictures;
- **move it** while you hold a button, go to its presets, and store or delete them. This needs the permission to send
  commands. A move ends by itself after 5 seconds unless it is renewed, so a lost connection does not leave a camera turning.

A `camera` tile for one device can show live video too. Public links only show pictures.

Other programs move a camera with the command `ptz`: `{"pan": 0.5, "tilt": 0, "zoom": 0, "seconds": 5}` with speeds from
-1 to 1, `{"stop": true}`, `{"preset": "Depot"}`, `{"home": true}`, `{"savePreset": "Yard"}` or `{"deletePreset": "Yard"}`.

Video leaves the camera's network only while someone watches, once however many do, and is not recorded. It is sent on
as the camera encodes it, without sound. Every current browser plays H.264. Whether H.265 plays depends on the browser
and the computer, so `smedge` picks an H.264 stream of at most 1280 pixels wide unless `liveProfile` names another. A page
shows at most four cameras live. Live video goes through one server's memory: with several servers, have the load balancer
send `/api/v1/device/events`, `/api/v1/device/video` and `/api/v1/devices/{id}/video` to the same one. A proxy in front
must not buffer these answers or cut them off when they go on for long.

### Integrations (TTN, ChirpStack, any webhook)

An integration is a secret URL (`/api/v1/hooks/smi_...`) that another system posts JSON to, plus a
converter that says where the device key, time and readings are. No code is run. Presets cover
The Things Stack uplinks (`preset: ttn`) and ChirpStack's HTTP integration (`preset: chirpstack`,
only `up` events are stored), and Traccar's position forwarding (`preset: traccar`, for [vehicles](#vehicles)); for anything else, give paths:

```json
{"items": "readings", "device": "sensor.id", "time": "ts", "values": "data",
 "fields": {"rssi": "radio.rssi"}, "match": "label:serial", "createDevices": true,
 "labels": {"kind": "environment"}, "verify": {"header": "X-Webhook-Secret", "secret": "hook-key"}}
```

Paths use dots and `[n]`; nested readings become streams like `battery.volts`. Unknown devices are
added to the workspace when `createDevices` is on (within its quota). `verify` checks a header against
a workspace secret. The web page has a **Test** box that converts a pasted message without storing it.

For a system that does not post, an integration can **fetch** a web address that answers with JSON:

```json
{"items": "stations", "device": "id", "time": "observed", "values": "data", "createDevices": true,
 "fetch": {"url": "https://api.example.com/latest?token=${secret:weather-key}", "every": 600,
           "headers": {"X-Api-Key": "${secret:other-key}"}}}
```

`every` is in seconds, 60 to 86400. Messages that are not newer than the last one of their device are left out, and so are those of
devices you do not have, unless `createDevices` is on. An address that fails is asked less and less often, down to every 2 hours. Answers
hold at most 8 MiB, and a redirect to another host is refused so that keys do not leak. **Test** without a message fetches at once.

Integrations can also carry **downlinks** back. Add a `downlink` block and `downlink` commands for the
integration's devices go out through the other system (the device's IDs come from its last uplink):

```json
{"preset": "ttn", "downlink": {"kind": "ttn", "url": "https://eu1.cloud.thethings.network",
  "webhook": "signalsmesh", "secret": "ttn-api-key"}}
{"preset": "chirpstack", "downlink": {"kind": "chirpstack", "url": "https://chirpstack.example.com:8090",
  "secret": "chirpstack-token"}}
{"device": "id", "values": "data", "remote": "id",
 "downlink": {"kind": "webhook", "url": "https://example.com/downlink"}}
```

`ttn` uses The Things Stack's webhook downlink push (an API key with traffic write rights), and
`chirpstack` the ChirpStack v4 REST API's device queue (an API token). `webhook` posts
`{"device", "deviceId", "remote", "app", "fPort", "data" (base64), "confirmed"}`, with the secret as a
bearer token if set. Every server checks for queued downlinks every two seconds; each goes out once,
and the command succeeds or fails with the other system's answer. Devices the built-in LoRaWAN server
knows use that instead.

### Secrets

Workspace admins store passwords and API keys as secrets, encrypted with AES-256-GCM under
`SIGNALSMESH_SECRET_KEY` and never returned by the API. Use them as `${secret:NAME}` in alarm webhook
URLs and headers, and in integration checks. Child workspaces can use their parents' secrets.

### Attributes

Besides streams, a device or asset keeps named values that are not time series: a location, a
serial number, a setpoint. There are three scopes:

- **server**: set by people (or `smctl`, templates, the API); devices never see them;
- **shared**: set by people and pushed to the device whenever they change;
- **client**: reported by the device.

Set them on the device page or with `PUT /api/v1/resources/{id}/attributes/{server|shared}` and a JSON
object. Values can be any JSON up to 16 KiB; a device holds up to 500. Reading needs `read_data`,
shared attributes can be changed by grantees with `write_attributes`, server ones need `manage`. A share
of only some streams leaves the attributes out, except that who may also send commands sees the client ones,
which say what the device can do.
Devices use them like this:

```sh
# MQTT: shared attributes arrive as one JSON object on subscribe and after each change
mosquitto_sub -h localhost -u <device-token> -t sm/v1/attributes/<device-id>
mosquitto_pub -h localhost -u <device-token> -t sm/v1/attributes -m '{"firmware": "1.4.2"}'

# HTTP
curl http://localhost:8080/api/v1/device/attributes -H "Authorization: Device <device-token>"
curl -X POST http://localhost:8080/api/v1/device/attributes -H "Authorization: Device <device-token>" -d '{"firmware": "1.4.2"}'
```

### Commands and firmware updates

Send a device a command from its page (or `POST /api/v1/devices/{id}/commands` with
`{"name": "reboot", "params": {...}, "ttl": "1h"}`). If the device has a type that declares commands,
only those names are accepted, and its [interlocks](#working-with-equipment) must allow them. A `reason` goes in the
operator log. Devices pick commands up either way:

```sh
# MQTT: subscribe to your own topic; commands arrive as {"id", "name", "params", "expiresAt"}
mosquitto_sub -h localhost -u <device-token> -t sm/v1/commands/<device-id>
# ...and report back on sm/v1/commands/result: {"id": "...", "ok": true, "result": {...}}

# HTTP polling: GET returns queued commands, POST reports the outcome
curl http://localhost:8080/api/v1/device/commands -H "Authorization: Device <device-token>"
curl -X POST http://localhost:8080/api/v1/device/commands/<id> -H "Authorization: Device <device-token>" -d '{"ok": true}'
```

`GET /api/v1/device/whoami` tells a device its ID and command topic. A command that is not finished
by its `ttl` (10 s to 7 days) expires; one sent but not answered is sent again after a while. Without a
`ttl` it is an hour, but 5 minutes for what an edge node carries out (`write`, `ptz` and `snapshot`), so that
a sign or a valve does not follow an old order when a connection comes back. For the same reason a `write` is
not sent again once a later one for the same stream went out. Cancelling stops a command that still waits;
one that the device already has may be carried out all the same, and then shows how it ended. An edge node
keeps on disk what it carried out until the server knows, so that a restart does not repeat a command.

A device that gets a new token, or is deleted, loses its MQTT connection within half a minute. MQTT client IDs
only need to be unique for one device.

Firmware updates are rollouts: an admin uploads an image on the **Firmware** page, picks devices by
label and a wave size, and previews the plan. Each device in a wave gets an `ota_update` command with
`{firmwareId, name, version, size, sha256, url}`; it downloads `url` with its device token, checks the
SHA-256 and reports the result like any command. The next wave starts after the wait you chose and
once the current one has finished. If more of a wave fails than the limit you set, the rollout pauses
with the reason shown; resuming accepts that wave and carries on.

### Edge node: PLCs, Modbus, DNP3, OPC UA and BACnet

`smedge` runs next to the equipment (a Raspberry Pi is plenty). It polls PLCs, Modbus TCP units, RTUs with DNP3, OPC UA
servers, BACnet/IP controllers, roadside equipment (NTCIP), visibility sensors on a serial line and flashing beacons (HTTP), accepts readings from local devices on the LAN, keeps everything
in a disk buffer while the link to the server is down, and sends it in order, with the original
times, when the link is back. Each unit, server or controller maps to one SignalsMesh device by its
token.

```sh
go build -o smedge ./cmd/smedge                         # or GOOS=linux GOARCH=arm64 for a Pi
smedge simulate -listen :5020 -bacnet :47808 &          # fake Modbus and BACnet equipment
smedge discover bacnet                                  # list BACnet devices (Who-Is)
smedge check -config deploy/edge/edge.example.yaml      # read every point once
smedge run -config deploy/edge/edge.example.yaml
```

#### Setting it up in the app

Instead of writing a file for each edge node, add it under **Edge nodes** in the app. It shows a file with four settings,
`server`, `token`, `dataDir` and `app`, to start `smedge` with. All equipment is then set up in forms, for every protocol below:
**Test connection** has the edge node read it once with the settings as typed, and **Find on its network** lists BACnet
devices and ONVIF cameras. A change arrives within seconds, without a restart. The
[devices guide](docs/devices.md#set-it-up-in-the-app) shows it with pictures.

- An edge node that runs already gets `app: {}` in its file, next to the `token` of its own device. What the file has goes on as
  before and is not interrupted by changes in the app.
- **Equipment from the file shows in the app** with all its settings, and can be taken over there and given back. The file is never
  changed; the edge node skips what the app has taken over. Its passwords are not sent to the server: they show as `${FILE}`, which the edge node fills in
  itself, and only for the address that the file has them for. Equipment that a rule of the edge node uses (as the file says, or by a wind warning's settings from the app), or with a password inside its address,
  stays in the file. The file's settings are sent only with `app` in it.
- **Writing needs two keys:** `writable` on the point or device in the app, and `allowWrites: true` under `app` in the file.
  Without the second, nothing from the app is ever written to, whoever set it up. Pan, tilt and zoom of a camera is not writing.
- **It can't cut itself off.** The server's address and the token are only in the file. A setup that the edge node can't
  start with, or that makes it stop three times in a row, is left for the last one that worked, and the page says why. A mistake in
  one device leaves the others alone. The setup is kept on disk, readable only by the user that runs `smedge`, so it starts without the server.
- Only admins of the edge node's workspace see and change this. The equipment can be in that workspace or in one inside it, and signs in through
  the edge node, so it needs no token. Changes are in the audit log.
- Passwords, SNMP communities and the values of headers are encrypted with `SIGNALSMESH_SECRET_KEY` and not shown again. When the address changes,
  they have to be typed again. The edge node gets them over its connection to the server, so use https. To keep one off the server, write `${SMEDGE_NAME}` and set
  that variable on the edge computer; only names that start with `SMEDGE_` work here.
- Certificates for OPC UA are files in `certs` under `dataDir`, or in `certDir` under `app`; the app only knows their names.
- The rules that an edge node runs by itself, such as `queueWarnings`, stay in the file and can only use equipment that is in the file.
- Both kinds of equipment have a buffer of `maxBufferMB` of their own.

**Modbus** points name a table (`holding`, `input`, `coil`, `discrete`), an address, a type
(`uint16` default, `int16`, `uint32`, `int32`, `float32`, `uint64`, `int64`, `float64`), `wordSwap`
for meters that put the low word first, and `scale`/`offset`. Neighbouring points are read in one
request.

**PLCs** are read in their maker's own protocol; see [below](#plcs).

**OPC UA** devices give an `endpoint` (`opc.tcp://host:4840`) and points with a `node` id
(`ns=2;s=Boiler1.Temperature`). Security is `none`, `sign` or `encrypt` (Basic256Sha256 unless
`policy` says otherwise); signed or encrypted sessions need the edge's own `certFile` and `keyFile`,
which the server must trust. Add `username` and `password` (`${ENV_NAME}` reads it from the
environment) for servers that require a login. All points of a device are read in one request.
With `subscribe: true` the server reports changes as they happen instead (an OPC UA subscription,
sent every `publishInterval`, 1s by default); a point's `deadband` skips changes smaller than that
amount. Subscriptions reconnect on their own after the server goes away.

**BACnet** devices give an `address` (port 47808 unless stated) and points with an `object`
(`analog-input:1`, or short `ai:1`) and optionally a `property` (`present-value` by default).
Controllers behind a BACnet router, such as MS/TP field devices, also need `network` and `mac`
(hex, `0c` for station 12); `smedge discover bacnet` prints both. Binary objects come through as
true/false. Points are read with ReadPropertyMultiple, many at a time, and long answers arrive in
segments; controllers without it are read one property at a time, which smedge works out by itself.

**Cameras** give their address as `onvif`, or the `url` of their still picture if they don't speak ONVIF.
`every` is how often to take a picture (5 minutes unless stated or set in the app), `snapshots: false` takes them only
when asked, and `username` and `password` sign in to the camera. With `onvif`, `profile` and `liveProfile` name the
camera's profiles for pictures and for live video, `live: false` and `ptz: false` leave out live video and movement, and
`url` helps with a camera that does not say where its pictures are. `smedge check` prints what a camera offers. `skipTLSVerify`
accepts a camera's own certificate. The password only goes to the address you gave. A `snapshot` command, or **Take a picture** in the app, takes one
right away. Pictures wait on disk while the link is down, up to `maxImageBufferMB` (512).

Points marked `writable` can be set from the server with a `write` command:
`{"stream": "setpoint", "value": 21.5}`. Scale and offset are undone before writing; OPC UA writes
use the node's own type, and BACnet writes go at `priority` 16 unless the point says otherwise
(`"value": null` releases that priority). `min` and `max` on a point are the lowest and highest number that the edge node
writes there, in the units of the stream, whoever sends it. `modbus_write` still works as a name for the same command.

With `listen` set, local devices post to the edge exactly as they would to the server
(`POST /api/v1/ingest` with their device token), and `GET /status` shows each buffer's backlog and
the last error. The buffer is capped by `maxBufferMB`; past it the oldest data goes first. A batch the
server refuses as invalid is dropped so it cannot block newer data; anything else (offline, 5xx,
quota) is kept and retried. Give the edge its own `token` to get `edge.backlog_bytes`,
`edge.dropped_samples` and `edge.poll_errors` as streams you can alarm on.

#### PLCs

```yaml
plc:
  - name: tank-1
    kind: s7
    address: 192.168.1.50
    token: smd_replace_me
    every: 5s
    points:
      - {stream: level, address: DB5.DBD0, type: real}
      - {stream: setpoint, address: DB5.DBD12, type: real, writable: true, min: 0, max: 80}
      - {stream: pump, address: DB5.DBX16.0, writable: true}
```

| `kind` | PLCs | Port | Addresses, as in the programming tool | Set up in the PLC first |
| --- | --- | --- | --- | --- |
| `s7` | Siemens S7-300, 400, 1200, 1500 | 102 | `DB5.DBD0`, `DB5.DBW4`, `DB5.DBX6.1`, `MW10`, `M0.1`, `IW64`, `Q0.0` | S7-1200 and 1500: permit PUT/GET communication, and turn off *optimized block access* of the data blocks |
| `logix` | Rockwell ControlLogix, CompactLogix | 44818 | tags: `Level`, `Tank[2].Level`, `Program:Main.Level`, `Status.3` | the tag's external access: read, or read/write |
| `micro800` | Rockwell Micro800 | 44818 | tags, as above | |
| `melsec` | Mitsubishi iQ-R, Q, L | yours | `D100`, `D100.A`, `W1F`, `R0`, `ZR0`, `M20`, `X1F`, `Y10`, `TN5` | a TCP port for the MC protocol (SLMP) in binary, with writing in RUN if you want to write |
| `melsec-fx` | Mitsubishi iQ-F (FX5) | yours | the same, with X and Y in octal | the same |
| `omron-fins` | Omron CS, CJ, CP | 9600 | `D100`, `D100.03`, `CIO0.01`, `W10`, `H5`, `A392`, `E0_100` | FINS/TCP on |
| `omron-nj` | Omron NJ, NX | 44818 | tags, as above | publish the variables to the network |

- **Other makes** mostly speak Modbus TCP or OPC UA, such as Schneider Modicon and ABB AC500; use `modbus` or `opcua` for those.
  Newer PLCs of the makers above have an OPC UA server too. Prefer it where you can: it can sign in and encrypt.
- `slot` is where the CPU is: 1 unless given for `s7` (2 for an S7-300, as in the hardware configuration for an S7-400, which may
  need `rack` too), 0 for `logix`.
- `type` is as in PLC programs (`bool`, `byte`, `sint`, `int`, `uint`, `word`, `dint`, `udint`, `dword`, `lint`, `real`, `lreal`) or as for Modbus,
  and `bcd16` or `bcd32`. Tags say their type themselves, all but BCD. Without a type, a word is a whole number from 0. Numbers of 32 and 64
  bits are put together in the order usual for the make; `wordSwap: true` is for programs that do it the other way round.
- Neighbouring addresses are read in one request, so keep what you read together in the PLC's memory.
- **Not possible yet:** text, whole structures, arrays of BOOL in Logix, timers and counters in S7 and FINS. One bit of a word can be read
  everywhere, and written in S7 and FINS only.

These protocols have **no password and no encryption**. Keep PLCs on a network of their own with the edge node, and leave `writable`
out where you only want to read. The edge node cannot stop a PLC or change its program. It does **not** replace the PLC, its interlocks or a safety
system: a command can come late or not at all, so the PLC must stay safe without it.

This has been tried with simulated PLCs only, not with real ones. Start with a point that you only read, and compare it with the
programming tool, before you write anything.

#### DNP3: RTUs and relays

For the remote terminal units (RTUs), protection relays and controllers of water, power and gas sites that speak DNP3 (IEEE 1815) over TCP:

```yaml
dnp3:
  - name: pumping-station-4
    address: 10.20.0.14          # port 20000 unless given
    outstation: 10               # the DNP3 address of the RTU
    master: 1                    # the DNP3 address that it expects from us, 1 unless given
    token: smd_replace_me
    every: 10s
    points:
      - {stream: level, point: "analog-input:0", scale: 0.1}
      - {stream: door_open, point: "bi:8"}
      - {stream: pumped, point: "counter:0"}
      - {stream: setpoint, point: "analog-output:0", writable: true, min: 10, max: 90}
      - {stream: breaker, point: "binary-output:1", writable: true, control: trip-close, pulse: 500ms}
```

- **Points:** `binary-input` (`bi`), `double-bit-input` (`dbi`), `binary-output` (`bo`), `counter` (`ctr`), `frozen-counter` (`fctr`),
  `analog-input` (`ai`) and `analog-output` (`ao`), with the index from the RTU's point list, which starts at 0.
- **Nothing is lost while the line is down.** Each time, the edge node first fetches the events that the RTU has kept, with the times when they
  happened, and then all present values. The RTU forgets an event only once it is on the edge node's disk. If its memory ran full, the
  device's failures say so.
- `events: false` leaves the events in the RTU, for one that has a memory for a single master and already has another one.
- **The clock** of the RTU is set when it asks for that, in UTC. `setClock: false` leaves it to someone else. Events from a clock that is
  plainly wrong get the time at which they were fetched.
- **Quality:** a value that the RTU marks as offline, out of range, or not measured since its restart is left out, with the reason.
- **Commands** are selected first and then operated; `direct: true` on the device is for RTUs that only take direct operation. `control` of a
  `binary-output` is `latch` (unless given), `pulse`, which only takes true, or `trip-close`, where true closes and false trips. `pulse` is how long,
  1s unless given. `type` of an `analog-output` is `float` (unless given), `double`, `int32` or `int16`. A command that gets no answer is
  **not** sent again, and says that it may have been carried out.
- **Not possible yet:** secure authentication and TLS, serial lines and UDP, and RTUs that send without being asked or that call the master. The edge node
  asks the RTU to wait until it is asked, so an alarm takes up to `every` to arrive.

DNP3 in this form has **no password and no encryption**: put a VPN or a private network between. It has been tried with a simulated RTU only,
and has no conformance certificate. Start with reading, and do not put it in place of a master station that people rely on.

#### Measurements: 4-20 mA, tanks and totals

Points of PLCs, Modbus, DNP3, OPC UA and BACnet can turn what an instrument sends into a measurement:

```yaml
    points:
      - stream: volume
        address: IW64
        type: int
        signal: {type: 4-20mA, raw: [0, 27648], range: [0, 5]}   # the card counts 0 at 4 mA, 27648 at 20 mA: 0 to 5 m
        lookup: [[0, 0], [1, 2.1], [2.5, 7.8], [5, 15.7]]        # a level of 1 m is 2.1 m³, and so on
      - stream: flow
        address: DB5.DBD8
        type: real
        cutoff: 0.2                                              # anything smaller is 0
        total: {stream: flow_total, per: h}                      # flow is in m³ per hour, so this is in m³
```

| Field | What it does |
| --- | --- |
| `signal` | An analog signal: `type` is `4-20mA` (unless given), `1-5V`, `2-10V`, `0-20mA`, `0-10V` or `0-5V`. `raw` is what the register holds at both ends; without it, the register holds the mA or V. `range` is what the ends mean, and may run backwards. `root: true` takes the square root, for a flow measured by pressure drop when the transmitter does not. It takes the place of `scale` and `offset`. |
| `cutoff` | Values closer to 0 than this are 0, so that a resting meter does not count |
| `lookup` | Pairs from low to high, with a straight line between them, and the first and last value beyond them |
| `total` | Adds the value up in a stream of its own; `per` is the time of the rate: `s`, `min` or `h` |

They apply in that order, and a point that has one of them cannot be `writable`.

- **Sensor faults.** A signal that starts above 0 shows when its wire is broken: 3.6 mA or less and 21 mA or more is a fault, as in the
  NAMUR recommendation NE 43 (in the same proportion for volts). The point then sends **no value**, and `<stream>.fault` is 1 for too low and 2 for
  too high, or 0 while all is well. Make an [alarm](#flows-and-alarms) on it. `faultBelow` and `faultAbove` (mA or V) change the
  limits, or set some for a signal that starts at 0.
- **Totals** are kept on the edge node's disk, so they go on after a restart. Time without readings is left out once it is longer than five
  polls and a minute; what flowed then is unknown. Where the meter or PLC has a counter of its own, read that instead: it misses nothing. A total needs
  regular polls, so it does not go together with OPC UA `subscribe`. To start again from 0, stop the edge node and delete the
  device's file in `totals` under `dataDir`.

Do not use these totals for billing or custody transfer, which need a certified meter. The guide [Measurement and calibration](docs/measurement.md) goes through an example.

#### Flashing beacons (HTTP)

Roadside beacons with a network relay or controller are switched with HTTP requests, and every maker has its own. `smedge`
sends the ones you describe, reads back whether the beacon flashes, and switches it off in time:

```yaml
beacons:
  # A network relay with an XML state page. This is how ControlByWeb documents its relays; the pulse is the
  # relay's own timer, so the beacon goes off even if the edge node is gone.
  - name: curve-km-12
    token: smd_replace_me
    writable: true
    username: admin                       # Basic or Digest, whichever it asks for
    password: ${BEACON_PASSWORD}
    switchOn: {url: "http://10.20.0.70/state.xml?pulseTime1={{seconds}}&relay1=2"}
    switchOff: {url: "http://10.20.0.70/state.xml?relay1=0"}
    status: {url: "http://10.20.0.70/state.xml", pattern: "<relay1>(.*?)</relay1>"}

  # A controller with a JSON interface and a key.
  - name: bridge-km-14
    token: smd_replace_me_too
    writable: true
    headers: {Authorization: "Bearer ${BEACON_KEY}"}
    switchOn: {url: "https://10.20.0.71/api/beacon", body: '{"state": "on", "seconds": {{seconds}}}'}
    switchOff: {url: "https://10.20.0.71/api/beacon", body: '{"state": "off"}'}
    status:
      url: https://10.20.0.71/api/beacon
      value: beacon.state                 # where the state is in the answer, like relays[0].on
      flashing: [flashing]                # what it says then; 1, true, on, flashing and active unless stated
      dark: [dark]                        # 0, false, off, dark and inactive unless stated
      streams: {battery_voltage: power.battery}   # other values to report
```

- A request is a GET, or a POST if it has a `body`; `method` and `headers` change that. `{{seconds}}` and `{{minutes}}` in
  `switchOn` say how long it is to flash. Use them if the beacon has a timer, because without one it **keeps flashing if the
  edge node stops working**, until that runs again. `${NAME}` comes from the environment. `skipTLSVerify` accepts the beacon's
  own certificate. Redirects are not followed.
- `smedge check` reads the state once without switching anything. Without `status` nobody can tell whether the beacon
  flashes, and the app says so. Point it at a value that says what the lamps do if the beacon has one; most relays only
  know that they are switched on.

Switch it on the **Beacon** tab of the device, from an automation, or with the `write` command:

```json
{"stream": "beacon", "value": {"on": true, "minutes": 60, "reason": "wind"}}
{"stream": "beacon", "value": {"on": false, "reason": "wind"}}
{"stream": "beacon", "value": false}
```

- **It always ends**, after `minutes`: 60 unless stated, at most a day. The edge node keeps the end on disk, so it also comes
  after a restart and while the server is away. If the beacon can't be switched off then, it is tried again every 10 seconds
  until it reports that it is dark.
- **It flashes for reasons.** Each has its own end, and the beacon goes dark with the last one. So a wind warning that is over
  does not switch off a beacon that a crew still needs. The same reason again moves its end. `false`, or **Switch off** in the
  app, ends all of them.
- **The command succeeds only once the beacon reports that it does as told**, within `confirmWithin` (5s). If it refuses or
  can't be reached, the command fails and nothing is tried again later by itself. If it did not answer or stays dark, the command fails
  too, but it may have heard it, so it is still switched off when the time is up.
- **A command that comes twice is carried out once.** If a beacon loses power or is switched off at the cabinet, `smedge` does not switch it
  on again by itself, but reports the `fault`. One that is switched on at the cabinet is left alone.

Streams are `flashing` (what the beacon reports), `answering`, `wanted` (whether it was told to flash), `reasons`, `minutes_left` and
`fault` (it stays dark, or won't go off).

#### Roadside equipment (NTCIP)

`smedge` also reads traffic equipment that speaks NTCIP over SNMP. Give each device a `kind` instead of
points, since the standards say what it holds:

| `kind` | Standard | Streams |
| --- | --- | --- |
| `sign` | 1203, message signs | `message`, `message_multi` (with its markup), `minutes_left` (0 when it has no end), `control_mode`, `message_source`, `error`, `errors`, `door_open`, `faults`, `failed_pixels`, `fonts`; more on version 2 signs, see below |
| `detector` | 1209 versions 1 and 2, vehicle detection | per zone `zone1.volume` (vehicles in the sample period), `zone1.flow` (vehicles an hour), `zone1.occupancy` (%), `zone1.speed` (km/h), `zone1.status`; `status` of the whole detector; in version 2 also `zone1.class2.volume` and `.speed` for each class of vehicle it tells apart; with `outputs: [1, 2]` also `output1` (on or off) and `output1.status` |
| `counter` | 1206, data collection stations | `study1.array1.volume` (vehicles in the recording interval), and by what the study counts, such as `study1.array1.class2.volume` or `study2.array1.speed3.volume`; `study1.status`, `battery_voltage`, `charging_current`, `clock_error` (s) |
| `ramp` | 1207 versions 1 and 2, ramp meters | per metered lane `lane1.metering`, `lane1.interval` (what the signal shows), `lane1.action`, `lane1.source` (who told it to), `lane1.rate` (vehicles an hour), `lane1.vehicles_per_green`, `lane1.plan`, `lane1.queue`, `lane1.demand_detector`, `lane1.command` (what `smedge` has it do); `mainline.flow`, `mainline.occupancy`, `mainline.speed`, `mainline1.status` |
| `weather` | 1204, road weather stations | `wind_speed`, `wind_direction`, `wind_gust`, `temperature`, `dewpoint`, `humidity`, `pressure`, `visibility`, `precipitation`, `precipitation_type`, `precipitation_rate`, `road_icy`, `faults`; per road sensor `pavement1.surface_temperature`, `pavement1.condition`, `pavement1.water_depth`, `pavement1.freeze_point`; and more, see below |
| `lighting` | 1213, street lighting | `luminaires`, `luminaires_on`, `luminaire_faults`, `error`, `faults`, `photocell`, `light_level`; per light `light1.on`, `.level` (%), `.status`, `.temperature`, `.voltage`, `.current`, `.energy` (kWh), `.burn_hours`; `circuit1.status`, `.on`, `.power` (kW), `.energy`, `.voltage_an`, `.current`, `.leakage` (mA), the same for `service1`; `zone1.switch_mode`, `zone1.level` |
| `rsu` | 1218, roadside units | `mode`, `status`, `uptime` (hours), `temperature`, `satellites`, `clock_source`, `latitude`, `longitude`, `elevation`, `position_deviation` (m), `radio1.enabled`, `.channel`, `.power` (dBm), `pc5_status`, `stored_messages`, `stored_messages_on`, `certificates_valid`, `certificate_hours`, `enrollment`, `enrollment_days`, `error`, `faults`; messages by kind, such as `sent_spat_map` and `received_bsm`, and `sent_spat_map_rate` (per second) |
| `signal` | 1202, traffic signal controllers | `phases_green`, `phases_yellow`, `phases_walk`, `vehicle_calls` and the like (phase numbers, such as `2, 6`), `phase2.green` (seconds its last green took), `pattern`, `plan`, `control`, `flash`, `preempt`, `alarms`, `detector1.volume`, `detector1.flow`, `detector1.occupancy`; see below |
| `signal-master` | 1210, field masters of signals | per section `section1.plan`, `section1.pattern`, `section1.mode` (who chose it), `section1.failed_intersections`; per signal `intersection1.plan`, `intersection1.control`, `intersection1.alarms`, `intersection1.communication` |

Values the device marks as missing or in error are left out. Read a detector at least once per sample
period (`every`): each sample is reported once, so volumes can be added up, but a skipped one is lost.
Weather stations work with the Road weather starter pack once the device has the label
`kind=road-weather`, or with the Weather station pack and `kind=weather-station`.

**Counters** measure by themselves and keep the results in files, which `smedge` fetches over FTP from the same
address (`ftpUsername`, `ftpPassword` and `ftpPort`; anonymous and port 21 unless set). Each reading has the time
its interval ended, so nothing is lost while the edge node or the network is down, as long as the station still has
the file. The first time, `smedge` takes the last 24 hours. The attribute `counter` says what each class and speed
range stands for. If the station's clock is more than five minutes wrong, its counts stay on it, with an error,
until that is put right. Only binned studies are read, not lists of single vehicles, and `smedge` changes nothing
on the station: it does not mark files as downloaded, and studies are set up with the maker's software.

**Ramp meters** take commands only with `writable: true`, from the **Ramp meter** tab of the device or with the
`write` command on the stream `meter`:

```json
{"stream": "meter", "value": {"lane": 1, "action": "fixed_rate", "rate": 600, "vehiclesPerGreen": 1, "minutes": 60}}
{"stream": "meter", "value": {"action": "release"}}
```

`action` is `fixed_rate`, `traffic_responsive` (with a `plan`), `rest_in_green`, `dark`, `emergency_green` or
`release`, which ends a command. Without a `lane` it goes to all lanes. The command succeeds once the meter says it
goes by it. If something comes before the network, such as a switch at the cabinet, it is taken back and the result
says so. `smedge` repeats a command until its `minutes` are up (60 unless stated, at most a day) and then ends it. If
the edge node or the network fails, or `smedge` restarts, the meter goes back to its own schedule after its
communications refresh threshold; a meter where that is 0 would never do so, and gets no commands. A command that
another system gives the meter meanwhile is left alone.

**Signs** take messages only with `writable: true`. Write them on the **Sign** tab of the device: type the lines,
choose a font, a graphic and how long it stays, and see a preview before you send it. The tab offers only what the
sign has, and says when the text won't fit. To send one from elsewhere, use the `write` command with the stream
`message`:

```json
{"stream": "message", "value": {"text": "QUEUE AHEAD\nSLOW DOWN", "minutes": 30, "priority": 128, "beacon": true}}
```

A line break starts a new line and an empty line a new page; use `multi` instead of `text` for MULTI
markup. `"value": null` blanks the sign. A message ends after `minutes` (60 unless stated; 0 keeps it until
it is replaced). It does not replace one with a higher `priority`. With `"replaces": "ICE ON ROAD"` it is sent only
if the sign still shows that text; otherwise the sign is left as it is, and the command succeeds. The sign checks the message first, and the
command succeeds only once the sign says it shows it; otherwise the result says why not. Messages are
stored in the sign's last changeable slot, unless something else is already there; set `slot` to choose
the slot, which is then overwritten.

The form works from the device's attributes, which `smedge` reports at the start and after a change: `sign` (its
size, fonts, graphics, beacons and whether it is writable), `sign.font.<number>` (the characters) and
`sign.graphic.<number>` (a picture). A font or graphic that takes more than 16 KiB has no preview.

`faults` has a line for each fault, such as `Fan 2: failed`. On signs that follow version 2 of NTCIP 1203 it
comes from the tables of power supplies, climate units, lamps, drums and sensors; `failed_power_supplies` and
the like count them, and `temperature1`, `humidity1` and `voltage1` are the readings of the sign's own sensors.
A version 1 sign only says how many pixels failed and how its controller is.

**Fonts and graphics** go to a writable sign from the **Sign** tab of its device, with a `write` command, or on
the edge node. `fonts` and `graphics` list what the sign has.

```sh
smedge sign -config edge.yaml my-sign                                   # list them
smedge sign -config edge.yaml -number 3 -name arrow my-sign arrow.png   # then show it with [g3]
smedge sign -config edge.yaml -number 5 my-sign 7x13.bdf                # then write in it with [fo5]
smedge sign -config edge.yaml -number 3 -delete graphic my-sign
```

```json
{"stream": "graphic", "value": {"number": 3, "name": "arrow", "image": "<PNG, GIF or JPEG file in base64>"}}
{"stream": "font", "value": {"number": 5, "bdf": "STARTFONT 2.1\n...", "charSpacing": 2, "lineSpacing": 3}}
{"stream": "message", "value": {"multi": "[g3][tr30,1,0,0]ROAD[nl]WORK"}}
```

A graphic needs a version 2 sign and an image with one pixel for each pixel of the sign; it is not scaled. It
takes the nearest colors the sign has, and transparent parts let through what is behind. With `oneColor` only
the lit pixels are stored and take the color of the text; `invert` lights the dark ones, for black drawings on
white. A font works on either version; its printable Latin-1 characters are used. A font or graphic with the
same number is replaced, except one that is built in or in use by the message on the sign.

**Road weather stations** follow version 1 of NTCIP 1204 more often than a later one, and `smedge` reads versions 1
to 4 without being told which. It reports what the station has:

| | Streams |
| --- | --- |
| Air | `temperature`, `temperature_min` and `temperature_max` (24 hours), `dewpoint`, `wet_bulb`, `humidity`, `pressure` |
| Wind | `wind_speed` and `wind_direction` (now; the average on most version 1 stations, which have no other), `wind_avg_speed`, `wind_avg_direction`, `wind_gust`, `wind_gust_direction`, `wind_situation` |
| Rain and snow | `precipitation`, `precipitation_type`, `precipitation_rate`, `precipitation_1h` to `precipitation_24h` (mm), `precipitation_start`, `precipitation_end`, `snowfall_rate`, `snow_depth`, `road_snow_depth`, `road_snow_pack` (cm), `ice_thickness` (mm) |
| Sight and sun | `visibility` (m), `visibility_situation`, `cloud_situation`, `cloud_cover` (eighths), `solar_radiation`, `terrestrial_radiation`, `total_radiation` (W/m²), `sun_minutes` |
| Road sensors | `pavement1.` with `condition`, `surface_temperature`, `temperature`, `freeze_point`, `water_depth` (mm of water or ice), `salinity` (%), `black_ice`; from version 2 `conductivity` (mS/cm); in version 4 `forecast`, `friction`, `ice_percentage`. Below the road `subsurface1.temperature` and `subsurface1.moisture` |
| Road, summed up | `road_icy` when any sensor sees ice, snow, slush or frost, `road_ice_risk` also when the station warns of it or the road is damp and within 1 °C of freezing, `road_surface_min` |
| Air quality and water | `co`, `co2` (ppm), `no`, `no2`, `so2`, `o3` (ppb), `pm10`, `pm25` (µg/m³), `water_level`, `water_level_warning` (cm) |
| Station | `faults` (a line for each), `fault_count`; from version 2 `door_open`, `battery`, `line_voltage` |
| Sprayer, from version 2 | `sprayer_mode`, `spraying`, `sprayings`, `last_sprayed` |
| On a truck | `latitude`, `longitude`, `vehicle_speed`, `vehicle_bearing`, `odometer` (km), `friction`, `treatment_amount`, `treatment_width` |

A second sensor of a kind adds `_2` to its streams, such as `temperature_2`. The **Station** tab of the device shows
all this with the station's sensors, where they are and what is wrong. The tab **Road forecast**
beside it says how the road will be, see [Road forecasts](#road-forecasts). `smedge` keeps that in the attribute `station`,
and the position in `latitude` and `longitude`, so that the station appears on maps. Where the station has it wrong, set the
server attributes `latitude` and `longitude`: they count first.

A station with a fixed sprayer lets you set its mode or spray from the Station tab once it has `writable: true`, or
with a `write` command. Spraying puts de-icing chemical on the road at once:

```json
{"stream": "sprayer_mode", "value": "automatic"}
{"stream": "spray", "value": true}
```

Not read: the compressed block objects, the station's snapshot pictures (they need FTP) and `essSolarRadiation`,
which can't hold the radiation of a sunny day.

**Signals** are read every second, and only what changed is reported, with everything once a minute. The
**Signal** tab of the device shows the phases by ring, the plan, alarms and the patterns that are programmed.
Further streams are `phases_ped_clear`, `ped_calls`, `overlaps_green`, `free_reason`, `preempt_state`,
`failed_detectors`, `clock_error` (seconds that the controller's clock is ahead), `priority_requests` and, on
controllers of version 2 on, `phase2.ended_by` (`gap_out`, `max_out` or `force_off`). Reading the alarms clears "power
restart" on the controller, as the standard has it, so another system would not see that one.

A signal is read-only unless its configuration has `writable: true`. Then a timing plan can be chosen for a while,
on the **Signal** tab or with the `write` command:

```json
{"stream": "pattern", "value": {"pattern": 3, "minutes": 30}}
{"stream": "pattern", "value": null}
```

`pattern` is a number, `"free"`, or `"flash"` if the configuration has `allowFlash: true` too. `null` hands control
back at once. The command ends after `minutes` (60 unless stated, 1440 at most). `smedge` repeats it within the
controller's own backup time (`unitBackupTime`), so when the edge node or its link stops, the controller goes back
to its schedule by itself. `smedge` refuses when the controller has no backup time, the pattern isn't
programmed, someone set a plan by hand, or another system commands the controller. When another system takes over
later, it lets go. After a restart it does not go on with an earlier command, and takes a new one once the
controller has dropped the old one, at most `unitBackupTime` later.

Where the controller has signal priority (NTCIP 1211), a bus can ask for a green. The controller decides what
comes of it:

```json
{"stream": "priority", "value": {"strategy": 4, "arrive": 30, "depart": 40, "vehicle": "BUS-12"}}
```

Single phases, preempts, holds and timings can't be written.

A **field master** (`signal-master`) chooses plans for sections of signals and reports on each of them. It is read
every 10 seconds and has a **Signals** tab. The same rules and settings apply; a command names the section, and
`null` lets the master choose again:

```json
{"stream": "pattern", "value": {"section": 1, "pattern": 3, "minutes": 30}}
```

**Lighting** is switched and dimmed only with `writable: true`, on the **Lighting** tab of the device or with the
`write` command. Name one `zone`, `light`, `circuit` or `service`:

```json
{"stream": "lights", "value": {"zone": 1, "switch": "on", "level": 80, "minutes": 120}}
```

`switch` is `on`, `off`, `schedule` (follow it again) or `none` (follow no schedule). On and off last until the
next event in the controller's schedule, unless `minutes` limits them or `"hold": true` keeps them. `level` can
also go alone. For a dashboard control, streams such as `zone1.on` and `light4.level` take a plain value. The
command succeeds once the controller says it has taken it. A light without power, or that otherwise stays dark
though switched on, has the status `dark`. `luminaires: [1, 2]` gives only those lights streams of their own, for
large controllers; the counts and `faults` stay about all.

Versions 2 (02.20) and 3 (03.37) of NTCIP 1213 number these objects alike. The MIB file `1213v0219`, a draft from
before version 2, has most of them one column further. `smedge` sees which one a controller follows.
SignalsMesh does not change the controller's own schedule.

**Roadside units** must use SNMP version 3, signed and encrypted, by the standard. `writable: true` allows, from the
**Roadside unit** tab or with the `write` command, the streams `mode` (`operate` or `standby`, in which it sends
nothing), `radio1.enabled` (`true` or `false`) and `reboot` (`true`). This manages and watches the unit: SignalsMesh
does not write the messages that go to vehicles, or read those that come from them. Versions 1 (01.38) and 1A
(01A.46) of NTCIP 1218 are covered; `pc5_status` is only on 1A.

```yaml
  - name: main-1st-rsu
    kind: rsu
    address: 10.20.0.90
    token: smd_replace_me
    version: "3"
    username: smedge
    authProtocol: SHA256          # MD5, SHA (default), SHA256 or SHA512
    authPassword: ${RSU_AUTH}
    privProtocol: AES256          # DES, AES (default) or AES256
    privPassword: ${RSU_PRIV}
```

SNMP version 1 is the default; `version` can be `2c` or `3`. Versions 1 and 2c send everything, the
community included, unencrypted, so keep them on a private network or VPN, and use version 3 with
`username`, `authPassword` and `privPassword` where the equipment has it. Try it without equipment:

```sh
smedge simulate -ntcip :1161      # a sign, two detection zones with a queue now and then, a weather station
```

#### Visibility sensors on a serial line

`smedge` reads a Campbell Scientific CS125 (visibility and present weather) or CS120A (visibility) directly, without a weather station or
data logger in between:

```yaml
sensors:
  - name: pass-visibility
    kind: cs125
    token: smd_replace_me
    port: /dev/ttyUSB0           # or COM3; or address: 10.20.0.80:4001, a converter from serial to TCP
    baud: 38400                  # as the sensor is set up; 38400 unless given
    id: 0                        # the sensor's ID, 0 to 9
    every: 30s
```

- **Streams:** `visibility` (m), `precipitation_type` and `precipitation` (as a weather station names them), `precipitation_rate` (mm/h), `weather` in words,
  `weather_code` (SYNOP), `weather_metar`, `particles` per minute, `temperature`, `humidity`, and about the sensor itself `sensor_status` (0 to 3) and
  `sensor_faults`, such as a dirty lens. Which of them come depends on the message that the sensor is set to: 0 to 2 have no weather, and a basic one has only
  visibility, status and the weather. The one it has from the factory, 5, has everything but the METAR code.
- **Asked or not:** `smedge` asks for a message each time (`POLL`), and also takes one that the sensor sent by itself. `listen: true` never asks.
- **Several on one line** (RS-485): give each an ID of its own, and an entry with the same `port` or `address`.
- **The line** has 8 data bits, no parity and 1 stop bit. On Linux, the user of `smedge` must be in the group that owns the port, usually `dialout`.
- A message with a wrong checksum is thrown away. `smedge` changes no setting of the sensor.

It was written from the maker's [manual](https://s.campbellsci.com/documents/us/manuals/cs120a-cs125.pdf) and tried with a simulator, not
yet with a real CS125.

##### Simulated equipment

[its-simulators](https://github.com/K0I05/its-simulators) has stricter test equipment than `smedge simulate`, with a
[download](https://github.com/K0I05/its-simulators/releases) for each device. Every program has a web page that shows
what it does, where you can also break it.

| Program | Simulates |
| --- | --- |
| [`smsign`](https://github.com/K0I05/its-simulators/tree/main/cmd/smsign) | message sign (NTCIP 1203) |
| [`smess`](https://github.com/K0I05/its-simulators/tree/main/cmd/smess) | road weather station (1204) |
| [`smsignal`](https://github.com/K0I05/its-simulators/tree/main/cmd/smsignal) | traffic signal controller and field master (1202, 1211, 1210) |
| [`smtraffic`](https://github.com/K0I05/its-simulators/tree/main/cmd/smtraffic) | vehicle detector, counting station or ramp meter (1209, 1206, 1207) |
| [`smlight`](https://github.com/K0I05/its-simulators/tree/main/cmd/smlight) | street lighting controller (1213) |
| [`smrsu`](https://github.com/K0I05/its-simulators/tree/main/cmd/smrsu) | roadside unit (1218) |
| [`smcam`](https://github.com/K0I05/its-simulators/tree/main/cmd/smcam) | fixed or pan-tilt-zoom camera (ONVIF) |
| [`smpwx`](https://github.com/K0I05/its-simulators/tree/main/cmd/smpwx) | visibility and present weather sensor (CS125) |

The tests here run against them too. They share no code with `smedge`, so that a misreading of a standard on one side
shows up when the two meet. None is a certified reference, and `smedge` has not been tried against real equipment.

##### A simulated flashing beacon

`smbeacon` is a flashing beacon that takes HTTP requests, to test against. It shares no code with `smedge`:

```sh
go build -o smbeacon ./cmd/smbeacon
smbeacon                                # requests on port 8231, the page on http://localhost:8230
smbeacon -sign-in digest                # user admin, password smbeacon; also basic, or bearer with that as the token
smbeacon -count 4                       # four of them, on ports 8231 to 8234
```

It answers in both ways of the example above: JSON at `/api/beacon`, and a relay at `/state.xml` and `/state.json`. The page shows
the lamps and every request. It can fail the lamps or have them stuck on, cut the power for a moment, take the beacon off the network, and have it refuse
requests, answer slowly, or say yes and do nothing. The two interfaces stand for many; it is not a model of any product.

##### Queue warnings

A queue warning is a rule that `smedge` runs by itself: when a detector sees a queue, the signs upstream warn
of it. It needs no server, so it keeps working when the link is down, and its reports are sent once the
link is back.

```yaml
queueWarnings:
  - name: km-41-queue
    token: smd_...                                 # a device of its own
    detectors: [{name: km-41-loops, zones: [1, 2]}]
    signs: [{name: sign-12}]                       # must be writable; slow, stopped and beacon set what it shows
    watchOnly: true                                # start by only reporting
```

| Setting | Default | |
| --- | --- | --- |
| `slowBelow`, `stoppedBelow`, `clearAbove` | 70, 25, `slowBelow` + 10 | km/h. Set them for the road's speed limit |
| `raiseAfter`, `clearAfter` | 2, 3 | sample periods in a row that must agree |
| `staleAfter` | 3m | a zone without a sample for this long counts as unknown |
| `minutes` | 10 | a warning ends by itself after this, unless renewed |
| `priority` | 100 | messages sent with `write` have 128 unless they say otherwise, so they stay; go above 128 to have warnings replace them |

A queue in any zone counts, and the worst zone decides the message. Where a zone reports no speed, high
occupancy stands in for it. A low speed at under 10% occupancy is taken for a single slow vehicle.

What happens when something fails:

- **The edge node or its link to the sign stops**: the sign ends the warning itself within `minutes`.
- **A detector stops**: missing readings never raise a warning, and never take one down early. A warning
  that no fresh reading supports ends within `minutes`.
- **Someone puts a message on the sign**: it stays, and the warning follows once it is gone. The end of the
  queue does not take it down either.

A warning replaces messages of the same or a lower priority, and what was there before is not put back
afterwards: the sign goes blank.

The rule's device gets `queue_state` (`clear`, `slow`, `stopped`, `unknown`), `queue`, `signs_showing`,
`sign_error` and `paused`, on every change and at least once a minute. To take warnings down and keep them off,
send that device `write` with `{"stream": "paused", "value": 30}` (minutes, up to 1440; 0 resumes). The pause
ends by itself and survives a restart. With the link down it can't be sent; use the sign's local control.

Before relying on it, have the signs check that the messages fit, without showing them:

```sh
smedge check -signs -config edge.yaml
```

This has been tested against the simulator only, not on real equipment. The defaults are a starting point:
the road's operator should set the speeds, the wording and the sign positions, and run with `watchOnly` first.

##### Stopped vehicles and wrong-way drivers

These two rules leave the detecting to the detector: radar, video and paired loops can switch an *output* on for a
vehicle that stands still or drives against the traffic. Set that up on the detector, list the outputs for
`smedge` to read, and point a rule at them:

```yaml
ntcip:
  - {name: ramp-7-radar, kind: detector, address: 10.20.0.43, token: smd_..., outputs: [1, 2]}
stoppedVehicles:
  - name: ramp-7-shoulder
    token: smd_...
    detectors: [{name: ramp-7-radar, outputs: [1]}]
    signs: [{name: sign-12}]        # text and beacon set what it shows
wrongWay:
  - name: ramp-7-wrong-way
    token: smd_...
    detectors: [{name: ramp-7-radar, outputs: [2]}]
    signs: [{name: sign-12, beacon: true}]
```

- **Stopped vehicles** raise a warning once an output has been on for `raiseAfter` (10s), and end it once it has been
  off for `clearAfter` (30s). Watch places where nobody should stand, such as a shoulder. In a traffic lane, use the
  detector's own stopped-vehicle function: a plain presence output there is also on in a queue.
- **Wrong-way drivers** raise a warning on the first sighting. It stays for `holdFor` (10m) after the last one, also
  across a restart of the edge node, since the driver is soon out of the detector's view. Pausing the rule ends it for good.
- Outputs are read every `outputsEvery` (1s). **Have the detector hold its outputs for at least 3 seconds**
  (its output extend time), or a short pulse falls between two reads and the driver is missed.
- Set the outputs to fail **off** (`outputFailsafeMode` 2). Detectors of version 1, and outputs tied to no zone, don't
  say when they are broken; if such an output is set to go on with a fault, its status is `failsafe_on` and the
  rules ignore it, since a fault would look like a driver. `forced_on`, an output switched on by hand, is ignored too.
  `smedge check` shows each output's status.
- An output counts only while the zone behind it works, and one that stays on for over 2 minutes is no wrong-way
  driver but a fault. Without a reading for `staleAfter` (1m) the state is unknown.

`minutes`, `priority`, `watchOnly`, `paused` and `smedge check -signs` work as for queue warnings, and so does what
happens on a failure. Only the priority of wrong-way warnings differs: it is 200, so they **replace a message a person
put on the sign**, which does not come back afterwards. While one is up, the sign refuses messages below 200; pause
the rule to take it down first, or set its `priority` below 128 to let people's messages stay. The rule's device gets `stopped_vehicle` or
`wrong_way`, `warning_state` (`clear`, `active`, `unknown`), `detected_by`, `signs_showing`, `sign_error` and
`paused`.

Rules of different kinds can share a sign. It shows the most urgent warning: a wrong-way driver, then a stopped
vehicle, then a queue. The next one follows when that is over.

Not covered yet: distances on signs ("2 KM"), different messages for near and far signs of one queue,
lights or signs aimed at the wrong-way driver, and SNMP traps.

##### High wind warnings

A wind warning shows the strongest gust of a few weather stations on signs along an exposed road, and flashes beacons while
it is dangerous. `smedge` runs it by itself, like the rules above, but by the clock: every period it reads the stations,
decides, and tells every sign and beacon, also when nothing changed or nothing answered.

```yaml
windWarnings:
  - name: kestrel-flats-wind        # beacons get this as their reason
    token: smd_...                  # a device of its own
    stations: [flats-west, flats-east]                  # ntcip devices of the kind weather, 1 to 8
    signs: [gust-sign-1, gust-sign-2]                   # writable; they can't have another rule
    beacons: [beacon-west, beacon-east]                 # writable
    watchOnly: true                 # start by only reporting
```

| Setting | Default | |
| --- | --- | --- |
| `every` | 5m | the period |
| `threshold` | 70 | km/h, in whole numbers as on the signs. An event starts with a gust of this or more |
| `hold` | 30m | the event lasts until no such gust came for this long |
| `blankAfter` | 5 | periods in a row without any valid station until everything goes dark |
| `minutes` | 20 | what is sent ends by itself after this, unless renewed; one period less than `blankAfter` |
| `stuckAfter` | 0 | leaves out a station with the same gust, other than 0, for more than so many periods; 0 never does |
| `priority` | 100 | a message that a person sends with `write` has 128 and stays, unless it says otherwise; go above 128 to have the gust replace it |
| `needDirection` | false | leaves out a gust without a wind direction |
| `leaveOutFrozen` | false | leaves out a station that reads 0 for 6 periods while another has 20 km/h or more, until it reads something else. Otherwise it still counts, with an alarm |

**All of these, and the stations, signs and beacons, can be changed in the app**, on the page of the rule's device under **Wind
warning**, or with `write` and `{"stream": "settings", "value": {"threshold": 60, "signs": ["gust-sign-1"]}}`. The edge node checks
them, refuses what can't be, uses them at once and keeps them over a restart. They go before the file; `null` for a setting, or as the
whole value, goes back to it. A sign or beacon that is taken out goes dark, and only then can another rule have it.

**For another site**, add a device and an entry with only a `name` and its `token`, and set up the rest in the app. The equipment has to be in the
configuration file of the same edge node, with `writable: true` for signs and beacons: what may be written to is decided there.

The highest valid gust counts, and the signs show it in km/h, set to the right: ` 29`. A station's gust is left out when the
station doesn't answer after three attempts, reports an error or a missing value (65535), or gives a gust under its own average
or above 350 km/h. Then:

| | Signs | Beacons |
| --- | --- | --- |
| Some stations are valid | the highest gust of those | flash during an event |
| None is valid | `---` | stay as they were |
| None for `blankAfter` periods | blank | off, and the event ends as a system error |
| One is valid again | its gust, at once | start again only with a gust at the threshold, or go on if the event had not ended |
| All switched off for maintenance | blank | off, without a fault |
| The edge node stops | blank after `minutes` | off after `minutes` |

A sign that keeps failing for `blankAfter` periods is told to go blank, since an old number is worse than none. State survives a
restart of `smedge`: an event goes on where it was.

The rule's device gets, every period, `wind_state` (`clear`, `high_wind`, `no_data`, `blanked`, `off`, `not_set_up`), `high_wind`, `gust`,
`governing_station`, `display`, `beacons_on`, `valid_stations`, `degraded`, `system_error`, `blanked` and, for each station,
`station1.gust`, `.valid`, `.reason`, `.direction` and more. `station1.suspect` is on when it has read 0 for 6 periods while another
has 20 km/h or more; it may be frozen. At the end of an event come `event.start`, `event.minutes`, `event.max_gust`,
`event.stations` and `event.result`. `signs_unconfirmed` and `beacons_unconfirmed` count what did not do as told.

Send that device `write` with `{"stream": "station1.enabled", "value": false}` to leave a station out for maintenance, or `true` to
bring it back, and `{"stream": "paused", "value": 30}` (minutes) to keep signs and beacons dark.

The **High wind warning** starter pack has the alarms and a dashboard. Label the rule's device `kind=wind-warning`, the signs
`gust-sign` and the beacons `wind-beacon`; the kinds `message-sign` and `beacon` belong to the highway corridor pack, which would
send them other messages. Its alarms tell people once when something goes wrong and once when it is over. For a reminder, add an
automation on `system_error` with `mode: every`, a `cooldown` such as `30m` and an `email` step. A monthly [report](#reports) of
the kind `wind` has the events and faults.

To try it with simulators, see [`deploy/edge/high-wind.example.yaml`](deploy/edge/high-wind.example.yaml). It has not been tried
with real equipment. Before relying on it, run `smedge check -signs`, which has each sign check a gust and `---` without showing them, start with `watchOnly`, and
ask who runs the road to confirm the limit and the times. Not covered: crosswind (only the strength counts), sections of a road with
beacons of their own (use a rule for each, with different signs), and a second edge node that takes over.

### Road forecasts

With the server attribute `road_forecast` on a weather station, the server forecasts its road every hour for the next 24 hours:
surface temperature, state (`dry`, `moist`, `wet`, `slush`, `snow`, `frost`, `ice`), grip (0.1 to 0.82) and the chance of ice. The
tab **Road forecast** of the station sets it up and shows it; the [guide](docs/road-forecast.md) says how to read it and how well
it did on real roads.

```json
{"enabled": true, "weather": "nws", "sensor": 1, "surface": "asphalt", "bridge": false, "skyView": 0.8, "traffic": 1, "salt": "yes"}
```

| Setting | |
| --- | --- |
| `weather` | Left out, the server uses the forecast that [did best at this station](docs/road-forecast.md#where-the-weather-comes-from). `public`: Environment and Climate Change Canada, for Canada and the north of the United States. `nws`: the National Weather Service, for the United States. `airport`: wind, clouds, rain and snow of an airport within 50 km, over one of those two. `own`: one that you send. `station`: the station's own readings only, which is good for about 6 hours. If the chosen one is not to be had, the best of the others is used |
| `sensor` | which road sensor, 1 for `pavement1` |
| `surface`, `bridge` | what the road is made of (`asphalt` or `concrete`) and whether air is below. Left out, they are what the station says |
| `skyView` | share of the sky that the road sees, 0.1 to 1 |
| `traffic` | how fast traffic wears off what lies on the road, 0 to 5; 1 is usual |
| `salt` | whether the road is salted and ploughed in winter, `yes` or `no`. Left out, the server learns it from the road sensor |
| `streams`, `belowDepth` | other stream names, see the [guide](docs/road-forecast.md#other-stations) |

It writes these streams for alarms, dashboards and automations: `forecast.ice_soon` (1 when ice is likely within 6 hours and there
is none yet), `forecast.salt_soon` (1 when the road freezes within 6 hours unless it is salted), `forecast.ice_chance_6h` and `forecast.ice_chance_12h` (%), `forecast.road_min_24h` (°C), `forecast.grip_min_24h`
and `forecast.weather` (whose weather was used, as in `weather` above). `GET /api/v1/devices/{id}/road-forecast` gives the hours, the last 12 hours of
readings and the scores. A share for all streams includes it. Forecasts are kept 14 days, scores 400 days.

`PUT /api/v1/devices/{id}/weather-forecast` takes your own weather forecast for a station, see the
[guide](docs/road-forecast.md#send-your-own-forecast).

The server asks Environment Canada for a small area around the stations, four times a day, and `api.weather.gov` and
`aviationweather.gov` for each place once an hour or less. It sends no names. The first forecast
contains information licenced under the [Data Server End-use Licence](https://eccc-msc.github.io/open-data/licence/readme_en) of
Environment and Climate Change Canada; keep that credit where you show it to others.


### Road forecasts for a network

Roads can be forecast stretch by stretch, also where there is no station. The [guide](docs/road-network.md) says how to add and read them
and how well it does. A road is an asset with the attribute `path` and the server attribute `road_stretches`:

```json
{"enabled": true, "length": 1000, "surface": "asphalt", "salt": "yes",
 "parts": [{"from": 5200, "to": 5260, "bridge": true}, {"from": 8000, "to": 9500, "surface": "concrete", "skyView": 0.6}]}
```

| Setting | |
| --- | --- |
| `length` | of a stretch in m, 200 to 5000; 1000 if left out. Bridges and other parts begin and end one. A road has at most 1000 |
| `surface` | `asphalt` (if left out) or `concrete` |
| `skyView` | how much of the sky is open, 0.1 to 1. Left out, it follows from the hills around |
| `salt` | `yes`, `no`, or left out: as at the nearest station |
| `traffic` | 0 to 5; 1 is a normal highway |
| `parts` | what differs, from and to in m from the beginning of the `path` |

Every hour at about six minutes past, the server forecasts each road from the stations in its workspace and those below that have a road
forecast. It writes `forecast.ice_soon`, `forecast.salt_soon`, `forecast.ice_chance_6h` (%), `forecast.ice_km_6h`, `forecast.ice_where` and
`forecast.road_min_24h` to the asset, for alarms (`"assets": true`) and charts. To share only the forecast, share the stream `road_stretches`.

| | |
| --- | --- |
| `GET /api/v1/resources/{id}/stretches` | one road: for each stretch its line, height, distance to the nearest station, and lists with an entry for each of the 25 hours from `at` on |
| `GET /api/v1/stretches?workspace=` | all roads for a map: `codes` has a digit for each hour, the place in `conditions` |
| `POST /api/v1/workspaces/{id}/roads` | makes roads of the lines in a GeoJSON file. `?dryRun=true` only lists them, `only=` (as often as needed) picks some by name, `name=` says which property has the name |


### Winter maintenance

When to plow and salt a route, what each choice leads to, and a record of the advice and the work. The
[guide](docs/winter-maintenance.md) says how to use it and what it cannot do. A route is an asset with the server attribute
`winter_route`:

```json
{"enabled": true, "roads": ["<asset>", "<asset>"], "lanes": 2, "target": "bare", "trucks": 2, "load": 10, "speed": 40,
 "salt": true, "brine": false, "sand": true}
```

| Setting | |
| --- | --- |
| `roads` | assets with `road_stretches`, of the route's workspace or one below it, in the order of the round; at most 50 |
| `lanes` | of both directions together, 1 to 12; 2 if left out |
| `target` | `bare` (if left out), `wheels` or `snow` |
| `trucks`, `load`, `speed` | how many, t each holds, km/h at work; 1, 10 and 40 if left out |
| `round` | hours to serve the whole route once; left out or 0, it is worked out |
| `salt`, `brine`, `sand` | what may be spread |
| `dry` | the salt is not wetted, so more of it is lost |

Plans are made every hour at about seven minutes past, once the roads have their forecast. The route gets the streams
`winter.round_soon`, `winter.rounds_24h`, `winter.salt_24h` (t), `winter.bad_hours_24h` and `winter.bad_hours_untreated_24h`.

| | |
| --- | --- |
| `GET /api/v1/winter-routes?workspace=` | all routes with their advice |
| `GET /api/v1/winter-routes/{id}?wait=2` | one route with all choices; `wait` is how many hours the choice to wait waits |
| `GET /api/v1/winter-routes/{id}/log?from=&to=` | the record, up to three months; `log.csv` for a spreadsheet |
| `POST /api/v1/winter-routes/{id}/log` | record a round: `{"at", "plow", "material", "rate", "note"}`, `rate` in kg on a km of lane, of brine in litres |
| `PUT /api/v1/winter-routes/{id}/log/{entry}` | answer advice: `{"decision": "follow"}`, `change` or `decline`, with a `note` |
| `DELETE /api/v1/winter-routes/{id}/log/{entry}` | take back a recorded round; advice stays |
| `GET`, `PUT`, `DELETE /api/v1/workspaces/{id}/winter-guide` | the amounts of salt; changing them needs the role admin |

Reading needs membership of the route's workspace, recording and answering the role editor. A share does not include plans or records.

### Fields and frost

Tonight's frost for fields, by crop and growth stage, and growing degree days. The [guide](docs/fields-and-frost.md) says how to use it
and how good it is. A field is an asset with the server attribute `field`, and its corners in `area` as `[[latitude, longitude], ...]`,
three or more:

```json
{"enabled": true, "crop": "apple", "stage": "full-bloom", "station": "<device>", "low": 1.5, "tz": "America/Halifax", "since": "2026-04-01"}
```

| Setting | |
| --- | --- |
| `crop`, `stage` | from `GET /api/v1/crops`; or `other`, with a `cropName` |
| `some`, `most` | your own limits in °C for the first and for heavy damage; they replace those of the stage |
| `station`, `stream` | a device, and its stream with the air temperature if it is not called `temperature`, `drybulb`, `dry_bulb` or `air_temperature` |
| `low` | how much colder the lowest spot gets on a clear, calm night, 0 to 8 °C |
| `weather` | `public` (Environment Canada), `nws` or `own` (`PUT /api/v1/devices/{id}/weather-forecast` for the station or the field); left out, the server chooses |
| `tz` | time zone of its days and nights |
| `since`, `method`, `base`, `cap` | the day from which degree days count, `average`, `limited`, `sine` or `chu`, and their limits; those of the crop if left out |

The field gets the streams `frost.level` (0 none, 1 advisory, 2 warning, 3 severe), `frost.level_name`, `frost.low`, `frost.wet_bulb`,
`frost.limit`, `frost.hours` (at or below the limit), `frost.now`, `air.temperature`, `air.wet_bulb`, `air.dew_point`, `air.humidity`, `air.vpd`
(kPa), `gdd.day` and `gdd.total`. Alarm rules, automations and dashboards can use them.

| | |
| --- | --- |
| `GET /api/v1/crops` | the crops with their stages, limits and sources |
| `GET /api/v1/fields?workspace=` | all fields with their outlook |
| `GET /api/v1/fields/{id}` | one field with its hours, nights, degree days, and how far off the outlooks were |
| `GET /api/v1/fields/{id}/days.csv` | the nights and days for a spreadsheet |

Reading needs membership of the field's workspace. A share of a field shows its streams, not its setup or nights.

### Irrigation

The water in the soil of a field, after FAO Irrigation and Drainage Paper 56, and orders to water it. The [guide](docs/irrigation.md) says how
to use it. The settings are in `water` of the attribute `field`:

```json
{"enabled": true, "start": "2026-05-14", "soil": "loam", "rate": 8, "use": 75, "most": 360, "valve": "<device>", "pump": "River pump",
 "meter": "<device>", "counts": "water_total", "in": "m3", "probe": "<device>", "probeStream": "soil_moisture"}
```

| Setting | |
| --- | --- |
| `start` | the day it was planted or began to grow |
| `full`, `short` | the morning on which the count begins, if not `start`, and how many mm were missing in the soil then |
| `soil`, or `holds` and `fullAt` | from `GET /api/v1/crops`, or your own mm per m of depth and % of volume when full |
| `kc`, `root`, `share`, `days` | your own values of the crop: its use against a lawn when young, in full growth and at the end; depth of the roots in m; share of the water it may use; lengths of the four growth stages |
| `rate`, `use`, `most` | mm/h that the field gets, the % of it that gets to the roots (75), and the longest that the valve may stay open in minutes (720) |
| `valve`, `order`, `param`, `unit` | the device, its command (`water`), what it calls the time (`seconds`), and `s` or `min` |
| `pump` | fields with the same one are watered one after another |
| `meter`, `counts`, `in` | the device and its counter, in `m3`, `L` or `gal` |
| `probe`, `probeStream` | a device in the soil, with % of volume |
| `rain`, `rainKind`, `sun`, `windAt`, `height` | streams of the station if they have no usual name; `amount`, `total`, `hour` or `rate`; W/m²; the height in m at which wind is measured (2); the height above the sea |

The field gets the streams `water.need` (0 enough, 1 soon, 2 tonight, 3 overdue), `water.need_name`, `water.short`, `water.limit`, `water.give`,
`water.eto`, `water.used` and `water.rain` in mm, and after each order `water.given` and `water.problem` (1 if it failed or was missed).

| | |
| --- | --- |
| `GET /api/v1/fields/{id}` | has the days, the advice and the orders in `soil` |
| `GET /api/v1/fields/{id}/water.csv` | the days for a spreadsheet |
| `PUT /api/v1/fields/{id}/water-days/{day}` | `{"rain": 12, "water": 20}` measured and given by hand, in mm; left out goes back to what the server knows |
| `POST /api/v1/fields/{id}/waterings` | `{"minutes": 90, "startsAt": "..."}`, up to 48 hours ahead; needs permission to command the valve |
| `DELETE /api/v1/fields/{id}/waterings/{watering}` | stops it, or calls it off |

### Floods

When water reaches a road, and how high it was before. The [guide](docs/floods.md) says how to use it. A place is an asset with the
server attribute `flood`. All heights are in metres over one mark, such as the bed of the stream:

```json
{"enabled": true, "device": "<device>", "stream": "distance", "reads": "distance", "unit": "cm", "zero": 3.5, "road": 2.0,
 "watch": 1.5, "lead": 30, "rain": {"device": "<device>", "stream": "rain_rate", "counts": "rate"}}
```

| Setting | |
| --- | --- |
| `device`, `stream` | what measures the water, of the same workspace or one inside it |
| `reads` | `level`, the height of the water, or `distance`, from the sensor down to it |
| `unit` | `m`, `cm`, `mm`, `ft` or `in` |
| `zero` | the height at which the sensor hangs, or from which a level counts (0) |
| `road` | the height at which water reaches the road |
| `watch` | the height that counts as high water, 0.5 m below the road if left out |
| `lead` | minutes to warn before the water reaches the road, 5 to 360 (30) |
| `rain` | a rain gauge; it `counts` as `rate` (mm/h), `amount` (mm since the last reading) or `counter` (mm in all) |

The place gets the streams `flood.level` (0 normal, 1 high water, 2 road at risk, 3 water on the road), `flood.level_name`,
`flood.height`, `flood.below_road` (negative once over it), `flood.depth` (over the road), `flood.rise` (m/h), `flood.rain_1h` and
`flood.rain_24h`. Alarm rules, warnings, automations and dashboards can use them.

| | |
| --- | --- |
| `GET /api/v1/floods?workspace=` | all places with their state |
| `GET /api/v1/floods/{id}` | one place with every high water, the newest first |
| `GET /api/v1/floods/{id}/events.csv` | the high waters for a spreadsheet |

Reading needs membership of the place's workspace. A share of a place shows its streams, not its settings or events. Events are kept for
ten years.

### Parking

How full a street or a lot is and usually is. The [guide](docs/parking.md) says how to use it. A place is an asset with the server
attribute `parking`:

```json
{"enabled": true, "spaces": 10, "counts": "spaces", "sensors": {"parking": "church-street"}, "stream": "occupied",
 "limit": 120, "from": "08:00", "to": "18:00", "days": [1, 2, 3, 4, 5, 6], "tz": "America/Halifax"}
```

| Setting | |
| --- | --- |
| `spaces` | how many there are, up to 20,000 |
| `counts` | `spaces` (a sensor in each), `gates` (counters of cars that go in and out), `taken` or `free` (something else counts) |
| `sensors`, `stream` | with `spaces`: the labels of the sensors, up to 10, and the stream that says whether a space is taken: a number from 0.5, or `occupied`, `taken`, `true` and the like |
| `device`, `stream` | with `taken` and `free`: what sends the number |
| `gates` | up to 20 counters that only go up: `{"device": "<device>", "stream": "cars_in"}`, with `"out": true` for cars that leave |
| `counted` | with `gates`: `{"at": "2026-03-02T06:00:00Z", "taken": 4}`, when somebody counted the cars, from which the counters go on |
| `almost`, `full` | from how many % taken it is almost full (85) and full (95) |
| `limit`, `from`, `to`, `days` | how many minutes a car may stay, 5 to 10,080, and when that holds; day 1 is Monday; only with `spaces` |
| `tz` | the time zone of the place |

The place gets the streams `parking.free`, `parking.taken`, `parking.used` (% taken), `parking.level` (0 free spaces, 1 almost full,
2 full), `parking.level_name`, `parking.silent` (sensors that sent nothing for 26 hours), `parking.over` (cars that stay too long) and
`parking.free_<kind>` for each label `space` of the sensors, such as `parking.free_accessible`.

| | |
| --- | --- |
| `GET /api/v1/parkings?workspace=` | all places with their state |
| `GET /api/v1/parkings/{id}` | one place with its spaces, its usual week from Monday by hour, and the hours of the last 8 days |
| `GET /api/v1/parkings/{id}/hours.csv?from=2026-01-01` | the hours for a spreadsheet, of the last year if `from` is left out |

Reading needs membership of the place's workspace. A share of a place shows its streams, not its settings or spaces. Hours are kept for
three years.

### Waste bins

When each bin will be full, and a round of those that need it. The [guide](docs/waste-bins.md) says how to use it. An area is an asset with
the server attribute `waste`:

```json
{"enabled": true, "bins": {"waste": "waterfront"}, "stream": "distance", "empty": 120, "full": 20, "limit": 80, "ahead": 1,
 "start": [44.656, -63.603], "tz": "America/Halifax"}
```

| Setting | |
| --- | --- |
| `bins` | the labels of the sensors in the bins, up to 10, in the workspace of the area or one inside it; 5,000 bins at most |
| `stream` | how full a bin is, in %, or the distance down to the waste |
| `empty`, `full` | for a distance: what the sensor reads in an empty bin and in a full one, in its own unit |
| `limit` | from how many % full a bin is to be emptied, 10 to 100 (80) |
| `ahead` | a round also has the bins that reach the limit within so many days, 0 to 14 (1) |
| `start` | where the truck sets out, latitude and longitude |
| `tz` | the time zone of the area |

The area gets the streams `waste.bins`, `waste.due` (at the limit), `waste.soon` (on the next round), `waste.full` (95 % or more),
`waste.silent` (nothing sent for 50 hours) and `waste.average` (% full).

| | |
| --- | --- |
| `GET /api/v1/waste-areas?workspace=` | all areas with their state |
| `GET /api/v1/waste-areas/{id}?ahead=3` | one area with its bins, the round and when bins were emptied in the last 90 days |
| `GET /api/v1/waste-areas/{id}/round.csv?ahead=3` | the stops of the round in order |
| `GET /api/v1/waste-areas/{id}/emptied.csv` | when bins were emptied in the last year |

Reading needs membership of the area's workspace. A share of an area shows its streams, not its settings or bins. When bins were emptied is
kept for three years.

### Buildings

What runs although a building is closed, and what its energy costs. The [guide](docs/buildings.md) says how to use it. A building is an
asset with the server attribute `building`:

```json
{"enabled": true, "type": "office", "area": 2400, "region": "CA-NS", "tz": "America/Halifax",
 "hours": [{"days": [1, 2, 3, 4, 5], "from": "08:30", "to": "16:30"}], "holidays": ["christmas"], "before": 60, "after": 30,
 "exceptions": [{"from": "2026-12-28", "to": "2026-12-31", "note": "Closed week"}],
 "equipment": [{"device": "<device>", "stream": "running", "kind": "heating", "fuel": "gas", "power": "input", "unit": "kW"}],
 "meters": [{"device": "<device>", "stream": "energy_kwh", "fuel": "electricity", "unit": "kWh"}],
 "tariffs": {"electricity": {"price": 0.16, "unit": "kWh"}}, "currency": "CAD"}
```

| Setting | |
| --- | --- |
| `type`, `region`, `holidays`, `fuel`, units | from `GET /api/v1/building-options` |
| `hours` | days from 1 (Monday) to 7; `to` may be `24:00`, or before `from` for the next morning |
| `exceptions` | days with their own hours (`open`, `till`) or without any; the last that fits counts |
| `before`, `after` | minutes that equipment may run before opening and after closing |
| `equipment` | it runs while `stream` is more than `over` (0 if left out); `power` is a stream with what it uses, or `rating` a fixed kW |
| `room`, `heatTo`, `coolTo` | heating and cooling that keep this `{device, stream}` at these °C while closed do not count as lost |
| `outside` | the temperature outside, to learn what is usual |
| `meters` | counters, or with `"now": true` the power at the moment |
| `tariffs` | for each fuel a `price` for a `unit`, and your own `carbon` in kg CO₂e per kWh |
| `limit` | `perArea` in kg CO₂e per m² a year, and the `price` of each tonne above it |
| `alone` | `true` lets whoever asks for another setpoint approve it too, if they may send commands |

The building gets the streams `building.open`, `building.in_use`, `closed.running`, `closed.minutes`, `closed.what` and `energy.day`.
Alarm rules, automations and dashboards can use them.

| | |
| --- | --- |
| `GET /api/v1/buildings?workspace=` | all buildings with what runs now and their last 30 days |
| `GET /api/v1/buildings/{id}` | one building with its equipment, findings, days and what is usual |
| `GET /api/v1/buildings/{id}/days.csv` | the days for a spreadsheet |
| `GET /api/v1/buildings/{id}/year?year=` | the months of a year, with how many days have readings, and the limit |
| `GET /api/v1/buildings/{id}/year.csv?year=&fuel=` | the complete months of one fuel: first day, last day, use and cost |
| `GET`, `POST /api/v1/buildings/{id}/floors` | its floors with their rooms as they are now; add one |
| `PUT`, `DELETE /api/v1/buildings/{id}/floors/{floor}` | change or remove one |
| `GET`, `PUT`, `DELETE /api/v1/buildings/{id}/floors/{floor}/picture` | its drawing, a PNG or JPEG of at most 4 MiB as the body |
| `POST /api/v1/buildings/{id}/setpoints` | ask for another setpoint |
| `GET`, `POST /api/v1/buildings/{id}/tenants` | who rents a part of it, with their last 30 days; add one (admins) |
| `PUT`, `DELETE /api/v1/buildings/{id}/tenants/{tenant}` | change or remove one (admins) |
| `GET /api/v1/tenancies?workspace=` | what the people of a workspace rent in any building |
| `GET /api/v1/tenancies/{id}` | what one tenant used: its days, months and usual day |
| `GET /api/v1/tenancies/{id}/energy.csv?by=month` | the same for a spreadsheet, by `month` or `day` |
| `GET /api/v1/resources/{id}/contains` | the devices in a place, by its [relationships](#relationships) |

A floor has a `name` and `rooms`. Corners go from 0 to 1 across and down the drawing:

```json
{"name": "Ground floor", "rooms": [{"name": "Council chamber", "corners": [[0, 0], [0.5, 0], [0.5, 1], [0, 1]],
 "inside": {"device": "<device>", "stream": "temperature"}, "low": 16, "high": 25,
 "setpoint": {"device": "<device>", "stream": "setpoint", "min": 15, "max": 23, "usual": 17}}]}
```

Its CO₂ is the stream `co2` of the device under `inside`, or `air` if that names another `{device, stream}`. Above `airMax` (1000 ppm if left out) it
needs fresh air.

To ask for another setpoint, send `{"floor": "<floor>", "room": "Council chamber", "value": 21, "until": "2026-12-30T22:00:00-04:00", "reason": "Council meeting"}`.
Every member of the workspace may. The answer is an approval, which somebody else approves with `POST /api/v1/approvals/{id}/approve`; only then the
device gets the command `write` with `{"stream": "setpoint", "value": 21}`. At `until` the server writes the usual setpoint again. Leave `until`
out for a change that stays.

A tenant has its own `meters`, written like those of the building. `workspaceId` is the workspace whose people see the tenancy, and only that.
A meter counts for one tenant a day, so `ends` of one comes before `starts` of the next:

```json
{"name": "Driftwood Studio", "place": "Floor 6", "area": 900, "starts": "2025-11-01", "ends": "2027-10-31",
 "meters": [{"device": "<device>", "stream": "energy_kwh", "fuel": "electricity", "unit": "kWh"}], "workspaceId": "<workspace>"}
```

Reading needs membership of the building's workspace, or for a tenancy that of its tenant. A share of a building shows its streams, not its
setup or days.

### Relationships

What contains, feeds, measures, controls or serves what. The [guide](docs/relationships.md) says how to use it. A relationship leads from
one device or asset to another:

```json
{"from": "<brine pump>", "kind": "feeds", "to": "<ice pad>", "medium": "cooling", "startsAt": "2026-01-05T00:00:00Z"}
```

| Field | |
| --- | --- |
| `kind` | `contains`, `feeds`, `measures`, `controls` or `serves` |
| `medium` | for `feeds`: `power`, `water`, `air`, `cooling`, `heat`, `gas`, `fuel` or `data`; may be left out |
| `startsAt`, `endsAt` | when it holds, to the second; from now on if left out |
| `note` | up to 500 characters |

| | |
| --- | --- |
| `GET /api/v1/relations?workspace=` | those with an end in the workspace or inside it, and the things at their ends; `ended=true` with those that are over |
| `GET /api/v1/resources/{id}/relations` | those of one device or asset |
| `GET /api/v1/resources/{id}/affects` | what depends on it, in the order in which trouble comes, and the open alarms that likely explain its own |
| `POST /api/v1/relations` | add one; needs the role editor for both ends |
| `PATCH`, `DELETE /api/v1/relations/{id}` | change its dates, `medium` or note (`"endsAt": ""` lets it go on), or delete it; needs the role editor for either end |
| `GET /api/v1/relations/suggestions?workspace=` | guesses from labels and names; `POST .../refuse` keeps one (`from`, `to`, `kind`) from coming back |
| `GET /api/v1/relations/export.csv?workspace=` | a table with the columns `from,kind,to,medium,starts,ends,note` |
| `POST /api/v1/relations/import?workspace=` | such a table as `{"csv": "...", "dryRun": true}`, up to 5000 rows and 1 MB, all or none |

An end that is not shared with the caller is `null`. A thing cannot contain itself, also not through others; loops of the other kinds
are fine. A question follows at most 5000 things. Suggestions read the labels `contains`, `feeds`, `measures`, `controls`, `serves`
and `in`, `fed_by`, `measured_by`, `controlled_by`, `served_by` with names of other things, and `room`, `zone`, `floor`, `building`, `site`,
`campus`, `district` and `city` where an asset has that `kind`.

Open alarms in `GET /api/v1/workspaces/{id}/alarms` have `cause` (the open alarm that likely explains it) and `affects`
(`names`, how many `more`, and how many `hidden` from the caller). Webhooks and emails of a raised alarm have the same as `cause`, `affects`
and `affectsMore`, with names only from the rule's workspace and those inside it.

### Weather radar

Maps can show the weather radar of North America, a picture every 6 minutes of the last hour and of about the next one: with the button
**Radar** on Overview, and with the option `radar` of a map tile. The server draws the pictures smoothly and keeps them for all who look, so
browsers do not contact the weather service. The [guide](docs/weather-radar.md) shows it.

With the server attribute `radar_watch` on an asset with a `path`, such as a stretch of road, or on a device with a position, the
server also looks whether rain or snow is about to reach it. The tab **Radar** sets it up and shows what is coming.

```json
{"enabled": true, "within": 5, "from": "light"}
```

`within` is how many km around count too (1 to 50), `from` the weakest that counts. What is left out comes from the
[weather settings](#weather-alerts) of the workspace, or else is 5 and `light`:

| | Rain | Snow |
| --- | --- | --- |
| `very light` | 0.1 mm/h | 0.1 cm/h |
| `light` | 1 mm/h | 0.2 cm/h |
| `moderate` | 2 mm/h | 1 cm/h |
| `heavy` | 8 mm/h | 2 cm/h |

It writes these streams: `radar.soon` (1 when it is on its way and not there yet), `radar.freezing_rain` (1 when that falls or comes,
however weak), `radar.precipitation` (what falls now: `none`, `rain`, `snow`, `mixed`, `freezing_rain` or `hail`), `radar.strength_now` and
`radar.strength_1h` (0 for none to 4 for heavy). A device gets them at the time of its last reading, so one that went quiet does not seem
to go on. `GET /api/v1/resources/{id}/radar` has the details. The starter pack **Weather radar** has the alarms.

All servers together make at most 80,000 requests a day to the weather service, below the 86,400 from which it wants to be told. Radar
maps stop at 50,000 and warnings at 70,000, so that road forecasts go on. With places in more than about 6 areas of 5 degrees, warnings
look at every second or third picture. The credit of [Road forecasts](#road-forecasts) applies to the radar too.

Maps show the pictures of the source that the workspace chose: `eccc`, or `nexrad` for the mosaic of US radars that the Iowa Environmental
Mesonet makes (every 5 minutes, strength of the echo in dBZ, nothing ahead). `GET /api/v1/radar?workspace={id}` lists them.

### Weather alerts

Workspaces can show the official weather alerts of Environment and Climate Change Canada and of the US National Weather Service, find the
roads and devices that they touch, and raise alarms or send emails for them. The [guide](docs/weather-alerts.md) shows it. Settings are made
on the page **Weather alerts**, or with the API:

```json
{"alerts": {"enabled": true, "sources": ["eccc"], "regions": ["CA-NS"], "skip": ["heat"], "from": 1, "within": 0, "language": "en",
   "places": {"assets": true, "devices": false, "labels": {"kind": "road-segment"}}, "begun": false,
   "alarm": {"from": 2}, "notify": {"from": 3, "emails": ["roads@example.com"], "ended": true}},
 "radar": {"source": "eccc", "within": 5, "from": "light"}}
```

A workspace without settings goes by the nearest one above it that has some. Levels are 1 minor, 2 moderate, 3 severe and 4 extreme. In
Canada they come from the colour (red 4, orange 3, yellow 2; without one, a warning is 2 and anything else 1), in the US from the severity
(unknown is 1). `places` are those that alerts act for: they get alarms, emails and these streams, on every change and about every 10
minutes.

| Stream | |
| --- | --- |
| `weather_alert.level` | of the worst alert, `0` for none |
| `weather_alert.count` | how many |
| `weather_alert.name`, `weather_alert.issuer` | of the worst one, in the words of the issuer, or `none` |
| `weather_alert.hazards` | what they are about, like `ice, wind` |
| `weather_alert.warned_hazards` | the same, of alerts from level 2 on |

A device gets them at the time of its last reading; one that never sent anything gets none. The hazards are `ice`, `tornado`, `tropical`,
`snow`, `fog`, `coast`, `sea`, `wind`, `flood`, `fire`, `heat`, `cold`, `air` and `other`, found by the words in the name of an alert.

| | |
| --- | --- |
| `GET`, `PUT`, `DELETE /api/v1/workspaces/{id}/weather` | the settings; changing them needs the role editor |
| `POST /api/v1/workspaces/{id}/weather/preview` | what settings would do now |
| `GET /api/v1/workspaces/{id}/weather-alerts?below=true` | the alerts in force with the places they touch |
| `GET /api/v1/workspaces/{id}/weather-alerts/map?bbox=…&zoom=…` | their areas |
| `GET /api/v1/resources/{id}/weather-alerts` | those at one device or asset |
| `GET /api/v1/weather-alerts/{source}/{id}` | one with its full text, up to 30 days after it is over |

The server asks each service that a workspace chose once a minute, and the US one only for the states chosen. US alerts name forecast areas
that are read one by one the first time, which takes some minutes for the whole country; pages say so meanwhile. While a service does not answer, its
last alerts stay until their own end, and after 10 minutes pages say that some may be missing.

### Public stations

Weather, road, air and water stations that others publish can be devices: **Add public stations** on the Devices page finds them on a map. The
[guide](docs/public-stations.md) lists the sources and their limits. The server looks at each station every 10 to 30 minutes, less often
while it has nothing (up to every 2 hours), and stores only what is new. A station that several workspaces have is asked for once.

| Method | Path | |
| --- | --- | --- |
| GET | `/api/v1/feeds` | The sources, with their credits |
| GET | `/api/v1/feeds/{source}/stations?area=south,west,north,east` | Stations in an area of at most 12 by 12 degrees, up to 500 |
| POST | `/api/v1/workspaces/{id}/feeds/{source}` | Add some: `{"area": "44,-64,45,-63", "stations": ["CYAA"], "labels": {"region": "north"}}` (editor) |
| GET | `/api/v1/devices/{id}/feed` | The station a device is read from, when it was looked at, and its problem if it has one |

Streams have the names and units of our own stations: `temperature`, `dewpoint`, `humidity`, `pressure`, `pressure_sea_level`,
`wind_speed`, `wind_gust`, `wind_direction`, `visibility`, `precipitation_1h`, `pavement1.surface_temperature` and so on. Tide gauges have
`water_level` and `water_level_predicted`, in m. Buoys, rivers and the air have the names of the [packs](docs/air-water-sea.md) for them. The
server needs a way out to `aviationweather.gov`, `api.weather.gc.ca`, `dd.weather.gc.ca`, `api.weather.gov`, `mesonet.agron.iastate.edu`,
`api.tidesandcurrents.noaa.gov`, `www.ndbc.noaa.gov`, `api-iwls.dfo-mpo.gc.ca` and `api.waterdata.usgs.gov`; it tells them nothing about
you.
`SIGNALSMESH_STATION_FEEDS=false` switches all of it off.

### Vehicles

A device with the server attribute `vehicle` is a vehicle: the page **Vehicles** shows where it is, its trips and what it plowed and
spread. The [guide](docs/vehicles.md) shows how to add one. The attribute can be empty (`{}`):

```json
{"kind": "plow", "plate": "AC 410",
 "inputs": {"1": {"stream": "plow.down"}, "2": {"stream": "spreader.on", "invert": true},
            "9": {"stream": "spreader.rate", "scale": 0.1}}}
```

`kind` is `plow`, `truck`, `van`, `car`, `bus`, `trailer`, `machine` or `other`. `inputs` is for a tracker that connects to the server
itself: it turns the numbers the tracker gives its values (AVL IDs) into streams, with `scale`, `offset`, `invert` for contacts and
`signed` for values that can be below zero. The ignition (239), odometer (16), voltages (66 and 67) and signal (21) need no entry.

Whoever sends the readings, these streams count:

| Stream | |
| --- | --- |
| `latitude`, `longitude` | degrees; a vehicle is where these say, even if someone set a position by hand |
| `speed`, `heading` | km/h, degrees from north; worked out from the positions if they are missing |
| `ignition` | true with the engine on |
| `plow.down`, `spreader.on` | true or 1 while it works |
| `spreader.rate`, `spreader.liquid_rate` | kg and L per km driven |
| `spreader.material` | a word, like `salt` |

A value that is not repeated holds for an hour. A position every 10 seconds or so while driving is good; with more than 5 minutes between
two, nothing is known about the way in between.

**Trackers that connect themselves.** `SIGNALSMESH_TRACKER_ADDR=:5027` takes connections of Teltonika trackers over TCP, with Codec 8 and
Codec 8 Extended. Each vehicle needs the IMEI of its tracker; others are turned away. A record is confirmed once it is stored, so a tracker
keeps what the server could not take. The IMEI is all a tracker says about who it is, and it is no secret: keep the port to a private APN or
VPN. `SIGNALSMESH_TRACKER_TLS_ADDR=:5028` takes encrypted connections with the certificate of MQTT, which hides the positions on the way but
does not prove who sends them. UDP and commands to trackers are not supported. In Helm: `tracker.enabled`.

**Other makes** come in through Traccar with an integration of the preset `traccar`.

**Road service.** Each drive of a vehicle along an asset with the label `kind=road-segment` and a `path` is kept as a pass, with the parts
that were plowed and treated. From the passes the server writes `service.hours_since_plowed` and `service.hours_since_treated` on the road,
every 5 minutes: hours since at least 80 % of it was served in both directions, or in one if the server attribute `oneway` is `true`.
Passes of the last 7 days count; older ones stay in the record. The vehicles of a workspace serve its roads, and those of the workspaces
inside it and around it.

`smctl truck-sim --imei ... --path "lat,lon lat,lon"` plays the tracker of a plow truck.

### LoRaWAN network server

The [guide](docs/lorawan.md) shows it step by step.

SignalsMesh can be the LoRaWAN network server itself, so gateways talk to it directly with no The
Things Stack or ChirpStack in between. It speaks both gateway protocols in common use, the Semtech
UDP packet forwarder and LoRa Basic Station, and handles LoRaWAN 1.0.x Class A and Class C devices:
over-the-air joins (OTAA) and personalized sessions (ABP), uplink checks and decryption,
acknowledgements for confirmed uplinks, downlinks in the receive windows after each uplink (RX1,
falling back to RX2), immediate downlinks for Class C devices, and adaptive data rate (ADR).
Regions: US915 and EU868.

```sh
SIGNALSMESH_SECRET_KEY=$(openssl rand -base64 32) \
SIGNALSMESH_LORAWAN_ADDR=:1700 SIGNALSMESH_LORAWAN_REGION=US915 ./signalsmesh
```

1. On the **LoRaWAN** page, add each gateway by its EUI. Packets from gateways not listed there are
   ignored. Point the gateway's packet forwarder at the server, UDP port 1700, or for Basic Station
   set its `tc.uri` to `wss://<your host>/lns` (`ws://` without TLS). Basic Station gateways get
   their channel plan from the server; on US915 it is sub-band 2 (channels 8-15 and 65) unless
   `SIGNALSMESH_LORAWAN_SUBBAND` says otherwise.
2. On a device, open **Connection**, choose **Over LoRaWAN** and enter its keys: DevEUI, JoinEUI and AppKey for OTAA, or DevAddr,
   NwkSKey and AppSKey for ABP, and the class (A for battery devices, C for mains-powered ones that
   always listen). Keys are stored encrypted with the server key.
3. Pick how the payload becomes streams: **Cayenne LPP** (`temperature_1`, `humidity_2`, ...), **fixed
   byte fields** (`temperature 0 int16 0.01`, one per line), or kept as hex in `payload`. Every uplink
   also records `lora.rssi` and `lora.snr`, so link quality can drive alarms.
4. Send a `downlink` command (`{"fPort": 10, "data": "01ff"}`, add `"confirmed": true` to wait for the
   device's acknowledgement). A Class A device gets it after its next uplink; a Class C device
   within a second or two, through the gateway that heard it last. Its status shows whether the
   gateway sent it.

Devices that set the ADR bit are moved to the fastest data rate and lowest power their link allows:
after 20 uplinks the server compares the best SNR with what the data rate needs (keeping a 10 dB
margin) and sends a LinkADRReq, keeping US915 devices on the sub-band they were heard on. The
device page shows the data rate and power step ADR has set.

Each join accept carries a JoinNonce that counts up per device, as LoRaWAN 1.0.4 asks, because strict
devices refuse one that is not higher than the last. The count is kept with the device's LoRaWAN keys: if
you delete the device here and add it again, a strict device may need its own join memory cleared (or a new
AppKey) before it can join.

Several servers can share the work: a frame heard by gateways connected to different servers is
handled by whichever claims it first in the database, so it is stored and answered once.

No gateway at hand? `smctl lorawan-sim --dev-eui ... --app-key ...` plays a gateway and a device:
it joins, sends Cayenne readings and prints any downlinks. Not covered yet: Class B, LoRaWAN 1.1,
and regions other than US915 and EU868.

## Configuration

| Variable | Default |
| --- | --- |
| `SIGNALSMESH_HTTP_ADDR` | `:8080` |
| `SIGNALSMESH_MQTT_ADDR` | `:1883`, MQTT without encryption (`off` for none) |
| `SIGNALSMESH_MQTT_TLS_CERT`, `SIGNALSMESH_MQTT_TLS_KEY` | unset; PEM files with a certificate (and its chain) and its key. They turn on encrypted MQTT, and are read again when they change |
| `SIGNALSMESH_MQTT_TLS_ADDR` | `:8883`, encrypted MQTT, when there is a certificate |
| `SIGNALSMESH_DATABASE_URL` | `postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable`; a server opens up to 20 connections, or more on many processors; add `&pool_max_conns=N` to change that |
| `SIGNALSMESH_ADMIN_EMAIL` | `admin@localhost` |
| `SIGNALSMESH_ENGINE_EVERY` | `10s` (how often flows and alarm rules run) |
| `SIGNALSMESH_SMTP_URL` | unset; `smtp://user:pass@host:587?from=alerts@example.com` sends alarm and report emails (`smtps://` for TLS from the start, port 465) |
| `SIGNALSMESH_MAIL_PER_HOUR` | `1000`, the most emails that automations and reports of one workspace send in an hour, counted per recipient and server; `0` for no limit. Alarm emails always go out |
| `SIGNALSMESH_WEBHOOKS_PRIVATE` | `true`; `false` stops webhooks and integration downlinks from reaching private addresses, for a server that other organizations use. Link-local addresses, where clouds hand out credentials, are always refused |
| `SIGNALSMESH_ADMIN_PASSWORD` | unset; password for the first admin |
| `SIGNALSMESH_SECRET_KEY` | unset; `openssl rand -base64 32`. Turns on workspace secrets and encrypts two-factor keys |
| `SIGNALSMESH_PUBLIC_URL` | unset; like `https://iot.example.com`, used for SSO redirects and integration URLs |
| `SIGNALSMESH_FRAME_ANCESTORS` | unset; sites that may show the app inside a page of theirs, separated by spaces, like `https://intranet.example.com` |
| `SIGNALSMESH_SESSION_TTL` | `12h` (how long a web sign-in lasts) |
| `SIGNALSMESH_OIDC`, `SIGNALSMESH_OIDC_FILE` | unset; single sign-on providers (see above) |
| `SIGNALSMESH_LORAWAN_ADDR` | unset (off); like `:1700`, the UDP address gateways send to |
| `SIGNALSMESH_LORAWAN_REGION` | `US915` (or `EU868`) |
| `SIGNALSMESH_LORAWAN_NETID` | `000000` (private network) |
| `SIGNALSMESH_LORAWAN_SUBBAND` | `2` (US915 sub-band set up on Basic Station gateways) |
| `SIGNALSMESH_TRACKER_ADDR` | unset (off); like `:5027`, the TCP address for [GPS trackers of vehicles](#vehicles) |
| `SIGNALSMESH_TRACKER_TLS_ADDR` | unset (off); like `:5028`, the same with encryption, using the certificate of MQTT |
| `SIGNALSMESH_IMAGE_KEEP_DAYS` | `30` (days camera pictures are kept; `0` keeps them for good) |
| `SIGNALSMESH_SIGNAL_LOG_DAYS` | `90` (days the event logs of traffic signals are kept; `0` keeps them for good) |
| `SIGNALSMESH_WEATHER_URL` | `https://geo.weather.gc.ca/geomet`, the public weather service for [road forecasts](#road-forecasts) and the [radar](#weather-radar); `off` for none |
| `SIGNALSMESH_NEXRAD_URL` | `https://mesonet.agron.iastate.edu`, the pictures of US [radars](#weather-radar) for workspaces that choose them; `off` for none |
| `SIGNALSMESH_WEATHER_ALERTS` | `true`; `false` to leave out official [weather alerts](#weather-alerts) |
| `SIGNALSMESH_ECCC_ALERTS_URL`, `SIGNALSMESH_NWS_ALERTS_URL` | `https://api.weather.gc.ca` and `https://api.weather.gov`; your own copies of these services, if you have any |
| `SIGNALSMESH_TERRAIN_URL` | `https://elevation-tiles-prod.s3.amazonaws.com/terrarium`, heights of the land for [roads](#road-forecasts-for-a-network), as terrarium tiles; `off` for none |
| `SIGNALSMESH_STATION_FEEDS` | `true`; `false` to leave out [public stations](#public-stations), and the American and airport forecasts for [road forecasts](#road-forecasts) |
| `SIGNALSMESH_MAP_TILES` | `https://tile.openstreetmap.org/{z}/{x}/{y}.png`; your own tile server for private or offline sites, `off` for no background |
| `SIGNALSMESH_MAP_ATTRIBUTION` | OpenStreetMap's credit; the credit your tile server asks for, as HTML |
| `SIGNALSMESH_ANTHROPIC_API_KEY` | unset; install-wide key for the assistant (a workspace secret `ANTHROPIC_API_KEY` wins) |
| `SIGNALSMESH_AI_MODEL` | `claude-opus-5-5` for the assistant, `claude-opus-5-6` for automations; sets both |
| `SIGNALSMESH_ANTHROPIC_BASE_URL` | unset; a different API endpoint or proxy for the assistant |

## Running it safely

Before anyone else can reach the server:

1. **Encrypt the web side.** Put a reverse proxy with a certificate (Caddy, nginx, Traefik, your cloud's load
   balancer) in front of port 8080, let nothing else reach that port, and set `SIGNALSMESH_PUBLIC_URL` to its `https://`
   address. Devices, `smedge` and `smctl` then use that address too.
2. **Encrypt MQTT.** Set `SIGNALSMESH_MQTT_TLS_CERT` and `SIGNALSMESH_MQTT_TLS_KEY`, move the devices to port 8883
   (`mqtts://`), and then set `SIGNALSMESH_MQTT_ADDR=off`. Without encryption anyone on the way can read a device's token
   and send data as that device. In Helm: `mqtt.tls.existingSecret` and `mqtt.plain: false`.
3. **Set `SIGNALSMESH_SECRET_KEY`,** and keep a copy of it apart from the database backups. Set it before anyone turns on
   two-factor sign-in: keys that were stored without it stay as they are.
4. **Keep the database to the server alone.** `deploy/docker-compose.yml` does not publish its port. To change the
   password of a database that has the old one (`signalsmesh`), run
   `docker compose -f deploy/docker-compose.yml exec db psql -U signalsmesh -c "ALTER USER signalsmesh PASSWORD '<new>'"`,
   put the same one in `deploy/.env`, and start again.
5. **Turn on two-factor sign-in** for every install admin, and give people the lowest role that does.
6. **Back up the database** every day, and restore a copy somewhere now and then to see that it works.
7. **Keep roadside and plant equipment on its own network** that only `smedge` reaches. `smedge` calls the server, so
   that network needs no way in.

Browsers are told to run only the app's own scripts and not to show it inside other sites; allow a site with
`SIGNALSMESH_FRAME_ANCESTORS`. When other organizations have accounts on the server, also set
`SIGNALSMESH_WEBHOOKS_PRIVATE=false`. [SECURITY.md](SECURITY.md) says how to report a problem and check a release.

## API

All `/api/v1` routes except ingest, hooks, public links and sign-in need `Authorization: Bearer <token>` (an API
token or a sign-in session).

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/healthz` | Server and database health |
| GET | `/api/v1/live?ids=` | Server-Sent Events: changes to up to 500 resources you can see |
| GET | `/api/v1/me` | Current user and memberships |
| GET, POST | `/api/v1/me/tokens` | Your API tokens and sign-ins (never their secrets); issue another API token (`{"name": "CI", "days": 90}`; 365 days without `days`, `0` for no end) |
| DELETE | `/api/v1/me/tokens/{id}` | Revoke a token or end a sign-in |
| POST | `/api/v1/users` | Create a user and their first token (install admins) |
| GET, POST | `/api/v1/workspaces` | List visible workspaces, create one |
| GET | `/api/v1/workspaces/lookup?slug=` | Find a workspace by its slug (to share with it) |
| GET | `/api/v1/workspaces/{id}` | Get one workspace |
| DELETE | `/api/v1/workspaces/{id}?confirm=<slug>` | Delete a workspace with everything it owns (owners; child workspaces first) |
| GET, POST | `/api/v1/workspaces/{id}/members` | List members, add or change a member's role |
| DELETE | `/api/v1/workspaces/{id}/members/{userId}` | Remove a member, or leave |
| GET, POST | `/api/v1/workspaces/{id}/invites` | Open invitations; add someone by email, with or without an account |
| DELETE | `/api/v1/workspaces/{id}/invites/{inviteId}` | Withdraw an invitation |
| GET, POST | `/api/v1/auth/invites/{token}` | Read or accept an invitation (no sign-in) |
| GET, POST | `/api/v1/workspaces/{id}/groups` | Smart groups (saved label selectors) |
| GET | `/api/v1/groups/{id}/devices` | Devices a smart group matches now |
| GET | `/api/v1/latest` | Latest values of many devices (`?label=`, `?device=`, `?stream=`, attributes as `stream=attr:<key>`, `?assets=true` for assets with the labels too), grant-filtered |
| GET | `/api/v1/map` | Where the web app gets map tiles, and their credit |
| GET | `/api/v1/overview?workspace=` | Counts by state, what needs attention, and the values to filter by. Filters: `label=key=value` and `status=` (both repeatable), `deviceType`, `systemType`, `q` |
| GET | `/api/v1/overview/map?workspace=&bbox=south,west,north,east&zoom=` | What the map shows there, grouped, with the same filters |
| GET | `/api/v1/replay?workspace=&from=&to=` | The alarms and incidents of a time, for a line to [replay](#replay) |
| GET | `/api/v1/resources/{id}/replay?at=` | A device or asset as it was: readings, open alarms, last seen |
| GET, POST | `/api/v1/systems` | List systems with their state (same filters), create one |
| GET, PUT, DELETE | `/api/v1/systems/{id}` | A system with its equipment, readings, limits and alarms; change or delete it |
| GET | `/api/v1/systems/{id}/events` | What happened with its equipment |
| GET, PUT | `/api/v1/systems/{id}/warning` | Its [warning](#warnings-of-a-system) with the present level, readings, responses and changes; set it (`{"mode": "watch", "warning": null}`, null for that of the template) |
| PUT | `/api/v1/systems/{id}/warning/level` | Set the level by hand (`{"level": "none", "for": "1h", "reason": "..."}`); `"level": null` lets the readings decide |
| POST | `/api/v1/systems/{id}/warning/try` | Work it out without sending or saving (`{"warning": null, "values": {"visibility": 150}, "hours": 24}`) |
| GET, POST | `/api/v1/workspaces/{id}/system-templates` | Templates this workspace can use, create one |
| GET, PUT, DELETE | `/api/v1/system-templates/{id}` | One template; one that systems follow cannot be deleted |
| GET | `/api/v1/system-templates/{id}/sites?workspace=&by=` | The values of a label and the equipment each would have |
| POST | `/api/v1/system-templates/{id}/systems` | Make a system of each value (`{"workspaceId", "by": "site", "values": ["km-12"], "name": "Wind {site}"}`) |
| GET, POST | `/api/v1/workspaces/{id}/map-views` | Saved views of the map, yours and everyone's |
| DELETE | `/api/v1/map-views/{id}` | Delete a saved view |
| GET, POST | `/api/v1/dashboards` | List owned and shared dashboards, create one |
| GET, PUT, DELETE | `/api/v1/dashboards/{id}` | Read, save (`ifUpdatedAt` refuses stale saves), delete |
| GET | `/api/v1/workspaces/{id}/grants` | Shares this workspace has given |
| GET | `/api/v1/workspaces/{id}/audit` | Audit log |
| GET | `/api/v1/workspaces/{id}/export` | Device types, flows, calculations, automations, alarm rules, response plans, dashboards, system templates and systems as YAML (`?format=json`) |
| POST | `/api/v1/workspaces/{id}/apply` | Create or update them from YAML or JSON by name (`?dryRun=true` previews) |
| GET, POST | `/api/v1/devices` | List owned and shared devices (`?label=site=hangar-7`; `?activity=true` adds the last data time and open alarms of owned devices), create a device |
| GET, PATCH, DELETE | `/api/v1/devices/{id}` | Read, rename or relabel, delete; also an asset |
| POST | `/api/v1/devices/{id}/move` | Give a device and its history to another workspace (`{"workspaceId", "newToken"}`; admins of both). With `newToken` it gets a new access token, and the old one stops working |
| POST | `/api/v1/devices/{id}/token` | Rotate the device access token |
| GET | `/api/v1/devices/{id}/latest` | Latest value of each stream you may read |
| GET | `/api/v1/devices/{id}/streams/{stream}` | History (`from`, `to`, `limit`; `bucket=5m&fn=avg` downsamples, `tz=America/Halifax` starts days at local midnight; `states=[{"op":">=","value":10}]` gives the seconds in each category instead, for each `bucket` or the whole period, where a reading counts for at most `hold=15m`), clamped to your grant |
| GET, POST | `/api/v1/workspaces/{id}/device-types` | Device types (streams, units, strict mode), including inherited ones |
| GET, PUT, DELETE | `/api/v1/device-types/{id}` | Read, change, delete a device type. `spec.connection` is its [connection profile](docs/devices.md#connection-profiles); a change of it reaches the devices that have it, and the answer says how many (`applied`) |
| POST | `/api/v1/device-types/{id}/apply` | Give devices of the type its connection profile, also those with settings of their own (`{"ids": [...]}`) |
| GET, POST | `/api/v1/assets` | List your workspaces' assets (`?label=`, `?workspace=`), create one (for example to hold group results) |
| GET, POST | `/api/v1/workspaces/{id}/flows` | Flows: windowed aggregation per device or across a group |
| POST | `/api/v1/workspaces/{id}/flows/preview` | What an unsaved `spec` would write for recent samples; writes nothing |
| GET, PUT, DELETE | `/api/v1/flows/{id}` | Read, change, pause (`enabled`), delete a flow |
| POST | `/api/v1/flows/{id}/backfill` | Recompute windows from `{"from": time}` |
| POST | `/api/v1/flows/{id}/run` | Compute due windows now |
| GET, POST | `/api/v1/workspaces/{id}/calculations`, `.../automations` | Calculations and automations |
| POST | `/api/v1/workspaces/{id}/calculations/test`, `.../automations/test` | Try a `spec` with a `resourceId`; nothing is written or sent |
| GET, PUT, DELETE | `/api/v1/calculations/{id}`, `/api/v1/automations/{id}` | Read, change, pause (`enabled`), delete |
| POST | `/api/v1/calculations/{id}/backfill` | Work out results for stored data from `{"from": time}` |
| GET | `/api/v1/automations/{id}/runs` | Latest runs with what each step did |
| GET | `/api/v1/workspaces/{id}/processing` | Changes waiting for calculations and automations |
| GET | `/api/v1/workspaces/{id}/approvals` | Commands that automations proposed (`?pending=true`, `?below=true` for the workspaces inside, `limit`) |
| GET | `/api/v1/approvals/{id}` | One of them |
| POST | `/api/v1/approvals/{id}/approve`, `.../reject` | Answer: `params` sends something else than proposed, `reason` is kept |
| POST | `/api/v1/approvals/{id}/override` | Take back what an automation did (`{"for": "1h", "reason": "..."}`), or send `params` instead; `GET .../approvals?live=true` lists what is in effect |
| GET | `/api/v1/workspaces/{id}/automatic` | Which automations ask first, for each device they run on; `PUT /automations/{id}/automatic` with `resourceIds` and `automatic` changes it |
| GET | `/api/v1/workspaces/{id}/holds` | Devices that automatic commands are kept off; `GET`, `PUT` (`{"for": "1h"}`) and `DELETE /devices/{id}/hold` for one |
| GET, POST | `/api/v1/workspaces/{id}/alarm-rules` | Alarm rules on raw or aggregated streams |
| POST | `/api/v1/workspaces/{id}/alarm-rules/preview` | When an unsaved `spec` would have raised alarms over the last `hours`; writes nothing |
| GET, PUT, DELETE | `/api/v1/alarm-rules/{id}` | Read, change, delete an alarm rule |
| GET | `/api/v1/workspaces/{id}/alarms` | Alarms, newest first (`?open=true` for open ones, `&below=true` to include the workspaces inside) |
| POST | `/api/v1/alarms/{id}/ack` | Acknowledge an alarm, with an optional `{"note"}` |
| POST | `/api/v1/alarms/{id}/shelve` | Set an open alarm aside: `{"for": "8h", "reason": "..."}`, up to 168h |
| GET, POST | `/api/v1/workspaces/{id}/call-lists` | People to text and call about alarms, those of the workspaces above included, and the phone service; see the [guide](docs/alarm-calls.md) |
| PUT, DELETE | `/api/v1/call-lists/{id}` | Change or delete a call list |
| POST | `/api/v1/call-lists/{id}/test` | Text and call one person of the list (`{"phone": "+19025550123"}`) |
| GET | `/api/v1/call-lists/{id}/runs` | What the list sent, and who answered; `GET /api/v1/workspaces/{id}/call-runs` (`?below=true`) has it for the alarms of a workspace |
| PUT, DELETE | `/api/v1/workspaces/{id}/phone-service` | The Twilio account to text and call with (admin); the `token` is never returned |
| GET | `/api/v1/workspaces/{id}/shelves` | What is shelved now (`?below=true`); `DELETE /api/v1/shelves/{id}` ends one early |
| GET | `/api/v1/devices/{id}/quality` | What the [quality checks](#quality-checks) make of a device's streams: marks, reasons, limits, shares of good readings |
| PUT | `/api/v1/devices/{id}/quality/limits` | Its own limits: `{"limits": {"temperature": {"min": -40}}}`; `{}` goes back to the usual ones |
| PUT, DELETE | `/api/v1/devices/{id}/quality/holds/{stream}` | Take a stream out of use or trust it: `{"mark": "bad"\|"good", "note", "since", "until"}`; `DELETE` ends it, with `?undo=true` also for readings already marked |
| GET | `/api/v1/devices/{id}/control` | What stands in the way of commands to a device: tags and interlocks |
| POST | `/api/v1/devices/{id}/tags` | Tag a device: `{"kind": "stop"\|"caution", "note"}`; `POST /api/v1/tags/{id}/remove` takes it off |
| GET | `/api/v1/workspaces/{id}/tags` | Tags on the workspace's devices (`?below=true`) |
| GET, POST | `/api/v1/workspaces/{id}/log` | Operator log, newest first (`from`, `to`, `kind`, `device`, `q`, `below`, `limit`, `after`; `/log.csv` for a file); write `{"text", "handover", "deviceId"}` |
| GET, POST | `/api/v1/workspaces/{id}/incidents` | Open incidents (`?closed=true` for closed ones, `?below=true`, `limit`); open one, also with an `alarmId` |
| GET, PATCH | `/api/v1/incidents/{id}` | One with its actions, tasks and log; correct its details, `position` (`[lat, lon]`) and `times` (`confirmed`, `responded`, `lanesOpen`, `cleared`; null takes one back) |
| POST | `/api/v1/incidents/{id}/notes`, `.../tasks`, `.../close`, `.../reopen` | Write in the log, add a task, close, open again; `PUT .../tasks/{task}` ticks one off |
| POST, DELETE | `/api/v1/incidents/{id}/shares`, `.../shares/{share}` | Share it with another workspace (`workspaceId`, `response`, `notes`, `expiresAt`; admins: `partner` lets editors share others with it); end that |
| GET, PUT, DELETE | `/api/v1/workspaces/{id}/incident-partners`, `.../{workspace}` | With whom editors may share incidents |
| GET | `/api/v1/incidents/{id}/plans/{plan}` | What a response plan would send for this incident; nothing is sent |
| POST | `/api/v1/incidents/{id}/actions`, `.../actions/end` | Send commands for the incident; take them back |
| GET, POST | `/api/v1/workspaces/{id}/work-zones` | Work zones that are planned or going on (`?over=true` for the others, `?below=true`), shared ones too; plan one (`name`, `labels`, `spec`) |
| GET, PUT, PATCH, DELETE | `/api/v1/work-zones/{id}` | One; change its plan; say what happened (`beganAt`, `endedAt`, `workers`, `cancelled`; null takes a time back); delete it |
| GET | `/api/v1/workspaces/{id}/work-zones/map` | Those in `?bbox=south,west,north,east`, those of feeds too |
| GET, POST | `/api/v1/workspaces/{id}/work-zone-sources` | WZDx feeds to read (`name`, `url`, `area`, `enabled`); `PUT` and `DELETE /api/v1/work-zone-sources/{id}`, `POST .../read` reads one now |
| GET, PUT, DELETE | `/api/v1/workspaces/{id}/work-zone-feed` | The feed for others and its address (`publisher`, `contactName`, `contactEmail`, `publicDomain`; `renew` makes a new address) |
| GET | `/api/v1/wzdx/{token}` | That feed, as WZDx 4.2, for anyone who has the address |
| GET, POST | `/api/v1/workspaces/{id}/response-plans` | Response plans (`?above=true` with those of the workspaces above) |
| GET, PUT, DELETE | `/api/v1/response-plans/{id}` | Read, change, delete one |
| POST | `/api/v1/grants` | Share a device or a label selector; pass on a received share with `parentGrantId` |
| GET | `/api/v1/grants/received` | Shares you have received |
| POST | `/api/v1/grants/{id}/revoke` | End a share now |
| GET | `/api/v1/shared/{token}` | What a public link shares: devices and latest values, or a dashboard's layout and devices (no sign-in) |
| GET | `/api/v1/shared/{token}/latest`, `/api/v1/shared/{token}/alarms` | Latest values (as `/api/v1/latest`) and open alarms of a public dashboard |
| GET | `/api/v1/shared/{token}/devices/{id}/streams/{stream}` | History through a public link, with the same parameters and limits |
| GET | `/api/v1/shared/{token}/cameras`, `/api/v1/shared/{token}/devices/{id}/images` | Pictures through a public link; add `/{image}/file` or `/thumb` for one |
| POST | `/api/v1/devices/bulk` | Label, retype or delete up to 5000 owned devices by labels or IDs (`dryRun`) |
| POST | `/api/v1/devices/import?workspace=` | Create devices from CSV (`name`, `type`, `label:<key>`); returns tokens once |
| POST | `/api/v1/ingest` | Device data (`Authorization: Device <device-token>`); one sample or a JSON array of up to 10000 |
| POST | `/api/v1/device/images` | For devices: one JPEG or PNG as the body or a form file (`?ts=`) |
| GET | `/api/v1/cameras` | Cameras, with their newest picture (`?device=`) |
| GET | `/api/v1/devices/{id}/video` | A camera's live video, for as long as the request is open (fragmented MP4) |
| GET | `/api/v1/device/events` | For devices: Server-Sent Events `commands`, `attributes` and `video` when there is something to fetch or send |
| POST | `/api/v1/device/video` | For `smedge`: live video while someone watches |
| GET, POST | `/api/v1/devices/{id}/images` | Pictures, newest first (`from`, `to`, `limit`, `kept=true`, `order=oldest`, `after=<next>`); add one |
| GET | `/api/v1/devices/{id}/images/{image}/file`, `.../thumb` | The picture, or a small preview |
| PATCH | `/api/v1/devices/{id}/images/{image}` | Set `kept` and `note` |
| POST | `/api/v1/devices/{id}/images/delete` | Delete pictures by `ids` |
| GET, PUT | `/api/v1/devices/{id}/images/settings` | How long this camera's pictures stay (`keepDays`), and what they take up |
| GET | `/api/v1/signals` | Traffic signals with an event log, each phase summed up over the last day |
| POST | `/api/v1/devices/{id}/signal-events` | Add an event log in CSV (`?timezone=`) |
| GET | `/api/v1/vehicles` | Vehicles with their last position and work (`workspace` and those inside it) |
| GET | `/api/v1/devices/{id}/trips` | Trips and track of a vehicle (`from`, `to`, at most two days) |
| PUT, DELETE | `/api/v1/devices/{id}/tracker` | The tracker of a vehicle: `{"imei": "..."}` |
| GET | `/api/v1/road-service` | When each road was last plowed and treated (`workspace`; sums `from`, `to`, the last day unless given) |
| GET | `/api/v1/road-service/{id}` | The passes over a road (`from`, `to`, at most a month) |
| GET | `/api/v1/devices/{id}/signal-performance` | How a signal did (`from`, `to`, at most a day; `phase` for its cycles and arrivals) |
| POST | `/api/v1/device/failures` | For edge nodes: what could not be read, and why |
| POST | `/api/v1/device/signal-events` | For devices: the same CSV |
| POST | `/api/v1/auth/login`, `/auth/login/verify` | Email and password, then a two-factor or recovery code if on |
| GET | `/api/v1/auth/providers` | Sign-in options (SSO providers, sign-up open) and branding |
| GET | `/api/v1/auth/oidc/{id}/start` | Start single sign-on; `/callback` finishes it, then `POST /auth/sso/exchange` |
| POST | `/api/v1/auth/signup`, `/auth/logout` | Self-registration (when open), end the current session |
| POST | `/api/v1/auth/verify`, `/auth/verify/resend` | Confirm an email from its link (signs in); send the link again |
| GET | `/api/v1/me/account` | Password and two-factor status |
| POST | `/api/v1/me/password`, `/me/totp/setup`, `/me/totp/enable`, `/me/totp/disable`, `/me/recovery-codes` | Account security |
| GET, POST | `/api/v1/users` | List users, create one (install admins) |
| POST | `/api/v1/users/{id}/password`, `/users/{id}/disabled` | Set a password, disable or enable (install admins) |
| GET | `/api/v1/settings` | Sign-up and branding settings (install admins); `PUT /settings/signup`, `PUT /settings/branding` |
| GET | `/api/v1/branding` | The brand for this host name |
| GET, PUT | `/api/v1/workspaces/{id}/quota` | Top-level quota, use and daily usage; set it (install admins) |
| GET | `/api/v1/workspaces/{id}/secrets` | Secret names; `PUT`/`DELETE /secrets/{name}` sets or removes one |
| GET, POST | `/api/v1/workspaces/{id}/integrations` | Integrations; creating one returns its URL once |
| GET, PUT, DELETE | `/api/v1/integrations/{id}` | Read, change, turn off, delete |
| POST | `/api/v1/integrations/{id}/token`, `/integrations/{id}/test` | New URL; convert a sample without storing |
| POST | `/api/v1/hooks/{token}` | Where the other system posts (no other auth; `verify` can add a header check) |
| GET, POST | `/api/v1/workspaces/{id}/reports` | Scheduled email reports |
| GET, PUT, DELETE | `/api/v1/reports/{id}` | Read, change, pause, delete; `GET /preview`, `POST /send` |
| GET | `/api/v1/packs`, `/api/v1/packs/{name}` | Starter packs and their YAML |
| POST | `/api/v1/workspaces/{id}/packs/{name}` | Install a starter pack (`?dryRun=true` previews) |
| GET, POST | `/api/v1/workspaces/{id}/assistant` | Whether the assistant is set up; ask it (`{"messages": [{"role", "text"}], "timeZone"}`) |
| GET, POST | `/api/v1/devices/{id}/commands` | Commands sent to a device, send one (`command` permission) |
| POST | `/api/v1/commands/{id}/cancel` | Cancel a command that has not finished |
| GET | `/api/v1/device/whoami`, `/api/v1/device/commands` | For devices (`Authorization: Device`): identity, queued commands |
| POST | `/api/v1/device/commands/{id}` | For devices: report `{"ok", "result", "error"}` |
| GET, POST | `/api/v1/device/attributes` | For devices: read shared and client attributes, report client ones |
| GET | `/api/v1/resources/{id}/attributes` | A device's or asset's attributes (`?scope=server|shared|client`) |
| PUT | `/api/v1/resources/{id}/attributes/{scope}` | Set server or shared attributes from a JSON object |
| DELETE | `/api/v1/resources/{id}/attributes/{scope}/{key}` | Remove one attribute |
| GET | `/api/v1/device/firmware/{id}` | For devices in a rollout: download the image (`X-Firmware-SHA256`) |
| GET, POST | `/api/v1/workspaces/{id}/firmware` | Firmware images; upload the raw file with `?name=&version=&notes=` (admins) |
| DELETE | `/api/v1/firmware/{id}` | Delete an image no rollout uses |
| GET | `/api/v1/lorawan` | Whether the LoRaWAN network server is on, and its region |
| WebSocket | `/lns/router-info`, `/lns/traffic/{eui}` | LoRa Basic Station gateways (registered ones only) |
| GET | `/api/v1/devices/{id}/connection` | How a device sends (`how`: `itself`, `edge`, `node`, `lorawan`, `station`, `tracker` or `integration`), over what it last came in, the server's addresses and topics, and the last refused messages; for the workspace that owns it |
| GET | `/api/v1/devices/{id}/edge-nodes` | The edge nodes that could read a device (admins) |
| GET, POST | `/api/v1/workspaces/{id}/edge-nodes` | [Edge nodes](#setting-it-up-in-the-app) of a workspace; add one (admins) |
| GET | `/api/v1/edge-nodes/{id}` | One, with what it reads and how each does |
| POST, PUT, DELETE | `/api/v1/edge-nodes/{id}/devices`, `.../devices/{device}` | Add, change or remove equipment that it reads (admins) |
| POST, GET | `/api/v1/edge-nodes/{id}/jobs`, `.../jobs/{job}` | Have it test a connection or search its network; the outcome (admins) |
| GET, PUT, DELETE | `/api/v1/devices/{id}/lorawan` | A device's LoRaWAN identity, keys (write only) and payload format |
| POST | `/api/v1/devices/{id}/lorawan/rejoin` | Forget an OTAA session so the device joins again |
| GET, POST | `/api/v1/workspaces/{id}/gateways` | LoRaWAN gateways allowed to forward packets (admins add them) |
| DELETE | `/api/v1/gateways/{eui}` | Remove a gateway |
| GET, POST | `/api/v1/workspaces/{id}/rollouts` | Rollouts; create with `name`, `firmwareId`, `labels`, `waveSize`, `waveEvery`, `maxFailurePct` (`dryRun`) |
| GET | `/api/v1/rollouts/{id}` | A rollout and each device's state |
| POST | `/api/v1/rollouts/{id}/pause`, `/resume`, `/cancel` | Control a rollout |

Roles: `viewer` reads, `editor` manages devices and groups, `admin` shares and manages members,
`owner` can add and remove owners and delete the workspace. Roles on a workspace apply to all its
child workspaces. A share with a workspace follows the same roles: its viewers only read, and commands,
attribute changes and `manage` need the `editor` role there. The members of the workspaces it is inside of
have the share too. What was sent to a device is only shown to its own workspace and to shares that include
commands.

**Inviting people.** Someone who already has an account joins as soon as an admin adds their email.
Anyone else gets an email with a link that works for 7 days, which needs `SIGNALSMESH_PUBLIC_URL` and
`SIGNALSMESH_SMTP_URL`. Without those only install admins can invite new people, and they get the link
to pass on themselves. Removing a member ends their access at once; if single sign-on gives them a role,
their next sign-in adds it again.

**Public links.** A share with "Public link" can be opened by anyone who has the link, without an
account. It shows device names, latest values and history, within the share's streams, start date and
end date, and stops working when the share is revoked. Devices are shared this way from the Sharing
page, a whole dashboard with its **Share** button (see [Public dashboards](#public-dashboards)).

**Moving a device.** Its history, token, attributes and commands move with it. Shares made for that one
device end, and label-based shares follow the new workspace's rules. The device type stays if the new
workspace can use it.

### Anomaly detection

Add `detect` to a flow to flag unusual windows without picking thresholds by hand:

```yaml
detect: {method: mad, baseline: 24, seasonal: daily, threshold: 3.5}
```

Each result is compared with earlier results of the same flow: the windows just before it, or with
`seasonal: daily` / `weekly` the same time on earlier days or weeks (so the usual Monday-morning peak
is normal and a 3 a.m. peak is not). `mad` (median and median absolute deviation, the default) is not
thrown off by past spikes; `zscore` uses mean and standard deviation. Two more streams are written next
to the output: `<output>.score` (how unusual, in standard deviations) and `<output>.anomaly` (1 or 0).
Put an alarm rule on either. Scoring starts once five earlier windows exist.

## Dashboards

A dashboard is a set of tiles on a 12-column grid: latest values, charts, gauges, status lights, maps,
controls, a table of every device matching labels, open alarms, open incidents, what waits for approval, diagrams and notes. Instead of copying a dashboard per device, add a
device picker (a variable with labels): viewers choose the device, and the choice is kept in the URL
so links point at one device. Dashboards are shared with grants like devices (selector kind
`dashboard`); each tile still reads data through the viewer's own device grants, so sharing a
dashboard never reveals data that was not shared. Charts ask the server for about 200 buckets over the
chosen range, so a 30-day chart stays light.

**Pages and clicking through.** A dashboard can have up to 20 pages, shown as tabs; a page can also be
hidden so it only opens from a click. Any tile can open a page, and what was clicked goes along: a
table row, light or map marker picks its device there. A picker can also pick a label value instead of
a device (`by: building`), and `$building` in the labels of a tile, or of a later picker, stands for
what is picked. A table can show one row per label value (average, minimum, maximum or sum of its
devices). Together they go from site to building to device with one set of tiles. The page is part of
the link, and the browser's Back button returns to the page before.

**Download.** Every tile with data has a CSV button. A chart gives the points as drawn or every stored
reading of the period (up to 200,000). Times come in the dashboard's zone and in UTC, and text that a
spreadsheet would run as a formula is quoted.

**Time.** Pick a rolling range (last 24h, 30d), a calendar one (today, last week, this month) or two
dates. Drag across a chart to zoom every chart into that stretch; **Reset zoom** or a double-click goes
back. The range is part of the link. A dashboard can fix a time zone; otherwise each viewer sees their
own. Days and weeks start at midnight and on Monday in that zone, also when the clocks change.

**Charts** (`chart`) draw lines, areas or bars, optionally stacked, with one point per minute, hour,
day or week, or an automatic size. They can add named limit lines, put some streams on a right-hand
scale, fix the scale's ends, and draw the period before (or the same time a day, week, month or year
earlier) as a dashed line. A device that went silent leaves a gap. Click a name in the legend to hide it.

**Coloured bars by category** (a `chart` with `style: category`) show how long readings were in each category: one bar for each, or with
`stack: true` bars over time that are split by category. The categories are colour rules, where the first match wins, for numbers and for text:

```yaml
- type: chart
  source: {variable: station}
  streams: [wind_10m]
  options:
    style: category
    stack: true          # over time; left out: one bar for each category
    bucket: 1h           # one bar per hour; left out: automatic
    rules: '>= 17.2 #d64545 "Gale", >= 10.8 #f2a600 "Strong", default #7fa8cf "Light"'
```

Without rules each text is a category of its own, such as `dry`, `wet` and `ice`, and numbers are sorted into about five ranges. A reading
counts until the next one, but no longer than the tile's or the dashboard's `staleAfter`, or without one an hour or 3.5 times the usual
distance between readings, whichever is longer. Set a long `staleAfter` for a device that only reports changes. Time without good readings
is in no category.

**Gauges** (`gauge`) show numbers on a dial or a bar. With `style: wind` a gauge is a **wind dial**: a compass with an arrow from where the
wind comes, the speed in the middle and the gust below it. Its `streams` are the speed, the direction in degrees and, if there is one, the
gust, in that order, and rules colour the arrow by the speed. **Status** tiles (`status`) show a light and a
word for one device or every device with labels. Both, and what is on a map, are coloured by rules where
the first match wins: `> 80 red "Too hot", > 60 orange "Warm", default green "Fine"`.

**Maps** (`map`) place devices by streams or attributes named `latitude`/`longitude` (or `lat`/`lon`,
or names you give) and can draw where the first ten have been in the chosen range. A position that you set as a server or
shared attribute counts before the one a device reports, except on a map that draws where they have been. With `assets` they
also show the assets that match the labels: at a point, or as a line when the asset has the server
attribute `path`, a list of `[latitude, longitude]` corners. The first stream of the tile gives the
colour, rules with a label make the legend, and what has not reported for the tile's `staleAfter` is gray. Click a marker, a line, a light or a table row to pick that device, or, on a map where nothing
follows the pick, to open the device or asset itself. Map backgrounds come from OpenStreetMap, straight to the
viewer's browser, unless `SIGNALSMESH_MAP_TILES` says otherwise. With `incidents` a map also marks the open
incidents, for people who may see them.

**Cameras** (`camera`) show the newest picture of one device, or of every device with labels, or live video of one device. Click a
picture to open it and step back through the older ones.

**Controls** (`control`) are buttons, switches and number fields. Each sends a command or sets a shared
attribute of the device, shows the present state from a stream or attribute, and reports
the device's answer. It can ask first, naming the device and what changes, and ask why (`reason`), for the operator log.
A command that the device has not collected after `ttl` is dropped, so that it does nothing by surprise later: 1 minute on
new controls, 1 hour where none is set. Once the device has answered, the tile watches the reading that shows the
state for half a minute and says so when nothing changed: a device can answer and still not move. A switch whose
state is unknown or old has an On and an Off button instead. The usual `command` and `write_attributes` permissions apply.

**Control loops** (`loop`) show a loop that a PLC or controller runs: the measured value against its setpoint, the output, whether it is in
automatic or manual, and a trend of all three in tiles of 4 rows or more:

```yaml
- type: loop
  source: {variable: tank}
  options:
    unit: "%"
    loop:
      value: level                 # streams
      setpoint: level_setpoint
      output: valve                # optional
      auto: auto                   # on in automatic; or manual: for one that is on in manual
      min: 0                       # of the value and the setpoint; outputMin, outputMax and outputUnit for the output
      max: 100
      change: [setpoint, mode, output]   # what people may change; nothing unless given
      reason: true                 # ask why, for the operator log
```

Changes go out as the `write` command of an [edge node](#edge-node-plcs-modbus-dnp3-opc-ua-and-bacnet), so the points need `writable: true`. They ask first, and tags, interlocks and the
check afterwards work as for controls. The output can be set only while the loop is known to be in manual. SignalsMesh does not run the loop: tuning, limits and the change between automatic and
manual without a jump are the controller's work. On a public link the tile shows the loop and changes nothing.

**Names of readings.** `names: {frost.low: "Expected low, °C"}` in the options of a table or value tile says what to call its streams.

**Old readings.** Set `staleAfter: 15m` on a dashboard, or on one of its tiles, and readings older than that are
shown as old: muted, with their age, and in a diagram nothing spins or flows on them. Attributes never grow old, except on a
map with an age of its own. On a public link it takes at least 90 seconds,
because visitors get fresh values once a minute. Without the setting only the age is shown. When the server itself cannot be reached, a red bar on
every page says since when.

**Assets** are things that are not devices: a site, a building, a stretch of road. The Assets page adds
them, draws their point or line on a map, and shows what calculations keep on them.

Tiles that show latest values can show attributes too: write `attr:site` where a stream goes. If a key
exists in more than one scope, client wins over shared, and shared over server.

### The map and systems

The Overview page is a map of every device, asset and system with a position, and a list of what needs someone. The
[guide](docs/systems.md) shows how to use it. The position is in `latitude`/`longitude` (or `lat`/`lon`): the attributes that you set, or else what the device reports. An
asset can have a line in `path`. A system without a position of its own is in the middle of its equipment.

The server keeps the state of everything in memory for a few seconds, groups what is close together and sends only what the
map shows. With 12,000 devices, 500 systems and 1,000 messages a second on 4 cores, with the database on the same computer, half of
the requests took 34 ms or less, and 56 ms or less with ten people at once.

A **system** is equipment that does one job. Its `design` comes from a template, or is its own:

```yaml
systemTemplates:
  - name: High wind warning
    design:
      type: High wind warning   # what the map filters by
      by: site                  # the label that tells the sites apart
      parts:
        - {key: warning, name: Warning, labels: {kind: wind-warning}, streams: [gust, display], open: wind}
        - {key: stations, name: Weather stations, labels: {kind: wind-station}, streams: [wind_gust], open: station}
        - {key: road, name: Road, labels: {kind: road-segment}, follows: true}   # assets that show the state
        - {key: others, name: Others}   # no labels: takes the rest
      state:
        parts: [warning]        # the worst of these counts
        stream: wind_state
        maxAge: 30m             # an older reading says nothing
        rules:                  # the first that fits
          - {op: eq, value: high_wind, level: warning, label: High wind}
      settings:
        - {key: threshold, name: High wind from, part: warning, unit: km/h, min: 20, max: 200, stream: settings, shown: wind.settings.threshold}
systems:
  - name: Kestrel Flats wind warning
    template: High wind warning
    spec:
      whole: true               # or site: {site: km-12}, or members: {stations: ['@flats-west']}
```

- **`level`** is `normal`, `advisory`, `fault` or `warning`. A warning is urgent. An advisory or a fault needs a look. A critical or
  major alarm is urgent too, a smaller one needs a look, and one that was acknowledged still counts.
- **`follows`** has the assets of a part, such as the road that a warning is for, show the state of the system on the map. They need
  no reading of their own.
- **`settings`** write a server attribute of that name to every device of the part. With `stream` they go out as a `write` command
  instead, and `shown` is the attribute that reports the present value. The person needs the permission to do that on each device.
- **Equipment** may be in the system's workspace or in one inside it. A template can be used in its workspace and all inside it.
- **Sharing** a system by its labels shows others its state, but not its equipment: share those devices as well for that.

### Replay

What the map, the systems and the equipment were like at any moment in the past. The [guide](docs/replay.md) shows how to use it, and says what is
as it was and what is as it is today. Nothing is recorded for it: the server works it out from the readings, the alarms and the dates of the
relationships that it keeps anyway.

These take **`at`**, a time such as `2026-12-30T14:50:00Z`, and answer as of then. Without it, or with one in the future, they answer as of now:

| Path | |
| --- | --- |
| `GET /api/v1/overview`, `/api/v1/overview/map` | counts, what needed attention, and the map |
| `GET /api/v1/systems`, `/api/v1/systems/{id}` | systems with the state and the readings they had |
| `GET /api/v1/relations`, `/api/v1/resources/{id}/relations`, `/api/v1/resources/{id}/affects` | what held then, and what a failure would have affected |
| `GET /api/v1/buildings/{id}/floors` | rooms with their temperatures then |

`GET /api/v1/replay` takes at most 31 days, and answers with at most 1,000 alarms, the worst first. A share counts from the time its data starts.
With 10,000 devices and 4 million readings, a moment took less than one second to work out, and the server keeps it for a minute.

### Warnings of a system

A system, or its template, can have a warning: what it looks at, when it warns and what it does. The [guide](docs/warnings.md) shows
how to set it up in the app. In YAML it is part of the design of a template or of a system:

```yaml
design:
  parts:
    - {key: signs, name: Signs, labels: {kind: message-sign}}
    - {key: weather, name: Weather, labels: {kind: road-weather}}
  warning:
    keep: 15m                   # how long a condition stays as it was without a reading
    timezone: America/Halifax   # for hour, weekday and month in formulas
    inputs:                     # up to 16
      - {key: visibility, name: Visibility, unit: m, part: weather, stream: visibility, combine: min}
      - {key: gust, name: Gust, unit: km/h, part: weather, stream: wind_gust, over: 10m, fn: max, maxAge: 5m, atLeast: 1, lost: keep}
    levels:                     # up to 6, the least severe first
      - key: fog
        name: Fog
        severity: warning       # or advisory
        raiseAfter: 1m
        clearAfter: 10m
        any:                    # one group is enough
          - of: [{input: visibility, op: lt, value: 200, end: 300}]
          - need: 1             # how many of these; without it all
            of: [{expr: "visibility < 400 && hour < 6"}, {input: gust, op: gte, value: 90}]
    responses:                  # up to 24
      - {key: words, levels: [fog], action: message, part: signs, labels: {sign: near}, text: "FOG\n{{visibility}} M", minutes: 60, priority: 90}
```

- **`op`** is `lt`, `lte`, `gt`, `gte`, `eq`, `ne`, `in` or `contains`. **`fn`** and **`combine`** are `max`, `min`, `avg`, `median` or
  `sum`, and `fn` also `change`. **`lost`** is `keep`, `yes` or `no`. `devices` limits an input or a response to some devices by ID, but
  not in a template. `skipSuspect: true` leaves out readings that the quality checks doubt.
- **`action`** is `message` (`text`, `minutes`, `priority`, `flash`), `beacon` (`minutes`), `camera` (`preset`, `endPreset`), `snapshot`,
  `command` (`command`, `params`, `endParams`) or `email` (`emails`, `subject`, `text`). `repeat` does it again while the level lasts.
- **A system** has `warningMode: watch` or `on` in its `spec`, and `warning:` there if it has its own. Without a mode the warning is off.
- **Every 10 seconds** the server works it out. It keeps `warning_level` (0 for none), `warning_level.name`, `warning_missing` and
  each input on the system, for charts and alarm rules.
- **Each response** runs as an [automation](#automations) of the system, so asking first, sending automatically, taking down and overriding work
  the same. Change it through the warning; it is not in the list of automations.

### Diagrams (SCADA view)

A **diagram** tile shows an SVG picture (drawn in Inkscape, draw.io or any editor) whose elements,
found by their `id`, follow live data: show a value with its unit, change fill or outline colour by
rules (`> 80 red, < 10 #36c, default gray`), appear only when a rule holds, fill like a tank between a
minimum and maximum, spin while a pump runs, or show flow in a pipe. Elements can also send a device
command when clicked, with an optional confirmation (the usual `command` permission applies), and show its answer, or open
another page of the dashboard. **Start from a sample** loads a
small tank, pump and valve picture. Pictures are sanitized in the browser (no scripts, event handlers,
external links or remote images) and the server refuses SVG that carries script.

The **drawing board** makes such a picture without another program: drag tanks, pumps, valves, boilers,
breakers and other symbols (33 of them, drawn for this project) onto a grid, join them with pipes, and
name the stream behind each moving part. It writes ordinary SVG and the same live values, so a drawing
can be exported, versioned as YAML and edited again, and a picture from elsewhere can be its background.

### Public dashboards

An admin of the workspace that owns a dashboard can make public links to it with **Share**, optionally
with a start of the history and an end date. A visitor sees every page without an account, and can
change the period, use the pickers, click through and download. The server works out from the tiles
what the link opens, on each request: only devices of the dashboard's own workspace that a tile or
picker covers, only the streams and attributes the tiles show, and open alarms on those streams if
there is an alarm tile. The labels a visitor sees are the ones the dashboard filters, picks or groups
by. Pictures open only for the devices on a camera tile, without their notes. Controls and commands are left out, and visitors get fresh values once a minute rather than live.
What tiles show is what is public, so while a link works only admins can change the dashboard, in the
app or through YAML. Someone a dashboard was shared with cannot make it public.

### On a phone

The web app is installable (Add to Home Screen) and uses the host's brand for its name and colour.
On small screens the menu folds into a top bar and dashboard tiles stack in reading order. The
service worker caches only the app itself, never API data.

## Assistant

**Ask** answers plain-language questions ("which freezers were above -15 °C last night?") from the
devices, readings, alarms and flows the person asking can see. It uses Claude through your own
Anthropic API key: a workspace admin adds a secret named `ANTHROPIC_API_KEY` (child workspaces use
their parent's), or the operator sets `SIGNALSMESH_ANTHROPIC_API_KEY` for the whole install.

- Its tools only read, and each one is an ordinary API call made with the asker's own sign-in, so it
  sees exactly what they may see (grants and history limits included) and can change nothing.
- The conversation lives in the browser tab; the server stores none of it. Questions and the data
  looked up to answer them are sent to Anthropic.
- The default model is `claude-opus-5-5`; set `SIGNALSMESH_AI_MODEL` to use another, and
  `SIGNALSMESH_ANTHROPIC_BASE_URL` to go through a gateway. The server never uses its own
  `ANTHROPIC_*` environment or sign-in profiles for a workspace's requests.

## Reports

A report emails a summary of the previous day, week or month at a set local time: count, minimum,
average, maximum and last value of each stream of every device matching labels, plus the devices that
sent nothing. The attachment is a CSV, a PDF with the table and a chart per numeric stream (up to 12,
with the average line and the min-max range), or both (`"format": "csv" | "pdf" | "both"`).
With `"kind": "wind"` it is the log of [high wind warnings](#high-wind-warnings) instead: how long the beacons flashed and
stations were missing, each event with its start, end, highest gust and stations, each fault, a CSV with every period and one
with the events, and in the PDF the gusts of all stations with the events shaded. Match the rule's device, such as `kind=wind-warning`.
**Preview** shows it in the browser, **PDF** downloads the PDF (`GET /api/v1/reports/{id}/pdf`) and
**Send now** mails it at once. Preview and PDF cover the last full period, or with `?current=true` the present one up to now.

### Data delivery and uptime

With `"kind": "delivery"` a report compares the data that came with what a contract asks for ([guide](docs/data-delivery.md)):

```json
{"kind": "delivery", "labels": {"kind": "weather-station"}, "period": "month", "format": "both",
 "every": "10m", "downAfter": "30m", "lateAfter": "15m",
 "targets": {"delivery": 98, "uptime": 99, "feed": 98}, "recipients": ["contracts@example.com"]}
```

| Figure | Is |
| --- | --- |
| **Delivery** | what came, of what was expected: one message for each `every`, and in it one reading of each stream that the device sends itself. The target is for both. Late data counts. More than expected does not make up for a gap (it is `extra` in the CSV), and what comes less than half an `every` apart counts as one. Expected is always received and missing together |
| **Uptime** | the share of time in which the device was not silent for longer than `downAfter` (default three times `every`). An outage begins when the first missing value was due |
| **Feed** | the share of time in which its data also arrived in time, at most `lateAfter` (default `15m`, at least `1m`) after it was measured. The label `late_after` of a device goes first |

- `every` comes from the label `report_every` of a device, else from the report. If neither says, it is estimated from what the
  device sent in the period or before, or from the other devices for one that sent next to nothing, and the report says so. A device
  added within a day that has sent fewer than 10 messages is left out of the totals.
- [Public stations](docs/public-stations.md) are published with a delay, so for them `lateAfter` is added to the time their data usually takes, and
  what may still be on its way is not missing. They are not expected more often than they are read. For a contract, set it.
- `streams` names the ones whose readings count, each on a line of its own; `["*"]` is all of them with a line for each. Each is expected at
  every interval, so leave out those that are only sent on a change. A stream that a working device adds in the period counts from its first value on.
  Uptime and feed always go by all that a device sends. Results that the server adds to a device never count.
- `GET /api/v1/reports/{id}/log` is the log behind the figures: a line for each message that was due, `received`, `incomplete` (without some
  readings), `late` or `missing`, with the reason. `?failures=true` leaves out what was received well.
- Reasons come from the server, which notes what it refuses, and from edge nodes, which report readings that failed, also after an outage of the
  link. Other programs can do the same: `POST /api/v1/device/failures` takes a JSON object on each line, `{"ts": "2026-01-02T15:04:05Z", "reason": "no answer"}`.
  The time is that of the reading that failed; there is one reason for each time. What `smedge` drops because its buffer is full is not noted.
- A device added in the period counts from its first data on, or from when it was added if it sent none. Deleted devices are not in the report.
- Percentages are cut off, not rounded, so 97.996 shows as 97.99 and misses a target of 98.
- The email has the totals, the devices below a target and the longest outages. The CSV files have a line per device and stream, all
  outages, what failed (up to 2,000 stretches of a device), and every day; the PDF has the totals, a chart by day, the devices, the reasons and up to 200 outages.
- When data arrived is kept for samples that come more than a minute late, from the update that added this on. Before that, all counts as in time.
- Readings that the [quality checks](#quality-checks) mark as bad count as delivered. Planned maintenance is not taken out.
- On 4 cores with the database on the same computer, a month of 20 devices with 5 values a minute each took under 2 seconds, and its log of 860,000 lines 5.

## Quotas and usage

Install admins can limit each top-level workspace (and everything under it): devices, dashboards,
flows (calculations and automations count as flows), data points per day and megabytes of pictures. Ingest past the daily limit is refused with HTTP 429 and nothing is
stored. Points received and notifications sent are metered per day and shown on the Admin page and
at `/api/v1/workspaces/{id}/quota`.

## Branding

Install admins set the product name, logo, accent color, support email and sign-in footer on the Admin
page. `hosts` in the branding settings gives each host name its own look, so one install can serve
several client portals. Without a custom logo, an install that keeps the name SignalsMesh shows the
SignalsMesh mark; the logo files (app tile, mark, favicon, maskable icon) are in `docs/brand`.

## Starter packs

Ready-made device types, flows, alarm rules and dashboards ([guide](docs/starter-packs.md)): **environment monitoring**
(`kind=environment`), **weather station** (`kind=weather-station`), **air quality** (`kind=air-quality`), **water quality** (`kind=water-quality`), **met-ocean** (`kind=met-ocean`, for all three see the [guide](docs/air-water-sea.md)), **road weather** (`kind=road-weather`, with [quality checks](#quality-checks), and a warning before ice where [road forecasts](#road-forecasts) are on), **fields and frost** (`kind=field`, see its [guide](docs/fields-and-frost.md)), **irrigation** (`kind=field`, `kind=irrigation-valve`, `kind=irrigation-meter` and `kind=soil-probe`, see its [guide](docs/irrigation.md)), **flood warning** (`kind=flood-point` and `kind=water-level`, see its [guide](docs/floods.md)), **parking** (`kind=parking`, and the same `guide` for a place and its signs, see its [guide](docs/parking.md)), **waste bins** (`kind=waste-bin` and `kind=waste-area`, see its [guide](docs/waste-bins.md)), **livestock barns** (`kind=barn-climate`, `kind=barn-fan`, `kind=barn-power` and `kind=barn-water`, see its [guide](docs/barns.md)), **highway corridor** (`corridor=...`, see below), **road condition warning** (`kind=message-sign`, `kind=road-weather` and more, see its [guide](docs/warnings.md)), **high wind warning** (`kind=wind-warning`, see [High wind warnings](#high-wind-warnings)), **energy metering** (`kind=energy-meter`, with `grid=north-america` for 120 V), **weather radar** (`kind=road-segment`, see its [guide](docs/weather-radar.md)), **weather alert signs** (the same `site` for a road and its signs, see [Weather alerts](docs/weather-alerts.md#messages-on-signs)), **ice arena** (`kind=brine-pump`, `kind=chiller`, `kind=ice-sensor` and `kind=switchboard`, see [Relationships](docs/relationships.md)), **municipal building** (`kind=building`, see [Buildings](docs/buildings.md)), **heating and ventilation faults** (`kind=air-handler`, `kind=boiler` and `kind=thermostat`, see [Buildings](docs/buildings.md#find-what-is-broken)) and **cold chain**
(`kind=cold-storage`). **Roadside equipment types** only has device types, for message signs, vehicle detectors, traffic counters, ramp meters, street lighting, roadside units, signals, field masters, beacons and cameras. A pack works on every device in the workspace with its label. Install from the
web app or `smctl packs install cold-chain my-site`.

In the cold chain pack, also give freezers the label `storage=freezer`: the Frozen alarm (below 0 °C)
skips them, and Freezer too warm (above -15 °C for 30 minutes) watches them. Units without it count as
fridges. Installing a pack again updates it, and puts back the pack's own limits and notification
settings on items that still have their original names.

### A highway corridor

The highway corridor pack has the equipment of one road work together. Give every device of the road the same
`corridor` label, and a `kind`:

| `kind` | Device |
| --- | --- |
| `message-sign` | message signs; `writable` in `smedge` |
| `beacon` | flashing beacons; `writable` in `smedge` |
| `road-weather` | weather stations; also a `segment` label with the stretch of road they stand for |
| `road-segment` | not a device but an asset: a stretch of road, with its `segment` label and its line on the map |
| `vehicle-detector` | detectors |
| `traffic-warning` | the devices of the edge node's queue, stopped vehicle and wrong-way rules |
| `traffic-signal` | signal controllers; `writable` to run timing plans; the server attribute `incident_pattern` is the number of the pattern to run during an incident |
| `camera` | cameras; the server attribute `incident_preset` is the name of the saved position to turn to |

- **Each weather station has levels**, none, advisory or warning, for wind, visibility and the road surface, and
  `hazard_level` is the worst of them:

  | | Advisory | Warning |
  | --- | --- | --- |
  | Gusts | from 15 m/s, until under 13 | from 25 m/s, until under 21 |
  | Visibility | 500 m or less for 5 minutes, until over 600 | 200 m or less for 5 minutes, until over 300 |
  | Road surface | ice is possible | ice |

  A level ends only after 15 minutes on the far side of its limit. Change the numbers under Calculations.
- **Road segments** on the map take the worst level of the stations with the same `segment` label. Add them on the
  Assets page with the labels `kind=road-segment`, `corridor` and `segment`, and draw their line. Gray means no station
  reported in the last 15 minutes.
- **Each level proposes a message** for the corridor's signs, for an operator to approve: an advisory such as "STRONG
  WINDS / TALL VEHICLES / USE CAUTION", or a warning such as "STRONG WINDS / REDUCE SPEED". It is proposed only while a
  sign is blank, or shows such a message with 5 minutes or less to go. A warning may also replace an advisory, but an
  advisory never a warning. A message stays up for 60 minutes at most, and comes down once its level is back to none.
  A warning that drops to an advisory stays as it is.
- **Or it goes up by itself.** Under **Approvals**, "Ask first or automatic", choose for each weather station which of its
  messages go out without asking, for example the warnings but not the advisories. Every one asks until you do. See
  "Without asking, and overriding it" under Automations for taking one down.
- **Beacons flash for a warning** of any kind, in the same way: "Flash the beacons" asks first until you let it go ahead. They
  stop when `hazard_level` is back to none. A beacon that was to flash and stays dark raises an alarm.
- **Queue, stopped vehicle and wrong-way warnings** come from the edge node and need no approval. They replace the
  weather message, which has priority 80 (advisory) or 90 (warning) against their 100 or more. Afterwards the sign is blank, and the weather message is
  proposed again if it is still needed.
- **A timing plan for queues** is proposed for the signals, for 30 minutes, once the queue warning's device has the server
  attribute `signal_plan` with the number of a pattern that the controllers hold. While it runs, an operator can give control back early.
- **Four response plans** for [incidents](#incidents): crash, stopped vehicle or debris, wrong-way driver and road closed. Signals
  and cameras without the attributes above are listed with what is missing, and get nothing. Put the phone numbers of
  the police and the tow operator in plans of your own, with other names: installing the pack again puts its own plans back.
- **The dashboard** has a corridor picker, what waits for approval and what is live, alarms, open incidents, a map, cameras, signs, weather, signals and
  traffic. The map places devices by their attributes `latitude` and `longitude`.

With several weather stations on a corridor, each proposes for all of its signs; use a `corridor` label per stretch to
keep them apart. Installing the pack again over an earlier version updates it, and its three weather automations become the
warnings. The road's operator should review the limits and wording first. It has been tried with
simulators only. To try it that way, make the devices, put their tokens in
[`deploy/edge/corridor.example.yaml`](deploy/edge/corridor.example.yaml), which names the simulators to start, and run
`smedge` with it. A simulated queue is `traffic: queue` on the detector's page.

## Templates as YAML

A workspace's device types, flows, calculations, automations, alarm rules, response plans, dashboards, system templates and systems can be exported as one YAML file and
applied to any workspace, which is how templates work: build a site once, then apply it to the next
fifty. Items are matched by name and created or updated; nothing is deleted. Devices and assets are
written as `@name`, so `deviceId: '@boiler'` points at the boiler of whichever workspace the file is
applied to. Every item is checked before anything is written, all changes are made in one database
transaction (so a failed apply changes nothing), and a dry run shows the plan. Keep the
files in Git to review changes. The Workspaces page has Export YAML and Apply YAML buttons.
Files are read as YAML 1.2: only `true` and `false` are booleans, so keys and values such as `y`,
`yes`, `no`, `on` and `off` stay text.

## Command line

`smctl` is built next to the server (`make build`, or `/smctl` in the container image):

```sh
smctl login --server http://localhost:8080 --token smu_...
smctl workspaces
smctl devices --label site=hangar-7
smctl export hangar-7 -o hangar-7.yaml
smctl apply hangar-8 -f hangar-7.yaml --dry-run
smctl apply hangar-8 -f hangar-7.yaml
smctl send --device-token smd_... temperature=21.5 door=false
smctl devices import hangar-7 -f devices.csv -o tokens.csv
smctl sync pull ./config            # one <slug>.yaml per workspace, ready for Git
smctl sync push ./config --dry-run  # exit code 2 when there are changes
smctl truck-sim --path "44.65,-63.57 44.70,-63.60"  # plays the GPS tracker of a plow truck
smctl farm-sim hangar-7 --at 45.10,-64.40  # sets up a small farm and plays its weather station through a frost night
smctl city-sim hangar-7                    # sets up a small town and plays a pump that stops, heating that runs all weekend, a flood, parking and waste bins that fill up
smctl barn-sim hangar-7                    # sets up a small dairy barn on a hot day and plays a fan that stops
smctl import-thingsboard --url https://tb.example.com --workspace acme --history 720h
```

### Moving from ThingsBoard

`smctl import-thingsboard` reads a ThingsBoard server through its public REST API with a tenant
administrator login (`TB_USERNAME` and `TB_PASSWORD`, or `TB_TOKEN`) and copies, into one workspace:
devices (profile and label become the labels `tb.profile` and `tb.label`, each profile becomes a device
type), assets, server and shared attributes (short server values also become `attr.<key>` labels, for
smart groups), and with `--history` telemetry
from that far back. Run it with `--dry-run` first. Devices that already exist are skipped, so it can be
re-run. Devices get new SignalsMesh tokens; point them at the new server (HTTP or MQTT) when ready.

### Configuration in Git

`smctl sync pull DIR` writes each workspace's templates to `DIR/<slug>.yaml`; `smctl sync push DIR`
checks every file first and then applies them. [docs/gitops/signalsmesh-sync.yml](docs/gitops/signalsmesh-sync.yml)
is a ready workflow for a config repository: pull requests show the plan, merges apply it.

## Running several servers

Any number of servers can share one database. Each runs its own HTTP API and MQTT broker, so put them
behind a load balancer. There is nothing to set up: a server joins when it starts, and one server alone
works the same way. Migrations run once under a lock at start-up.

The servers divide the work among themselves. Each takes flows, alarm rules, automation runs, reports and
traffic signal measures that are due and that no other server has. The queue of calculations is divided
by device, so the changes of one device stay in order. Raising the number of servers helps as long as the
database keeps up. One flow or one alarm rule is not divided, so split a very large one by labels.

- **A server stops:** it finishes what it is doing and the others go on at once.
- **It crashes:** the others take its work over within about 5 seconds.
- **It hangs, or loses the database:** the others take over after 15 seconds. Should it come back, the
  database refuses what it still wants to save, so no alarm, command or result comes twice.

Webhooks, emails and reports leave the database, so there a crash right after sending can repeat one.
Alarm webhooks carry an `Idempotency-Key` header that stays the same for every attempt; receivers can use it to
ignore repeats. An alarm notification that fails is tried again after 10 s, 30 s, 2 min and 10 min.

`/healthz` tells whether a server takes part (`engine`) and how many do (`servers`). Keep the clocks of
the servers in step, for example with NTP: a server that is more than 2 seconds off the database's clock logs a
warning. Each server opens up to 20 database connections, so check `max_connections` of Postgres.

The servers never talk to each other, only to the database. When that is on another computer, encrypt the
way there with `sslmode=verify-full` in `SIGNALSMESH_DATABASE_URL`, and let only the servers reach its port.

To update, replace the servers one by one. Servers of the version before this one ran everything on a
single leader; while one of those leads, new ones serve pages and devices but leave the engine's work to it.

Pages update live: dashboards, the open device and the alarm list refresh when their data, attributes,
commands or alarms change, whichever server wrote the change. Each server batches its changes every
half second into a Postgres `NOTIFY` on the channel `sm_live` and every server `LISTEN`s, so no extra
message bus is needed. Browsers follow resources with `GET /api/v1/live?ids=...` (Server-Sent Events,
`event: change` with `{"k": "data|attributes|command|alarm", "id": ...}`); data and attribute changes
are sent only to callers with `read_data`. A proxy in front must not buffer `text/event-stream`
responses (the server sends `X-Accel-Buffering: no` for nginx). Pages also reload once a minute.

### Kubernetes

```sh
helm install signalsmesh deploy/helm/signalsmesh \
  --set database.url='postgres://user:pass@timescale:5432/signalsmesh' \
  --set replicaCount=3
```

The chart expects an existing PostgreSQL with TimescaleDB. MQTT gets its own LoadBalancer service.
With `--set lorawan.enabled=true` (and a `secretKey`) the LoRaWAN network server gets a UDP
LoadBalancer on port 1700 with client IP affinity, so each gateway stays on one pod; Basic Station
gateways connect through the ingress at `/lns`. Copies of one uplink that reach different pods are
handled once.
Images are published to `ghcr.io/k0i05/signalsmesh` when a `v*` tag is pushed.

The login is saved to `~/.config/signalsmesh/cli.json` (mode 600). `SIGNALSMESH_SERVER` and
`SIGNALSMESH_TOKEN` override it.

## Flows and alarms

A flow reads one stream from one device or every device matching labels, and writes one value per
fixed window as a new stream:

```json
{
  "name": "Line 1 energy per hour",
  "spec": {
    "source": { "labels": { "line": "1" }, "stream": "energy" },
    "aggregate": { "fn": "delta", "window": "1h", "across": "group", "grace": "2m" },
    "output": { "stream": "energy_1h", "resourceId": "<asset id>" }
  }
}
```

The **Flows** page draws every flow, calculation, automation and alarm rule as a map, with a line for
each stream one of them reads from another. Press **New…**, or the **+** beside a stream, to build any of
the four there. Click a card to edit, pause or delete it. Drag a stream's **+** onto a card to make that
card read it; on a calculation or automation it becomes an extra input. The **+** on an alarm rule starts
an automation that runs when alarms are raised or cleared. The map is worked out from the definitions, so
cards have no positions to keep.

A flow is built block by block: devices, reading, function and window, anomalies, result. A chart shows
the stored readings and what the flow would make of them before anything is saved. An alarm rule shows
when it would have raised alarms over the last day, week or month, and its limit can be dragged in the
chart. Besides limits, an alarm can wait for silence (`"condition": {"op": "silent"}, "for": "15m"`): it is raised when
a stream that used to come has stopped for that long, and cleared by its next value. For two minutes after the
server started, or its computer woke from standby, silence raises nothing, so that devices can connect again and send
what they kept. Calculations and automations can be tried on one device's latest values.

The flow preview covers up to the last 48 windows, fewer when they hold more than 200,000 samples, and ends
at the devices' last sample when they went quiet. It shows five devices one by one, or reads up to 200 for a group result.
The alarm preview checks up to 50 devices, looks back less far when there are more than 200,000 samples,
and draws five devices.

Functions: `avg`, `min`, `max`, `sum`, `count`, `first`, `last`, `stddev`, `delta` (counter increase,
reset-safe), `rate`, `twa` (time-weighted average), `integral` (value × hours), `time_in_state`,
`wind` (speed and direction averaged as vectors, see below).
`across: "device"` (the default) writes each device's result back to that device. Windows divide a
day (`1m`, `15m`, `1h`) or are whole days. Windows inside the grace period are recomputed on every
run, so late samples count.

For local calendar periods use `"calendar": "day"`, `"week"` (from Monday), `"month"`, `"quarter"` or
`"year"` with a `"timezone"` instead of `window`. With `"partial": true` the window in progress has a
result too, refreshed until the window closes, such as today's energy so far. Neither works with anomaly
detection. A month or year of fast raw data is a lot to read: point such a flow at the output of an
hourly one.

With `"shared": true` in the source, a flow also reads devices that other workspaces share with its
workspace, as long as the share includes `read_data` on that stream. Such a flow must write one group
result to a resource of its own (`across: "group"`), and it never reads data from before the share's
`dataFrom`; when the share is revoked or expires, those devices drop out of the next run. A client
can, for example, total the energy of every meter their installers share with them.

### Acknowledging and shelving

The Alarms page lists what nobody has acknowledged first, then the worst, then the newest. An editor can acknowledge
an alarm, with a note if that helps, or **shelve** it for up to a week with a reason: a known fault, a sensor that is being
replaced. A shelf holds for that rule on that device. While it lasts its alarms are not counted, no webhook or email goes out,
also when it clears and comes back, and they are listed under **Shelved**. When the time is up, or somebody takes it off the
shelf, an alarm that came up meanwhile and is still on is sent to people after all. Automations that run on alarms run as always.

Where [relationships](#relationships) are known, an open alarm says what it affects, and one that another explains stands right below that
one. Each still counts and is sent.

### Wind

Directions can't be averaged like other numbers: 350° and 10° average to north, not to 180°. The
`wind` function reads a speed stream and a direction stream together and averages them as vectors:

```json
{
  "name": "Wind 10 min",
  "spec": {
    "source": { "labels": { "kind": "weather-station" }, "stream": "wind_speed", "directionStream": "wind_direction" },
    "aggregate": { "fn": "wind", "window": "10m" },
    "output": { "stream": "wind_10m" }
  }
}
```

| Stream | Value |
| --- | --- |
| `wind_10m` | Average speed (scalar mean) |
| `wind_10m.min`, `wind_10m.max` | Lowest and highest speed sample |
| `wind_10m.max_dir` | Direction at the highest speed |
| `wind_10m.stddev` | Standard deviation of the speed |
| `wind_10m.dir` | Average direction weighted by speed (resultant), 0 to 360° (360 is written as 0) |
| `wind_10m.unit_dir` | Average direction with every reading counted equally (unit vector mean) |
| `wind_10m.dir_stddev` | Standard deviation of the direction in degrees, readings counted equally (Yamartino method) |
| `wind_10m.dir_stddev_w` | The same weighted by speed: 81 × √(1 − vector speed ÷ average speed) |
| `wind_10m.vector_speed` | Speed of the average wind vector; lower than the average speed when the wind turns |

The results match the `WindVector` options of Campbell Scientific loggers
([formulas](https://help.campbellsci.com/crbasic/cr6/Content/Info/wv_calculations.htm)): use `unit_dir`
with `dir_stddev` for option 0, which Campbell describes as following EPA guidelines for straight-line
Gaussian dispersion models, and `vector_speed`, `dir` and `dir_stddev_w` for option 2. `dir_stddev_w`
is an approximation for deviations up to about 40°.

If a sensor reports east and north components instead (`wind_u` and `wind_v`, the direction the air
moves towards), add a calculation that turns them into speed and direction, and point the flow at those:

```json
{
  "kind": "expression",
  "source": { "labels": { "kind": "sonic" } },
  "outputs": [
    { "stream": "wind_speed", "expr": "sqrt(wind_u * wind_u + wind_v * wind_v)" },
    { "stream": "wind_direction", "expr": "(degrees(atan2(-wind_u, -wind_v)) + 360) % 360" }
  ]
}
```

Use one flow per window, such as `2m`, `10m` and `1h`; the web app creates them together when the
window field lists several. Windows follow the clock and do not overlap. Speeds keep the unit they
arrive in. A speed is paired with the nearest direction sample within one minute; speeds without one
still count for the speed results. Calm samples (speed 0) have no direction, and negative speeds and
directions outside 0 to 360 are ignored as sensor error codes. `max` is the highest sample received,
so it is a 3-second gust only if the station reports 3-second averages. With `across: "group"`, the
readings of all stations are pooled. For shared devices, the share must include both streams.

An alarm rule raises an alarm when the latest value meets a condition for a while, and clears it
when it stops:

```json
{
  "name": "Freezer too warm",
  "spec": {
    "source": { "labels": { "room": "cold" }, "stream": "temp" },
    "condition": { "op": "gt", "value": -10 },
    "for": "5m",
    "severity": "major",
    "notify": { "webhook": "https://hooks.example.com/alarms", "emails": ["ops@example.com"] }
  }
}
```

To leave out some of the matching devices, add `except` with the labels they have, such as
`"except": { "storage": "freezer" }`; a device is left out when it has all of them. When a rule stops
covering a device, its open alarm clears.

A rule with labels looks after devices. With `"assets": true` it looks after assets instead, such as the stretches of a road.

Point a rule at a flow's output stream to alarm on aggregates, such as an hourly average.

When an alarm needs more than one person's look, **Open incident** beside it starts an [incident](#incidents).

## Signal performance

The Signals page shows whether traffic signals are timed well: which phases leave vehicles waiting, which have time to
spare, and whether vehicles come on green. It works from a log of every change of the lights and detectors, in one
of these ways:

- **`smedge` records it.** Add `events: true` to a `kind: signal` device. The edge node then asks the controller for its
  state five times a second (`eventsEvery: 200ms`, from 100 ms to 1 s) and notes what changed. While the server can't be
  reached the log waits on disk.
- **You add a log file**, if the controller or central system keeps a high-resolution log: a CSV with a time, an event
  code and a parameter on each line. A column before the time, such as a signal's number,
  is skipped.
- **A program sends it**, the same CSV with the device's token:

```sh
curl --data-binary @log.csv -H "Authorization: Device <device-token>" \
  "http://localhost:8080/api/v1/device/signal-events?timezone=America/Halifax"
# 2026-06-01 07:00:00.1,1,2      phase 2 turns green
# 2026-06-01 07:00:31.4,5,2      its green is forced off
```

The codes are those of the [Indiana hi-resolution data logger enumerations](https://docs.lib.purdue.edu/jtrpdata/4),
which many controllers use. Times without a zone are in `timezone`, or UTC. What is there already is skipped, so a log may be
sent twice. Events count toward a workspace's daily points.

A signal's page has, for up to a day at a time:

- a table of the phases, with what stands out in words above it;
- why each green ended: it gapped out, reached its maximum, or was forced off by the plan;
- how long each green was, against the split in the timing plan (read by `smedge`);
- when vehicles come within each cycle (the coordination diagram), and on green, yellow or red by the quarter of an hour;
- greens that left vehicles waiting (split failures): the stop line detector was busy for 80% or more of the green and
  of the first 5 seconds of red.

The last two need to know where the detectors are. Fill that in under Detectors, which starts from what the
controller says. It is the server attribute `signal_detectors`:

```json
{"detectors": [{"detector": 10, "phase": 2, "use": "arrivals", "seconds": 7.2},
               {"detector": 2, "phase": 2, "use": "stop_line"}]}
```

`seconds` is how long a vehicle takes from the detector to the stop line without slowing down.

A few minutes after each hour its results are kept as streams with the time the hour began, for dashboards, alarms, automations and
reports: `phase2.at_limit` (% of greens that maxed out or were forced off), `phase2.split_failures`, `phase2.arrivals`,
`phase2.arrivals_on_green` (%), `phase2.arrival_delay` and `phase2.walk_wait` (seconds). A later log or another setup of
the last day changes them. The log itself is kept for `SIGNALSMESH_SIGNAL_LOG_DAYS`.

What it can't do: NTCIP 1202 has no high-resolution log, so what `smedge` records is only as exact as its asking
interval, by the edge node's clock, and it misses a vehicle that is on a detector for less than that. Controllers with version 1 don't say
why a green ended. The wait for green leaves out time spent in a queue. Makers' own binary logs, fetching logs from controllers,
speeds, turning counts, travel times and corridor views are not there yet. It was tested with `smsignal`, not with
a controller on the street.

## Calculations

A calculation works out new values the moment data arrives, for one device (`resourceId`) or every
device or asset with matching labels. Its results are ordinary streams or attributes, so other
calculations, flows, alarms and dashboards can use them.

```yaml
# expression: values from a formula
kind: expression
source: {labels: {kind: freezer}}
inputs:
  limit: {attribute: max_temp, from: {label: site}, default: -12}   # kept on the site's asset
  recent: {stream: temperature, window: 10m}                        # a list of recent values
when: door == 0
outputs:
  - {stream: margin, expr: limit - temperature}
  - {stream: swing, expr: "round(max(recent) - min(recent), 1)"}
```

- **Names** in an expression are the source's streams unless `inputs` says otherwise. An input is a
  stream or an attribute (`scope` server, shared or client), of the source or of another device or
  asset (`from`), with an optional `default` and `maxAge`.
- **`to`** writes the results elsewhere: `{label: site}` means the assets whose `site` label equals
  the source's (add `kind: device` for devices), and `{resourceId: ...}` means one.
- **`kind: rollup`** combines the latest values of many devices into one: `outputs` take an `fn`
  (`avg`, `min`, `max`, `sum`, `count`, `distinct`, `median`, `stddev`), `when` leaves devices out,
  `to` is required, and results come at most `every` 10 seconds.
- **`kind: geofence`** compares a position with `zones` (circles and polygons, given in the
  calculation or read from an attribute, so each site can hold its own) and writes `<zone>.inside`
  (1 or 0) and `<zone>.event` (`entered` or `left`).
- **`kind: levels`** turns a value into a level of warning, such as none, advisory and warning.
- **`kind: quality`** marks readings that cannot be right or look doubtful, see [Quality checks](#quality-checks).

```yaml
# levels: advisory, then warning, without switching back and forth near a limit
kind: levels
source: {labels: {kind: road-weather}}
levels:
  value: wind_gust          # a stream or an expression
  stream: wind_level        # gets 0, 1 or 2, and wind_level.name none, advisory or warning
  clearAfter: 15m           # a level ends only after this long on the far side of clear
  steps:                    # least severe first
    - {name: advisory, at: 15, clear: 13}
    - {name: warning, at: 25, clear: 21}
```

A level starts when the value reaches `at`, or has done so for `raiseAfter`, and ends when the value has been
under `clear` for `clearAfter`. With `below: true` low values are the severe ones, as for visibility. Levels
move only when readings arrive, so a station that goes quiet keeps its last level: give what reads the level a
`maxAge`, and a map `staleAfter`. A reading older than the last one is left out, and levels have no backfill.

Expressions have `+ - * / %`, comparisons, `and or not`, `a ? b : c`, and functions for numbers
(`round`, `abs`, `sqrt`, `ln`, `clamp`, `distance`, ...), lists (`avg`, `median`, `stddev`, `first`,
`last`, `increase`, `slope`, ...), text (`lower`, `contains`, `len`, ...) and local time
(`hour(ts, 'America/Halifax')`), and [air, water and sea](#air-water-and-sea). They cannot loop or reach anything outside their inputs. A missing
input gives no result instead of a wrong one.

Late data is worked out with the values of its own time. **Backfill** does the same for stored
history. A value that did not change starts nothing, and a chain of calculations that comes back to
one it already passed stops there. **Try** shows the result for a device before anything is saved.

### Air, water and sea

Functions for formulas that follow a published method. They give no result where the method does not apply. The packs Air quality,
Water quality and Met-ocean use them, see the [guide](docs/air-water-sea.md).

| Function | Gives |
| --- | --- |
| `aqhi(o3, no2, pm25)` | Air Quality Health Index of Canada, a whole number from 1; 11 and more is "10+". Takes 3-hour averages in ppb, ppb and µg/m³, or the hourly values of the last 3 hours (`window: 3h`), of which 2 must be there |
| `aqhiSmoke(pm25)` | The same index from the last hour of fine particles alone, which British Columbia uses beside the other and reports the higher |
| `nowcast(pm)` | The EPA's NowCast of particles from hourly values (`window: 12h`); 2 of the last 3 hours must be there |
| `aqi('pm25', value)` | US Air Quality Index of one pollutant, with the limits of May 2024: `pm25`, `pm10` (24 hours or NowCast, µg/m³), `o3` (8 hours), `o3_1h`, `no2`, `so2` (1 hour), `so2_24h` (all ppb) and `co` (8 hours, ppm). `o3` stops at 301 and `so2` at 200, where `o3_1h` and `so2_24h` take over |
| `oxygenSaturation(temp, salinity, pressure)` | Oxygen in mg/L that water holds in balance with the air (Benson and Krause, as the USGS uses it); salinity 0 and 1013.25 hPa if left out. Use the pressure at the place, not the one reduced to sea level |
| `salinity(conductivity, temp, pressure)` | Practical salinity (PSS-78) from mS/cm and °C, with depth in dbar if not at the surface. For conductivity given at 25 °C, use 25 |
| `freeAmmonia(total, ph, temp)` | The part of the total ammonia of fresh water that is not ionized, in the unit of the total |
| `waterQuality(values, lowest, highest, ...)` | CCME Water Quality Index, 0 to 100, from lists of values with their limits, `null` for none. It needs 4 parameters with 4 values each |
| `seaState(height)` | WMO sea state, 0 to 9, from the significant wave height in m |
| `waveSteepness(height, period)` | Height of the waves over their length in deep water |
| `icing(wind, air, water, freezes)` | Overland's index for ice from spray on vessels: above 0 light, from 22.4 moderate, 53.3 heavy, 83 extreme. Water freezes at -1.7 °C if left out |
| `dewPoint(air, humidity)` | Dew point in °C from °C and % |
| `wetBulb(air, humidity, pressure)` | Wet bulb temperature in °C, as in FAO-56; 1013 hPa if left out |
| `thi(air, humidity)` | Temperature humidity index for the heat stress of cattle and pigs, from °C and %: above 68 mild for dairy cattle |
| `vpd(air, humidity)` | Vapour pressure deficit in kPa |
| `degreeDays(low, high, base, cap)` | Growing degree days of a day, from its lowest and highest temperature. With a cap, both are first brought within base and cap, as is usual for corn |
| `cornHeatUnits(low, high)` | Corn heat units of a day, as in Ontario |

`sameTime(list, ts, 1)` keeps the values of a window that were measured on earlier days within an hour (or as many as you say, up to 12) of the same
time of day, so `max(sameTime(days, ts))` is the most that is usual at this hour.

A `window` reaches back 366 days at most and has the newest 1,000 values, so give long ones a stream with one value an hour or a day.

### Quality checks

`kind: quality` looks at each reading before anything else uses it and marks it good, suspect or bad. The
[guide](docs/data-quality.md) shows it with pictures; the Road weather pack brings limits for road weather stations.

```yaml
kind: quality
source: {labels: {kind: road-weather}}
quality:
  streams:                                # one * stands for any letters and digits
    temperature:
      min: -60                            # outside min and max: bad
      max: 57
      usual: [{months: [12, 1, 2], max: 20}]              # outside: suspect, as for all below
      jump: [{by: 5, in: 5m}, {by: 20, in: 1h}]           # the most it can change in a time
      stuck: {for: 6h, by: 0.1}                           # must change by this much within this time
      near: 10                                            # at most this far from the neighbours' middle value
    wind_direction: {min: 0, max: 360, stuck: {for: 6h, by: 10, while: {stream: wind_speed, above: 0.5}}}
    pavement*.surface_temperature: {min: -60, max: 80, stuck: {for: 6h, by: 0.1, except: {min: -0.5, max: 0.5}}}
  agree:                                  # must be true between readings of one device
    - {name: Dew point is above the air temperature, ok: dewpoint <= temperature + 0.5}
    - {name: The station says this road sensor fails, ok: state == 'ok', inputs: {state: "pavement*.sensor"}, marks: ["pavement*.surface_temperature"], mark: bad}
  near: {km: 30, height: 200, atLeast: 2, within: 90m}    # which devices are neighbours
  derived: {road_surface_min: ["pavement*.surface_temperature"]}   # worked out by the device from these
```

- **Bad** readings are stored and shown, but alarms, calculations, flows, reports and road forecasts leave them out. They neither
  raise nor clear an alarm. **Suspect** ones count; alarms and results that rest on them are marked too.
- A device is checked by one calculation: the one for that device alone, else the one with the most labels that fit.
- Each report with checked readings adds the streams `quality.bad`, `quality.suspect` (how many now) and `quality.good_percent`,
  for alarms, flows and dashboards. What the device worked out itself (`derived`) does not count in them.
- A device's own limits are its server attribute `quality_limits`, such as `{"temperature": {"min": -40, "stuck": null}}`. What it
  names replaces that part of the limits, `null` takes it away, and `{"off": true}` leaves a stream unchecked.
- Changed checks, limits and decisions count at once on the server that took them, and within 10 seconds on others. Positions and
  readings of neighbours are up to 30 seconds old.
- Late readings are checked against what was known at their arrival, not again when others follow. There is no backfill; **Try**
  shows what the checks make of the last 7 days, without the neighbours.
- Checking costs time: on 4 cores with the database on the same machine, a server that took 20,000 messages a second (3 values each)
  without checks kept up with 8,000 when every device was checked.

## Automations

For signs, beacons and cameras at one site that act together at several levels, a [warning of a system](#warnings-of-a-system) needs less work.

An automation does something when a condition starts to hold (`mode: change`, the default), for every
new value (`mode: every`), or when an alarm is raised or cleared (`on: alarm`):

```yaml
source: {labels: {kind: freezer}}
when: margin < 0
cooldown: 10m
steps:
  - {type: ai, name: answer, prompt: "{{device.name}} is at {{temperature}} °C, door {{door}}. Likely cause?",
     fields: [{name: cause}, {name: urgent, type: bool}]}
  - type: if
    when: answer.urgent
    then:
      - {type: command, command: set_speed, params: {speed: "{{min(100, abs(margin) * 10)}}"},
         to: {label: site, labels: {role: fan}}}
  - {type: wait, for: 15m}          # later steps see the newest values
  - type: if
    when: margin < 0
    then:
      - {type: email, emails: [ops@example.com], subject: "{{device.name}} is still warm: {{answer.cause}}"}
```

Steps are `set`, `if`, `ai`, `wait`, `write`, `command`, `webhook` and `email`. Texts and JSON bodies
can hold `{{ expression }}`; a value that is only `{{ ... }}` keeps its type.

- A failed step is tried again after 10 s, 30 s, 2 min and 10 min, and the run goes on from that step,
  also after a restart. Webhooks carry an `Idempotency-Key` that stays the same for every attempt.
- `maxPerHour` stops a faulty sensor from sending thousands of messages: 1000 runs an hour by default,
  60 when there is an `ai` step. Data more than an hour old starts nothing.
- The run log (`/api/v1/automations/{id}/runs`) shows what each step did and is kept for 7 days.
- The `ai` step asks Claude with the same key as the [assistant](#assistant) and sends only its filled-in
  prompt. The default model is `claude-opus-5-6`, which Anthropic offers only to organizations with 30-day
  data retention; under zero data retention set `model` on the step or `SIGNALSMESH_AI_MODEL`. When the
  model declines a request, Anthropic may answer it with a fallback model.
- `${secret:NAME}` works in a webhook's address and headers, for workspace admins. It is not expanded
  in bodies.

**Asking a person first.** With `approval` a `command` step only proposes: nothing is sent until someone
approves it on the **Approvals** page or on a dashboard's approvals tile.

```yaml
- type: command
  command: write
  params: {stream: message, value: {text: "ICE ON ROAD\nREDUCE SPEED", minutes: 60, priority: 90}}
  to: {label: corridor, kind: device, labels: {kind: message-sign}}
  approval: {within: 15m, note: "{{device.name}} sees ice."}
```

- The page shows the reason, the readings and, for message signs, a preview on each sign and what it shows now.
  Whoever may send commands to every device it goes to can approve it, change it first or turn it down. The command
  is sent in that person's name, exactly as they saw it, and both the proposal and what was sent are kept.
- It goes away by itself when the condition ends, or when the automation is changed, paused or deleted. If nobody
  answers `within` that time (1m to 24h, default 15m) nothing is sent; while the condition still holds it is asked
  anew with the values of then, for up to 24 hours.
- Later steps run only after a yes. After a no the `cooldown` counts as usual. Otherwise it is asked again as soon as
  the condition ends and comes back.
- **The condition is only checked when the source sends something.** An automation with approval should set `maxAge`
  on its inputs, so that old readings do not ask for anything.

**Without asking, and overriding it.** An automation with `approval` asks until someone lets it go ahead, for each
device or asset it runs on, on the Approvals page under "Ask first or automatic". That takes an editor who may send commands
to every device it goes to. The choice stays when the automation is changed or its pack is installed again, and is not part of
exported YAML.

- **Live** lists what was sent, by itself or after approval, and is still in effect, with what each sign reports. An operator can
  **take it down**, or **replace** it with a message of their own, which has priority 128 or more.
- Either one **keeps automatic commands off** those devices for a while: 1 hour unless you choose otherwise, or as long as
  your own message lasts. What you took down does not come back in that time, whatever the readings say. If another automation
  wants to send something there, such as a warning after an advisory, it asks first, even if it may otherwise go ahead. Devices that are not held
  get theirs as usual. When the time is up, or you end it, what is still needed goes up again with the next reading.
- The **Sign** tab can do the same for one sign: when you clear it, or with "Keep automatic messages off".
- Commands of automations without `approval` skip a device that is held. The edge node's own rules (queue, stopped vehicle,
  wrong way) know nothing of this; pause them on their own device.
- **History** keeps what was sent, by whom or automatically, the readings behind it, and who ended it, when and why. The audit log
  has every change of these settings.

With `end`, what a command did is taken back when it is no longer needed:

```yaml
  approval: {within: 15m}
  end: {when: surface_level == 0}                             # a sign message or a flashing beacon needs no more
  # end: {when: queue == 0, params: {stream: pattern, value: null}}   # anything else says how
```

`when` is looked at with every new value of the source that it uses. A sign goes blank only if it still shows that message, and a
beacon goes dark only if it flashes for no other `reason`. The former needs a `smedge` of the same version; with an older one it stays until its minutes are up. If the source goes quiet,
nothing is taken down early either. Without `when`, `params` only lets an operator take it back.

Kafka, SQS and other brokers are reached through a webhook. Calculations and automations read devices of
their own workspace and its children; use a flow for devices shared by others. A change on another device
or asset read with `from` is used the next time the source itself changes.

## Working with equipment

**Tags.** Whoever may send a device commands can hang a tag on it. *Do not operate* stops every command and shared attribute,
whoever or whatever sends it: people, automations, incidents and firmware updates. What the device has not answered yet is
cancelled. *Caution* shows its note and asks before anything is sent from a dashboard. The person who hung a tag takes it off,
or an admin of the workspace that owns the device. Taking it off sends nothing: an automation that skipped the device does
not catch up, and what it shows is not changed until something new is sent.

**Interlocks** belong to a command of a device type, and say when it may be sent:

```yaml
commands:
  - name: run
    interlocks:
      - allow: level > 20 && door == 0      # the device's own readings
        when: params.value == true           # only for starting it; optional
        message: The tank is too low to pump
        maxAge: 2m                           # older readings do not count; 5m unless given
```

`inputs` gives a short name to a stream that cannot be written in an expression, or to an attribute: `{"mode": "attr:mode"}`.
A reading that is missing or old counts as no. The command also waits no longer than `maxAge` to be collected, because
what was true then may not be later. To look at other equipment, have a calculation write what matters to this device.

Both are checked on the server and help against mistakes from here. They do **not** replace a lock on the equipment, an
emergency stop or the protection in a controller: somebody can still operate it on site, a command that is already being
carried out goes on, and rules in an edge node work without the server.

**Operator log.** Alarms raised, acknowledged and cleared, commands with who sent them, why and how they went, tags and
shelving, and what people write themselves, for a workspace and what is inside it. A handover note stays on top for the
next shift until there is a newer one, for a week at most. It can be searched and downloaded, and looks back up to 31 days at a time.
Firmware updates are on their own page.

### Calibrations

`POST /api/v1/devices/{id}/calibrations` writes down the calibration of the instrument behind a stream:

```json
{"stream": "level", "doneOn": "2026-05-01", "dueOn": "2027-05-01", "result": "adjusted", "foundError": 1.4, "leftError": 0.1,
 "doneBy": "Harbour Instruments", "certificate": "HI-2041", "note": "Zero had drifted."}
```

`result` is `passed`, `adjusted` or `failed`; all but `stream`, `doneOn` and `result` may be left out. The newest of a stream says how it stands: `failed`, `overdue`, `soon` (30 days or less),
`ok`, or `none` without a next day. `GET` on the same address lists all of a device, `GET /api/v1/workspaces/{id}/calibrations` the newest of each stream (`.csv` too), both only
for members of the owner's workspace. Editors write and delete; the operator log keeps a line about both.

## Incidents

An incident is one record of something that happened, such as a crash: what and where, what was sent to signs, signals
and cameras for it, who was called, and when. Open one on the **Incidents** page or from an alarm, which fills in what
the alarm knows. An alarm has at most one open incident. Viewers can read incidents; opening and working on them takes an editor.

- **The log** holds every step with its time and person, and your notes. Nothing in it can be changed or removed.
- **Times** are when it was first known and confirmed, when responders arrived, when all lanes were open and when the scene was
  cleared. Fill them in as they happen or afterwards; corrections are in the log too.
- **Tasks and calls** come from the plan, or you add them. Tick one off with what came of it.

**Response plans** say what usually has to be done. Choosing one shows every command it would send, with a preview of
each sign and what it shows now. Change the text or leave devices out, then send. Nothing goes out before that.

```yaml
responsePlans:
- name: Crash
  spec:
    kinds: [crash, fire, spill]     # suggested for these; `from: major` suggests it only from that severity
    actions:
    - title: Warn drivers
      command: write
      to: {label: corridor, kind: device, labels: {kind: message-sign}}
      params: {stream: message, value: {text: "CRASH AHEAD\n{{upper(incident.lanes)}}", minutes: 60}}
    - title: Turn the camera
      command: ptz
      to: {label: corridor, kind: device, labels: {kind: camera}}
      params: {preset: "{{attributes.incident_preset}}"}
    tasks: [Ask the police whether anyone is hurt]
    contacts:
    - {name: Police dispatch, role: Highway patrol, phone: "555 0100"}
```

- `to` finds devices with the same value of `label` as the incident, which takes its labels from its device. Texts can use
  `incident.*`, `labels.*`, `device.*` and `attributes.*`; the last two are of the device that the command goes to. If a value is
  missing, that device is shown with the reason and gets nothing.
- A plan reaches devices of the incident's workspace and those inside it, and devices shared with it. You also
  need permission to command each one. If one of them may not be sent to, nothing is.
- **What was sent stays while the incident is open.** Sign messages and timing patterns are sent again before their minutes
  run out, for up to 12 hours after someone last worked on the incident. After that they end by themselves.
- **Automations ask first** on devices in use for an incident. Edge node rules (queue, stopped vehicle, wrong way) go on as always.
- **Closing takes everything back**: signs that still show the message go blank and signals return to their schedule. Cameras stay
  where they are. One device can also be taken back earlier. If another incident takes a sign over, both logs say so.
  A message or pattern of an automation that the incident replaced goes up again, or is asked about again, with the next
  reading, if it is still needed.

Contacts are shown for people to call; SignalsMesh does not call, text or email them. Plans have been tried with
simulated signs, signals and cameras only.

### Sharing an incident

An incident can be shared with other workspaces from its page, each with limits of its own, and the share can be ended at any
time. An admin may share with any workspace, an editor with the partners that an admin picked under **Sharing**.

- **They see** what happened, where, severity, lanes, times, changes of these, and notes that were marked for them. With
  `response` they also see what was sent to devices. They follow it live, in their list of incidents and on their map.
- **They never see** tasks, calls, plans, the alarm, labels, other notes, or names of people. The names of devices are part of `response`.
- **They cannot change anything.** With `notes` their editors can write in the log; the owner sees who wrote it, other partners
  only from which workspace. They cannot pass it on.
- A share ends when an editor of the owner ends it or at `expiresAt`. A closed incident stays shared until then. The log
  says when it was shared and with whom.

## Work zones

A work zone is a stretch of road where people work: a line on the map in the direction of travel, planned times, lanes from the
left edge of the road, and the signs, arrow boards and cameras that belong to it. Plan them on the **Work zones** page. They are on the
**Overview** map from a week before they start.

- **What happened counts before the plan.** A zone starts and ends as planned, until someone says that work began. From then on it
  goes on until someone says it ended, and is *running late* after its planned end.
- Its devices only belong to it: a work zone sends nothing to signs by itself.
- **Share** them like devices, by labels, under **Sharing**. The others see everything but devices and labels.
- **Feeds of others.** Admins can add [WZDx](https://github.com/usdot-jpo-ode/wzdx) feeds of version 4, the format in which road
  agencies in the United States publish work zones. They are read every five minutes, also for the workspaces inside. If a feed
  breaks, the last reading stays on the map for 24 hours, and the page says what is wrong. A feed may hold up to 40 MB, and up to 5,000 work
  zones in the area you name. A key belongs in a [secret](#secrets): `https://example.com/wzdx?key=${secret:WZDX_KEY}`.
- **A feed for others.** An admin can publish the work zones that are marked for it, those of the workspaces inside too, as WZDx 4.2 at
  an address that needs no sign-in. A zone that runs late stays in it with an unverified end one to two hours ahead. Devices and labels
  are never in it.

Not covered: work that repeats every night (plan each night, or one zone for the whole time), WZDx's own feeds of devices and
restrictions, and WZDx before version 4.

## Layout

```
cmd/signalsmesh        server entry point
cmd/smctl              command-line tool (sync, ThingsBoard import, CSV import, packs, secrets)
cmd/smload             load test tool
cmd/smbeacon           simulated flashing beacon that takes HTTP requests, with a web page to watch and break it
cmd/smedge             edge node: PLC, Modbus TCP, DNP3, OPC UA, BACnet and NTCIP polling, cameras, disk buffer, local ingest
internal/auth        passwords (Argon2id), TOTP two-factor codes, secret sealing (AES-GCM)
internal/convert     declarative converters for integrations (TTN, ChirpStack, generic JSON)
internal/secrets     workspace secrets and ${secret:NAME} expansion
internal/packs       starter packs (embedded YAML bundles)
internal/engine      flow runner, aggregation functions, calculations, automations, alarm rules and notifications
internal/expr        the expression language of calculations and automations
internal/ai          the AI step of automations (Claude Messages API)
internal/quality     checks of readings: possible, stuck, jumping, at odds with others
internal/access      grant evaluation: who may do what, on which stream, from when
internal/ingest      device payload parsing shared by HTTP and MQTT
internal/tlscert     certificates from files, read again when renewed
internal/mqtt        embedded MQTT broker for device ingest and commands
internal/edge        edge node agent (buffer, pollers, forwarding)
internal/images      camera picture checks and previews
internal/modbus      Modbus TCP client and in-memory server
internal/plc         PLC clients: Siemens S7, EtherNet/IP tags (Rockwell, Omron), MELSEC and FINS
internal/dnp3        DNP3 master over TCP (events, present values, select and operate, clock) and test outstation
internal/bacnet      BACnet/IP client (Who-Is, ReadProperty(Multiple), WriteProperty, segmentation) and test device
internal/ntcip       NTCIP client for signs, detectors, counters, ramp meters, weather stations, lighting and roadside units, and test device
internal/vehicle     trips of vehicles, and their passes over roads
internal/farm        crops and their limits, frost outlook, wet bulb, degree days
internal/twin        how devices and assets hang together: what a failure affects, which alarm explains others, suggestions
internal/tracker     GPS trackers that connect themselves (Teltonika Codec 8 and 8 Extended)
internal/signalperf  event logs of traffic signals and the measures worked out from them
internal/onvif       ONVIF client: finding cameras, their pictures and streams, pan, tilt and zoom
internal/video       live video on its way from edge nodes to viewers
internal/beaconsim   the beacon that smbeacon simulates, independent of internal/edge
internal/lorawan     LoRaWAN 1.0.x network server, payload formats, and a simulated gateway and device
internal/lns         connects the LoRaWAN server to devices, keys, streams and downlink commands
internal/api         REST handlers and web app serving
internal/store       PostgreSQL access and embedded SQL migrations
internal/model       core domain types
web/                 Vue 3 + TypeScript app (Vite)
web/help-plugin.ts   makes the help inside the app from docs/ and this page
docs/                guides with pictures, and the design
docs/brand/          Logo and icon sources (SVG)
deploy/              Dockerfile, Docker Compose and Helm chart
```

## Tests

```sh
make test
# with a disposable database for integration tests:
SIGNALSMESH_TEST_DATABASE_URL=postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable make test
```

## Load testing

`smload` finds the message rate a server can keep up with. It fills the database with made-up devices and
readings, so run it only against an install you can throw away.

```sh
go build -o bin/smload ./cmd/smload
bin/smload setup --server http://localhost:8080 --token smu_... --workspaces 20 --devices 2000 -o load.json
bin/smload run -f load.json --mqtt localhost:1883 --rates 250,500,1000,2000,4000
```

`smload engine` measures the other work: how often flows run, how long an alarm takes to come up after its
reading, and how many changes a second the calculations get through. Name every server's MQTT address to
load them all. More than 100 flows or rules need as many groups of devices (`setup --groups 400`).

```sh
bin/smload engine -f load.json --token smu_... --mqtt server1:1883,server2:1883 --flows 400 --rules 400
```

Every device keeps its own MQTT connection open and publishes with QoS 1. The server answers once a reading
is stored, so the times shown are times to a durable write. Run it on another computer than the server where
you can: on the same one, the two compete for the processor. Try one workspace as well as many, because all
of a workspace's writes update the same daily count of readings.

## License

Apache License 2.0. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md).
