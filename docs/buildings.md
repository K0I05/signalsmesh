# Buildings

A town hall is heated all weekend because somebody changed a schedule and forgot about it. Nobody is there to notice, and the bill comes two
months later. On the page **Buildings** you say when each building is open and which equipment should rest when it is not. The server then
says what runs although nobody is there, since when, what that costs and which schedule is wrong. It also compares your buildings with each
other, and each one with its own past.

![Two buildings: the town hall lost more than the arena while it was closed](images/buildings.png)

The town and its readings in these pictures are made up. The page **has not been tried in a real building yet**. It only watches: it switches
nothing on or off.

## What it needs

- **Whether equipment runs**: any reading that goes above a number while it runs, such as `running` 1 or 0, a fan's speed or its power. Building
  controllers with BACnet or Modbus are read by an [edge node](devices.md).
- **The meters** where energy comes in: a counter such as `energy_kwh` or the `volume` of a gas meter, or the power at the moment. Without
  them the page still says what runs while the building is closed, but not what the whole building uses.
- **The temperature outside**, to know what is usual in each weather, and the temperature of a room. Neither is a must.

A reading counts until the next one, but for no more than an hour. Send whether equipment runs at least every hour, not only when it changes.

## Add a building

1. Open **Buildings** and press **Add building**. If you already made it as an asset, for example on the page
   [Relationships](relationships.md), choose it under **Which**. Devices that it contains then come first in the lists.
2. Choose its **kind**, its **floor area** and its **region**. The region fills in the usual holidays and the carbon of the electricity there.
3. Enter the **opening hours**, one line for each group of days. The heating may start before people come: say how many minutes before
   opening and after closing equipment may run.
4. Add the **equipment** that should rest. Leave out what has to run all the time, like the ice plant of an arena.
5. Add the **meters** and the **price** of each kind of energy, from the bill.

![The settings of the town hall: its opening hours and holidays](images/buildings-settings.png)

The server works out the past from the readings that it has, up to 400 days, a week at a time. That takes a few minutes. It does so again
when you change the settings, so a corrected opening hour also corrects the figures of last month.

### Holidays and other days

Tick the holidays on which the building is closed. The page knows their dates for every year. Under **Other days with their own hours** you
enter the rest: a closed week, an election day, a tournament that goes on until midnight. The last line that fits a day counts, and it also
counts more than a holiday. A holiday on a weekend is **not** moved to the next Monday: enter that Monday yourself.

## Find the schedule that is wrong

Open a building. The first lines say what is going on.

![The town hall: its boiler and its ventilation run on Saturdays and Sundays, since when, and what that cost](images/building.png)

For each piece of equipment you see its usual week, from the last four weeks. Blue is when it runs, orange when it runs although the building
is closed, and the green line marks the opening hours. The page tells apart:

| It says | Look for |
| --- | --- |
| It hardly ever stops | a switch on *Hand*, or a controller without a schedule |
| It runs on Saturdays and Sundays | a schedule for seven days in place of five |
| It ran on holidays | a controller that does not know the holidays |
| It starts long before opening, or stops long after closing | a start time that was moved for one event or one cold week |

What happened only once does not count as a wrong schedule. It is under **When that was**.

**Heating that is needed does not count.** If you name a room and a temperature, heating may keep the room at it while the building is closed,
give or take one degree, and cooling the same. If the room has no reading, the page gives the equipment the benefit of the doubt.

## Compare buildings

The list shows for the last 30 whole days what each building lost while closed, its energy per square metre, cost and carbon. Choose what to
**sort by**. Compare energy per square metre only between buildings of the same **kind**: an arena makes ice, an office does not.

## Is it more than usual?

![Energy of the town hall for each day of three months, with the line of what is usual](images/building-energy.png)

From the days before the last four weeks the server learns how much the building uses in each weather, when it is open and when it is closed.
The white line is that amount. So a cold month does not look like waste, and a new boiler shows what it saves. It needs 40 days with
readings before the last four weeks and the temperature outside. The page only calls a difference one when it is more than 5 % and more than days
differ by chance.

## Get told

Install the starter pack **Municipal building**. It raises an alarm when equipment has been running for two hours while a building is closed,
and has a dashboard with all buildings. Its rule goes by the label `kind=building`, which the page gives to each building. Who gets an email or a
call is set under [Alarms](alarms.md).

The server also writes readings on the building itself, for your own rules, charts and automations:

| Reading | What it is |
| --- | --- |
| `building.open` | 1 while it is open, 0 while it is closed. An automation can start when it changes |
| `building.in_use` | the same with the minutes before and after |
| `closed.running` | how many pieces of equipment run although it is closed |
| `closed.minutes` | for how long the one that runs longest has been running |
| `closed.what` | their names |
| `energy.day` | kWh of the day before |

## Voltage in North America

The starter pack **Energy metering** alarms below 207 V and above 253 V, which fits 230 V. Give a meter that measures 120 V the label
`grid=north-america` as well: its limits are then 114 and 126 V, the normal range at the service entrance in
[ANSI C84.1](https://www.pacificpower.net/content/dam/pcorp/documents/en/pp-rmp/power-quality-standards/1C_2_1_PF.pdf). For a meter that
measures between two phases (208, 240, 480 or 600 V), copy the rules and set your own limits.

## Try it without a building

```sh
smctl packs install municipal-building my-workspace
smctl packs install energy-metering my-workspace
smctl city-sim my-workspace
```

[`smctl city-sim`](relationships.md#try-it-without-an-arena) sets up the arena and the town hall of these pictures with 100 days of readings.
The heating and the ventilation of the town hall have been running through the weekends for three weeks.

## Where the figures come from

- **Cost** is energy times your price. Demand charges, prices that change with the time of day, and fees that stay the same whatever you use
  are not in it. Where these matter, it is less exact than the bill.
- **Carbon** of electricity is the 2026 figure of each Canadian province, and that of gas, oil and propane are national ones, from
  [Environment and Climate Change Canada](https://www.canada.ca/en/environment-climate-change/services/climate-change/pricing-pollution-how-it-will-work/output-based-pricing-system/federal-greenhouse-gas-offset-system/emission-factors-reference-values.html).
  For the United States and elsewhere, enter your own next to the price.
- **Heat in fuels** is the higher heating value from
  [Statistics Canada](https://www150.statcan.gc.ca/n1/pub/57-601-x/2010004/appendix-appendice1-eng.htm): a cubic metre of natural gas is 10.6 kWh.
- **Holidays** of a region are the paid ones for most workers there. Public buildings often keep more, so check them. No list is filled in for the
  prairies, British Columbia and the territories yet.

## What it does not do yet

- It does not change setpoints or schedules.
- A meter reading that arrives more than two days late is only counted after you save the settings again.
- In a time zone with a half hour, like Newfoundland, hours are sorted into open and closed exactly, but the picture of the week is half an
  hour off.
- People outside the workspace of a building do not see its energy, also when the building is shared with them.
