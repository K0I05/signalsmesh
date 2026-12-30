# SignalsMesh design

The living design proposal is kept as a shared document:
https://claude.ai/artifact/1MDA1hEs3xgAZbJyuW2C9s

Summary of decisions so far (2026-12-20):

- **Scope:** feature parity with ThingsBoard Cloud / Professional Edition, each area improved, all in
  the open-source core.
- **Core model:** one owner workspace per resource; revocable grants (target resource or smart-group
  selector, grantee, permissions, stream scope, data window, expiry, re-share flag) checked at query
  time, so data is never copied between workspaces. Nested workspaces: a parent sees its children.
- **Aggregation:** a built-in flow step (time windows, counters and rates, time-weighted, wind vectors, across a
  group, group-by label, hierarchy rollups, state duration), results written as new streams.
- **Stack:** Go backend, Vue 3 + TypeScript frontend, PostgreSQL + TimescaleDB, in-process bus on one
  node and NATS JetStream on a cluster, embedded MQTT broker.
- **License:** Apache 2.0 with DCO sign-off.

## Roadmap

0. Foundations: repo, CI, schema, workspaces, auth, audit log. *(done)*
1. MVP *(done: auth, devices, labels, smart groups, grants and re-sharing, HTTP/MQTT ingest,
   grant-aware queries, device types, flows with aggregation, alarms with webhook/email, dashboards with device pickers, YAML templates, CLI)*: MQTT/HTTP ingest, device types, labels, smart groups, streams, grants, alarms, flows with
   aggregation, core widgets, dashboard templates, CLI.
2. Migration and scale *(done: ThingsBoard importer over its public REST API, several servers on one
   database (they share the work since step 11), Helm chart, bulk actions and CSV import,
   batch ingest, Git sync through smctl)*. NATS is deferred until live push to browsers needs a message
   bus between servers; nothing crosses servers today except through the database.
3. Enterprise without a paywall *(done: email and password with Argon2id and lockout, TOTP two-factor
   with recovery codes, OIDC single sign-on with PKCE, auto-provisioning and group-to-role mapping,
   sessions, self-registration, quotas and daily metering per top-level workspace, AES-GCM workspace
   secrets with `${secret:NAME}`, inbound integrations with declarative converters and TTN/ChirpStack
   presets, scheduled email reports run by the engine, white-label branding per host, three
   starter packs)*. (PDF reports and integration downlinks came in 6c.)
   The web app is dark by default; each person can pick light or match-device under Your account, kept in
   that browser. Colours are `light-dark()` pairs at the top of `web/src/style.css`: use those names, never
   a fixed colour, in new pages.
4. Field: edge node, OTA rollouts, gateway (Modbus, OPC UA, BACnet), LoRaWAN, SCADA editor,
   analytics, AI assistant, mobile app. *(4a done: device commands over MQTT and HTTP polling with
   expiry, redelivery and results; firmware images; staged rollouts in waves that pause on a failure
   threshold and resume by accepting the failed wave.)* Commands live in Postgres and the MQTT broker
   polls for them every two seconds, so any server can queue a command for a device connected to
   another; a bus can replace the poll later without changing the API. *(4b done: `smedge` edge node
   with a Modbus TCP client written from the public spec, a per-device disk buffer of segment files
   with an acknowledged position, local ingest, and Modbus writes by command. OPC UA and BACnet are
   next for the gateway; LoRaWAN is covered by the TTN/ChirpStack integrations.)* *(4c done: anomaly detection in flows with
   robust or classic scoring and daily/weekly seasonality; SVG diagram tiles with live bindings and
   click-to-command, sanitized in the browser; installable web app with a per-brand manifest and a
   phone layout. A native app is not planned while the installable one covers alarms and dashboards.)* *(4d done:
   assistant on the Claude Messages API with a bring-your-own key per workspace; read-only tools that
   call this API as the asker, so permissions need no second implementation; no conversation storage.
   OPC UA and BACnet gateways remain on the roadmap.)*
