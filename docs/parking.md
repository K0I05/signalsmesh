# Parking: see where there is room

Drivers look for a space on Church Street while the lot around the corner is half empty. SignalsMesh counts the free spaces of each street and
lot, says **how full each one usually is at each hour**, shows which cars stay longer than they may, and proposes a message for the signs when a
lot is full.

![Places to park on a map, with how many spaces are free](images/parking-map.png)

The places in these pictures are made up. You can [play them yourself](#try-it-without-a-sensor).

**Sensors count, they do not identify.** SignalsMesh keeps that a space is taken, and since when. It knows no plates, drivers or permits.

## What you need

One of these for each street or lot:

| What counts | Good for | It knows |
| --- | --- | --- |
| **A sensor in each space** | streets, accessible spaces, chargers | each space, and how long a car stays |
| **Counters at the ways in and out** | lots and garages | only how many cars are inside |
| **Something that sends a number** | a camera that counts, or the parking system you already have | only how many are taken or free |

Anything that sends over [LoRaWAN](lorawan.md), MQTT, HTTP or an [edge node](devices.md#the-edge-node) will do.

## Add a place

![The settings of a place](images/parking-setup.png)

1. Open **Parking** and press **Add place**. Say how many spaces there are.
2. Choose what counts the cars.
   - **A sensor in each space:** give all sensors of the place the same label, such as `parking=church-street`, and enter it. The form says
     how many devices have it. The stream is 1 or `occupied` when the space is taken.
   - **Counters:** choose the streams that go up with each car, one for cars that go in and one for those that go out. Then count the cars
     there now. The counters go on from there.
   - **A number:** choose the device and its stream.
3. Say from how much it is almost full and full. Left as they are, that is 85 % and 95 % taken.
4. If cars may only stay for some time, tick **There is a limit** and enter the minutes, the hours and the days.
5. Click on the map where it is, and **Save**.

The server also goes through the readings of the last eight weeks, so the usual week is there within minutes if the sensors are not new.

**Special spaces:** give their sensors the label `space=accessible`, `space=charging` or `space=loading` too. The page then shows how many of
those are free. Any other word works as well.

## Read the page

![A street with each of its spaces, and cars that stay too long](images/parking.png)

- **Free now** counts the spaces whose sensor is known. A sensor that sent nothing for 26 hours is left out, and the page says how many are.
- **Room elsewhere** appears when the place is almost full or full, with the closest places that have room.
- **Too long** is for people who walk by and look. A limit from 08:00 counts from 08:00 for a car that was there all night.

A level goes up at once. It goes down only when it was better for 3 minutes, so that one car does not make a sign flicker.

## When is it usually full

![The usual week of a street, by weekday and hour](images/parking-week.png)

**The usual week** is the average of the last eight weeks for each hour of each weekday. Hours in which the place is full at least half the time stand out.
It answers questions that a town council has:

- Is the street full all day, or only at lunch? A shorter limit helps against the second, not against the first.
- Is there always room 300 m away? Then a sign may do more than new spaces.
- Did the change of last month do anything? **Download the hours as CSV** has every hour of the last year, with the cars that came and the minutes it was full.

San Francisco set its prices so that each block would be [60 to 80 % taken](https://www.sfmta.com/sites/default/files/reports-and-documents/2018/04/sfpark_eval_summary_2014.pdf):
well used, with a space left for the next driver. That is a good measure to begin with.

## Alarms and signs

Install the starter pack **Parking**. It has

- alarms for a place that is full, cars that stay too long, silent sensors, and a place that is not counted any more,
- a system that proposes messages for signs,
- a dashboard.

For the signs:

1. Give the place and its signs the same label, such as `guide=harbour-lot`. The signs also have `kind=message-sign`.
2. Open **Systems**, **Templates**, press **Make systems** beside *Parking guide* and choose `guide`.
3. Open the system and set its warning to **Only watching** first, then to **On**.

Messages wait on the system's page and under **Approvals** until somebody agrees. [Warnings you set up yourself](warnings.md) says how to change
the words or have them go by themselves.

Everything a place knows is also a stream, such as `parking.free` and `parking.free_accessible`, for [dashboards](dashboards.md), flows and other
systems.

## How far to trust it

- **Counters drift.** They miss a car now and then, and the errors add up. Count the cars again when the number is off, and enter it under **Settings**.
  The number never goes below none or above all.
- A sensor sees metal. A trailer, a snow pile with a shovel in it or a car across two spaces can fool it.
- When one car leaves and the next arrives between two readings, the sensor sees one long stay. Have somebody look before a ticket is written.
- It was tried with made-up cars only, not with real sensors or gates.

## Try it without a sensor

```sh
smctl packs install parking my-workspace
smctl city-sim my-workspace --at 44.65,-63.60
```

Church Street has ten spaces with a sensor each, and somebody who parks there for four hours. The Harbour lot has 60 spaces and a gate. Both fill
up on weekdays around noon and are half empty on Sundays. The past eight weeks are there from the start.

All settings are under [Parking](../README.md#parking) in the reference.
