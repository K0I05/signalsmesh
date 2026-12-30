# Devices

A device is anything that sends readings or takes commands: a freezer probe, a meter, a road sign.

![The list of devices](images/devices.png)

## Labels do the work

Labels are pairs such as `kind=cold-storage` or `site=port-alder`. Dashboards, alarm rules, flows and shares all pick devices
by label, so a device with the right labels is covered at once and you never add devices to rules one by one. Decide early on
a few that you use everywhere:

| Label | Says |
| --- | --- |
| `kind` | what it is; the [starter packs](starter-packs.md) go by this one |
| `site`, `building` or `corridor` | where it belongs |
| `quiet_after` | after how long without data it counts as quiet, such as `26h` |
| `report_every` | how often it should send, such as `10m`, for reports on [data delivery](data-delivery.md) |
| `late_after` | when its data is late, such as `30m`, for the same reports |

## Many devices at once

1. Make a CSV file with a `name` column, an optional `type` column, and one `label:` column for each label:

   ```csv
   name,label:kind,label:storage,label:site
   freezer-4,cold-storage,freezer,port-alder
   fridge-3,cold-storage,fridge,port-alder
   ```

2. On **Devices** press **Import from CSV** and choose the file.
3. Press **Preview**. Nothing is made yet, and names that exist are skipped.
4. Press **Import**, then **Download tokens**. They are shown only this once.

![Importing devices from a CSV file](images/import-csv.png)

`smctl devices import port-alder -f devices.csv -o tokens.csv` does the same from the command line, with the short name of
the workspace.

## The page of a device

Click a device to open it.

![A freezer with its newest readings and a chart](images/device-panel.png)