5. Field protocols. *(5a done: `smedge` reads OPC UA servers through the MIT-licensed gopcua client
   (security none/sign/encrypt, anonymous or user name, writes converted to each node's own type) and
   BACnet/IP devices through a client written from ANSI/ASHRAE 135: ReadProperty, WriteProperty with
   priority, Who-Is discovery and devices behind BACnet routers. All sources share one interface, so
   the buffer, status and the generic `write` command work the same for each; `modbus_write` stays as
   an alias. No segmentation or ReadPropertyMultiple yet: one request per point, fine for the tens
   of points a controller usually exposes.)* *(5b done: a LoRaWAN 1.0.x Class A network server written from the
   LoRaWAN specification and regional parameters: Semtech UDP gateways (registered ones only), OTAA
   with DevNonce replay checks and ABP, 32-bit counters with optional reset tolerance for ABP,
   de-duplication across gateways with the best signal chosen for the answer, ACKs, LinkCheck and
   DeviceTime, queued downlinks from `downlink` commands with RX2 fallback, US915 and EU868. Keys are
   sealed in Postgres. Payload formats are declarative (Cayenne LPP, byte fields) rather than
   scripts. Left for later: Class B/C, LoRaWAN 1.1, ADR, Basic Station, de-duplication across
   replicas.)*
6. Closing the gaps. *(6a done: device and asset attributes in three scopes (server, shared, client)
   with shared ones pushed over MQTT from any server, using a change time on the device row that the
   brokers poll like commands; flows that read devices shared with their workspace, checked against
   live grants on every run, clamped to `dataFrom`, and limited to group results; bundle apply in one
   transaction through a transactional view of the store; email confirmation for self-registration,
   with links built only from `SIGNALSMESH_PUBLIC_URL`; the ThingsBoard importer copies server and
   shared attributes.)* *(6b done: live updates. Instead of NATS, each server batches change notices
   (data, attributes, commands, alarms) into Postgres NOTIFY every 500 ms and every server LISTENs,
   relaying them to browsers as Server-Sent Events filtered by the caller's permissions. Browsers
   reload what changed; payloads stay small and nothing new has to be run or secured.)* *(6c done:
   downlinks back through integrations (The Things Stack webhook push, ChirpStack v4 REST queue, or a
   generic webhook), dispatched from every server with row locks so each goes out once; PDF reports
   from a small built-in PDF writer (standard fonts, vector charts), so no rendering service is
   needed.)* *(6d done: LoRaWAN ADR (SNR history per device, 3 dB steps with a 10 dB margin, data
   rate first and then power, LinkADRReq blocks that keep US915 devices on their sub-band, state in a
   `mac_state` column), ADRACKReq answers, Class C (queued downlinks sent at once in RX2 through the
   gateway that heard the device last, by whichever server holds that gateway), de-duplication across
   servers by claiming each frame's hash in an unlogged table, and LoRa Basic Station (router-info and
   traffic WebSockets on the main HTTP port, router_config built from the region, frames rebuilt from
   the station's fields, dnmsg with the uplink's xtime and rctx, dntxed as the send confirmation).
   Class B and LoRaWAN 1.1 remain out of scope.)* *(6e done: BACnet ReadPropertyMultiple in batches of up to 40 properties
   with per-property errors, segmented answers reassembled with one SegmentACK per segment, batches
   halved when a device can't segment, and a remembered fallback to ReadProperty for devices without
   the service; OPC UA subscriptions in smedge (monitored items per point, absolute deadbands asked
   of the server and enforced locally, reconnect with backoff, watchdog on the connection state).)*
7. Visualization. *(7a done: calendar and fixed time ranges in a chosen zone, with the server cutting
   buckets at local midnight; line, area and bar charts with stacking, limit lines, a right-hand scale,
   drag to zoom and comparison with an earlier period; gauge, status, map and control tiles; attributes
   on any latest-value tile. Charts stay hand-drawn SVG; maps use Leaflet (BSD), loaded only by
   dashboards that show one.)* *(7b done: pages with click-through, pickers for label values
   and tables grouped by a label; public links to a dashboard, where the server derives one narrow
   grant per device from the tiles so the usual access checks apply, and only admins may change what is
   public; CSV from a tile; a drawing board with an original symbol library that writes plain SVG.)*
   Next: custom widgets.
8. Data processing *(done: calculations and automations as separate, flat definitions rather than one
   graph of rule nodes, since most rules are "work this out" or "when this, do that". Changes go into
   `data_queue` in the transaction that writes them, only while something is enabled and only when a
   value differs. The engine works through the queue in order for each device or asset. Each
   change carries the calculations and automations it passed through, which stops loops. Automation runs
   are rows claimed with `SKIP LOCKED` by any server; their state is saved after every step, so retries
   and waits survive restarts. Delivery is at least once: a crash between an action and its save can
   repeat that action. Expressions are a small language of our own, with no loops and no access outside
   its inputs, instead of embedded JavaScript. Labels say what they read; relations came later, see 14. Flows gained calendar
   windows in a time zone and results for the window in progress.)* Left out: direct Kafka, SQS or MQTT
   outputs (use a webhook), using a webhook's reply in later steps, and starting from changes on a device
   that is only read with `from`.
