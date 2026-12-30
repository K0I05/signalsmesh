# Waste bins: empty the ones that need it

The truck empties all bins on Tuesday and Friday. The one at the ferry has run over since Wednesday, and the one at the lookout is almost empty.
With a sensor in each bin, SignalsMesh learns **how fast each one fills**, says when it will be full, and gives you a **round of the bins that need
it**, in an order that makes a short way.

![The next round on a map, with the bins in order](images/waste.png)

The bins in these pictures are made up. You can [play them yourself](#try-it-without-a-sensor).

## What you need

- **A sensor in each bin.** Most look down from the lid and send the distance to the waste, or work out how full the bin is. Any that sends over
  [LoRaWAN](lorawan.md), MQTT or HTTP will do.
- **A few readings a day.** One a day works too, but then everything is known a day later.
- **Where each bin is.** Set the position on the page of each device, under **Devices**.

## Add an area

![The settings of an area](images/waste-setup.png)

An area is what one truck empties. Paper and glass are areas of their own if other trucks collect them.

1. Give the sensors of all its bins the same label, such as `waste=waterfront`.
2. Open **Waste bins** and press **Add area**. Enter that label. The form says how many devices have it.
3. Choose the stream. If the sensor reads the distance down to the waste, enter what it reads in an empty bin and in a full one. The form says how full
   the first bin is by these numbers. Go and look whether that is right.
4. Say from how much a bin is to be emptied, 80 % if you leave it, and how many days a round looks ahead.
5. Click on the map where the truck sets out, and **Save**.

The server also goes through the readings of the last 90 days, so it knows the pace of each bin at once if the sensors are not new.

## The next round

The round has every bin that is at your limit, and those that get there within the days you choose. With **1 day** it holds what must
not wait until tomorrow. Before a long weekend, choose **3 days**.

- The numbers on the map are the stops in order. The way begins and ends where the truck sets out.
- **Download the round as CSV** gives the stops with their positions, for a printout or a navigation device.
- Below the map are bins whose sensor sent nothing for two days. Look at those too.

**The distance is in straight lines.** It is good for comparing rounds and for the order, not for the time it takes. It knows no
one-way streets, turns, rivers or how much fits in the truck.

## How each bin does

![All bins with how full they are and when they need a visit, and whether the trips were worth it](images/waste-bins.png)

- **A day** is how much a bin fills in a day, from the time since it was emptied and the times before, of which the last ones count most.
- **At 80 %** is when it reaches your limit at that pace.
- **Last emptied** comes from the sensor. Nobody has to press a button.

A big jump is only believed when the next reading says the same. A bag that lies right below the sensor looks like a full bin until it slips.

**Was it worth the trip?** says how full the bins were when somebody came. Many trips **too early** mean that you can come less often, many **too late**
that a bin is too small or the round comes too seldom. **Download as CSV** has each time of the last year.

## Alarms

Install the starter pack **Waste bins**. It has

- an alarm when bins are full to the brim, from 95 %,
- an alarm when sensors sent nothing for 50 hours,
- a serious alarm when a bin is at 70 °C or more, for sensors that also send the temperature: something may be burning. Have it
  [call somebody](alarm-calls.md),
- a dashboard.

The alarm for a hot bin needs the label `kind=waste-bin` on the devices and a stream `temperature` in °C. A sensor that sends once an hour sees a fire an
hour late. It is no fire alarm.

## How far to trust it

- The pace is an average. A fair, a holiday or a hot weekend fills a bin much faster. Look further ahead then.
- A sensor sees one spot. Waste piles up on one side, and a wet lid or a spider can fool it. Clean them now and then.
- Emptying is seen as a drop. A bin that was emptied at less than about 10 % is not counted.
- It was tried with made-up bins only, not with real sensors or trucks.

## Try it without a sensor

```sh
smctl packs install waste-bins my-workspace
smctl city-sim my-workspace --at 44.65,-63.60
```

Twelve bins on the waterfront fill up at their own pace. A truck empties all of them every fourth morning, so you see at once which visits were not needed. The past three months are there from the start.

All settings are under [Waste bins](../README.md#waste-bins) in the reference.
