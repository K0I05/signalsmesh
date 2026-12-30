# High wind warnings

This guide sets up a warning for an exposed stretch of road: two weather stations, four small signs that show the strongest gust in
km/h, and two beacons that flash when it is dangerous.

![The high wind dashboard with gusts, signs and beacons](images/wind-dashboard.png)

It works by the clock. Every five minutes the edge node reads the stations, takes the highest valid gust, puts it on the signs, and
flashes the beacons from 70 km/h until 30 minutes have passed without such a gust. It needs no server to do this.

It has been tried with simulators only. The place, Kestrel Flats, is made up.

## Set it up

1. **Start the simulators.** The first two are [downloads](https://github.com/K0I05/its-simulators/releases), and the third is built
   here with `go build -o smbeacon ./cmd/smbeacon`. Stop those of the [corridor guide](highway-corridor.md) first, because they
   use the same ports.

   ```sh
   smess -count 2 -weather gale
   smsign -count 4 -width 30 -height 10
   smbeacon -count 2
   ```

2. **Make a workspace** such as "Kestrel Flats" and install the pack **High wind warning** in it.

3. **Import the devices** from this file and download their tokens:

   ```csv
   name,label:kind
   flats-west,wind-station
   flats-east,wind-station
   gust-sign-1,gust-sign
   gust-sign-2,gust-sign
   gust-sign-3,gust-sign
   gust-sign-4,gust-sign
   beacon-west,wind-beacon
   beacon-east,wind-beacon
   kestrel-flats-wind,wind-warning
   ```

   The last one is the warning itself. Don't use the kinds `message-sign` and `beacon` here: the highway corridor pack would send those
   other messages.

4. **Start the edge node.** Copy [`deploy/edge/high-wind.example.yaml`](../deploy/edge/high-wind.example.yaml) to `wind.yaml`, put the tokens in,
   and run
   `./smedge run -config wind.yaml`. The [corridor guide](highway-corridor.md#4-start-the-edge-node) says how to build it.

5. **Make it one system.** Give the stations, signs and beacons the server attributes `latitude` and `longitude`. Then open **Systems**,
   the tab **Templates**, press **Make systems** next to *High wind warning*, and choose **One for the whole workspace**.

   The [map](systems.md) shows the warning as one item, and a click on it all equipment and the limit.

   ![The wind warning as one system](images/system.png)

   To colour the road as well, add it under **Assets** with the label `kind=road-segment` and draw its line on the tab **Position**. It is
   red while the warning is.

   With many sites in one workspace, give the equipment of each site a label such as `site=km-12` instead, the warning device
   included, and make one system for each site.

## Change it

Open the device `kestrel-flats-wind` and its tab **Wind warning**.

![The Wind warning tab with the stations and all settings](images/wind-tab.png)

The times in this picture are shortened for trying it out. It starts with 5 and 30 minutes.

| To | Do |
| --- | --- |
| change the limit or the times | edit **High wind from**, **Look every** or **Goes on after the last such gust**, then **Save** |
| choose other stations, signs or beacons | tick them. One that you take out goes dark |
| take a station out for maintenance | press **Switch off** next to it |
| keep everything dark for a while | press **Keep signs and beacons dark** and say for how many minutes |
| try it without showing anything | tick **Watch only** |

The edge node checks the settings, uses them at once and keeps them when it restarts.

**Another site** needs only a device and an entry with its name and token in the file. Choose the rest in the app.

## When something fails

| What happens | Signs | Beacons |
| --- | --- | --- |
| One station fails | the gust of the other | as usual |
| Both fail | `---` | stay as they were |
| Both fail for five periods in a row | blank | off |
| The edge node stops | blank after 20 minutes | off after 20 minutes |

The pack raises an alarm for each of these, and one when a sign or a beacon does not do as it was told.

## A monthly record

Open **Reports**, press **New report** and choose *high wind events*. It lists every event with its start, end, highest gust and stations, and
every fault, as a PDF and a table.

## Before you use it on a real road

- Start with **Watch only** and compare what it reports with the weather for some weeks.
- `./smedge check -signs -config wind.yaml` has each sign check a gust and `---` without showing them.
- Ask who runs the road to confirm the limit and the times. 70 km/h and 30 minutes are only where it starts.
- Only the strength of the wind counts, not whether it comes from the side.

All settings are under [High wind warnings](../README.md#high-wind-warnings) in the reference.
