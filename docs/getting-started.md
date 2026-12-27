# Getting started

This guide installs SignalsMesh on your own computer, adds a device, sends it readings and puts them on a dashboard with
alarms. It uses a small food warehouse as the example.

## 1. Start the server

You need [Docker](https://docs.docker.com/get-docker/) and the source:

```sh
git clone https://github.com/K0I05/signalsmesh.git
cd signalsmesh
sh deploy/init-env.sh
```

The last line writes `deploy/.env` with a new database password and secret key. Open that file and choose the password for
your first sign-in before you go on. It needs at least 10 characters; with a shorter one the server stops, and the account is
left without a password:

```sh
SIGNALSMESH_ADMIN_EMAIL=you@example.com
SIGNALSMESH_ADMIN_PASSWORD=a-long-password
```

Then start it. The first time takes a few minutes, because it builds the server:

```sh
docker compose -f deploy/docker-compose.yml up --build
```

Open <http://localhost:8080> and sign in.

![The sign-in page](images/sign-in.png)

**Started without a password?** The log of the first start has a one-time token. Press **Use an API token** on the sign-in
page and paste it. Setting the password in `deploy/.env` afterwards changes nothing, because the account exists by then.

**Without Docker for the server:** with Go 1.25 or newer, Node 22 or newer and Docker for the database only, run `make db`,
`make web` and `make run`.

This is fine on your own computer. Before others can reach it, go through [Running a server](administration.md).

## 2. Make a workspace

A workspace holds the devices, dashboards and rules of one organization, site or project, and workspaces can be inside each
other. Open **Workspaces** under *Manage* and make one, such as "Port Alder warehouse". Then pick it in the list at the top
left: everything you add goes there.

## 3. Install a starter pack

A starter pack is a set of device types, alarm rules and dashboards for one kind of work. Open **Starter packs** and press
**Preview** next to **Cold chain**. You see what it adds; press **Install**.

![What the cold chain pack adds, before it is installed](images/pack-preview.png)

A pack finds its devices by a label. For the cold chain that is `kind=cold-storage`, and freezers also get
`storage=freezer`.

## 4. Add a device

1. Open **Devices** and press **Add device**.
2. Give it a name, such as `freezer-1`.
3. Under labels write `kind=cold-storage, storage=freezer`.
4. Press the button to add it.

![The form that adds a device](images/add-device.png)

The next window shows the **token** of the device, which is its password. It is shown only once, so copy it now. If it gets
lost, make a new one under **Settings** on the page of the device.

## 5. Send a reading

Put your token in place of `smd_...`:

```sh
curl -X POST http://localhost:8080/api/v1/ingest \
  -H "Authorization: Device smd_..." -d '{"temperature": -19.5, "door_open": false}'
```

Or over MQTT, with the token as the username:

```sh
mosquitto_pub -h localhost -u smd_... -t sm/v1/streams -m '{"temperature": -19.5, "door_open": false}'
```

There is nothing to set up first: each name in the message becomes a stream of the device. Click the device to see it.

![The page of a freezer with the chart of its temperature](images/device-panel.png)

## 6. Look at the dashboard

Open **Dashboards** and then **Cold chain**, which came with the pack. It covers every device with the label, so the next
freezer you add shows up by itself.

![The cold chain dashboard](images/cold-dashboard.png)

Now send `{"temperature": -9}` a few times. The rule *Freezer too warm* raises an alarm when a freezer stays above -15 °C
for 30 minutes. To see one sooner, change **For** to `1m` on the page **Alarms** under **Rules**.

## Where next

- [Finding your way](finding-your-way.md) around the app
- [Add many devices](devices.md#many-devices-at-once), or connect [the ones you have](devices.md#equipment-that-cannot-send-by-itself)
- [Build a dashboard of your own](dashboards.md)
- [Set up a road](highway-corridor.md) with signs, weather stations and signals
