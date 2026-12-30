# Running a server

For the person who installs SignalsMesh and keeps it going for others.

## Before others can reach it

Do these in order. [Running it safely](../README.md#running-it-safely) has the details of each.

1. **Put a web server with a certificate in front** of port 8080, such as Caddy or nginx, and let nothing else reach that port. Set
   `SIGNALSMESH_PUBLIC_URL` to the `https://` address.
2. **Encrypt MQTT** with a certificate, move the devices to port 8883, then turn the open port off.
3. **Set `SIGNALSMESH_SECRET_KEY`.** `deploy/init-env.sh` does it for you.
4. **Turn on two-factor sign-in** for every install admin.
5. **Set up a daily backup,** and [restore one](#restore-one) to see that it works.

The settings of the Docker setup are in `deploy/.env`. That file has the five most common ones. For any other
[setting](../README.md#configuration), write a second file, such as `deploy/local.yml`:

```yaml
services:
  signalsmesh:
    environment:
      SIGNALSMESH_SMTP_URL: "smtp://user:password@mail.example.com:587?from=alerts@example.com"
      SIGNALSMESH_WEBHOOKS_PRIVATE: "false"
```

and name both each time:

```sh
docker compose -f deploy/docker-compose.yml -f deploy/local.yml up --build -d
```

For Kubernetes there is a [Helm chart](../README.md#kubernetes).

### Email

Alarms, reports, invitations and automations send email only when `SIGNALSMESH_SMTP_URL` is set, as in the example above.

## Users, limits and looks

The **Admin** page is for install admins only.

![The Admin page with users, quotas, self-registration and branding](images/admin.png)

- **Users:** add people, reset a password with **Set password**, or disable an account. What they may see comes from their role in a
  [workspace](sharing.md#people-and-what-they-may-do), not from here. An install admin sees everything.
- **Quotas and usage:** limit the devices, dashboards, flows, points per day and pictures of each top-level workspace. Past the
  daily limit, readings are refused and not kept.
- **Self-registration:** let people make their own account, if you like only with certain email domains. Set small limits before you
  turn it on for the public.
- **Branding:** your own name, logo and colour.

People can also sign in with your organization's accounts; see [First sign-in](../README.md#first-sign-in).

## Back it up

Everything is in the PostgreSQL database: devices, readings, dashboards, users and pictures. With the Docker setup, this writes it all to
one file while the server keeps running:

```sh
docker compose -f deploy/docker-compose.yml exec -T db pg_dump -U signalsmesh -Fc signalsmesh > signalsmesh-$(date +%F).dump
```

Run it every day from a scheduler and keep the files on another computer. Some warnings about circular foreign keys are normal with
TimescaleDB.

**Also keep a copy of `deploy/.env`,** apart from the backups. Without its secret key nobody can read the stored secrets and two-factor
keys, and whoever has both files can read everything.

### Restore one

Try this on another computer now and then. It needs the same versions of PostgreSQL and TimescaleDB as the backup. Start with a copy of
the source and your `deploy/.env`, and **without** a database there:

```sh
docker compose -f deploy/docker-compose.yml up -d --wait db
docker compose -f deploy/docker-compose.yml exec -T db psql -U signalsmesh -d signalsmesh \
  -c "CREATE EXTENSION IF NOT EXISTS timescaledb" -c "SELECT timescaledb_pre_restore()"
docker compose -f deploy/docker-compose.yml exec -T db pg_restore -U signalsmesh -d signalsmesh < signalsmesh-2026-12-27.dump
docker compose -f deploy/docker-compose.yml exec -T db psql -U signalsmesh -d signalsmesh -c "SELECT timescaledb_post_restore()"
docker compose -f deploy/docker-compose.yml up -d --build
```

Then sign in and look at a dashboard. The steps follow the
[TimescaleDB instructions](https://www.tigerdata.com/docs/deploy/self-hosted/backup-and-restore/logical-backup).

A backup that you test sends real emails and webhooks, and texts and calls people, when alarms come up in it. Leave `SIGNALSMESH_SMTP_URL` out, and keep the computer off
the network that its webhooks and devices are on.

## Update it

1. Make a backup.
2. Get the new version: `git pull`.
3. Start it again: `docker compose -f deploy/docker-compose.yml up --build -d`. The database is brought up to date by itself.
4. Update `smedge` at every site too, so that both have the same version.

You cannot go back to an older version with a database that a newer one has changed. Restore the backup for that.

## See that it is well

`http://localhost:8080/healthz` answers `"status": "ok"` and how many servers share the work. Have your monitoring look at it every minute.
The log has the rest: `docker compose -f deploy/docker-compose.yml logs -f signalsmesh`.

## When something is wrong

| You see | Look at |
| --- | --- |
| Equipment of an edge node has no data | its page under **Edge nodes** says what is wrong with each. *Not connected*: is `smedge` running there, does its file have `token` and `app`, and is it as new as the server? |
| A device has no data | its token, and whether the clock of the device is right: times more than a day ahead are refused. `smedge check` prints what it reads |
| A page is empty | the workspace list at the top left |
| No emails | `SIGNALSMESH_SMTP_URL`, and the log of the server |
| "Workspace secrets are off" | `SIGNALSMESH_SECRET_KEY` is not set |
| Readings are refused with 429 | the quota of the workspace, on the Admin page |
| Pages do not update by themselves | whether the web server in front holds back `text/event-stream` answers |
| No map behind the devices | whether browsers can reach the map server; you can set [your own](../README.md#configuration) |
| Somebody is locked out | ten wrong passwords lock an account for 15 minutes |

More, for the people who use the server, is under [When something does not work](troubleshooting.md).

To report a security problem, see [SECURITY.md](../SECURITY.md).
