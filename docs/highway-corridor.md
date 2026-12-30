# A highway corridor

This guide sets up a stretch of road with message signs, a weather station, a vehicle detector, a traffic signal, a flashing
beacon and a camera. They work together: ice on the road proposes a message for the signs, a queue warns the drivers
behind it, and a crash is handled from one page.

![The dashboard of a road with its map, camera, signs and alarms](images/corridor-dashboard.png)

Everything here is simulated, so you can follow along at your desk. **SignalsMesh has not been tried with real roadside
equipment yet.** Before you connect any, read [Before you use it on a real road](#before-you-use-it-on-a-real-road).

## How the parts fit together

| Part | Does |
| --- | --- |
| **Equipment** | signs, stations and signals that speak NTCIP, cameras that speak ONVIF, beacons that take HTTP requests |
| **`smedge`,** the edge node | reads them over the roadside network, passes on commands, and runs the queue, stopped vehicle and wrong-way warnings by itself, also without the server |
| **The server** | keeps the readings, works out warning levels, proposes messages, shows it all |

## Set it up

You need a running server; see [Getting started](getting-started.md).

### 1. Start the simulators

Download the first five from [its-simulators](https://github.com/K0I05/its-simulators/releases). The beacon is in this repository:
build it with `go build -o smbeacon ./cmd/smbeacon`. Start each in a window of its own:

```sh
smsign -ntcip-version 2 -count 2
smtraffic -ntcip-version 2 -period 20s
smess -weather clear
smsignal
smbeacon
smcam
```

Each has a page where you see what it does and can break it:

| Simulator | Page |
| --- | --- |
| Signs | <http://localhost:8203> |
| Detector | <http://localhost:8211> |
| Camera | <http://localhost:8215> |
| Weather station | <http://localhost:8224> |
| Signal | <http://localhost:8225> |
| Beacon | <http://localhost:8230> |

![The page of the simulated signs](images/sim-sign.png)

### 2. Make the workspace and install the pack

Make a workspace such as "Route 900 corridor", pick it at the top left, open **Starter packs** and install **Highway corridor**.

![The starter packs](images/packs.png)

### 3. Add the devices

All of them get the same `corridor` label, and a `kind` that says what each is. Save this as `corridor.csv` and
[import it](devices.md#many-devices-at-once):

```csv
name,label:corridor,label:kind,label:segment
sign-km-38,route-900,message-sign,
sign-km-40,route-900,message-sign,
detector-km-41,route-900,vehicle-detector,
weather-km-39,route-900,road-weather,900-west
signal-exit-12,route-900,traffic-signal,
beacon-km-39,route-900,beacon,
camera-km-41,route-900,camera,
queue-km-41,route-900,traffic-warning,
shoulder-km-41,route-900,traffic-warning,
wrong-way-km-41,route-900,traffic-warning,
```

The last three are not equipment. They are the warnings that the edge node runs, and each reports as a device of its own.
Download the tokens.

### 4. Start the edge node

Copy [`deploy/edge/corridor.example.yaml`](../deploy/edge/corridor.example.yaml) to `corridor.yaml`, put the tokens in place of the
`smd_…` ones, and run:

```sh
go build -o smedge ./cmd/smedge
./smedge check -config corridor.yaml     # reads everything once and prints it
./smedge run -config corridor.yaml
```

After a minute every device on the **Devices** page has data.

### 5. Put them on the map

Set the **server** attributes `latitude` and `longitude` on the [Attributes](devices.md#attributes) tab of each device. Then draw the
road:

1. Open **Assets** and add one, such as "Route 900 west, km 36 to 41", with the labels `kind=road-segment`, `corridor=route-900` and
   `segment=900-west`.
2. Open it, and on the tab **Position** click along the road to draw its line. Press **Save position**.

A stretch takes the colour of the weather stations with the same `segment` label: green for no warning, amber for an advisory, red
for a warning, gray when no station has reported in the last 15 minutes.

![A stretch of road drawn on the map](images/assets.png)

### 6. Finish the settings

A few server attributes say what may happen at each device:

| Device | Attribute | Says |
| --- | --- | --- |
| signal | `incident_pattern` | the number of the timing plan to run during an incident, such as `3` |
| camera | `incident_preset` | the saved position to turn to. The simulated camera has `Northbound`, `Southbound` and `Depot` |
| queue warning | `signal_plan` | the timing plan to propose for the signals when there is a queue, such as `2` |

### 7. Make it one system

Open **Systems**, the tab **Templates**, and press **Make systems** next to *Highway corridor*. It finds the label `corridor` and its
value `route-900`. Give the system a name and press **Add 1 system**.

The [map](systems.md) now shows the road as one item with the worst level of its segments and weather stations.

## Look at the equipment

Every kind has its own tab on the page of the device.

**Sign:** what it shows, and a form to write a message, with a preview. Say how many minutes it stays.

![The Sign tab of a message sign](images/sign-tab.png)

**Station:** the weather and the state of the road.

![The Station tab of a road weather station](images/station-tab.png)

The tab **Road forecast** next to it says when the road will freeze. See [Road forecast](road-forecast.md).

**Signal:** the lights now, the plan that runs, and changing the plan.

![The Signal tab of a traffic signal](images/signal-tab.png)

**Beacon:** whether it flashes and why, with a switch.

![The Beacon tab of a flashing beacon](images/beacon-tab.png)

**Pictures:** press **Watch live** to see the camera and turn it, or go through earlier pictures.

![Live video of a camera and its earlier pictures](images/camera-live.png)

**Ramp meter:** the rate and how it is set. Press **Add a tag** and choose *Do not operate* while a crew works on it.

![A ramp meter with a tag](images/ramp-tab.png)

## Decide what goes up

Make some ice: on the page of the simulated weather station choose freezing rain, and move the clock on by an hour
a few times until the road is icy. The
station's level becomes *warning*, the stretch of road turns red, and **Approvals** has two proposals: a message for the signs and
flashing the beacon.

![Proposals that wait for a yes, with a preview of the signs](images/approvals-waiting.png)

You see why it is proposed, what the signs show now and what they would show.

- **Approve** sends it in your name.
- **Change it first** lets you edit the words.
- **Turn down** sends nothing, and it isn't asked again for a while.

If nobody answers within 15 minutes nothing goes up. It is asked anew while the ice is still there.

What is up is listed under **Live**. **Take down** removes it, and **Replace** puts up a message of your own. Either one keeps automatic
messages off those signs for a while. When the ice is gone, the message comes down by itself.

![What is live now, with buttons to take it down or replace it](images/approvals-live.png)

**Without asking.** Under **Ask first or automatic** choose, for each weather station, which messages may go up by themselves.
Everything asks until you change it here.

![Choosing what asks first and what goes up by itself](images/approvals-automatic.png)

### What goes up without a server

The queue, stopped vehicle and wrong-way warnings run in the edge node. They act within seconds, need no approval and keep working when
the link to the server is down. They replace a weather message. To stop one for a while, pause it on the page of its own device.

## Work on an incident

An incident is one record of what happened, what was done about it and when. Press **New incident** on the **Incidents** page, or **Open
incident** next to an alarm, which fills in what is known.

![An incident with its response plan, times, tasks and log](images/incident.png)

1. **Choose a response plan,** such as *Crash*. The plans that fit are blue. You see every command it would send, with a preview of each
   sign. Change the words or leave devices out.

   ![The commands of a response plan before they are sent](images/incident-plan.png)

2. **Send.** The signs, the signal and the camera are set together. If one of them may not be sent to, nothing is sent.
3. **Fill in the times** as they happen, with **Now**: confirmed, responders arrived, lanes open, scene cleared.
4. **Tick off tasks and calls,** and write notes. SignalsMesh does not call anyone; the numbers are there for you.
5. **Close the incident.** The signs go blank and the signals return to their schedule. The camera stays where it is.

To let the police or a neighbouring road agency follow it, [share the incident](across-agencies.md#share-an-incident) with them.

The log keeps every step with its time and the person, and nothing in it can be changed.

Put the phone numbers of your police and tow operators in plans of your own under **Response plans**. Give them other names than those of the
pack, because installing the pack again puts its own plans back.

## See how the signals do

**Signals** lists the traffic signals. Open one to see its performance, from the events the controller records: how many drivers arrive on
green, how often a green is used up, and how long people wait who press the button.

![The performance charts of a traffic signal](images/signal-performance.png)

This needs `events: true` on the signal in the file of the edge node. [Signal performance](../README.md#signal-performance) explains each
chart.

## Before you use it on a real road

- Nothing here has been tried with real equipment. Test each device on a bench first.
- Start with `writable` left out, so that the edge node only reads. Add it device by device.
- Give the queue, stopped vehicle and wrong-way warnings `watchOnly: true`. They then report what they would have shown. Compare that with
  what you see on the cameras for some weeks.
- `./smedge check -signs -config corridor.yaml` has each sign check the messages without showing them.
- Agree with those who run the road on the words, the limits and who approves.
- Keep the roadside equipment on a network of its own that only `smedge` reaches.

The [reference](../README.md#roadside-equipment-ntcip) has the settings of every kind of equipment, and also covers street lights, roadside
units and counting stations.
