# Buildings

A town hall is heated all weekend because somebody changed a schedule and forgot about it. Nobody is there to notice, and the bill comes two
months later. On the page **Buildings** you say when each building is open and which equipment should rest when it is not. The server then
says what runs although nobody is there, since when, what that costs and which schedule is wrong. It also compares your buildings with each
other, and each one with its own past.

![Two buildings: the town hall lost more than the arena while it was closed](images/buildings.png)

The town and its readings in these pictures are made up. The page **has not been tried in a real building yet**. By itself it switches nothing
on or off. The only thing it changes is a [setpoint](#ask-for-another-temperature) that one person asked for and another one approved.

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

## Put rooms on a drawing

![The ground floor of the town hall: somebody asked for 21 °C in the council chamber until ten in the evening](images/building-rooms.png)

Under **Rooms** you see each floor with its rooms and their temperature. Blue is too cold, green comfortable and orange too warm. While the
building is not in use, rooms are grey: nobody minds a cold office at night.

1. Open a building and press **Add a floor**. Give it a name and choose a **drawing**: SVG, PNG or JPEG. Save a PDF or a CAD drawing as one of
   these first. Without a drawing you get squared paper.
2. Drag across a room to mark it. For a room with more corners, click them one after the other, and the first one again to finish.
3. Give the room a **name** and choose the device that measures its **temperature**. Comfortable is 20 to 25 °C unless you say otherwise: a gym or
   an archive has its own limits.
4. If the thermostat takes a new setpoint, choose it under **Its setpoint is changed on**, with the lowest and the highest value that
   people can ask for, and the usual one.

A room can also need **fresh air**. If the device that measures its temperature sends `co2` in ppm too, the page shows it, and calls the
room *stuffy* above 1,000 ppm. Choose another device under **Its CO₂ comes from**, or another number, where that fits better.

![Marking the rooms of a floor on its drawing](images/building-floor-edit.png)

The browser turns the drawing into a picture before it sends it, and the server keeps the picture and not your file. Only people of the
workspace of the building see it, also when the building is shared. Floors are not part of the YAML that `smctl` exports: a backup of the
database has them.

## Ask for another temperature

The council meets at seven and its chamber is kept at 17 °C. Click the room and press **Ask for another temperature**. Say how warm, until
when, and why.

- **Anybody in the workspace can ask**, also a viewer. Nothing is sent by asking.
- **Somebody who may send commands to the thermostat approves**, in the room or under [Approvals](highway-corridor.md#decide-what-goes-up). It has to be somebody else than the one
  who asked. For a building that one person looks after, switch that off in its settings.
- **It goes back by itself** at the time you gave, to the usual setpoint of the room. Without a usual one it goes back to what it was when you asked.
  *For good* leaves it as it is.
- Whoever asked can take it back. A request that nobody answers ends after a day, or when its time is up.

There is one open request for each setpoint. When a new one is approved, it takes the place of the one before. The [log](alarms.md#the-operator-log) and the
history under Approvals keep who asked, who approved and why.

The rule of two people is about this page. Somebody who may send commands can still write to the thermostat on its own page, and
that is in the log too. A thermostat that is tagged *Do not operate* takes no change, and one that has to go back does so once the tag is gone.
A thermostat that is offline at that time gets the command when it comes back within a day.

For the thermostat the change is a normal command, `write` with `{"stream": "setpoint", "value": 21}`: over MQTT, HTTP, or through an edge
node to BACnet and Modbus. See [Commands](devices.md#commands).

## Find what is broken

Heating that is wrong for months often feels fine: a stuck cooling valve just makes the boiler work harder. Install the starter pack
**Heating and ventilation faults** (`hvac-faults`). It looks for these:

| Alarm | When | Look for | Needs |
| --- | --- | --- | --- |
| Heats and cools at the same time | both valves more than 5 % open for 30 minutes | a leaking or stuck valve, two controllers that work against each other | `heating_valve`, `cooling_valve` |
| Cools although the air outside is cold enough | cooling valve open for an hour, and outside more than 2.8 °C colder than the supply setpoint | an outside air damper that does not open | `cooling_valve`, `outside_air`, `supply_setpoint` |
| Supply air is off its setpoint | by more than 1.7 °C for an hour | a valve, a coil or a filter | `supply_temperature`, `supply_setpoint` |
| Air temperatures cannot be right | mixed air is more than 1.7 °C colder or warmer than both outside and return air for 30 minutes | a sensor that is wrong or in the wrong place | `mixed_air`, `outside_air`, `return_air` |
| Ventilation does not start | asked to run but stands still for 5 minutes | a belt, a breaker, a switch on *Off* | `running`, `wanted` |
| Boiler starts too often | more than 6 starts in an hour | a boiler that is too large, a setpoint with too little slack | `starts`, a counter |
| Room does not get warm | more than 2 °C below its setpoint for 2 hours | a radiator valve, a heater, an open window | `temperature`, `setpoint` |

The rules go by labels: `kind=air-handler`, `kind=boiler` and `kind=thermostat`. A rule stays quiet for equipment that does not send what it
needs. All rules for air handlers but the one about the fan do not count while `running` is 0. If a building lets its rooms get cold at night, have
the thermostat report the setpoint of that moment, or the last rule alarms every night.

The first four follow the rules for air handlers that the US National Institute of Standards and Technology published and tried in real
buildings ([NISTIR 6994](https://nvlpubs.nist.gov/nistpubs/Legacy/IR/nistir6994.pdf)), with its 1.7 °C of tolerance and 1.1 °C for the warmth of the
fan. The 5 % for valves, the durations and the last three rules are our own start. Change them under **Alarm rules** and
**Calculations** to fit your equipment.

### Too little fresh air, or too much

People breathe out carbon dioxide, so the air of a room tells whether enough fresh air comes in for those who are there. Outside it has
about 430 ppm. The same pack has three rules for it:

| Alarm | When | Look for | Needs |
| --- | --- | --- | --- |
| Room needs fresh air | above 1,000 ppm for 30 minutes | more people than the room is made for, a closed damper or window | `co2` of a thermostat |
| Too little fresh air | above 1,000 ppm in the air that comes back, for 30 minutes while it runs | an outside air damper that is stuck or set too low | `return_co2` of an air handler |
| Ventilates although hardly anybody is there | below 500 ppm for 2 hours while it runs | hours or a fan speed that could be lower | `return_co2` of an air handler |

1,000 ppm is what [Health Canada](https://www.canada.ca/en/health-canada/services/publications/healthy-living/residential-indoor-air-quality-guidelines-carbon-dioxide.html)
recommends as the mean over 24 hours in homes. It is a good point to look at the ventilation, not a limit between healthy and unhealthy: the
engineers' society [ASHRAE](https://www.ashrae.org/file%20library/about/government%20affairs/public%20policy%20resources/briefs/indoor-carbon-dioxide--ventilation-and-indoor-air-quality.pdf)
warns against reading it that way. The 500 ppm and the durations are our own start. SignalsMesh does not move dampers by itself: a
controller in the building should do that.

## Compare buildings

The list shows for the last 30 whole days what each building lost while closed, its energy per square metre, cost and carbon. Choose what to
**sort by**. Compare energy per square metre only between buildings of the same **kind**: an arena makes ice, an office does not.

## Tenants

In an office tower most of the energy is used by companies who rent a floor. They rarely see how much, because the bill for the whole tower
goes to its owner. If a tenant has a **meter of its own**, give it a page that shows its energy and nobody else's.

![The tenants of an office tower with what each of them used, and what is left for lifts, corridors and heating](images/building-tenants.png)

1. Open the building and press **Add a tenant** under **Tenants**. Only an **admin** of the building's workspace can do this, because it lets
   other people see something.
2. Enter its **name**, **where** it is, its **floor area** and its **first day**.
3. Add **its own meters**: only those that count nothing but this tenant.
4. Choose **who sees its page**: the people of a workspace that belongs to the tenant. If it is not one of yours, find it by its slug. Left
   out, only the people of the building see the page.

When a tenant moves out, enter its **last day** and add the next one from the day after with the same meter. Each sees its own days only.

**Everything else** in the list is what the building's meters count without those of the tenants: lifts, corridors, shared heating and
cooling, and floors that have no meter here. It is worked out from days on which all meters have readings.

### What a tenant sees

People of the tenant's workspace open **Buildings** and find it under **What you rent**.

![The page of a design studio: something uses 6 kW all night since the middle of the month](images/building-tenant.png)

- What it used in the last 30 days, the cost at the building's prices, and how much of that was while the building was closed.
- Whether that is more than usual in the same weather, with the same rules as [for a building](#is-it-more-than-usual).
- Its usual power **over the day**. What is left at night never rests: servers, fridges, or something that somebody forgot.
- Each month, and all days or months as a CSV file.

A tenant does **not** see other tenants, what the whole building uses, devices, equipment, rooms, or days before its first and after its last.
It can change nothing. A viewer role in its own workspace is enough.

The figures are **not a bill**. A share of the lifts and the shared heating is not in them, nor are fixed fees. Whether you may charge
tenants by such a meter depends on the law where you are. In Canada a meter that decides what a tenant pays has to be of an approved type,
verified and sealed ([Measurement Canada](https://ised-isde.canada.ca/site/measurement-canada/en/laws-and-requirements/information-attribution-and-use-revenue-meters-under-electricity-and-gas-inspection-act)).

## Is it more than usual?

![Energy of the town hall for each day of three months, with the line of what is usual](images/building-energy.png)

From the days before the last four weeks the server learns how much the building uses in each weather, when it is open and when it is closed.
The white line is that amount. So a cold month does not look like waste, and a new boiler shows what it saves. It needs 40 days with
readings before the last four weeks and the temperature outside. The page only calls a difference one when it is more than 5 % and more than days
differ by chance.

## The year, for the city

Some cities want the energy of each large building once a year. **The year, for the city** on the page of a building has it by month.

![The office tower by month, with a file for each kind of energy and its limit of carbon](images/building-year.png)

- **Montreal** wants the monthly energy of the year before by **June 30**, for buildings from 2,000 m² or 25 dwellings
  ([by-law 21-042](https://montreal.ca/en/articles/law-concerning-ghg-emission-disclosures-and-ratings-large-buildings-20548)).
- **New York** limits the carbon of most buildings over 25,000 ft². The report is due on **May 1**, and each tonne above the limit costs $268
  ([Local Law 97](https://www.nyc.gov/assets/buildings/pdf/ll97_emissions.pdf)).

Both use the free website ENERGY STAR Portfolio Manager. SignalsMesh sends nothing there. It gives you a CSV file for each kind of
energy, with the first day, the last day, the use and the cost of each month. In Portfolio Manager open the meter, and enter the lines or paste them
without the first one. Check the dates and the unit there before you save. We have **not tried this with a real account yet**.

Three things to know:

- **Only complete months are in the file.** Montreal wants no estimates. For a month with missing days use the bill, and if you have
  bills for all months, use those: they are what the city can check.
- Montreal also asks for the **billing demand** in kW for electricity. That is on the bill, and SignalsMesh does not have it.
- The **cost** is energy times your price, without fixed fees.

### A limit on its carbon

Enter one in the settings, in kg of CO₂ for each square metre in a year, and the page says how much of it is used up, or what being above
costs. For an office in New York (the [rule](https://www.nyc.gov/assets/buildings/rules/1_RCNY_103-14.pdf) has the other kinds of building):

| | 2024 to 2029 | 2030 to 2034 |
| --- | --- | --- |
| Limit | 81.6 kg per m² (0.00758 t per ft²) | 29.0 kg per m² (0.002690852 t per ft²) |
| Carbon of electricity, next to its price | 0.289 kg per kWh | 0.145 kg per kWh |
| Carbon of natural gas | 0.181 kg per kWh | 0.181 kg per kWh |

This is an estimate to plan with. In New York a registered design professional certifies the report, and there are
credits that the page does not know.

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
smctl packs install hvac-faults my-workspace
smctl city-sim my-workspace
```

[`smctl city-sim`](relationships.md#try-it-without-an-arena) sets up the arena, the town hall and the office tower of these pictures with 100
days of readings.
The heating and the ventilation of the town hall have been running through the weekends for three weeks. Its ventilation heats and cools at the
same time, and the heater of the clerk's office is broken. In the meeting room the air is stuffy on working days. Its thermostats take setpoints: ask for 21 °C in the council chamber, have a second
user approve it, and watch the room get warm in half an hour.

The tower has five tenants and one who moved out. To see the page as a tenant does, make a workspace for it, invite a second user there, and
choose that workspace under **Who sees its page**.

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

- It does not change schedules, and changes a setpoint only when people ask for it.
- It draws no heat map between sensors, and one drawing shows one floor.
- A meter reading that arrives more than two days late is only counted after you save the settings again.
- In a time zone with a half hour, like Newfoundland, hours are sorted into open and closed exactly, but the picture of the week is half an
  hour off.
- People outside the workspace of a building do not see its energy, also when the building is shared with them. Tenants see
  [their own](#tenants).
- It does not split the energy of lifts, corridors and shared heating between tenants, and writes no bills.
