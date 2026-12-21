# SignalsMesh

SignalsMesh is an open-source (Apache 2.0) IoT platform for collecting, processing, visualizing and
acting on device data, on-premise or in the cloud. It is built for operators who run hundreds to
tens of thousands of devices and dashboards across many organizations.

What makes it different:

- **Share without copying.** Every device, stream and dashboard has one owner workspace. Owners hand
  out revocable grants to other workspaces, teams or users, limited by stream, data window and expiry.
- **Manage by rule, not by click.** Labels, smart groups and templates let one change reach a whole fleet.
- **Aggregation built in.** Time windows, counters, group and hierarchy rollups are flow steps, not scripts.
- **Configuration as code.** Every resource has a YAML form for review, diff and Git sync.
- **Light to run.** One binary plus PostgreSQL (with TimescaleDB) for a site; the same code scales out.

> Status: **Phase 1 in progress.** Sign-in with API tokens, workspaces and members, devices with
> labels, smart groups, sharing grants, HTTP and MQTT ingest, and grant-aware data queries.
> See [docs/design.md](docs/design.md) for the full design and roadmap.

## Quick start

Requirements: Go 1.25+, Node 22+, Docker.

```sh
make db        # start TimescaleDB in Docker
make web       # build the Vue app (embedded into the binary)
make run       # build and start the server on http://localhost:8080
```

Or everything in containers:

```sh
make up
```

Web development with hot reload: run the server, then `cd web && npm run dev` (proxies `/api` to :8080).

## First sign-in

On an empty database the server creates an install admin (`SIGNALSMESH_ADMIN_EMAIL`) and prints a
one-time API token in its log. Paste it on the web sign-in page, or send it as
`Authorization: Bearer <token>`.

## Sending data

Each device gets an access token when it is created.

```sh
# HTTP
curl -X POST http://localhost:8080/api/v1/ingest \
  -H "Authorization: Device <device-token>" -d '{"temperature": 21.5, "door": true}'

# MQTT: username = device token, topic sm/v1/streams
mosquitto_pub -h localhost -u <device-token> -t sm/v1/streams -m '{"ts": 1798772645000, "values": {"kwh": 12.4}}'
```

A payload is either a flat object of stream values or `{"ts": ..., "values": {...}}`, where `ts` is
Unix milliseconds or RFC 3339.

## Configuration

| Variable | Default |
| --- | --- |
| `SIGNALSMESH_HTTP_ADDR` | `:8080` |
| `SIGNALSMESH_MQTT_ADDR` | `:1883` (`off` disables the broker) |
| `SIGNALSMESH_DATABASE_URL` | `postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable` |
| `SIGNALSMESH_ADMIN_EMAIL` | `admin@localhost` |
| `SIGNALSMESH_ENGINE_EVERY` | `10s` (how often flows and alarm rules run) |
| `SIGNALSMESH_SMTP_URL` | unset; `smtp://user:pass@host:587?from=alerts@example.com` sends alarm emails |

## API

All `/api/v1` routes except ingest need `Authorization: Bearer <api-token>`.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/healthz` | Server and database health |
| GET | `/api/v1/me` | Current user and memberships |
| POST | `/api/v1/me/tokens` | Issue another API token |
| POST | `/api/v1/users` | Create a user and their first token (install admins) |
| GET, POST | `/api/v1/workspaces` | List visible workspaces, create one |
| GET | `/api/v1/workspaces/lookup?slug=` | Find a workspace by its slug (to share with it) |
| GET | `/api/v1/workspaces/{id}` | Get one workspace |
| GET, POST | `/api/v1/workspaces/{id}/members` | List members, add or change a member's role |
| GET, POST | `/api/v1/workspaces/{id}/groups` | Smart groups (saved label selectors) |
| GET | `/api/v1/groups/{id}/devices` | Devices a smart group matches now |
| GET | `/api/v1/latest` | Latest values of many devices (`?label=`, `?device=`, `?stream=`), grant-filtered |
| GET, POST | `/api/v1/dashboards` | List owned and shared dashboards, create one |
| GET, PUT, DELETE | `/api/v1/dashboards/{id}` | Read, save (`ifUpdatedAt` refuses stale saves), delete |
| GET | `/api/v1/workspaces/{id}/grants` | Shares this workspace has given |
| GET | `/api/v1/workspaces/{id}/audit` | Audit log |
| GET | `/api/v1/workspaces/{id}/export` | Device types, flows, alarm rules and dashboards as YAML (`?format=json`) |
| POST | `/api/v1/workspaces/{id}/apply` | Create or update them from YAML or JSON by name (`?dryRun=true` previews) |
| GET, POST | `/api/v1/devices` | List owned and shared devices (`?label=site=hangar-7`), create a device |
| GET, PATCH, DELETE | `/api/v1/devices/{id}` | Read, rename or relabel, delete |
| POST | `/api/v1/devices/{id}/token` | Rotate the device access token |
| GET | `/api/v1/devices/{id}/latest` | Latest value of each stream you may read |
| GET | `/api/v1/devices/{id}/streams/{stream}` | History (`from`, `to`, `limit`; `bucket=5m&fn=avg` downsamples), clamped to your grant |
| GET, POST | `/api/v1/workspaces/{id}/device-types` | Device types (streams, units, strict mode), including inherited ones |
| GET, PUT, DELETE | `/api/v1/device-types/{id}` | Read, change, delete a device type |
| POST | `/api/v1/assets` | Create an asset (for example to hold group results) |
| GET, POST | `/api/v1/workspaces/{id}/flows` | Flows: windowed aggregation per device or across a group |
| GET, PUT, DELETE | `/api/v1/flows/{id}` | Read, change, pause (`enabled`), delete a flow |
| POST | `/api/v1/flows/{id}/backfill` | Recompute windows from `{"from": time}` |
| POST | `/api/v1/flows/{id}/run` | Compute due windows now |
| GET, POST | `/api/v1/workspaces/{id}/alarm-rules` | Alarm rules on raw or aggregated streams |
| GET, PUT, DELETE | `/api/v1/alarm-rules/{id}` | Read, change, delete an alarm rule |
| GET | `/api/v1/workspaces/{id}/alarms` | Alarms, newest first (`?open=true`) |
| POST | `/api/v1/alarms/{id}/ack` | Acknowledge an alarm |
| POST | `/api/v1/grants` | Share a device or a label selector; pass on a received share with `parentGrantId` |
| GET | `/api/v1/grants/received` | Shares you have received |
| POST | `/api/v1/grants/{id}/revoke` | End a share now |
| POST | `/api/v1/devices/bulk` | Label, retype or delete up to 5000 owned devices by labels or IDs (`dryRun`) |
| POST | `/api/v1/devices/import?workspace=` | Create devices from CSV (`name`, `type`, `label:<key>`); returns tokens once |
| POST | `/api/v1/ingest` | Device data (`Authorization: Device <device-token>`); one sample or a JSON array of up to 10000 |

Roles: `viewer` reads, `editor` manages devices and groups, `admin` shares and manages members,
`owner` can add owners. Roles on a workspace apply to all its child workspaces.

## Dashboards

A dashboard is a set of tiles on a 12-column grid: latest values, line charts, a table of every
device matching labels, open alarms, and notes. Instead of copying a dashboard per device, add a
device picker (a variable with labels): viewers choose the device, and the choice is kept in the URL
so links point at one device. Dashboards are shared with grants like devices (selector kind
`dashboard`); each tile still reads data through the viewer's own device grants, so sharing a
dashboard never reveals data that was not shared. Charts ask the server for about 200 buckets over the
chosen range, so a 30-day chart stays light.

## Templates as YAML

A workspace's device types, flows, alarm rules and dashboards can be exported as one YAML file and
applied to any workspace, which is how templates work: build a site once, then apply it to the next
fifty. Items are matched by name and created or updated; nothing is deleted. Devices and assets are
written as `@name`, so `deviceId: '@boiler'` points at the boiler of whichever workspace the file is
applied to. Every item is checked before anything is written, and a dry run shows the plan. Keep the
files in Git to review changes. The Workspaces page has Export YAML and Apply YAML buttons.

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
smctl import-thingsboard --url https://tb.example.com --workspace acme --history 720h
```

