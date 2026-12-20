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

> Status: **Phase 0** (foundations). Workspaces API, core schema, grant evaluation and the web shell.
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

## Configuration

| Variable | Default |
| --- | --- |
| `SIGNALSMESH_HTTP_ADDR` | `:8080` |
| `SIGNALSMESH_DATABASE_URL` | `postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable` |

## API (Phase 0)

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/healthz` | Server and database health |
| GET | `/api/v1/workspaces` | List workspaces |
| POST | `/api/v1/workspaces` | Create a workspace `{name, slug, parentId?}` |
| GET | `/api/v1/workspaces/{id}` | Get one workspace |

## Layout

```
cmd/signalsmesh        server entry point
internal/access      grant evaluation: who may do what, on which stream, from when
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