9. Visual flows *(done: the Flows page is a map derived from the definitions on every load, not a stored
   graph. A line means "reads this stream, and the two selectors can pick the same device", so it can show
   a link that no device uses yet. The builder previews an unsaved flow with the engine's own window
   code. Alarm rules, calculations and automations are made and edited on the same map. An alarm rule's
   preview replays stored readings against its condition, so a limit can be set by looking.)*
10. Interface *(done: one workspace switcher in a grouped menu, kept between visits, instead of a picker on
   every page. Lists of devices, dashboards and alarms cover the picked workspace and everything inside it;
   pages that configure something show one workspace at a time. Forms, details and questions open in one
   kind of dialog that ×, Escape and a click outside always close; a form for something new keeps what was typed.)*
11. Scale *(done, on one server: messages that arrive while the database is busy are saved together by the next of
   four transactions, with no added wait on a quiet server; quotas stay exact, and a group the database refuses
   is halved until only the bad message is left out. Flows and alarm rules read and write hundreds of devices
   per query and have no limit on the number of devices. IDs are compared as UUIDs so that lookups use their
   index. `smload` measures the result.)*
   *(Done, over several servers: every flow, alarm rule, share of the queue and regular job is a row in
   `engine_work` that a server claims with `SKIP LOCKED`. A claim gets a new number, its epoch, and each
   transaction that saves something for the work first checks that the epoch is still the current one. So a
   server that hung can't add to work that another took over, whatever the clocks say. Servers are rows in
   `engine_servers`; each also holds an advisory lock on its number, which Postgres drops when the process
   dies. An alarm, the queue entry for automations and what people are told are one transaction, and so
   are an automation's commands and its progress. A flow waits for the flows whose results it reads. While
   calculations are behind, a server runs one flow at a time.)* Not divided: a single flow or rule. Next, if one
   database is not enough: tenants on databases of their own.
12. Cameras *(done: still pictures from any device over HTTP, MQTT or `smedge`, which reads a camera's snapshot
   address with Basic or Digest sign-in and buffers on disk. Pictures live in Postgres, in a table apart from
   their details, so one backup covers everything and nothing new has to be run; the store is behind a few
   functions, so object storage can replace it for large fleets. Each picture writes its size to the stream
   `image`, which lets shares, flows, limits on it and "last seen" work without a second set of rules. Retention per
   camera with pictures kept by hand, a quota in megabytes, a camera tile, public links.)* *(ONVIF done: `smedge`
   finds cameras, reads their profiles, takes snapshots at an interval set in the app, streams live and moves them
   with presets. The camera is only reached from the edge node, which passes H.264 or H.265 on in quarter-second
   fragments (MP4) while someone watches, over the same HTTPS as everything else. That is a fraction of a second behind and
   needs no open ports, media server or TURN relay, unlike WebRTC. An event stream to the edge node makes commands
   immediate; polling stays as the fallback. `smcam` simulates a camera and shares no code with the client. For fixed and
   PTZ cameras this takes the place of NTCIP 1205 and 1208.)* Left out: recording, sound, object storage, pictures
   attached to alarms, live video on public links and between several servers.
