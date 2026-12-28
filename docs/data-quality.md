# Data quality: which readings to trust

Sensors fail quietly. A frozen wind cup reports calm for days, a broken probe sends 727.9 °C, and a loose wire makes a value jump.
With quality checks the server looks at every reading as it arrives and marks it **good**, **suspect** or **bad**, before anything
else uses it.

![The Quality tab of a station with a broken road sensor and a wind sensor that is stuck](images/quality-tab.png)

The places and readings in these pictures are made up.

## What the marks do

| Mark | Means | What the server does |
| --- | --- | --- |
| **Good** | nothing speaks against it | uses it |
| **Suspect** | it is possible, but unlikely | uses it, and says so on whatever it starts |
| **Bad** | it cannot be right, the device says that its sensor fails, or a person took it out of use | keeps it, but leaves it out of alarms, calculations, flows, reports and road forecasts |

No reading is thrown away or changed. You can always see what the device sent.

**A suspect reading can start a warning.** That is on purpose: a real gale can look like a fault. The alarm then has the label
**suspect reading**, so that whoever gets it checks another way first. A suspect reading can end an alarm too.

**A bad reading ends no warning.** If the sensor behind an open alarm goes bad, the alarm stays on with the label **sensor is bad**,
until a reading that is not bad says that it is over.

![An alarm that a suspect reading started](images/quality-alarm.png)

## Switch it on

For road weather stations, install the starter pack **Road weather** and give each station the label `kind=road-weather`. If you
have the pack already, install it again; that also puts back the pack's own limits. The checks count from the next reading on.

For other devices, press **New calculation** under **Calculations** and choose the kind **Quality checks**.

![The limits of the road weather pack](images/quality-checks.png)

1. **Runs on:** which devices, by label. If two fit a device, the one with more labels checks it.
2. **Limits:** one line for each stream. The checks are [below](#the-checks).
3. **Try it with** a device before you save. It runs the checks over the readings of the last 7 days and says how many each one would
   have marked, and when first. A check that marks many readings of a sound sensor is too strict.

## The checks

| Check | Marks | Example |
| --- | --- | --- |
| **Possible** | bad | an air temperature of 727.9 °C, which some stations send for “no reading” |
| **The device says so** | bad | the station reports a fault of its road sensor |
| **Usual for the month** | suspect | 25 °C in January |
| **Jump** | suspect | 13 °C warmer than ten minutes before |
| **Stuck** | suspect | the same wind speed for 24 hours |
| **Agreement** | suspect or bad | a dew point above the air temperature |
| **Neighbours** | suspect | 10 °C away from the stations within 30 km |
| **Worked out** | suspect or bad | the coldest of two road sensors, when one of them is bad |

**Stuck** has exceptions, because some things do stand still: a road stays at 0 °C while ice melts, and the humidity stays near
100 % in fog.

**Neighbours** needs at least two others with a position and a good reading of the last 90 minutes. With fewer nothing is
compared. It compares with the middle value, so one broken neighbour does not spoil it.

## See it in charts and tables

![A temperature with one jump and an hour of bad readings](images/quality-chart.png)

A diamond on the line is a suspect reading. A cross at the bottom is where bad readings were left out. Point at one for the number.
Tiles and tables show the words **bad** and **suspect** beside a value.

The dashboard of the pack has the share of good readings, and a list of all stations with how many of their sensors are bad or
suspect now. The alarm **Sensor sends impossible readings** comes when a station sends bad readings for 15 minutes.

## When you know better

Open the device, choose the tab **Quality** and click a stream.

- **Take out of use…** marks every reading as bad, for example while a sensor waits for repair. Say why, and until when if you know.
- **Trust it anyway…** marks every reading as good, for example when a crew has checked that the value is right.
- **Limits of its own…** changes the limits for this device only, for example on a mountain that is always colder.
- **Let the checks decide again** ends either decision. If it was a mistake, it can undo the marks too.

![Taking a sensor out of use](images/quality-hold.png)

A decision can also count for readings from before, so that charts and new results leave them out. Alarms and results that are
already there stay as they are. Decisions are in the [operator log](alarms.md#the-operator-log) with the name and the reason.

To do any of this you need the role editor or higher. People who see the device through a share see the marks of the streams they may
read, but not the reasons that people wrote.

## How far to trust it

The limits of the road weather pack were tried on 43,561 real reports from 59 public stations in Ontario, 28 November to
27 December 2026:

- Every number that those stations send for “no reading”, such as 727.9 °C and 65535, was marked bad. There were 2,193 of them.
- Five stations sent an average wind of exactly 0 for longer than a day. One of them did so for 715 reports.
- One station had a dew point above its air temperature in 28 reports.
- Nothing else was marked, apart from one air temperature and one dew point that did not move for 6 hours.

Nobody has checked on site whether those sensors were really broken. The stations stand too far apart for the neighbour
check: none had two others within 30 km, so that check has only been tried with made-up readings.

The checks find sensors that fail plainly. A sensor that slowly drifts half a degree away looks fine to them.

For every setting, see the [main README](../README.md#quality-checks).
