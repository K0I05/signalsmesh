# Livestock barns

In a closed barn the fans are the animals' air. When they stop on a hot day, somebody has to know within minutes, also at night. The
starter pack **Livestock barn** watches heat, ammonia, carbon dioxide, fans, power and water, and calls people until one of them takes care
of it.

![A dairy barn in which one of three fans stands still, with the heat stress index rising](images/barn-dashboard.png)

The farm in these pictures is made up, and its barn is simulated. The pack **has not been tried in a real barn yet**.

> **Keep the barn's own controller and its own alarm.** SignalsMesh does not run the ventilation and does not replace an alarm that works
> without the internet. It comes on top.

## Set it up

1. Open **Starter packs** and install **Livestock barn**.
2. Add your devices, or edit the ones that you have, and give them these labels:

   | Device | Labels | Readings |
   | --- | --- | --- |
   | Climate sensor, at the height of the animals | `kind=barn-climate` and `animals=dairy`, `pigs` or `poultry` | `temperature` °C, `humidity` %, `ammonia` ppm, `co2` ppm |
   | Fan | `kind=barn-fan` | `running` 1 or 0, `wanted` 1 while the controller asks for it, `power` kW |
   | Electrical panel | `kind=barn-power` | `voltage` V, `power` kW, `energy` counter in kWh |
   | Water meter | `kind=barn-water` | `water_total` counter in litres |

   A device needs only the readings that it has. Without `wanted`, a fan should always run. A controller or a power meter with Modbus is read
   by an [edge node](devices.md), and sensors with LoRaWAN or MQTT send by themselves.
3. Open **Alarms**, then **Call lists**. The rules of the pack call a list named **Barn**. If you have none, the page says so: press
   **Make it** and enter [who is called, in which order](alarm-calls.md).

   ![The Call lists tab says that nine alarm rules call a list that does not exist yet](images/barn-call-list.png)

4. Test it: switch a fan off at its breaker while the controller asks for it, and see who gets called. Do it again after each change.

## When a fan stops

A fan that should run and does not raises an alarm after a minute. The first person on the list gets a text and a call. If they do not
answer in time, the next one does.

![The first person missed the call, the second one was called and took care of it, and the first one got a text about that](images/barn-phones.png)

If you say how the barn is connected on the page [Relationships](relationships.md) (the panel feeds the fan, the fan feeds the barn with air,
the barn serves the herd), the alarm also names what it affects. When the heat alarm follows, it shows the fan as its likely cause.

![The alarms of the fan and of the heat that followed](images/barn-alarms.png)

## What it warns about

Those marked with a phone call the list **Barn**. Change any limit under **Alarms**, **Rules** or **Calculations**.

| | Dairy cattle | Pigs | Poultry | |
| --- | --- | --- | --- | --- |
| Heat stress | index 80 high, 90 severe | index 79 danger, 84 emergency | 34 °C | ☎ |
| Fan stands still though it should run | 1 minute | 1 minute | 1 minute | ☎ |
| Voltage below 90 V (set it higher where 230 V is normal) | at once | at once | at once | ☎ |
| Climate sensor is silent | 10 minutes | 10 minutes | 10 minutes | ☎ |
| Carbon dioxide above 3000 ppm | 15 minutes | 15 minutes | 15 minutes | ☎ |
| Ammonia above 25 ppm | 15 minutes | 15 minutes | 15 minutes | |
| Ammonia above the target | 10 ppm for an hour | | 20 ppm for an hour | |
| Water runs far faster than usual at this time of day | 10 minutes | 10 minutes | 10 minutes | |
| Water use in 24 hours | 30 % less or 60 % more than in the three days before | the same | the same | |

**The heat stress index** puts temperature and humidity together, because animals that cannot sweat much lose less heat in damp air. At 26 °C
and 60 % it is 74, at 32 °C and 75 % it is 85. The levels:

- Dairy cattle: mild from 68, moderate from 72, high from 80, severe from 90.
- Pigs: alert from 74, danger from 79, emergency from 84.
- Poultry: no index. Young birds want it warmer than old ones, so set the temperature to a few degrees above what your flock needs at its age.

**Water** is compared with the three days before, in two ways:

- **The last 60 minutes against the same time of day.** It is worked out with every reading, so a broken pipe that doubles the use is
  noticed within about an hour. Too much is half more than in the busiest of the hours around this time on the days before, plus a tenth of an average hour.
  It starts after two days. A small leak shows at night, when the animals drink little.
- **The last 24 hours against the days before.** It starts after about three days. Animals that drink less are often the first sign of an illness
  or of a blocked line. A slow leak shows here as well, but only after many hours, and a hot day can look the same.

"Water per hour" in the chart carries the time at which the hour **began**, and is written five minutes after it ended. So its newest
value looks one to two hours old, and that is right. "Last hour" in the table is up to date.

## Where the limits come from

- Index: the common formula with the air temperature in °F and the relative humidity,
  `F - 0.55 × (1 - humidity / 100) × (F - 58)`, as in [Progressive Dairy](https://agproud.com/topics/herd-health/how-do-i-determine-how-do-i-calculate-temperature-humidity-index-thi).
- Dairy levels: [University of Florida](https://ask.ifas.ufl.edu/publication/AN356), and 68 as the start from
  [Wisconsin](https://dairy.extension.wisc.edu/?p=191) and [Minnesota](https://extension.umn.edu/dairy-milking-cows/heat-stress-dairy-cattle).
- Pig levels: [a review of heat stress in pigs](https://pmc.ncbi.nlm.nih.gov/articles/PMC7201167).
- Carbon dioxide 3000 ppm and ammonia 20 ppm: the
  [European rules for broilers](https://legislation.gov.uk/eudr/2007/43/annex/II/division/2/data.pdf). We use the carbon dioxide limit for all
  animals, as a sign that too little air is changed.
- Ammonia 10 ppm for dairy: the [Canadian code of practice](https://www.nfacc.ca/pdfs/codes/dairy/DairyCattle_23_FINAL.pdf). 25 ppm is where
  [Alberta](https://www1.agric.gov.ab.ca/$Department/deptdocs.nsf/all/agdex8271) draws the line for people who work there for eight hours.
- Water down by 30 %: [Minnesota, for pigs](https://extension.umn.edu/swine-nutrition/using-water-intake-monitor-pig-performance). We use it
  for all animals.
- **Our own choices**, to be set to your barn: 34 °C for poultry, 60 % more water in a day and half more in an hour, 90 V, and how long each one has to last.

Ask your veterinarian or ventilation adviser which limits fit your animals. The rules of your country may ask for more.

## What it does not do

- It switches nothing. Fans, curtains and heaters stay with the barn controller.
- It cannot call anybody while the internet or the server is down. Run the server somewhere else than in the barn: then the alarm for a silent
  climate sensor also covers a line that went dead with the power.
- A sensor for ammonia drifts in barn air. Enter it under **Calibrations** ([how](measurement.md)) so that you know when it is due.

## Try it without a barn

`smctl barn-sim` sets up a dairy barn with three fans on a hot day. After three minutes one fan stops for 25 minutes, and the air gets warm
and stale:

```sh
smctl packs install livestock-barn my-workspace
smctl barn-sim my-workspace
```

With `smctl phone-sim` and a list **Barn** ([how](alarm-calls.md#try-it-without-an-account)) the simulated phones ring too. Leave the program running, or the barn goes silent, which is an alarm as well. It adds eight things labelled `barn=simulated`, so use a workspace of its own.