### Moving from ThingsBoard

`smctl import-thingsboard` reads a ThingsBoard server through its public REST API with a tenant
administrator login (`TB_USERNAME` and `TB_PASSWORD`, or `TB_TOKEN`) and copies, into one workspace:
devices (profile and label become the labels `tb.profile` and `tb.label`, each profile becomes a device
type), assets, short server-side attributes (as `attr.<key>` labels), and with `--history` telemetry
from that far back. Run it with `--dry-run` first. Devices that already exist are skipped, so it can be
re-run. Devices get new SignalsMesh tokens; point them at the new server (HTTP or MQTT) when ready.

### Configuration in Git

`smctl sync pull DIR` writes each workspace's templates to `DIR/<slug>.yaml`; `smctl sync push DIR`
checks every file first and then applies them. [docs/gitops/signalsmesh-sync.yml](docs/gitops/signalsmesh-sync.yml)
is a ready workflow for a config repository: pull requests show the plan, merges apply it.

## Running several servers

Any number of servers can share one database. Each runs its own HTTP API and MQTT broker, so put them
behind a load balancer. Migrations run once under a lock at start-up. Flows and alarm rules run on
exactly one server at a time, chosen with a Postgres advisory lock; if it stops, another takes over
within one engine interval. `/healthz` shows which server leads (`engineLeader`).

### Kubernetes

```sh
helm install signalsmesh deploy/helm/signalsmesh \
  --set database.url='postgres://user:pass@timescale:5432/signalsmesh' \
  --set replicaCount=3
```

The chart expects an existing PostgreSQL with TimescaleDB. MQTT gets its own LoadBalancer service.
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

Functions: `avg`, `min`, `max`, `sum`, `count`, `first`, `last`, `stddev`, `delta` (counter increase,
reset-safe), `rate`, `twa` (time-weighted average), `integral` (value × hours), `time_in_state`.
`across: "device"` (the default) writes each device's result back to that device. Windows divide a
day (`1m`, `15m`, `1h`) or are whole days. Windows inside the grace period are recomputed on every
run, so late samples count.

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

Point a rule at a flow's output stream to alarm on aggregates, such as an hourly average.

## Layout

```
cmd/signalsmesh        server entry point
cmd/smctl              command-line tool (sync, ThingsBoard import, CSV import)
internal/engine      flow runner, aggregation functions, alarm rules and notifications
internal/access      grant evaluation: who may do what, on which stream, from when
internal/ingest      device payload parsing shared by HTTP and MQTT
internal/mqtt        embedded MQTT broker for device ingest
internal/api         REST handlers and web app serving
internal/store       PostgreSQL access and embedded SQL migrations
internal/model       core domain types
web/                 Vue 3 + TypeScript app (Vite)
deploy/              Dockerfile, Docker Compose and Helm chart
```

## Tests

```sh
make test
# with a disposable database for integration tests:
SIGNALSMESH_TEST_DATABASE_URL=postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable make test
```

## License

Apache License 2.0. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md).
