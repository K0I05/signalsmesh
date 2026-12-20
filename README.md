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

## API

All `/api/v1` routes except ingest need `Authorization: Bearer <api-token>`.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/healthz` | Server and database health |
| GET | `/api/v1/me` | Current user and memberships |
| POST | `/api/v1/me/tokens` | Issue another API token |
| POST | `/api/v1/users` | Create a user and their first token (install admins) |
| GET, POST | `/api/v1/workspaces` | List visible workspaces, create one |
| GET | `/api/v1/workspaces/{id}` | Get one workspace |
| GET, POST | `/api/v1/workspaces/{id}/members` | List members, add or change a member's role |
| GET, POST | `/api/v1/workspaces/{id}/groups` | Smart groups (saved label selectors) |
| GET | `/api/v1/groups/{id}/devices` | Devices a smart group matches now |
| GET | `/api/v1/workspaces/{id}/grants` | Shares this workspace has given |
| GET | `/api/v1/workspaces/{id}/audit` | Audit log |
| GET, POST | `/api/v1/devices` | List owned and shared devices (`?label=site=hangar-7`), create a device |
| GET, PATCH, DELETE | `/api/v1/devices/{id}` | Read, rename or relabel, delete |
| POST | `/api/v1/devices/{id}/token` | Rotate the device access token |
| GET | `/api/v1/devices/{id}/latest` | Latest value of each stream you may read |
| GET | `/api/v1/devices/{id}/streams/{stream}` | History (`from`, `to`, `limit`), clamped to your grant |
| POST | `/api/v1/grants` | Share a device or a label selector with a workspace, user or public link |
| GET | `/api/v1/grants/received` | Shares you have received |
| POST | `/api/v1/grants/{id}/revoke` | End a share now |
| POST | `/api/v1/ingest` | Device data (`Authorization: Device <device-token>`) |

Roles: `viewer` reads, `editor` manages devices and groups, `admin` shares and manages members,
`owner` can add owners. Roles on a workspace apply to all its child workspaces.

## Layout

```
cmd/signalsmesh        server entry point
internal/access      grant evaluation: who may do what, on which stream, from when
internal/ingest      device payload parsing shared by HTTP and MQTT
internal/mqtt        embedded MQTT broker for device ingest
internal/api         REST handlers and web app serving
internal/store       PostgreSQL access and embedded SQL migrations
internal/model       core domain types
web/                 Vue 3 + TypeScript app (Vite)
deploy/              Dockerfile and Docker Compose
```

## Tests

```sh
make test
# with a disposable database for integration tests:
SIGNALSMESH_TEST_DATABASE_URL=postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable make test
```

## License

Apache License 2.0. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md).
