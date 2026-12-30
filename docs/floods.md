# Floods: know before the water is on the road

A brook goes through a culvert below a road. In heavy rain it gets onto the road within the hour, often at night. A sensor for a few
hundred dollars sees it coming. SignalsMesh works out **when the water gets to the road**, says so in time, proposes a message for the signs, and
says what else depends on that road.

![A brook that rises towards the road, with the time at which it gets there](images/flood.png)

The place in these pictures is made up. You can [play it yourself](#try-it-without-a-brook).

**This is advice.** People decide about closing a road, and emergency services about moving people.

## What you need

- A **sensor for the water**: one in the water that reads its height, or one above it that reads the distance down to the water. Any that sends
  over [LoRaWAN](lorawan.md), MQTT, HTTP or an [edge node](devices.md#the-edge-node) will do. A
  [public river station](public-stations.md) works too.
- **A reading every 5 minutes or more often.** With fewer the server cannot tell how fast the water rises. It uses the last 15 and 30
  minutes, and needs four readings.
- A **rain gauge** close by, if you like. It is shown beside the water.

## Add a place

![The settings of a place](images/flood-setup.png)

1. Open **Floods** and press **Add place**.
2. Choose the sensor and its stream. Say whether it reads the height of the water or the distance down to it.
3. Give the heights **in metres, all from one mark**, such as the bed of the stream:
   - where the sensor hangs, or from where it counts,
   - where the water reaches the road. Take the lowest spot of the road, not the middle,
   - from where it is high water. Left empty, that is 0.5 m below the road.

   The form says how high the water stands now by these numbers. Compare that with what you see at the brook.
4. Say how many minutes before the road you want to hear of it. Think of how long somebody needs to get there with a barrier.
5. Click on the map where it is, and **Save**.

The server also goes through the readings of the last 90 days and lists each high water in them.

## What the levels mean

| Level | When |
| --- | --- |
| **Normal** | none of these |
| **High water** | the water is above the height you gave, or gets to the road within twice your minutes |
| **Road at risk** | at the present pace it gets to the road within your minutes, or it is less than 5 cm below it |
| **Water on the road** | it is at the height of the road or over it |

A level goes up at once. It goes down only when the water was lower for 10 minutes, so that waves do not make it come and go. Single wrong readings,
such as a leaf below the sensor, do not count.

**When the sensor falls silent, the level stays.** The page says since when, and that nobody knows whether the water went down.

## What is at risk

![The place with what depends on it, and the high waters before](images/flood-risk.png)

Say on [Relationships](relationships.md) what the place serves: the culvert serves the road, and the road serves the school bus, a fire station or the
only way to a village. The page of the place and its alarms then name them.

**High water before** lists each one: how high it was, how long the road was under water, and **how many minutes before it was said**. Look
at that column after each storm. If the minutes were too few, raise them in the settings. **Download as CSV** gives the
list for a report or for the engineer who sizes the next culvert.
**Replay** beside each one [plays that night again](replay.md), with the map, the alarms and what people did.

## Alarms and signs

Install the starter pack **Flood warning**. It has

- alarms for high water, for a road at risk, for water on the road, and for a sensor that fell silent. Have the serious ones
  [call somebody](alarm-calls.md) at night,
- a system that proposes messages for signs, flashes beacons and takes pictures,
- a dashboard.

For the signs:

1. Give the place, its signs, beacons, camera and the road the same label, such as `site=mill-road`. Signs have `kind=message-sign`, beacons
   `kind=beacon`, cameras `kind=camera` and the road is an asset with `kind=road-segment`.
2. Open **Systems**, **Templates**, press **Make systems** beside *Flood warning* and choose `site`.
3. Open the system and set its warning to **Only watching** first, then to **On**.

![The message for the sign waits for a yes](images/flood-system.png)

Messages wait on the system's page and under **Approvals** until somebody agrees. [Warnings you set up yourself](warnings.md) says how to
change the words or have them go by themselves. The message goes when the water has left the road for 10 minutes. **That does not mean that the road is safe:** water
washes out the ground below, so have somebody look first.

## Close a road

While a road is at risk, the page of the place has the button **Open an incident**. In it you note which lanes are closed, call people from a plan and
[share it with other agencies](across-agencies.md).

## Rain that is coming

- **Radar:** open the place under **Assets**, tab **Radar**, and tick **Watch the radar for this place**. Its page then says whether rain
  gets here within the hour. See [Weather radar](weather-radar.md).
- **Official alerts:** where [weather alerts](weather-alerts.md) are switched on, those for the place are on its page.

Neither changes the level: that comes from the water alone.

## How far to trust it

- It takes the pace of the last minutes and draws a straight line. Streams often rise faster and faster, so the water may be there **earlier**
  than it says. It knows nothing of rain that is still to come.
- One sensor sees one spot. A blocked grate, a wave or ice can make the road flood where the sensor sees nothing.
- A place that is flooded in 10 minutes gives nobody 30 minutes of warning. Put a second sensor further up the stream and add it as a place of its own.
- The server works this out. When the server or its connection is down, there is no warning. Where lives depend on it, use beacons that
  a float switch at the road turns on by itself, and let SignalsMesh watch them.
- It was tried with made-up storms only, not at a real brook.

As a guide for the height at which to close: a [study for Texas](https://library.ctr.utexas.edu/hostedPDFs/tti/0-6262-1.pdf) found that Austin and the
Phoenix area close roads at about 6 inches (15 cm) of water. The
[National Weather Service](https://www.weather.gov/safety/flood-turn-around-dont-drown) asks drivers never to drive through any.

## Try it without a brook

```sh
smctl packs install flood-warning my-workspace
smctl city-sim my-workspace --at 44.65,-63.60 --storm-in 5m
```

Mill Brook rises about a quarter of an hour after the rain began and is on Mill Road after 50 minutes. The second place, an underpass, stays just dry.
With `--storm-in -30m` the rain began half an hour ago, and you need not wait.

All settings are under [Floods](../README.md#floods) in the reference.