| Tab | For |
| --- | --- |
| **Readings** | newest values; click one for its chart |
| **Connection** | how its data gets here, and [changing that](#how-a-device-connects) |
| **Relationships** | what it [feeds, measures or controls](relationships.md), and what is in trouble when it stops |
| **Quality** | which of its readings [can be trusted](data-quality.md) |
| **Calibration** | the [calibrations](measurement.md#keep-track-of-calibrations) of its instruments |
| **Pictures** | of devices that send them, and live video of ONVIF cameras |
| **Attributes** | facts about the device and settings for it |
| **Commands** | sending one, and what became of earlier ones |
| **Settings** | name, type, labels, moving it, deleting it |

Signs, beacons, signals, weather stations and other roadside equipment have a tab of their own as well; see
[A highway corridor](highway-corridor.md).

### How a device connects

The tab **Connection** says how the data of a device gets here, whatever way that is, and is where you change it.

![A weather board that sends by itself, with what to enter in it](images/connection.png)

| The device | You see | You can |
| --- | --- | --- |
| sends by itself, over MQTT or HTTP | the server, port, topics and an example to enter in it, which of the two it used last, and messages that were not taken | make a new token |
| is read by an [edge node](#the-edge-node) | the protocol, address, what is read, and whether it works | change all of it, test it, pause it, remove it (admins) |
| uses LoRaWAN | its keys' names, payload format, signal and whether it has joined | change them, make it join again |
| is a public station, a GPS tracker or comes through an integration | where it comes from | follow the link to where that is set up |

For each of them, **Quiet after** and **Expected every** say how often it should send. They are the labels `quiet_after` and `report_every`.

A device that sends by itself can be connected another way under **Connect it another way**: through an edge node or over LoRaWAN. It
keeps its name, history and alarms. Stop the old way first, or both send.

The topics and the format of messages are the same for all devices. A device with a format of its own comes in through an
[integration](#integrations), which can translate it.

### Attributes

Attributes hold what does not change with every reading.

![The attributes of a freezer](images/attributes.png)

- **Server** attributes are notes for SignalsMesh. `latitude` and `longitude` put the device on maps. They count
  before a position that the device reports, so set them when that is wrong, and remove them for something that moves.
- **Shared** attributes go to the device, such as how often it should report.
- **Client** attributes come from the device, such as its firmware version.

### Commands

Under **Commands** choose what to send, the parameters, how long to keep trying and why. The reason goes in the
[operator log](alarms.md#the-operator-log). A device collects its commands over MQTT or HTTP; see
[Commands and firmware updates](../README.md#commands-and-firmware-updates) for the device's side.

### Tags

Working on something? Press **Add a tag** at the top of its page.

![A ramp meter with a "do not operate" tag](images/ramp-tab.png)

- **Do not operate** stops every command, whoever or whatever sends it: people, automations, incidents and firmware updates.
- **Caution** shows a note, and dashboards ask before they send anything.

The person who hung the tag, or an admin, takes it off. A tag does **not** replace a lock on the equipment itself: somebody
can still operate it on site.

## Device types and assets

A **device type** says which streams a kind of device has, with their units, and which commands it takes. Packs bring their
own; add yours under **Device types**. (Other platforms call this a device profile.)

Click a type to see all of it, and press **Give to devices** to choose which devices are of that type, as many at once as you like.
**Choose all** takes those that the search finds. On the page **Devices** you can also tick devices and press **Set type**. For message signs, detectors,
signals and other road equipment, install the pack **Roadside equipment types**: its types know which label their devices have, so
those are chosen already. A type of a workspace above is used here too, and is changed there.

### Connection profiles

A type can also say how its devices connect. Many devices then share one set of settings, and one change reaches all of them.

1. Connect one device, and give it the type under **Settings**.
2. On its tab **Connection**, press **Make this the profile**. Or press **Set up** next to the type under **Device types** and fill in the form.
3. Give the type to other devices with **Give to devices**, and leave *Also give them its connection profile* ticked. When you add new
   equipment to an edge node, the type is offered first, and you only type the address.

![The connection profile of a meter: what to read, and how often](images/connection-profile.png)

| Shared | Each device keeps its own |
| --- | --- |
| what an edge node reads and how: protocol, registers, scales, limits, times | address, unit or station number, user name, password |
| LoRaWAN class and payload format | DevEUI and keys |
| **Quiet after** and **Expected every** | |

When you change the profile, every device that has its settings gets the new ones. A device that was given settings of its own is left alone;
its tab **Connection** says so, and **Use the profile** brings it back. The app names a device that could not be changed.

To change what an edge node reads you need to be an admin. Three things can't use that part of a profile: flashing beacons, whose web
requests are their own; equipment that is read as the file of the edge node says, until the app takes it over; and devices that send by
themselves over MQTT or HTTP, which only share the times.

An **asset** is a thing that is not a device: a building, a tank, a stretch of road. Assets have labels and attributes too, and
can be drawn on a map.

![A stretch of road as an asset, drawn on a map](images/assets.png)

## Equipment that cannot send by itself

| You have | Use |
| --- | --- |
| PLCs (Siemens, Rockwell, Mitsubishi, Omron and others), Modbus, OPC UA or BACnet equipment, RTUs and relays with DNP3, visibility sensors, cameras, NTCIP roadside equipment | the [edge node](#the-edge-node) next to it |
| The Things Network, ChirpStack, or a service with webhooks | an [integration](#integrations) |
| LoRaWAN gateways without a network server | the [built-in one](lorawan.md) |
| ThingsBoard | [`smctl import-thingsboard`](../README.md#moving-from-thingsboard) |

### The edge node

`smedge` is a small program that runs on the same network as the equipment. It calls the server, so the equipment's network
needs no way in. While the link is down it keeps the readings on disk and sends them later with their original times.

What it reads is set up in the app, or in a file on its computer. Both work side by side.

#### Set it up in the app

You need to be an admin of the workspace.

1. Open **Edge nodes** and press **Add edge node**. Give it a name, such as the building it stands in.
2. Save the text it shows as `edge.yaml` on a computer near the equipment, and start `smedge` there:
   `smedge run -config edge.yaml`. The page says *Connected* within seconds.
3. Press **Add equipment** and pick what it speaks. For BACnet and cameras, **Find on its network** lists what is there.
4. Fill in the address, and a line for each value you want. **More** opens limits, 4-20 mA signals, tank tables and totals.
5. Press **Test connection**. The edge node reads everything once and shows the values. Nothing is saved or written yet.
6. Press **Add**. The edge node takes it over by itself.

![Adding a boiler that speaks Modbus, with the values of a test](images/edge-form.png)

The page of the edge node says how each one does. **Pause** stops reading for a while; **Remove** forgets the connection, but
keeps the device and its history. A device has the same settings on its tab **Connection**.

![An edge node with six pieces of equipment, one of which does not answer](images/edge-node.png)

**Writing to equipment** needs two people to agree, or one in two places: tick *Can be written* in the app, and set `allowWrites: true`
in the file on the edge computer. Until then it only reads, whatever is ticked. Give every number that can be written a lowest and a highest value.

If a change goes wrong, the edge node goes back to the settings before and the page says why. Its connection to the server is
not part of what the app can change, so it stays reachable.

If smedge runs already, choose **One that runs already** when you add it, and put `app: {}` in its file. All other rules are in the
[reference](../README.md#setting-it-up-in-the-app).

#### Equipment that is already in the file

The page of the edge node also lists what its configuration file has. Every setting shows there and on the tab **Connection** of the
device, except passwords, which stay on the edge computer.

![An edge node with equipment from its configuration file](images/edge-file.png)

Press **Edit** to change one. When you save, the app takes the device over: the edge node reads it as the app says, and leaves that part
of its file alone. **Take over all** does it for all at once, with the settings they have. The device, its history and its password stay.
**Give back** undoes it.

Before you do that, know that:

- Signs, lights and other equipment that is controlled can only be read after it, until the file has `allowWrites: true` under `app`.
- Equipment that a warning rule of the edge node uses can only be changed in the file, also when it was chosen for the rule in the app, as for
  high wind warnings. The page names the rule.
- The same goes for equipment with a password inside its address. Put it in `username` and `password` in the file first.

#### Try it, or set it up in a file

Try it with equipment that it makes up. You need Go for this:

```sh
go build -o smedge ./cmd/smedge
./smedge simulate -listen :5020 -bacnet :47808
```

Then, in a second window:

1. Make a device for each unit in [`deploy/edge/edge.example.yaml`](../deploy/edge/edge.example.yaml), and put their tokens in a
   copy of the file. Take out the equipment you don't have.
2. `./smedge check -config my-edge.yaml` reads every point once and prints it. Repeat until the values are right.
3. `./smedge run -config my-edge.yaml` keeps going.

Nothing can be written to the equipment unless its point says `writable: true`. Add `min` and `max` to a number, so that nobody can
write a value beyond them. All settings are in the [reference](../README.md#edge-node-plcs-modbus-dnp3-opc-ua-and-bacnet).

### PLCs

The edge node reads PLCs of Siemens, Rockwell, Mitsubishi and Omron directly, with the addresses or tag names of the PLC's program:

```yaml
plc:
  - name: tank-1
    kind: s7                       # or logix, micro800, melsec, melsec-fx, omron-fins, omron-nj
    address: 192.168.1.50
    token: smd_replace_me
    points:
      - {stream: level, address: DB5.DBD0, type: real}
      - {stream: setpoint, address: DB5.DBD12, type: real, writable: true, min: 0, max: 80}
```

Most PLCs need a setting changed before they answer. The [reference](../README.md#plcs) says which, for each make. Use
`smedge check` to compare the values with the programming tool before you go on.

This has been tried with simulated PLCs only. SignalsMesh watches over a PLC and gives it setpoints; it does not replace the PLC or a
safety system.

[Measurement and calibration](measurement.md) shows how to read 4-20 mA signals, tanks and flow meters.

### RTUs over DNP3

Remote terminal units, protection relays and controllers at water, power and gas sites often speak DNP3. The edge node fetches the changes
that they kept while the line was down, with their own times, then the present values:

```yaml
dnp3:
  - name: pumping-station-4
    address: 10.20.0.14
    outstation: 10                 # the DNP3 address of the RTU
    token: smd_replace_me
    points:
      - {stream: level, point: "analog-input:0"}
      - {stream: door_open, point: "binary-input:8"}
      - {stream: setpoint, point: "analog-output:0", writable: true, min: 10, max: 90}
```

1. Get the point list of the RTU, and its two DNP3 addresses: its own, and the one of the master that it expects (1 here unless you give `master`).
2. If the RTU has another master, ask whether it can keep events for two. If not, add `events: false`, or that master misses them.
3. Run `smedge check`. It only reads present values, so it takes no events away from anyone.

This has been tried with a simulated RTU only. DNP3 here has no password and no encryption, so use a private network. The
[reference](../README.md#dnp3-rtus-and-relays) has the rest, such as how breakers are operated.

### Visibility sensors

The edge node reads a Campbell Scientific CS125 visibility and present weather sensor directly, or a CS120A:

1. Connect its RS-232 or RS-485 line to a converter that puts it on the network, or to a serial port of the edge node's computer.
2. Open the edge node in the app, press **Add equipment** and pick **Visibility sensor**.
3. Enter the address of the converter, such as `10.20.0.80:4001`, or the port, such as `/dev/ttyUSB0` or `COM3`.
4. Press **Test connection**. It shows the visibility, the weather and what the sensor says about its own state.

![Adding a visibility sensor, with the values of a test](images/edge-sensor.png)

If nothing comes, compare the speed of the line and the ID with those of the sensor. From the factory they are 38400 and 0. Several sensors
on one RS-485 line need IDs of their own.

A dirty lens or another fault shows under `sensor_faults`. The starter pack [Road condition warning](warnings.md) raises an alarm for it.

This has been tried with a simulated CS125 only. The [reference](../README.md#visibility-sensors-on-a-serial-line) has all settings.

### Integrations

![A new integration](images/integration-new.png)

1. Open **Integrations** and press **New integration**.
2. Choose The Things Network, ChirpStack or a format of your own. For your own, say where in the message the device and its
   readings are.
3. Tick **Add unknown devices** to have devices made as they first report.
4. Copy the address it gives you into the other system.
5. Press **Test** and paste a message of that system to see what it would become. Nothing is stored.

Keep the passwords it needs under **Secrets** on the same page, rather than in the settings.

## Firmware

**Firmware** sends a new version to many devices in waves. Upload the file, press **New rollout**, choose the devices by label
and press **Preview** to see how many it reaches. The rollout pauses by itself when too many fail. The device has to
[support it](../README.md#commands-and-firmware-updates).