13. Traffic management. *(13a done: `smedge` reads message signs (NTCIP 1203), vehicle detectors (1209) and
   road weather stations (1204) over SNMP 1, 2c and 3 with the BSD-licensed gosnmp, and puts messages on signs.
   Object numbers come from the MIBs that ITE publishes; the older objects are used where a device lacks the
   newer ones. A sign message is stored, checked by the sign, read back and only then shown, never over
   another owner's stored message, and ends by itself unless told otherwise, so that a lost link does not
   leave a stale warning up. The simulator is an SNMP agent with the sign's own message states.)*
   *(13b done: queue warnings, a fixed rule in the edge node that needs no server. Every warning ends by itself
   and is renewed only while fresh readings show the queue; missing readings neither raise nor clear one; its
   priority is below that of people's messages; it can be paused from the server and run watch-only.)*
   *(13c done: stopped vehicles and wrong-way drivers, from the outputs that detectors switch on themselves
   (NTCIP 1209), read every second. Rules share signs, the most urgent warning first.)*
   *(Test sign done: `smsign` simulates a sign of NTCIP 1203 version 1 or 2. Like the other simulators below it now
   lives in its own repository, K0I05/its-simulators, whose packages the tests here use. It shares no code with the client on
   purpose, so that a misreading of the standard in one shows up against the other. It found four faults:
   blanking a version 1 sign kept later, less important messages off it, a message row left half written blocked the
   next message, a version 2 sign under local control gave an error that did not say so, and text in version 2's
   rectangles was read as one word.)*
   *(Sign files done: `smedge` stores fonts and graphics on signs and reads the fault tables of version 2, from the
   Sign tab of a device, a `write` command or `smedge sign`.)*
   *(Message form done: the Sign tab writes messages, with a preview drawn from the sign's own fonts and graphics.
   `smedge` reports those as attributes; it sends only what changed, and keeps no backlog of them.)*
   *(Counters and ramp meters done: `smedge` reads data collection stations (NTCIP 1206) and ramp meters (1207), and
   version 1 detectors, which it took for empty before. A station's files are its own backlog, so the edge node only
   remembers what it has read; the counts go to the buffer with the time they are for, past the rules, which are
   about now. A ramp command is a loan: it is repeated while it lasts and lapses by itself without us, so a meter
   that would keep it for ever gets none, and what does not take effect is taken back. `smtraffic` simulates all
   three, and like `smsign` shares no code with the client.)*
   *(Traffic signals done: `smedge` reads signal controllers (NTCIP 1202) every second, and `smsignal` simulates
   one, with its rings, coordination, preemption and signal priority (1211). By default it only reads. Where
   writing is allowed it can choose a timing plan for a limited time and ask for priority, never set a phase,
   a preempt or a timing. The command is renewed within the controller's own backup time, so when the edge node
   stops the controller goes back to its schedule by itself. The same holds for the sections of a field master
   (NTCIP 1210), which `smsignal -master` simulates.)*
   *(Signal performance done: NTCIP 1202 has no high-resolution log, so `smedge` makes one by asking the state five
   times a second, over a connection of its own, and logs from elsewhere come in as CSV with the same event codes. The
   server keeps a row per signal and minute, so parts may come twice or late, and turns each hour into
   ordinary streams that alarms and dashboards can use.)*
   *(Road weather done: `smedge` reads road weather stations of NTCIP 1204 versions 1 to 4, by asking first how many
   sensors of each kind there are. `smess` simulates one, on the same terms as `smsign`. The versions name the state
   of a road differently, so `road_icy` and `road_ice_risk` sum it up for alarms. A sprayer runs only where the edge
   node's configuration says `writable`.)*
   *(Road forecast done: `internal/roadcast` follows the heat of the road through 16 layers, with equations published for
   RoadSurf 1.1 (CC BY 4.0) and code of our own; METRo is GPL, so nothing of it is used. The last three hours are run
   freely to find the heat the model misses, which then fades out. 30 runs with other weather give the range and the
   chance of ice. `internal/geomet` reads the HRDPS forecast of Environment Canada as small maps, shared by the
   stations in them, at most 60,000 requests a day for the install. Each forecast is scored against what came.)*
   *(Lighting and roadside units done: `smedge` reads street lighting (NTCIP 1213 versions 2 and 3) and roadside
   units (1218 versions 1 and 1A), and commands them where the edge node's configuration allows it. A light
   switched by hand goes back to its schedule at the next event unless told otherwise. Roadside units are managed,
   not spoken through: no V2X messages. `smlight` and `smrsu` simulate them.)*
   *(Operator approval and the corridor done: `approval` on an automation's command step stores the filled-in
   command and has the run wait. The answer sends it, in the person's name and in the same transaction, so nothing
   but what a person saw can go out. A proposal is withdrawn when its condition ends. Rules on the edge node stay
   without approval, since they must work when the link is down. The highway corridor pack ties the devices of a
   road together with a `corridor` label.)*
   *(Automatic sending with override done: someone may let an automation with `approval` go ahead for one source. The
   check and the sending share a transaction that locks the devices, so nothing goes out after an operator put one on
   hold. A hold has what was taken down stay down and everything else ask first, rather than silencing a worse
   warning. Taking a message down names the text it replaces, so it never blanks something newer.)*
   *(Edge setup in the app done: the server holds the settings of each device as `smedge`'s file would, checked by the same
   code, and the edge node asks for them, so nothing has to reach into its network. They run in an agent of their own beside
   the one for the file. The edge node keeps the last setup that worked and goes back to it when a new one fails; how it reaches
   the server is never part of the setup. Writing also needs a yes in the file, so an account in the app is not enough to
   move equipment that its owner did not open. A device signs in as `<token of the edge node>~<its ID>`.)*
   Next: exchange between centers (ngTMDD). Signal timing
   stays in the signal controllers.
14. Relations *(done: five kinds, contains, feeds, measures, controls and serves, between devices and assets, each with a start
   and an end, so that a later replay knows how things hung together then. Labels stay the way to pick devices; relations are for what
   follows from what. A question reads the part of the graph that it needs from the database level by level, each thing once, so loops
   end and the size of the install does not matter. What explains an alarm is worked out when somebody looks and never stored, and it
   changes neither what is raised nor who is told. Both ends need an editor, and an end that is not shared is there without a name.
   Suggestions wait for a person. The kinds are close to Brick's, to read and write its models later.)*
   Next: replay, building templates.
